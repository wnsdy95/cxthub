//go:build postgres

package app

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// anchoredPGMembers is a private repository on PostgreSQL with two members,
// read from the provider once. The pool of the fixture holds two
// connections, so a store call that left its transaction would show.
func anchoredPGMembers(t *testing.T, provider *remoteGitTestProvider) (*Service, *store.PostgresStore, domain.ContentHash, context.Context, context.Context) {
	t.Helper()
	service, storage, repo := remoteGitPG(t)
	ctx := systemTestContext()
	suffix := domain.NewID("")[:10]
	users := map[string]string{}
	for _, name := range []string{"owner", "member-a", "member-b"} {
		user := domain.User{ID: domain.NewID("u_"), Username: name + "-" + suffix, Email: name + suffix + "@example.test", Name: "Test"}
		if err := storage.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
		users[name] = user.ID
	}
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: "walk-" + suffix, OwnerID: users["owner"], Visibility: domain.VisibilityPrivate, CreatedAt: time.Now().UTC()}
	if err := storage.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"member-a", "member-b"} {
		if err := storage.AddMember(ctx, domain.Membership{RepositoryID: repository.ID, UserID: users[name], Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	current, err := storage.GetRepo(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	current.RepositoryID = repository.ID
	if _, err := storage.PutRepo(ctx, current); err != nil {
		t.Fatal(err)
	}
	worker, err := NewRemoteGitSync(RemoteGitSyncConfig{Metadata: storage, Blobs: storage, Repositories: storage, Reader: provider})
	if err != nil {
		t.Fatal(err)
	}
	clock := remoteGitTestTime(100000)
	worker.now = func() time.Time { return clock }
	if err := worker.SyncRemoteGit(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	return service, storage, repo, anchoredActor(users["member-a"]), anchoredActor(users["member-b"])
}

// The walk along a branch on PostgreSQL: it starts at the newest of the
// folder's commits the server holds, for a branch the remote holds and for
// one it does not, and each summary is given as another session is given
// it, with the commit it stands at.
func TestPGWalkStartsAtTheFoldersCommitsTheServerHolds(t *testing.T) {
	provider := newRemoteGitTestProvider(100)
	old := provider.chain(1, "")
	middle := provider.chain(3, old)
	stale := provider.commit(middle)
	newer := provider.commit(stale)
	provider.heads["main"] = newer
	service, _, repo, alice, bob := anchoredPGMembers(t, provider)
	commits := []string{old, stale, newer}
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2 * len(commits)}
	for index, commit := range commits {
		first := 2 * index
		body.Segments = append(body.Segments, domain.AnchoredSegment{
			AnchoredRange: domain.AnchoredRange{First: "m" + string(rune('a'+first)), Last: "m" + string(rune('a'+first+1)), FirstOrdinal: first, LastOrdinal: first + 1},
			Commits:       []domain.AnchoredCommit{{SHA: commit, Rule: domain.AnchoredLinkPrintedNumber}}})
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{old: "Old work.", stale: "Work the folder has.", newer: "Work the folder has not pulled."}
	for _, commit := range commits {
		summary := domain.AnchoredSummaryBody{Summary: texts[commit]}
		if commit == stale {
			summary = domain.AnchoredSummaryBody{Summary: "1. Primary Request and Intent:\n   - Push only to topic.\n2. Problem Solving:\n   " + texts[commit], OpenTasks: []string{"Document it."}, TasksAuthoritative: true}
		}
		if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-1", commit, summary); err != nil {
			t.Fatal(err)
		}
	}
	said := func(memory domain.AnchoredMemory) []string {
		listed := []string{}
		for _, summary := range memory.Summaries {
			listed = append(listed, summary.Body.Summary+" @ "+summary.At[:4])
		}
		return listed
	}

	behind, err := service.ReadAnchoredMemory(bob, repo, "main", []string{stale, middle}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if behind.Branch != "main" || behind.Head != newer || behind.Base != stale ||
		!reflect.DeepEqual(said(behind), []string{"2. Problem Solving:\n   Work the folder has. @ " + stale[:4], "Old work. @ " + old[:4]}) || behind.Summaries[0].Body.TasksAuthoritative {
		t.Fatalf("a folder behind main: %+v %v", behind, said(behind))
	}
	local, err := service.ReadAnchoredMemory(bob, repo, "feature/local-only", []string{anchoredTestSHA("e"), stale}, 5)
	if err != nil || local.Branch != "" || local.Base != stale || len(local.Summaries) != 2 {
		t.Fatalf("a branch the remote does not hold: %+v %v", local, err)
	}
	none, err := service.ReadAnchoredMemory(bob, repo, "feature/local-only", []string{anchoredTestSHA("e")}, 5)
	if err != nil || none.Walked != 0 || len(none.Summaries) != 0 {
		t.Fatalf("a folder of unpushed commits only: %+v %v", none, err)
	}
	along, err := service.ReadAnchoredMemory(bob, repo, "feature/local-only", nil, 5)
	if err != nil || along.Branch != "main" || len(along.Summaries) != 3 || along.Summaries[0].At != newer {
		t.Fatalf("naming no commit: %+v %v", along, err)
	}
}

// A spawning call is stored with the report on PostgreSQL, read back with
// the spawn point, and given with the place the session was spawned at.
func TestPGSpawningCallIsKeptWithTheReport(t *testing.T) {
	provider := newRemoteGitTestProvider(100)
	pushed := provider.chain(1, "")
	provider.heads["main"] = pushed
	service, _, repo, alice, bob := anchoredPGMembers(t, provider)
	parent := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1},
			Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}}}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-parent", parent); err != nil {
		t.Fatal(err)
	}
	child := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: "session-parent",
		Spawn:       &domain.AnchoredSpawn{AtRecord: "m2", AtOrdinal: 1, Rule: domain.AnchoredSpawnToolCall, CallID: "toolu_1"},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s2", FirstOrdinal: 0, LastOrdinal: 1}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-child", child); err != nil {
		t.Fatal(err)
	}
	for name, reader := range map[string]context.Context{"the uploader": alice, "another member": bob} {
		stored, err := service.GetAnchoredSession(reader, repo, domain.ProviderClaude, "session-child")
		if err != nil || stored.Body.Spawn == nil || *stored.Body.Spawn != *child.Spawn {
			t.Fatalf("the spawn point %s reads: %+v %v", name, stored.Body.Spawn, err)
		}
		listed, err := service.ListAnchoredSessions(reader, repo)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, summary := range listed {
			if summary.SessionID == "session-child" && summary.SpawnedIn != nil {
				// Only the uploader is told whether the spawn point is open:
				// here it is, in the segment of the pushed commit.
				place, open := *summary.SpawnedIn, summary.SpawnedIn.Open
				place.Open = nil
				found = place == (domain.AnchoredSummarySpawn{SegmentNo: 1, Rule: domain.AnchoredSpawnToolCall, CallID: "toolu_1"}) &&
					(name == "the uploader") == (open != nil) && (open == nil || *open)
			}
		}
		if !found {
			t.Fatalf("the place %s is given: %+v", name, listed)
		}
	}
}

// A conversation hit on PostgreSQL is titled from the matched event's agent
// fields, read from the beginning of the event, and a compaction summary or
// a summary cxt seeded, longer than that beginning, from its first line.
func TestPGSearchHitSaysWhetherAnAgentOrTheToolSaidIt(t *testing.T) {
	provider := newRemoteGitTestProvider(100)
	provider.heads["main"] = provider.chain(1, "")
	service, storage, repo, alice, _ := anchoredPGMembers(t, provider)
	ctx := systemTestContext()
	doc := domain.SessionDoc{CIR: domain.CIRDocument{}}
	doc.CIR.Envelope.CIRVersion, doc.CIR.Envelope.SourceProvider = domain.CIRVersionV2, "claude"
	doc.CIR.Events = []domain.CIREvent{
		{Kind: domain.EventMessage, Seq: 0, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: "Fix the gadget parser."}}},
		{Kind: domain.EventMessage, Seq: 1, Role: domain.RoleUser, AgentMessage: true, AgentAuthor: "a1", Blocks: []domain.ContentBlock{{Type: "text", Text: "The gadget tests pass."}}},
		{Kind: domain.EventMessage, Seq: 2, Role: domain.RoleUser, AgentMessage: true, AgentAuthor: "harness:claude-code", Blocks: []domain.ContentBlock{{Type: "text", Text: "Base directory for the gadget skill."}}},
		{Kind: domain.EventMessage, Seq: 3, Role: domain.RoleUser, CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text",
			Text: "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. " + strings.Repeat("The lexer was split. ", 80) + "The lexer tokens were counted."}}},
		{Kind: domain.EventMessage, Seq: 4, Role: domain.RoleUser, CompactSummary: true, Blocks: []domain.ContentBlock{{Type: "text",
			Text: "[cxt seed] Branch-switch context: main -> topic\n\n" + strings.Repeat("The scanner was kept. ", 80) + "The gauge cache was dropped."}}},
	}
	raw, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = domain.HashContent(raw)
	if _, err := storage.PutDoc(ctx, repo, doc); err != nil {
		t.Fatal(err)
	}
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 5,
		Content:     &domain.AnchoredContent{Events: 5, Parts: []domain.AnchoredContentPart{{Doc: doc.Hash, Events: 5}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m5", FirstOrdinal: 0, LastOrdinal: 4, FirstEvent: 0, Events: 5}, Places: []domain.AnchoredPlace{}, Unplaced: true}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	// A session gives at most three hits, so each summary is looked for on its
	// own.
	titles := map[int]string{}
	for _, query := range []string{"gadget", "lexer tokens", "gauge cache"} {
		var found domain.AnchoredSearchResult
		for round := 0; round < 5; round++ {
			if found, err = service.SearchAnchored(alice, repo, query); err != nil {
				t.Fatal(err)
			}
			if !found.Truncated {
				break
			}
		}
		if found.Truncated {
			t.Fatalf("%q: the search stays truncated", query)
		}
		for _, hit := range found.Hits {
			if hit.Kind == domain.AnchoredHitSegment && hit.Event != nil {
				titles[*hit.Event] = hit.Title
			}
		}
	}
	if want := map[int]string{0: "user", 1: "agent", 2: "notice", 3: "summary", 4: "summary"}; !reflect.DeepEqual(titles, want) {
		t.Fatalf("hit titles: %v", titles)
	}
}
