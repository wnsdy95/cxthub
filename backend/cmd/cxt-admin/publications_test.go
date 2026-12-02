//go:build postgres

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
		"the whole listing":       {"--by", "branch-push", "--detail"},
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
		if options.detail != (name == "the whole listing") {
			test.Fatalf("%s: the summary or the detail: %+v", name, options)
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
		"PUBLICATIONS_DETAIL": "true", "PUBLICATIONS_REOPEN": "TRUE", "PUBLICATIONS_REFRESH_USAGE": "1"}
	options, err := parsePublicationsOptions(nil, func(name string) string { return environment[name] })
	if err != nil || options.by != "branch-push" || options.repo != domain.ContentHash(repo) || !options.json || !options.detail || !options.reopen || !options.refreshUsage {
		test.Fatalf("the variables: %+v %v", options, err)
	}
	options, err = parsePublicationsOptions([]string{"--refresh-usage=false", "--json=false", "--detail=false"}, func(name string) string { return environment[name] })
	if err != nil || options.json || options.detail || !options.reopen || options.refreshUsage {
		test.Fatalf("arguments over the variables: %+v %v", options, err)
	}
	for name, value := range map[string]string{"PUBLICATIONS_JSON": "yes", "PUBLICATIONS_DETAIL": "all", "PUBLICATIONS_REOPEN": "now", "PUBLICATIONS_REFRESH_USAGE": "2", "PUBLICATIONS_BY": "commit", "PUBLICATIONS_REPO": "acme/app"} {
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

// The summary, the default output, names per repository what hides most and
// counts the rest: the sessions that hide records or events, the spawned
// sessions grouped by parent, and the pushes per branch.
func TestPublicationSummaryIsPrintedForAReader(test *testing.T) {
	at := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	committed := at.Add(-time.Minute)
	repo := domain.HashContent([]byte("repository"))
	child := func(id, parent string, ordinal int, stored bool, records [][2]int) domain.AnchoredPublicationAuditChild {
		return domain.AnchoredPublicationAuditChild{Provider: domain.ProviderClaude, SessionID: id, Uploader: "u_alice", Parent: parent, SpawnOrdinal: ordinal, SpawnStored: stored,
			HiddenRecords: records, HiddenEvents: [][2]int{}}
	}
	audit := domain.AnchoredPublicationAudit{Reopened: true, UsageRefreshed: true, Repos: []domain.AnchoredPublicationAuditRepo{{
		Repo: repo, Address: "https://cxthub.example/acme/app",
		Sessions: []domain.AnchoredPublicationAuditEntry{
			{Provider: domain.ProviderClaude, SessionID: "covered", Uploader: "u_bob", Ranges: []domain.AnchoredPublicationAuditRange{{Branch: "topic", At: at}},
				HiddenRecords: [][2]int{}, HiddenEvents: [][2]int{}},
			{Provider: domain.ProviderClaude, SessionID: "parent", Uploader: "u_alice", Ranges: []domain.AnchoredPublicationAuditRange{
				{FirstOrdinal: 4, LastOrdinal: 9, FirstEvent: 6, Events: 12, At: at, Branch: "topic"}, {FirstOrdinal: 10, LastOrdinal: 11, At: at, Branch: "main"}},
				HiddenRecords: [][2]int{{4, 10}}, HiddenEvents: [][2]int{{6, 18}}},
		},
		Children: []domain.AnchoredPublicationAuditChild{
			child("agent-1", "parent", 5, true, [][2]int{{0, 3}}), child("agent-2", "parent", 9, false, [][2]int{{0, 2}}),
			child("agent-3", "parent", 7, true, [][2]int{{1, 3}}), child("agent-4", "other", -1, false, [][2]int{{0, 2}}),
		},
		Pushes: []domain.AnchoredPublicationAuditPush{{Branch: "topic", SHA: strings.Repeat("a", 40), SeenAt: at, CommittedAt: &committed},
			{Branch: "main", SHA: strings.Repeat("c", 40), SeenAt: at, CommittedAt: &committed}, {Branch: "topic", SHA: strings.Repeat("b", 40), SeenAt: at.Add(time.Hour)}},
		Reopened: []string{"claude/agent-2"},
	}}}
	var out bytes.Buffer
	if err := writePublicationSummary(&out, summarizePublicationAudit(audit)); err != nil {
		test.Fatal(err)
	}
	want := strings.Join([]string{
		"repository " + string(repo) + " https://cxthub.example/acme/app",
		"  sessions with a branch-push range: 2, 1 hiding 6 records and 12 events",
		"    claude/parent by u_alice: hides 6 records and 12 events; 2 ranges of topic, main",
		"  spawned sessions resting on hidden records: 4 in 2 parents, hiding 9 records and 0 events",
		"    in claude/parent: 3 sessions spawned at records 5-9, 1 with nothing of the parent stored at its point, hiding 7 records and 0 events; e.g. claude/agent-1, claude/agent-2, claude/agent-3",
		"    in claude/other: 1 session spawned, 1 with nothing of the parent stored at its point, hiding 2 records and 0 events; e.g. claude/agent-4",
		"  pushes of those branches: 3 on 2 branches",
		"    topic: 2 pushes seen 2031-01-02T03:04:05Z to 2031-01-02T04:04:05Z, the last to " + strings.Repeat("b", 40) + ", commit not read",
		"    main: 1 push seen 2031-01-02T03:04:05Z to 2031-01-02T03:04:05Z, the last to " + strings.Repeat("c", 40) + ", committed 2031-01-02T03:03:05Z",
		"  reopened: 1 session, e.g. claude/agent-2",
		"total: 1 repository; 2 sessions with a branch-push range (1 hiding 6 records and 12 events), 4 spawned sessions resting on hidden records (hiding 9 records and 0 events), 3 pushes, 1 session reopened",
		"usage open flags computed again for the sessions listed",
	}, "\n") + "\n"
	if out.String() != want {
		test.Fatalf("the summary:\n%s\nwant:\n%s", out.String(), want)
	}
	out.Reset()
	if err := writePublicationSummary(&out, summarizePublicationAudit(domain.AnchoredPublicationAudit{})); err != nil || out.String() != "no repository holds a range a branch push opened\n" {
		test.Fatalf("an empty audit: %q %v", out.String(), err)
	}
}

// publicationTestAudit is an audit of repos repositories, each with
// sessions sessions hiding records, children spawned sessions in parents
// parents, and pushes pushes on branches branches, all reopened.
func publicationTestAudit(repos, sessions, children, parents, pushes, branches int) domain.AnchoredPublicationAudit {
	at := time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC)
	audit := domain.AnchoredPublicationAudit{Reopened: true, UsageRefreshed: true, Repos: []domain.AnchoredPublicationAuditRepo{}}
	for r := 0; r < repos; r++ {
		repo := domain.AnchoredPublicationAuditRepo{Repo: domain.HashContent([]byte(fmt.Sprint("repository ", r))), Address: fmt.Sprintf("https://cxthub.example/acme/app-%d", r),
			Sessions: []domain.AnchoredPublicationAuditEntry{}, Children: []domain.AnchoredPublicationAuditChild{}, Pushes: []domain.AnchoredPublicationAuditPush{}, Reopened: []string{}}
		for s := 0; s < sessions; s++ {
			ranges := []domain.AnchoredPublicationAuditRange{}
			for b := 0; b < 6; b++ {
				ranges = append(ranges, domain.AnchoredPublicationAuditRange{FirstOrdinal: b, LastOrdinal: b, At: at, Branch: fmt.Sprintf("branch-%d", b)})
			}
			repo.Sessions = append(repo.Sessions, domain.AnchoredPublicationAuditEntry{Provider: domain.ProviderCodex, SessionID: fmt.Sprintf("session-%d", s), Uploader: "u_alice",
				Ranges: ranges, HiddenRecords: [][2]int{{0, s + 1}}, HiddenEvents: [][2]int{{0, 2 * (s + 1)}}})
		}
		for c := 0; c < children; c++ {
			id := fmt.Sprintf("child-%d", c)
			repo.Children = append(repo.Children, domain.AnchoredPublicationAuditChild{Provider: domain.ProviderCodex, SessionID: id, Uploader: "u_alice",
				Parent: fmt.Sprintf("parent-%d", c%parents), SpawnOrdinal: 59142 + c, SpawnStored: true, HiddenRecords: [][2]int{{0, 100}}, HiddenEvents: [][2]int{{0, 200}}})
			repo.Reopened = append(repo.Reopened, "codex/"+id)
		}
		for p := 0; p < pushes; p++ {
			repo.Pushes = append(repo.Pushes, domain.AnchoredPublicationAuditPush{Branch: fmt.Sprintf("branch-%d", p%branches), SHA: fmt.Sprintf("%040x", p), SeenAt: at.Add(time.Duration(p) * time.Minute)})
		}
		audit.Repos = append(audit.Repos, repo)
	}
	return audit
}

// The summary's size has a bound whatever the data, as a job log keeps only
// so many lines: twice the data prints as many lines, of which the last ones
// still say how much there was.
func TestPublicationSummaryHasABoundWhateverTheData(test *testing.T) {
	// One repository as the production audit found it: one parent with 249
	// spawned sessions is one line. The lines: the repository, its
	// sessions and the 14 that hide, its spawned sessions and their parent,
	// its pushes and their branch, the reopened, the totals, the usage.
	var out bytes.Buffer
	if err := writePublicationSummary(&out, summarizePublicationAudit(publicationTestAudit(1, 14, 249, 1, 3, 1))); err != nil {
		test.Fatal(err)
	}
	if lines := strings.Count(out.String(), "\n"); lines != 1+1+14+1+1+1+1+1+1+1 ||
		!strings.Contains(out.String(), "    in codex/parent-0: 249 sessions spawned at records 59142-59390, hiding 24900 records and 49800 events; e.g. codex/child-0, codex/child-1, codex/child-2\n") ||
		!strings.Contains(out.String(), "  reopened: 249 sessions, e.g. codex/child-0, codex/child-1, codex/child-2\n") {
		test.Fatalf("the summary of one repository (%d lines):\n%s", lines, out.String())
	}
	// Every list longer than it names.
	bound := summaryRepos*(1+1+summarySessions+1+1+summaryGroups+1+1+summaryGroups+1+1) + 3
	measure := func(scale int) (string, string, publicationsSummary) {
		test.Helper()
		summary := summarizePublicationAudit(publicationTestAudit(summaryRepos+3*scale, (summarySessions+5)*scale, 400*scale, (summaryGroups+4)*scale, 60*scale, (summaryGroups+2)*scale))
		var text, encoded bytes.Buffer
		if err := writePublicationSummary(&text, summary); err != nil {
			test.Fatal(err)
		}
		encoder := json.NewEncoder(&encoded)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(summary); err != nil {
			test.Fatal(err)
		}
		return text.String(), encoded.String(), summary
	}
	text, encoded, summary := measure(1)
	larger, largerEncoded, largerSummary := measure(2)
	if lines := strings.Count(text, "\n"); lines != bound || strings.Count(larger, "\n") != bound {
		test.Fatalf("the summary is %d and %d lines, not %d", lines, strings.Count(larger, "\n"), bound)
	}
	if strings.Count(encoded, "\n") != strings.Count(largerEncoded, "\n") || len(larger) > 2*len(text) || len(larger) > 128<<10 {
		test.Fatalf("the summary grew with the data: %d and %d bytes, JSON %d and %d lines", len(text), len(larger), strings.Count(encoded, "\n"), strings.Count(largerEncoded, "\n"))
	}
	for _, line := range []string{"    and 5 more sessions hiding records or events\n", "    and 4 more parents\n", "    and 2 more branches\n", "and 3 more repositories: "} {
		if !strings.Contains(text, line) {
			test.Errorf("the summary lacks %q:\n%s", line, text)
		}
	}
	totals := largerSummary.Totals
	if totals.Repos != summaryRepos+6 || totals.Sessions != totals.Repos*(summarySessions+5)*2 || totals.SessionsHiding != totals.Sessions ||
		totals.Children != totals.Repos*800 || totals.ChildHiddenRecords != totals.Children*100 || totals.ChildHiddenEvents != totals.Children*200 ||
		totals.Pushes != totals.Repos*120 || totals.Reopened != totals.Children || largerSummary.MoreRepos == nil || largerSummary.MoreRepos.Repos != 6 {
		test.Fatalf("the totals: %+v, more %+v", totals, largerSummary.MoreRepos)
	}
	// The sessions named are those that hide the most.
	if named := summary.Repos[0].Hiding; len(named) != summarySessions || named[0].Session != fmt.Sprintf("codex/session-%d", summarySessions+4) ||
		named[0].HiddenRecords != summarySessions+5 || len(named[0].Branches) != summaryExamples || named[0].MoreBranches != 3 {
		test.Fatalf("the sessions named: %+v", named)
	}
}

// The last line says the run ended and what it changed: a job log without
// it was cut.
func TestPublicationsFinishedSaysWhatWasChanged(test *testing.T) {
	audit := publicationTestAudit(2, 1, 3, 1, 1, 1)
	for want, flags := range map[string][2]bool{
		"publications: finished: 2 repositories listed; nothing was changed":                                  {false, false},
		"publications: finished: 2 repositories listed; reopened 6 sessions":                                  {true, false},
		"publications: finished: 2 repositories listed; usage open flags computed again":                      {false, true},
		"publications: finished: 2 repositories listed; reopened 6 sessions; usage open flags computed again": {true, true},
	} {
		audit.Reopened, audit.UsageRefreshed = flags[0], flags[1]
		if got := publicationsFinished(audit); got != want {
			test.Errorf("%v: %q", flags, got)
		}
	}
	if got := publicationsFinished(domain.AnchoredPublicationAudit{}); got != "publications: finished: 0 repositories listed; nothing was changed" {
		test.Errorf("an empty audit: %q", got)
	}
}
