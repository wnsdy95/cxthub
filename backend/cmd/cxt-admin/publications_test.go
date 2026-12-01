//go:build postgres

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestParsePublicationsOptions(test *testing.T) {
	none := func(string) string { return "" }
	repo := string(domain.HashContent([]byte("repository")))
	for name, args := range map[string][]string{
		"a listing":               {"--by", "branch-push"},
		"a listing as JSON":       {"--by", "branch-push", "--json"},
		"one repository":          {"--by", "branch-push", "--repo", repo},
		"a reopening":             {"--by", "branch-push", "--reopen"},
		"usage refreshed":         {"--by", "branch-push", "--refresh-usage"},
		"a listing in a bundle":   {"--dir", "/migrations", "--by", "branch-push"},
		"both switches, as a job": {"--by=branch-push", "--reopen", "--refresh-usage", "--json"},
	} {
		options, err := parsePublicationsOptions(args, none)
		if err != nil {
			test.Fatalf("%s: %v", name, err)
		}
		if options.by != "branch-push" || options.json != (name == "a listing as JSON" || name == "both switches, as a job") {
			test.Fatalf("%s: %+v", name, options)
		}
		if options.reopen != (name == "a reopening" || name == "both switches, as a job") || options.refreshUsage != (name == "usage refreshed" || name == "both switches, as a job") {
			test.Fatalf("%s: the switches are %+v", name, options)
		}
		if (options.repo == domain.ContentHash(repo)) != (name == "one repository") {
			test.Fatalf("%s: the repository is %q", name, options.repo)
		}
		if want := map[bool]string{true: "/migrations", false: "schemas/db/migrations"}[name == "a listing in a bundle"]; options.directory != want {
			test.Fatalf("%s: the directory is %q", name, options.directory)
		}
	}
	if options, err := parsePublicationsOptions([]string{"--by", "branch-push"}, func(name string) string {
		return map[string]string{"CXT_MIGRATIONS_DIR": " /bundle "}[name]
	}); err != nil || options.directory != "/bundle" {
		test.Fatalf("the directory from the environment: %+v %v", options, err)
	}
	// The Render job's image has no shell: every option comes from its
	// variable too, and an argument wins over it.
	environment := map[string]string{"PUBLICATIONS_BY": " branch-push ", "PUBLICATIONS_REPO": repo, "PUBLICATIONS_JSON": "true",
		"PUBLICATIONS_REOPEN": "TRUE", "PUBLICATIONS_REFRESH_USAGE": "1"}
	options, err := parsePublicationsOptions(nil, func(name string) string { return environment[name] })
	if err != nil || options.by != "branch-push" || options.repo != domain.ContentHash(repo) || !options.json || !options.reopen || !options.refreshUsage {
		test.Fatalf("the variables: %+v %v", options, err)
	}
	options, err = parsePublicationsOptions([]string{"--refresh-usage=false", "--json=false"}, func(name string) string { return environment[name] })
	if err != nil || options.json || !options.reopen || options.refreshUsage {
		test.Fatalf("arguments over the variables: %+v %v", options, err)
	}
	for name, value := range map[string]string{"PUBLICATIONS_JSON": "yes", "PUBLICATIONS_REOPEN": "now", "PUBLICATIONS_REFRESH_USAGE": "2", "PUBLICATIONS_BY": "commit", "PUBLICATIONS_REPO": "acme/app"} {
		variables := map[string]string{"PUBLICATIONS_BY": "branch-push", name: value}
		if _, err := parsePublicationsOptions(nil, func(key string) string { return variables[key] }); err == nil {
			test.Fatalf("%s=%s was taken", name, value)
		}
	}
	for name, args := range map[string][]string{
		"nothing":               {},
		"another kind":          {"--by", "commit"},
		"no kind":               {"--reopen"},
		"a repository name":     {"--by", "branch-push", "--repo", "acme/app"},
		"an argument left over": {"--by", "branch-push", "extra"},
		"an unknown option":     {"--by", "branch-push", "--apply"},
		"an empty directory":    {"--dir", " ", "--by", "branch-push"},
		"a kind without value":  {"--by"},
	} {
		if _, err := parsePublicationsOptions(args, none); err == nil {
			test.Fatalf("%s was taken", name)
		}
	}
	if _, err := parsePublicationsOptions([]string{"--help"}, none); !errors.Is(err, flag.ErrHelp) {
		test.Fatalf("help: %v", err)
	}
}

func TestPublicationsNeedsTheDatabaseBeforeOpeningIt(test *testing.T) {
	test.Setenv("CXT_POSTGRES_DSN", "")
	var stdout, stderr bytes.Buffer
	if err := runPublications(context.Background(), []string{"--by", "branch-push"}, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "CXT_POSTGRES_DSN is required") || stdout.Len() != 0 {
		test.Fatalf("without a database: %v %q", err, stdout.String())
	}
	test.Setenv("CXT_POSTGRES_DSN", "postgres://user:synthetic-secret@[::1:bad")
	if err := runPublications(context.Background(), []string{"--by", "branch-push"}, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "must be a valid PostgreSQL connection string") || strings.Contains(err.Error(), "synthetic-secret") {
		test.Fatalf("an invalid connection string: %v", err)
	}
	stderr.Reset()
	if err := runPublications(context.Background(), []string{"--help"}, &stdout, &stderr); err != nil || !strings.Contains(stderr.String(), "cxt-admin publications --by branch-push") {
		test.Fatalf("help: %v %q", err, stderr.String())
	}
}

// The listing an operator reads names each session, what of it is hidden,
// the spawned sessions resting on it and the pushes of the branches named.
func TestPublicationAuditIsPrintedForAReader(test *testing.T) {
	at := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	committed := at.Add(-time.Minute)
	repo := domain.HashContent([]byte("repository"))
	audit := domain.AnchoredPublicationAudit{Reopened: true, UsageRefreshed: true, Repos: []domain.AnchoredPublicationAuditRepo{{
		Repo: repo, Address: "https://cxthub.example/acme/app",
		Sessions: []domain.AnchoredPublicationAuditEntry{{Provider: domain.ProviderClaude, SessionID: "parent", Uploader: "u_alice",
			Ranges:        []domain.AnchoredPublicationAuditRange{{FirstOrdinal: 4, LastOrdinal: 9, FirstEvent: 6, Events: 12, At: at, Branch: "topic"}},
			HiddenRecords: [][2]int{{4, 10}}, HiddenEvents: [][2]int{{6, 18}}}},
		Children: []domain.AnchoredPublicationAuditChild{{Provider: domain.ProviderClaude, SessionID: "agent-1", Uploader: "u_alice", Parent: "parent", SpawnOrdinal: 5, SpawnStored: true,
			HiddenRecords: [][2]int{{0, 3}}, HiddenEvents: [][2]int{}}},
		Pushes:   []domain.AnchoredPublicationAuditPush{{Branch: "topic", SHA: strings.Repeat("a", 40), SeenAt: at, CommittedAt: &committed}, {Branch: "topic", SHA: strings.Repeat("b", 40), SeenAt: at}},
		Reopened: []string{"claude/agent-2"},
	}}}
	var out bytes.Buffer
	if err := writePublicationAudit(&out, audit); err != nil {
		test.Fatal(err)
	}
	for _, line := range []string{
		"repository " + string(repo) + " https://cxthub.example/acme/app",
		"  sessions with a branch-push range: 1",
		"    claude/parent by u_alice; hidden records 4-9, events 6-17",
		"      records 4-9, events 6+12, opened 2031-01-02T03:04:05Z by a push of topic",
		"  spawned sessions resting on hidden records: 1",
		"    claude/agent-1 by u_alice, spawned in parent at record 5 (stored, not counted); hidden records 0-2, events none",
		"  pushes of those branches: 2",
		"    topic " + strings.Repeat("a", 40) + " seen 2031-01-02T03:04:05Z, committed 2031-01-02T03:03:05Z",
		"    topic " + strings.Repeat("b", 40) + " seen 2031-01-02T03:04:05Z, commit not read",
		"  reopened: claude/agent-2",
		"usage open flags computed again for the sessions listed",
	} {
		if !strings.Contains(out.String(), line+"\n") {
			test.Errorf("the listing lacks %q:\n%s", line, out.String())
		}
	}
	out.Reset()
	if err := writePublicationAudit(&out, domain.AnchoredPublicationAudit{}); err != nil || out.String() != "no repository holds a range a branch push opened\n" {
		test.Fatalf("an empty audit: %q %v", out.String(), err)
	}
}
