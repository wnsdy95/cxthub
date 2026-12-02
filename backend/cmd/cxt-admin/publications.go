//go:build postgres

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

const publicationsUsage = `usage: cxt-admin publications --by branch-push [--repo REPO] [--json] [--detail] [--reopen] [--refresh-usage] [--dir DIR]
Lists, per repository, what a branch push opened of sessions before the
server stopped opening that way: each session with such a range (uploader,
records and events, when, branch), the records and events of it that no range
that counts covers any more, the sessions spawned at a point only such a
range opened, and the pushes of those branches with when the server saw each
beside the pushed commit's committer time. Such ranges stay stored and count
for nobody but the uploader.
By default it prints a summary whose size has a bound whatever the data, to
fit a job log: per repository the sessions that hide records or events, the
spawned sessions grouped by parent and the pushes per branch, each list its
largest first with the rest counted. --detail prints every session, range,
spawned session and push instead, which can run to thousands of lines that a
job log may cut. --json prints either as JSON; the summary as JSON takes
about ten times the lines of the text, so give a job log the text. The last
line, on standard error, says the run finished: a log without it was cut.
Without --reopen or --refresh-usage nothing is changed. --reopen runs the
publication rule once for each repository listed, before it is listed again;
it only adds what commits and spawn points open now. --refresh-usage computes
the token-usage open flags of the sessions listed again. Both write as the
server's own workers do, to repositories of either document identity. Every
option can also be given as PUBLICATIONS_<OPTION> in the environment
(PUBLICATIONS_BY=branch-push, PUBLICATIONS_REOPEN=true, ...), as the job of
deploy/render-publications.yaml gives them; an argument wins over its
variable. Requires CXT_POSTGRES_DSN, as the API's account; it runs while the
API serves. Directory: --dir, CXT_MIGRATIONS_DIR, schemas/db/migrations.`

type publicationsOptions struct {
	directory    string
	by           string
	repo         domain.ContentHash
	json         bool
	detail       bool
	reopen       bool
	refreshUsage bool
}

// parsePublicationsOptions reads the arguments, each defaulting to its
// PUBLICATIONS_ variable, as the Render job's image has no shell to pass
// arguments with.
func parsePublicationsOptions(args []string, getenv func(string) string) (publicationsOptions, error) {
	env := func(name string) string { return strings.TrimSpace(getenv("PUBLICATIONS_" + name)) }
	directory := strings.TrimSpace(getenv("CXT_MIGRATIONS_DIR"))
	if directory == "" {
		directory = "schemas/db/migrations"
	}
	switches := map[string]bool{}
	for _, name := range []string{"JSON", "DETAIL", "REOPEN", "REFRESH_USAGE"} {
		if value := env(name); value != "" {
			on, err := strconv.ParseBool(value)
			if err != nil {
				return publicationsOptions{}, fmt.Errorf("PUBLICATIONS_%s must be true or false", name)
			}
			switches[name] = on
		}
	}
	var options publicationsOptions
	var repo string
	flags := flag.NewFlagSet("publications", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&options.directory, "dir", directory, "migration bundle directory")
	flags.StringVar(&options.by, "by", env("BY"), "what opened the ranges listed: branch-push")
	flags.StringVar(&repo, "repo", env("REPO"), "only this repository, by its identifier")
	flags.BoolVar(&options.json, "json", switches["JSON"], "print the summary, or with --detail the whole audit, as JSON")
	flags.BoolVar(&options.detail, "detail", switches["DETAIL"], "print the whole audit instead of its summary")
	flags.BoolVar(&options.reopen, "reopen", switches["REOPEN"], "run the publication rule once for each repository listed")
	flags.BoolVar(&options.refreshUsage, "refresh-usage", switches["REFRESH_USAGE"], "compute the token-usage open flags of the sessions listed again")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return publicationsOptions{}, flag.ErrHelp
		}
		return publicationsOptions{}, errors.New("invalid publications arguments\n" + publicationsUsage)
	}
	switch {
	case flags.NArg() != 0:
		return publicationsOptions{}, errors.New("unexpected publications arguments\n" + publicationsUsage)
	case options.by != "branch-push":
		return publicationsOptions{}, errors.New("publications needs --by branch-push, the only kind it lists\n" + publicationsUsage)
	case strings.TrimSpace(options.directory) == "":
		return publicationsOptions{}, errors.New("publications --dir requires a nonempty migration directory")
	}
	if repo = strings.TrimSpace(repo); repo != "" {
		if domain.ValidateContentHash(domain.ContentHash(repo)) != nil {
			return publicationsOptions{}, errors.New("publications --repo takes a repository identifier, a content hash")
		}
		options.repo = domain.ContentHash(repo)
	}
	return options, nil
}

func runPublications(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	options, err := parsePublicationsOptions(args, os.Getenv)
	if errors.Is(err, flag.ErrHelp) {
		_, err := fmt.Fprintln(stderr, publicationsUsage)
		return err
	}
	if err != nil {
		return err
	}
	dsn := strings.TrimSpace(os.Getenv("CXT_POSTGRES_DSN"))
	if dsn == "" {
		return errors.New("CXT_POSTGRES_DSN is required for publications; PostgreSQL only")
	}
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return errors.New("CXT_POSTGRES_DSN must be a valid PostgreSQL connection string")
	}
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return errors.New("publications PostgreSQL connection failed; check CXT_POSTGRES_DSN")
	}
	defer storage.Close()
	if err := storage.VerifyMigrations(ctx, options.directory); err != nil {
		return fmt.Errorf("publications needs the database of this release; run cxt-admin migrate first: %w", err)
	}
	audit, err := app.NewService(storage, storage, storage).AuditBranchPushPublications(inbound.WithSystemActor(ctx),
		app.AnchoredPublicationAuditOptions{Repo: options.repo, Reopen: options.reopen, RefreshUsage: options.refreshUsage, At: time.Now().UTC()})
	if err != nil {
		return fmt.Errorf("publications: %w", err)
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	switch {
	case options.detail && options.json:
		err = encoder.Encode(audit)
	case options.detail:
		err = writePublicationAudit(stdout, audit)
	case options.json:
		err = encoder.Encode(summarizePublicationAudit(audit))
	default:
		err = writePublicationSummary(stdout, summarizePublicationAudit(audit))
	}
	if err != nil {
		return err
	}
	if !options.reopen && !options.refreshUsage {
		if _, err := fmt.Fprintln(stderr, "nothing was changed; --reopen gives spawned sessions back what their parents' commits open, --refresh-usage computes the usage open flags again"); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(stderr, publicationsFinished(audit))
	return err
}

// writePublicationAudit prints the whole audit for a reader (--detail): one
// block for each repository listed.
func writePublicationAudit(w io.Writer, audit domain.AnchoredPublicationAudit) error {
	var out strings.Builder
	if len(audit.Repos) == 0 {
		out.WriteString("no repository holds a range a branch push opened\n")
	}
	spans := func(list [][2]int) string {
		if len(list) == 0 {
			return "none"
		}
		parts := make([]string, 0, len(list))
		for _, span := range list {
			parts = append(parts, fmt.Sprintf("%d-%d", span[0], span[1]-1))
		}
		return strings.Join(parts, ",")
	}
	for _, repo := range audit.Repos {
		fmt.Fprintf(&out, "repository %s %s\n", repo.Repo, repo.Address)
		fmt.Fprintf(&out, "  sessions with a branch-push range: %d\n", len(repo.Sessions))
		for _, session := range repo.Sessions {
			fmt.Fprintf(&out, "    %s/%s by %s; hidden records %s, events %s\n", session.Provider, session.SessionID, session.Uploader, spans(session.HiddenRecords), spans(session.HiddenEvents))
			for _, opened := range session.Ranges {
				fmt.Fprintf(&out, "      records %d-%d, events %d+%d, opened %s by a push of %s\n", opened.FirstOrdinal, opened.LastOrdinal, opened.FirstEvent, opened.Events,
					opened.At.UTC().Format(time.RFC3339), opened.Branch)
			}
		}
		fmt.Fprintf(&out, "  spawned sessions resting on hidden records: %d\n", len(repo.Children))
		for _, child := range repo.Children {
			stored := "not stored"
			if child.SpawnStored {
				stored = "stored, not counted"
			}
			fmt.Fprintf(&out, "    %s/%s by %s, spawned in %s at record %d (%s); hidden records %s, events %s\n", child.Provider, child.SessionID, child.Uploader,
				child.Parent, child.SpawnOrdinal, stored, spans(child.HiddenRecords), spans(child.HiddenEvents))
		}
		fmt.Fprintf(&out, "  pushes of those branches: %d\n", len(repo.Pushes))
		for _, push := range repo.Pushes {
			committed := "commit not read"
			if push.CommittedAt != nil {
				committed = "committed " + push.CommittedAt.UTC().Format(time.RFC3339)
			}
			fmt.Fprintf(&out, "    %s %s seen %s, %s\n", push.Branch, push.SHA, push.SeenAt.UTC().Format(time.RFC3339), committed)
		}
		if audit.Reopened {
			reopened := "none"
			if len(repo.Reopened) > 0 {
				reopened = strings.Join(repo.Reopened, ", ")
			}
			fmt.Fprintf(&out, "  reopened: %s\n", reopened)
		}
	}
	if audit.UsageRefreshed {
		out.WriteString("usage open flags computed again for the sessions listed\n")
	}
	_, err := io.WriteString(w, out.String())
	return err
}
