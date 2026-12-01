package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The uploader's own list says what of each session is open to the team, and
// what the publication rule opens with what the server read that no stored
// publication holds yet. Another member is told neither.
func TestOwnListSaysWhatIsOpenAndWhatOpensUnstored(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	provider.heads["main"] = provider.chain(1, "")
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	local := anchoredTestSHA("c")
	parent := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 4,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1},
			Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m4", FirstOrdinal: 2, LastOrdinal: 3}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	spawned := func(session string, at int) {
		t.Helper()
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: "session-parent",
			Spawn:       &domain.AnchoredSpawn{AtRecord: "m", AtOrdinal: at, Rule: domain.AnchoredSpawnToolCall},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s2", FirstOrdinal: 0, LastOrdinal: 1}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, session, body); err != nil {
			t.Fatal(err)
		}
	}
	listed := func(reader context.Context) (map[string]domain.AnchoredSessionSummary, string) {
		t.Helper()
		summaries, err := service.ListAnchoredSessions(reader, repo)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]domain.AnchoredSessionSummary{}
		for _, summary := range summaries {
			byID[summary.SessionID] = summary
		}
		encoded, err := json.Marshal(summaries)
		if err != nil {
			t.Fatal(err)
		}
		return byID, string(encoded)
	}
	part := func(summary domain.AnchoredSessionSummary) domain.AnchoredSummaryUncommitted {
		t.Helper()
		if summary.Uncommitted == nil {
			t.Fatalf("%s has no part after its last commit", summary.SessionID)
		}
		return *summary.Uncommitted
	}
	spawnOpen := func(summary domain.AnchoredSessionSummary) bool {
		t.Helper()
		if summary.SpawnedIn == nil || summary.SpawnedIn.Open == nil {
			t.Fatalf("%s is not placed in its parent with its mark: %+v", summary.SessionID, summary.SpawnedIn)
		}
		return *summary.SpawnedIn.Open
	}

	// The sub-sessions are reported before their parent, as a collector that
	// reads the sub-sessions' files first does. Nothing of them is open.
	spawned("child-in-segment", 0)
	spawned("child-after", 3)
	own, _ := listed(alice)
	for _, id := range []string{"child-in-segment", "child-after"} {
		if got := part(own[id]); own[id].SpawnedIn != nil || got.Open != domain.AnchoredOpenNone || got.OpensUnstored != "" {
			t.Fatalf("%s before its parent is reported: %+v %+v", id, got, own[id].SpawnedIn)
		}
	}

	// The parent's commit is pushed and read, and then the parent is
	// reported: its own upload opens its segment, but the sub-sessions
	// spawned there are not looked at again until the next read. The rule
	// opens the one spawned in the segment; nothing stores it yet.
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{provider.heads["main"]}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	fixture.nextPass(t)
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-parent", parent); err != nil {
		t.Fatal(err)
	}
	own, _ = listed(alice)
	if commit := own["session-parent"].Commits[0]; commit.Open == nil || !*commit.Open || commit.OpensUnstored {
		t.Fatalf("the pushed commit: %+v", commit)
	}
	if got := part(own["child-in-segment"]); !spawnOpen(own["child-in-segment"]) || got.Open != domain.AnchoredOpenNone || got.OpensUnstored != domain.AnchoredOpenWhole {
		t.Fatalf("the sub-session the rule opens and nothing stores: %+v", got)
	}
	if got := part(own["child-after"]); spawnOpen(own["child-after"]) || got.Open != domain.AnchoredOpenNone || got.OpensUnstored != "" {
		t.Fatalf("the sub-session spawned after the last commit: %+v", got)
	}
	shared, encoded := listed(bob)
	if _, ok := shared["child-in-segment"]; ok || len(shared) != 1 || shared["session-parent"].SpawnedIn != nil {
		t.Fatalf("another member's list before the sub-session is stored: %+v", shared)
	}
	for _, mark := range []string{`"open"`, `"open_part"`, `"opens_unstored"`, `"open_by"`, `"held_turns"`, `"held_from"`} {
		if strings.Contains(encoded, mark) {
			t.Errorf("another member is told %s: %s", mark, encoded)
		}
	}

	// The next read stores it: it is open as a whole, by its parent.
	fixture.nextPass(t)
	own, _ = listed(alice)
	got := part(own["child-in-segment"])
	if got.Open != domain.AnchoredOpenWhole || got.OpensUnstored != "" || got.OpenBy == nil || *got.OpenBy != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "session-parent", AtRecord: "m", AtOrdinal: 0}) {
		t.Fatalf("the sub-session once stored: %+v", got)
	}
	shared, encoded = listed(bob)
	if _, ok := shared["child-in-segment"]; !ok || shared["child-in-segment"].SpawnedIn == nil || shared["child-in-segment"].SpawnedIn.Open != nil {
		t.Fatalf("another member's list once the sub-session is stored: %+v", shared)
	}
	for _, mark := range []string{`"open"`, `"open_part"`, `"opens_unstored"`, `"open_by"`} {
		if strings.Contains(encoded, mark) {
			t.Errorf("another member is told %s once it is open: %s", mark, encoded)
		}
	}
}
