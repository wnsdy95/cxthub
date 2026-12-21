package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The uploader's computer's name reaches no other reader through any read of
// sessions, worktrees, notes, collectors or search while the uploader does not
// show it; it does once the uploader shows it, and stops again once hidden.
// The uploader always reads it.
func TestComputerNamesReachOtherReadersOnlyWhileShown(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	system := systemTestContext()
	alice, bob, visitor := anchoredActor("member-a"), anchoredActor("member-b"), context.Background()
	const computer = "Alex-Kims-MacBook-Pro"
	pushed := provider.chain(1, "")
	provider.heads["main"] = pushed
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	for _, user := range []domain.User{{ID: "member-a", Username: "alex", Email: "alex@example.test", Name: "Alex"}, {ID: "member-b", Username: "blake", Email: "blake@example.test", Name: "Blake"}} {
		if err := fixture.storage.UpsertUser(system, user); err != nil {
			t.Fatal(err)
		}
	}
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Machine: computer,
		Content: &domain.AnchoredContent{Events: 2, Parts: []domain.AnchoredContentPart{{Doc: anchoredPublicationDoc(t, fixture, 2), Events: 2}}},
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
				Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}},
				Origin:  &domain.AnchoredOrigin{Kind: domain.AnchoredOriginLocal, Computer: computer}},
		},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ReportWorktrees(alice, repo, domain.WorktreeReport{Machine: computer, Worktrees: []domain.WorktreeReportEntry{{Name: "app", Branch: "main"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateAnchoredNote(alice, repo, domain.AnchoredNoteTarget{Kind: domain.AnchoredNoteWorktree, Worktree: "app", Machine: computer}, "a worktree note"); err != nil {
		t.Fatal(err)
	}
	if err := service.ReportCollector(alice, repo, domain.CollectorReport{Machine: computer, Version: "1.2.3",
		Pushes: []domain.CollectorPush{{Branch: "main", SHA: pushed, At: 1_700_000_000}}}); err != nil {
		t.Fatal(err)
	}

	// Everything a reader reads of the repository, as one document.
	readAll := func(who context.Context) string {
		t.Helper()
		var answers []any
		add := func(answer any, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			answers = append(answers, answer)
		}
		add(service.GetAnchoredSession(who, repo, domain.ProviderClaude, "session-1"))
		add(service.ListAnchoredSessions(who, repo))
		add(service.AnchoredCommitSegments(who, repo, pushed))
		add(service.SearchAnchored(who, repo, "main"))
		add(service.ListReportedWorktrees(who, repo))
		add(service.ListAnchoredNotes(who, repo))
		add(service.PushOrigins(who, repo))
		encoded, err := json.Marshal(answers)
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	sessionMachine := func(who context.Context) string {
		t.Helper()
		session, err := service.GetAnchoredSession(who, repo, domain.ProviderClaude, "session-1")
		if err != nil {
			t.Fatal(err)
		}
		return session.Body.Machine
	}
	show := func(shown bool) {
		t.Helper()
		if _, err := fixture.storage.UpdateUserPreferences(system, "member-a", domain.UserPreferencesPatch{ShowComputerName: &shown}); err != nil {
			t.Fatal(err)
		}
	}

	// The uploader reads its computer's name.
	if own := readAll(alice); !strings.Contains(own, computer) || sessionMachine(alice) != computer {
		t.Fatalf("the uploader does not read its computer's name: %s", own)
	}
	// By default, neither a member nor a reader without an account does;
	// both are told the same hidden computer in its place.
	hidden := sessionMachine(bob)
	if !domain.IsHiddenComputer(hidden) || sessionMachine(visitor) != hidden {
		t.Fatalf("hidden computer: %q %q", hidden, sessionMachine(visitor))
	}
	for name, who := range map[string]context.Context{"a member": bob, "a reader without an account": visitor} {
		if got := readAll(who); strings.Contains(got, computer) || strings.Contains(got, "Kims") {
			t.Fatalf("%s read the computer's name: %s", name, got)
		}
	}
	// Alice shows her computers' names: every reader who reads the session
	// or the collector is told it, the computer where the segment was
	// worked included.
	show(true)
	for name, who := range map[string]context.Context{"a member": bob, "a reader without an account": visitor} {
		if sessionMachine(who) != computer {
			t.Fatalf("%s is not told a shown name", name)
		}
		session, err := service.GetAnchoredSession(who, repo, domain.ProviderClaude, "session-1")
		if err != nil || session.Body.Segments[0].Origin == nil || session.Body.Segments[0].Origin.Computer != computer {
			t.Fatalf("%s is not told where the segment was worked: %+v %v", name, session.Body.Segments[0].Origin, err)
		}
	}
	if origins, err := service.PushOrigins(bob, repo); err != nil || len(origins.Collectors) != 1 || origins.Collectors[0].Machine != computer {
		t.Fatalf("a member is not told the collector's shown name: %+v %v", origins.Collectors, err)
	}
	// Worktrees and their notes stay the uploader's alone.
	if worktrees, err := service.ListReportedWorktrees(bob, repo); err != nil || len(worktrees) != 0 {
		t.Fatalf("another member read the worktrees: %+v %v", worktrees, err)
	}
	// Hidden again: nothing tells it, and the hidden computer is the same.
	show(false)
	for name, who := range map[string]context.Context{"a member": bob, "a reader without an account": visitor} {
		if got := readAll(who); strings.Contains(got, computer) {
			t.Fatalf("%s read the computer's name after it was hidden again: %s", name, got)
		}
	}
	if sessionMachine(bob) != hidden {
		t.Fatalf("the hidden computer changed: %q %q", hidden, sessionMachine(bob))
	}
	if sessionMachine(alice) != computer {
		t.Fatal("the uploader does not read its computer's name")
	}

	// A second computer of the same person gets the next number; the first
	// keeps its own. The list names the person as the profile shows them.
	if !strings.HasPrefix(hidden, "computer-1-") {
		t.Fatalf("the first computer's number: %q", hidden)
	}
	second := body
	second.Machine = "build-box"
	second.Segments = []domain.AnchoredSegment{body.Segments[0]}
	second.Segments[0].Origin = &domain.AnchoredOrigin{Kind: domain.AnchoredOriginLocal, Computer: "build-box"}
	second.Content = &domain.AnchoredContent{Events: 2, Parts: []domain.AnchoredContentPart{{Doc: anchoredPublicationDoc(t, fixture, 2), Events: 2}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-2", second); err != nil {
		t.Fatal(err)
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	for _, who := range []context.Context{bob, visitor} {
		summaries, err := service.ListAnchoredSessions(who, repo)
		if err != nil {
			t.Fatal(err)
		}
		machines := map[string]string{}
		for _, summary := range summaries {
			if summary.UploaderDisplayName != "Alex" {
				t.Fatalf("the uploader's public name: %#v", summary)
			}
			machines[summary.SessionID] = summary.Machine
		}
		if len(machines) != 2 || machines["session-1"] != hidden || !strings.HasPrefix(machines["session-2"], "computer-2-") || !domain.IsHiddenComputer(machines["session-2"]) {
			t.Fatalf("numbered computers: %v", machines)
		}
	}
}
