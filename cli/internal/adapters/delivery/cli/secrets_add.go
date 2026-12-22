package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// secretsAddTries is how often adding is tried when others change the list.
const secretsAddTries = 3

// secretsAddWait is how long the answer is waited for: Claude Code writes its
// records a moment after the agent goes on.
var secretsAddWait = 3 * time.Second

// addSecrets puts values in the newest .cxtsecrets of the team and in the
// local file, under the lock of push and pull. It never sends what the person
// changed in the local file and did not push: then it sends nothing.
func addSecrets(ctx context.Context, withLock func(context.Context, string, func() error) error, remote secretsRemote, cwd, repo, pass string, values []string) error {
	if withLock == nil {
		return errors.New("secrets lock unavailable")
	}
	return withLock(ctx, cwd, func() error {
		baseline, err := loadSecretsBaseline(remote, cwd, repo)
		if err != nil {
			return err
		}
		local, err := providerfs.ReadRepoFile(cwd, capture.SecretsFile)
		here := err == nil
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		known := baseline.Revision != ""
		switch {
		case known && (!here || baseline.PlainHash != secretsPlainHash(local)):
			return errors.New("your .cxtsecrets has edits you have not pushed, and they are not sent for you. Push them first (cxt secrets push), or take the team's list instead (cxt secrets pull --force)")
		case !known && here:
			return errors.New("your .cxtsecrets was never pushed or pulled on this computer, and it is not sent for you. If the team has no list yet, share yours: cxt secrets push. If it has one, keep a copy of yours, run cxt secrets pull --force and add what is missing")
		}
		for try := 1; ; try++ {
			plain, revision, fingerprint, err := fetchSecrets(ctx, remote, repo, pass)
			if !known && errors.Is(err, domain.ErrNotFound) {
				plain, revision, fingerprint, err = "", "absent", "", nil
			}
			if err != nil {
				return err
			}
			list, changed, err := capture.AddSecretLines([]byte(plain), values)
			if err != nil {
				return err
			}
			if changed {
				revision, fingerprint, err = sendSecrets(ctx, remote, repo, pass, list, false, fingerprint, revision)
				if secretsConflict(err) && try < secretsAddTries {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(time.Duration(try) * 100 * time.Millisecond):
					}
					continue
				}
				if err != nil {
					return err
				}
			}
			// An editor does not take the lock.
			now, err := providerfs.ReadRepoFile(cwd, capture.SecretsFile)
			if err == nil && !here || err != nil && !errors.Is(err, os.ErrNotExist) || string(now) != string(local) {
				return errors.New("the team has it now, but your .cxtsecrets changed meanwhile and was left as it is. Keep a copy of your edits, run cxt secrets pull --force and add them again")
			}
			if err := providerfs.WriteRepoFileAtomic(cwd, capture.SecretsFile, list, 0600); err != nil {
				return fmt.Errorf("the team has it now, but your .cxtsecrets could not be written; run cxt secrets pull: %w", err)
			}
			baseline.Revision, baseline.Fingerprint = revision, fingerprint
			if err := saveSecretsBaseline(cwd, baseline, list); err != nil {
				return fmt.Errorf("the team has it now, but its revision could not be recorded; run cxt secrets pull --force before you edit .cxtsecrets: %w", err)
			}
			return nil
		}
	})
}

// runSecretsAdd is cxt secrets add --suspected. In a person's terminal
// running it is the person's answer. Anywhere else it needs one, given in an
// agent session. Without it the string stays masked on this computer and its
// question stays open: marking it answered could take the place of an answer
// the tool has not written yet.
func runSecretsAdd(ctx context.Context, c *Container, cwd, typed string, t suspectedTerminal) error {
	if c == nil || c.Suspected == nil {
		return errors.New("session record reader unavailable")
	}
	code, number := suspectedCode(typed)
	ref := suspectedRef(code, number)
	if t.person {
		asked, _, err := c.Suspected.Reveal(ctx, cwd, code)
		if err != nil {
			return err
		}
		// One string named alone may have been answered about before. Of
		// several, those are left as they are.
		if number == 0 && len(asked.Strings) == 1 {
			number = asked.Strings[0].Number
		}
		if _, err := c.Suspected.Answer(ctx, cwd, code, number, domain.SuspectedTeamKey); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		return addSuspected(ctx, c, cwd, []string{ref}, t)
	}
	why := ""
	for until := time.Now().Add(secretsAddWait); why == ""; {
		refused, _ := c.Suspected.Take(ctx, cwd)
		for _, each := range refused {
			if each.Session == t.session && each.Ref == ref && each.Answer == domain.SuspectedTeamKey {
				why = suspectedDoubts[each.Why]
			}
		}
		asked, _, err := c.Suspected.Reveal(ctx, cwd, code)
		if err != nil {
			return err
		}
		open := false
		for _, each := range asked.Strings {
			if number != 0 && each.Number != number {
				continue
			}
			if each.Answer == domain.SuspectedTeamKey {
				return addSuspected(ctx, c, cwd, []string{ref}, t)
			}
			open = open || each.Answer == ""
		}
		if why == "" && (!open || t.session == "" || !time.Now().Before(until)) {
			why = "no person said so"
		}
		if why == "" {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	return fmt.Errorf("%s was not added to the team keys: %s. The string stays as it was, masked on this computer unless a person said that it is not a secret. The person can add it in their own terminal, in this repository: %s", ref, why, secretsAddCommand(ref))
}

func suspectedRef(code string, number int) string {
	if number == 0 {
		return code
	}
	return fmt.Sprintf("%s.%d", code, number)
}

func secretsAddCommand(ref string) string { return "cxt secrets add --suspected " + ref }

// addSuspected adds to the team keys the strings of refs that a person said
// to add. When it fails they stay masked on this computer, and it can be run
// again.
func addSuspected(ctx context.Context, c *Container, cwd string, refs []string, t suspectedTerminal) error {
	type one struct {
		code   string
		number int
	}
	var adding []one
	var values []string
	failed := func(err error) error {
		again := ""
		for _, ref := range refs {
			again += "\n  " + secretsAddCommand(ref)
		}
		return fmt.Errorf("not added to the team keys: %w\nIt stays masked on this computer. To try again, in this repository:%s", err, again)
	}
	for _, ref := range refs {
		code, number := suspectedCode(ref)
		asked, found, err := c.Suspected.Reveal(ctx, cwd, code)
		if err != nil {
			return failed(err)
		}
		for _, each := range asked.Strings {
			if number != 0 && each.Number != number || each.Answer != domain.SuspectedTeamKey {
				continue
			}
			value, ok := found[each.Number]
			if !ok {
				return failed(fmt.Errorf("%s.%d is no longer in the records on this computer", code, each.Number))
			}
			adding = append(adding, one{code, each.Number})
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		return failed(errors.New("every string it names was answered about in another way; name one alone, as in S-7Q4K.2"))
	}
	if err := shareSecrets(ctx, c, cwd, values); err != nil {
		return failed(err)
	}
	for _, each := range adding {
		// They are masked for the team now, whatever becomes of this note.
		_, _ = c.Suspected.Answer(ctx, cwd, each.code, each.number, domain.SuspectedMaskHere)
	}
	fmt.Fprintf(t.out, "✓ Added to the team keys (.cxtsecrets, shared encrypted): %d. Others mask it after their next cxt secrets pull.\n", len(values))
	uploadAgain(c, cwd, t, "with it masked as a team key")
	return nil
}

// noSecretsPassphrase never leads an agent to ask for the passphrase.
func noSecretsPassphrase(goos string) error {
	enter := "read -rs CXT_SECRETS_PASSPHRASE && export CXT_SECRETS_PASSPHRASE"
	if goos == "windows" {
		enter = "$env:CXT_SECRETS_PASSPHRASE = Read-Host 'Team passphrase'   (PowerShell)"
	}
	return errors.New("no team passphrase on this computer. Never type or ask for it in a conversation. The person enters it in their own terminal, in this repository, and then runs the command below there:\n  " + enter)
}

// keepSecretsIgnored makes sure that Git ignores .cxtsecrets before a value is
// written to it. It could be committed otherwise, and Claude Code shows what a
// command changed in files Git does not ignore, and keeps it in its records.
func keepSecretsIgnored(ctx context.Context, root string) error {
	ignored := func() bool {
		return exec.CommandContext(ctx, "git", "-C", root, "check-ignore", "-q", "--", capture.SecretsFile).Run() == nil
	}
	if ignored() {
		return nil
	}
	if err := githooks.EnsureExcluded(root); err != nil {
		return err
	}
	if !ignored() {
		return errors.New("Git does not ignore .cxtsecrets here: it is tracked, or a .gitignore takes it back in. Correct that first (git rm --cached .cxtsecrets, if it is tracked)")
	}
	return nil
}

func shareSecrets(ctx context.Context, c *Container, cwd string, values []string) error {
	if err := requireRemote(cwd); err != nil {
		return err
	}
	roots, err := gitctx.ResolveRepositoryRoots(ctx, cwd)
	if err != nil {
		return err
	}
	if err := keepSecretsIgnored(ctx, roots.WorktreeRoot); err != nil {
		return err
	}
	conn, err := c.Connection.Connect(ctx, roots.WorktreeRoot)
	if err != nil {
		return err
	}
	repo := string(conn.Repo.ID)
	pass := os.Getenv("CXT_SECRETS_PASSPHRASE")
	if pass == "" {
		pass = loadStoredPassphrase(repo)
	}
	if pass == "" {
		return noSecretsPassphrase(runtime.GOOS)
	}
	remote, ok := c.Settings.(secretsRemote)
	if !ok {
		return errors.New("secrets client unavailable")
	}
	return addSecrets(ctx, c.WithSecretsLock, remote, roots.WorktreeRoot, repo, pass, values)
}
