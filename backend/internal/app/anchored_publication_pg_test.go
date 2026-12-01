//go:build postgres

package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// anchoredPublicationPG is a private repository on PostgreSQL whose members
// are the names given, each a user of its own, with a provider held in
// memory that pass reads.
func anchoredPublicationPG(t *testing.T, members ...string) (*Service, *store.PostgresStore, domain.ContentHash, map[string]string, *remoteGitTestProvider, func()) {
	t.Helper()
	service, storage, repo := remoteGitPG(t)
	ctx := systemTestContext()
	suffix := domain.NewID("")[:10]
	users := map[string]string{}
	for _, name := range append([]string{"owner"}, members...) {
		user := domain.User{ID: domain.NewID("u_"), Username: name + "-" + suffix, Email: name + suffix + "@example.test", Name: "Test"}
		if err := storage.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
		users[name] = user.ID
	}
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: "test-" + suffix, OwnerID: users["owner"], Visibility: domain.VisibilityPrivate, CreatedAt: time.Now().UTC()}
	if err := storage.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	for _, name := range members {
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
	provider := newRemoteGitTestProvider(100)
	worker, err := NewRemoteGitSync(RemoteGitSyncConfig{Metadata: storage, Blobs: storage, Repositories: storage, Reader: provider})
	if err != nil {
		t.Fatal(err)
	}
	clock := remoteGitTestTime(100000)
	worker.now = func() time.Time { return clock }
	pass := func() {
		t.Helper()
		clock = clock.Add(5 * time.Minute)
		if err := storage.RequestRemoteGitSync(context.Background(), repo, clock); err != nil {
			t.Fatal(err)
		}
		if err := worker.SyncRemoteGit(context.Background(), repo); err != nil {
			t.Fatal(err)
		}
	}
	return service, storage, repo, users, provider, pass
}

// anchoredOpenTokensPG answers the output tokens of that account that count
// for another reader.
func anchoredOpenTokensPG(t *testing.T, storage *store.PostgresStore, uploader string, around time.Time) int64 {
	t.Helper()
	slots, err := storage.SumTokenUsage(context.Background(), domain.TokenUsageQuery{Uploader: uploader, From: around.Add(-time.Hour), To: around.Add(time.Hour), OpenOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	for _, slot := range slots {
		total += slot.Tokens
	}
	return total
}

// TestASpawnedRangeOfAnEarlierServerIsKeptOnlyAtAPointItCountedAt on
// PostgreSQL, with token usage: a spawned range an earlier server stored at a
// point only a branch push opened is not kept there when the sub-session is
// cut again, so neither the sub-session nor its token counts open when that
// point is pushed while its report names a later one.
func TestPGASpawnedRangeOfAnEarlierServerIsKeptOnlyAtAPointItCountedAt(t *testing.T) {
	service, storage, repo, users, provider, pass := anchoredPublicationPG(t, "member-a", "member-b")
	first := provider.chain(1, "")
	second := provider.commit(first)
	provider.heads["main"] = first
	pass()
	alice, bob := anchoredActor(users["member-a"]), anchoredActor(users["member-b"])
	parent := func(pushed bool) domain.AnchoredSessionBody {
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 6,
			Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "p1", Last: "p2", FirstOrdinal: 0, LastOrdinal: 1},
				Commits: []domain.AnchoredCommit{{SHA: first, Rule: domain.AnchoredLinkPrintedNumber}}}},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "p3", Last: "p6", FirstOrdinal: 2, LastOrdinal: 5},
				Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "topic", Rule: domain.AnchoredPlaceRecorded}}}}
		if pushed {
			body.Segments = append(body.Segments, domain.AnchoredSegment{AnchoredRange: domain.AnchoredRange{First: "p3", Last: "p4", FirstOrdinal: 2, LastOrdinal: 3},
				Commits: []domain.AnchoredCommit{{SHA: second, Rule: domain.AnchoredLinkPrintedNumber}}})
			body.Uncommitted.AnchoredRange = domain.AnchoredRange{First: "p5", Last: "p6", FirstOrdinal: 4, LastOrdinal: 5}
		}
		return body
	}
	child := func(at int) domain.AnchoredSessionBody {
		return domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: "parent",
			Spawn:       &domain.AnchoredSpawn{AtRecord: fmt.Sprintf("p%d", at+1), AtOrdinal: at, Rule: domain.AnchoredSpawnStartTime},
			Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s2", FirstOrdinal: 0, LastOrdinal: 1}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	}
	put := func(id string, body domain.AnchoredSessionBody) {
		t.Helper()
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body); err != nil {
			t.Fatal(err)
		}
	}
	put("parent", parent(false))
	put("child-old", child(3))
	put("child-new", child(3))
	at := time.Now().UTC().Add(-time.Hour)
	legacy := domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent"}}
	for id, ranges := range map[string][]domain.AnchoredPublishedRange{
		"parent": {{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: first}},
			{FirstOrdinal: 2, LastOrdinal: 5, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "topic"}}},
		"child-old": {legacy},
	} {
		if err := storage.PutAnchoredPublication(context.Background(), repo, domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: id, Ranges: ranges}); err != nil {
			t.Fatal(err)
		}
	}
	put("child-old", child(5))
	put("child-new", child(5))
	usageAt := time.Now().UTC().Truncate(time.Hour).Add(-24 * time.Hour)
	for index, id := range []string{"child-old", "child-new"} {
		session, err := storage.GetAnchoredSession(context.Background(), repo, domain.ProviderClaude, id)
		if err != nil {
			t.Fatal(err)
		}
		slot := domain.AnchoredUsageSlot{At: usageAt.Add(time.Duration(index*15) * time.Minute), FirstOrdinal: 0, LastOrdinal: 1, Output: 1000, Messages: 1}
		if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, id, domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: session.BodyHash, Slots: []domain.AnchoredUsageSlot{slot}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		t.Helper()
		for _, id := range []string{"child-old", "child-new"} {
			if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, id); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("%s: another member reads %s, whose report names a point of the parent that is not pushed: %v", when, id, err)
			}
		}
		if got := anchoredOpenTokensPG(t, storage, users["member-a"], usageAt); got != 0 {
			t.Errorf("%s: %d open tokens", when, got)
		}
	}
	if stored, err := storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "child-old"); err != nil || len(stored) != 1 || stored[0].By != legacy.By {
		t.Errorf("what is stored of the child cut again: %+v %v", stored, err)
	}
	check("cut again")
	provider.heads["main"] = second
	pass()
	put("parent", parent(true))
	pass()
	check("after the parent's records up to the earlier point were pushed")
}

// TestASpawnedRangeCountsOnlyInAParentOfTheSameAccount on PostgreSQL:
// another member who reports a session under the identifier of the parent a
// member's sub-session names opens nothing of the sub-session by it, nor of
// its token counts.
func TestPGASpawnedRangeCountsOnlyInAParentOfTheSameAccount(t *testing.T) {
	service, storage, repo, users, provider, pass := anchoredPublicationPG(t, "member-a", "member-b", "member-c")
	pushed := provider.chain(1, "")
	provider.heads["main"] = pushed
	pass()
	alice, bob, mallory := anchoredActor(users["member-a"]), anchoredActor(users["member-b"]), anchoredActor(users["member-c"])
	child := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 5, Sub: true, Parent: "parent-of-alice",
		Spawn: &domain.AnchoredSpawn{AtRecord: "p8", AtOrdinal: 8, Rule: domain.AnchoredSpawnToolCall},
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "c1", Last: "c2", FirstOrdinal: 0, LastOrdinal: 1},
			Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}}}},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "c3", Last: "c5", FirstOrdinal: 2, LastOrdinal: 4}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "agent-alice", child); err != nil {
		t.Fatal(err)
	}
	session, err := storage.GetAnchoredSession(context.Background(), repo, domain.ProviderClaude, "agent-alice")
	if err != nil {
		t.Fatal(err)
	}
	usageAt := time.Now().UTC().Truncate(time.Hour).Add(-24 * time.Hour)
	slots := []domain.AnchoredUsageSlot{{At: usageAt, FirstOrdinal: 0, LastOrdinal: 1, Output: 100, Messages: 1},
		{At: usageAt.Add(time.Duration(domain.AnchoredUsageSlotSeconds) * time.Second), FirstOrdinal: 2, LastOrdinal: 4, Output: 1000, Messages: 1}}
	if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "agent-alice", domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: session.BodyHash, Slots: slots}); err != nil {
		t.Fatal(err)
	}
	forged := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 10,
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "f1", Last: "f10", FirstOrdinal: 0, LastOrdinal: 9},
			Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}}}}}
	if _, err := service.PutAnchoredSession(mallory, repo, domain.ProviderClaude, "parent-of-alice", forged); err != nil {
		t.Fatal(err)
	}
	pass()
	if view, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "agent-alice"); err != nil || view.Body.Uncommitted != nil {
		t.Errorf("another member reads the part never committed: %+v %v", view.Body.Uncommitted, err)
	}
	if got := anchoredOpenTokensPG(t, storage, users["member-a"], usageAt); got != 100 {
		t.Errorf("%d open tokens, want the pushed segment's 100", got)
	}
	if stored, err := storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "agent-alice"); err != nil || len(stored) != 1 || stored[0].By.Kind != domain.AnchoredPublishedByCommit {
		t.Errorf("what is stored of the sub-session: %+v %v", stored, err)
	}
}

// A report opens what is pushed inside the transaction that stores it, and a
// read of the provider in the transaction right after the one that finishes
// it. The pool of this fixture holds two connections, so a store call that
// left its transaction would show.
func TestPGSessionOpensInTheTransactionThatLearnsOfThePush(t *testing.T) {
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
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: "test-" + suffix, OwnerID: users["owner"], Visibility: domain.VisibilityPrivate, CreatedAt: time.Now().UTC()}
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
	provider := newRemoteGitTestProvider(100)
	pushed := provider.chain(1, "")
	provider.heads["main"] = pushed
	worker, err := NewRemoteGitSync(RemoteGitSyncConfig{Metadata: storage, Blobs: storage, Repositories: storage, Reader: provider})
	if err != nil {
		t.Fatal(err)
	}
	clock := remoteGitTestTime(100000)
	worker.now = func() time.Time { return clock }
	if err := worker.SyncRemoteGit(context.Background(), repo); err != nil {
		t.Fatal(err)
	}

	alice, bob := anchoredActor(users["member-a"]), anchoredActor(users["member-b"])
	local := anchoredTestSHA("e")
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 3,
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m1", FirstOrdinal: 0, LastOrdinal: 0}, Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}}},
			{AnchoredRange: domain.AnchoredRange{First: "m2", Last: "m2", FirstOrdinal: 1, LastOrdinal: 1}, Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}},
		},
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m3", FirstOrdinal: 2, LastOrdinal: 2,
			StartedAt: anchoredAt(clock.Add(time.Minute)), EndedAt: anchoredAt(clock.Add(time.Minute))},
			Places: []domain.AnchoredPlace{{Worktree: "app", Branch: "main", Rule: domain.AnchoredPlaceRecorded}}},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	open := func() [][2]int {
		t.Helper()
		ranges, err := storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "session-1")
		if err != nil {
			t.Fatal(err)
		}
		return domain.PublishedOrdinals(ranges)
	}
	if got := open(); !reflect.DeepEqual(got, [][2]int{{0, 1}}) {
		t.Fatalf("open when reported: %v", got)
	}

	// The local commit is pushed on main: its segment opens. The part after
	// the last commit, though its branch was pushed after it began, does not.
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{pushed}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	// The server is told of the push, as a delivery from the provider or the
	// pusher's cxt does: without being told it reads again only after
	// domain.RemoteGitSyncEvery.
	clock = clock.Add(5 * time.Minute)
	if err := storage.RequestRemoteGitSync(context.Background(), repo, clock); err != nil {
		t.Fatal(err)
	}
	if err := worker.SyncRemoteGit(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	if got := open(); !reflect.DeepEqual(got, [][2]int{{0, 2}}) {
		t.Fatalf("open after the push: %v", got)
	}
	pushes, err := storage.ListRemotePushes(context.Background(), repo, []string{"main"})
	if err != nil || len(pushes) != 1 || pushes[0].SHA != local || !pushes[0].SeenAt.Equal(clock) {
		t.Fatalf("pushes recorded: %+v %v", pushes, err)
	}
	summaries, err := service.ListAnchoredSessions(bob, repo)
	if err != nil || len(summaries) != 1 || !summaries[0].Shared || summaries[0].Segments != 2 || summaries[0].Uncommitted != nil {
		t.Fatalf("what another member lists: %+v %v", summaries, err)
	}
	notes, err := service.ListAnchoredNotes(bob, repo)
	if err != nil || len(notes) != 0 {
		t.Fatalf("notes: %+v %v", notes, err)
	}
}
