package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/secretscrypto"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

type secretsRemote interface {
	SecretsOrigin() string
	PullSecrets(context.Context, string) ([]byte, error)
	PushSecrets(context.Context, string, []byte, bool, string, string) (string, error)
}

type secretsBaseline struct {
	Origin      string `json:"origin"`
	Repo        string `json:"repo"`
	Revision    string `json:"revision"`
	Fingerprint string `json:"fingerprint"`
	PlainHash   string `json:"plain_hash"`
}

func secretsPlainHash(plain []byte) string {
	sum := sha256.Sum256(plain)
	return hex.EncodeToString(sum[:])
}

// This file belongs to this worktree, never the shared context object store.
const secretsBaselinePath = ".cxt/secrets-baseline.json"

// loadSecretsBaseline reads what the last push or pull recorded. Its Revision
// is empty when there was none.
func loadSecretsBaseline(remote secretsRemote, cwd, repo string) (secretsBaseline, error) {
	baseline := secretsBaseline{Origin: remote.SecretsOrigin(), Repo: repo}
	raw, err := providerfs.ReadRepoFile(cwd, secretsBaselinePath)
	if errors.Is(err, os.ErrNotExist) {
		return baseline, nil
	}
	if err != nil {
		return baseline, err
	}
	if err := json.Unmarshal(raw, &baseline); err != nil {
		return baseline, fmt.Errorf("invalid secrets baseline: %w", err)
	}
	if baseline.Origin != remote.SecretsOrigin() || baseline.Repo != repo {
		return baseline, fmt.Errorf("secrets baseline belongs to another repository or server; preserve .cxtsecrets and remove %s before pulling the correct version", secretsBaselinePath)
	}
	return baseline, nil
}

// fetchSecrets reads and decrypts the list on the server.
func fetchSecrets(ctx context.Context, remote secretsRemote, repo, pass string) (plain, revision, fingerprint string, err error) {
	raw, err := remote.PullSecrets(ctx, repo)
	if err != nil {
		return "", "", "", fmt.Errorf("could not read server secrets: %w", err)
	}
	var meta struct {
		Revision string `json:"revision"`
	}
	if err = json.Unmarshal(raw, &meta); err != nil {
		return "", "", "", err
	}
	if meta.Revision == "" {
		return "", "", "", fmt.Errorf("server does not support secrets edit revisions; update the server")
	}
	var env secretscrypto.Envelope
	if err = json.Unmarshal(raw, &env); err != nil {
		return "", "", "", err
	}
	plain, err = secretscrypto.Decrypt(pass, env, repo)
	return plain, meta.Revision, env.Fingerprint, err
}

// sendSecrets encrypts the list and replaces the revision given.
func sendSecrets(ctx context.Context, remote secretsRemote, repo, pass string, plain []byte, rotate bool, fingerprint, revision string) (newRevision, newFingerprint string, err error) {
	env, err := secretscrypto.Encrypt(pass, string(plain), repo)
	if err != nil {
		return "", "", err
	}
	env.UpdatedAt = time.Now().UTC()
	raw, err := json.Marshal(env)
	if err != nil {
		return "", "", err
	}
	newRevision, err = remote.PushSecrets(ctx, repo, raw, rotate, fingerprint, revision)
	if err == nil && newRevision == "" {
		err = fmt.Errorf("missing secrets revision acknowledgment")
	}
	return newRevision, env.Fingerprint, err
}

func saveSecretsBaseline(cwd string, baseline secretsBaseline, plain []byte) error {
	baseline.PlainHash = secretsPlainHash(plain)
	raw, err := json.Marshal(baseline)
	if err != nil {
		return err
	}
	return providerfs.WriteRepoFileAtomic(cwd, secretsBaselinePath, raw, 0600)
}

func secretsConflict(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "secrets_conflict") || strings.Contains(err.Error(), "rotate_conflict"))
}

// keepSecretsIgnored makes sure that Git ignores .cxtsecrets in the folder
// before cxt writes a value to it. It could be committed otherwise, and Claude
// Code shows what a command changed in files Git does not ignore, and keeps it
// in its records. Outside a Git repository there is nothing to do.
func keepSecretsIgnored(ctx context.Context, root string) error {
	ignored := func() (bool, string) {
		check := exec.CommandContext(ctx, "git", "-C", root, "check-ignore", "-q", "--", capture.SecretsFile)
		check.Env = append(os.Environ(), "LC_ALL=C")
		var said strings.Builder
		check.Stderr = &said
		return check.Run() == nil, said.String()
	}
	is, said := ignored()
	if is || strings.Contains(said, "not a git repository") {
		return nil
	}
	if err := githooks.EnsureExcluded(root); err != nil {
		return fmt.Errorf(".cxtsecrets was not written: Git cannot be told to ignore it: %w", err)
	}
	if is, _ := ignored(); !is {
		return errors.New(".cxtsecrets was not written: Git does not ignore .cxtsecrets here, because it is tracked or a .gitignore takes it back in. Correct that first (git rm --cached .cxtsecrets, if it is tracked)")
	}
	return nil
}

func syncSecrets(ctx context.Context, withLock func(context.Context, string, func() error) error, remote secretsRemote, cwd, repo, sub, pass string, rotate, force bool) error {
	if withLock == nil {
		return fmt.Errorf("secrets lock unavailable")
	}
	return withLock(ctx, cwd, func() error {
		baseline, err := loadSecretsBaseline(remote, cwd, repo)
		if err != nil {
			return err
		}
		plain, readErr := providerfs.ReadRepoFile(cwd, ".cxtsecrets")
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return readErr
		}
		if sub == "push" {
			if readErr != nil {
				return fmt.Errorf(".cxtsecrets not found")
			}
			if err := secretscrypto.ValidatePassphrase(pass); err != nil {
				if rotate {
					return err
				}
				fmt.Fprintf(os.Stderr, "warning: %v; required for --rotate\n", err)
			}
			if baseline.Revision == "" {
				_, err := remote.PullSecrets(ctx, repo)
				if !errors.Is(err, domain.ErrNotFound) {
					if err != nil {
						return err
					}
					return fmt.Errorf("no editing baseline for existing server secrets; keep a copy of .cxtsecrets, pull and compare before applying your edits")
				}
				baseline.Revision = "absent"
			}
			revision, fingerprint, err := sendSecrets(ctx, remote, repo, pass, plain, rotate, baseline.Fingerprint, baseline.Revision)
			if err != nil {
				if secretsConflict(err) {
					return fmt.Errorf("secrets changed since your last pull; your .cxtsecrets draft is unchanged. Copy it aside, pull --force, compare and reapply edits before pushing: %w", err)
				}
				return err
			}
			baseline.Revision, baseline.Fingerprint = revision, fingerprint
		} else {
			if err := keepSecretsIgnored(ctx, cwd); err != nil {
				return err
			}
			decrypted, revision, fingerprint, err := fetchSecrets(ctx, remote, repo, pass)
			if err != nil {
				return err
			}
			if readErr == nil && string(plain) != decrypted && !force && (baseline.PlainHash == "" || baseline.PlainHash != secretsPlainHash(plain)) {
				return fmt.Errorf("local .cxtsecrets has unsaved edits; preserve a copy and use pull --force only after reviewing the overwrite")
			}
			plain = []byte(decrypted)
			if err = providerfs.WriteRepoFileAtomic(cwd, ".cxtsecrets", plain, 0600); err != nil {
				return err
			}
			baseline.Revision, baseline.Fingerprint = revision, fingerprint
		}
		if err := saveSecretsBaseline(cwd, baseline, plain); err != nil {
			return fmt.Errorf("secrets %s completed, but baseline persistence failed; keep your draft and pull before editing again: %w", sub, err)
		}
		fmt.Printf("✓ Secrets %s completed; editing revision recorded\n", sub)
		return nil
	})
}
