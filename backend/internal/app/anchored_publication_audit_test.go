package app

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// auditTestFamily stores the sessions of anchoredSpawnFamily as a server
// before this one left them: the parent's segment open by its commit, its
// part by a push of topic, the child spawned in that part and the grandchild
// it spawned open by their spawn points, and the child spawned in the segment
// open only by a push of its own branch. Each session has one usage slot,
// stored open as that server computed it. The push of topic is recorded.
func auditTestFamily(t *testing.T) (*remoteGitTestFixture, string) {
	t.Helper()
	fixture := anchoredPublicationFixture(t)
	provider := fixture.provider
	local := anchoredTestSHA("c")
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{}, AuthorName: "A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	provider.heads["topic"] = local
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	anchoredSpawnFamily(t, fixture, local)
	// topic is pushed: the read records it.
	provider.heads["topic"] = provider.commit(local)
	fixture.nextPass(t)
	at := remoteGitTestTime(100)
	anchoredStorePublication(t, fixture, "parent",
		domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: local}},
		domain.AnchoredPublishedRange{FirstOrdinal: 2, LastOrdinal: 3, FirstEvent: 0, Events: 0, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "topic"}})
	anchoredStorePublication(t, fixture, "child-in-part", domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent"}})
	anchoredStorePublication(t, fixture, "grandchild", domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "child-in-part"}})
	anchoredStorePublication(t, fixture, "child-in-segment", domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "worktree-agent"}})
	for index, id := range []string{"parent", "child-in-part", "grandchild", "child-in-segment"} {
		slot := domain.AnchoredUsageSlot{At: usageTestNow.Add(time.Duration(index) * time.Hour), FirstOrdinal: 0, LastOrdinal: 1, Output: int64(1) << (4 * index), Messages: 1}
		last := 1
		if id == "parent" {
			// The parent's slot counts its part after its last commit.
			slot.FirstOrdinal, slot.LastOrdinal, last = 2, 3, 3
		}
		if _, err := fixture.storage.PutAnchoredSessionUsage(systemTestContext(), fixture.repo, domain.ProviderClaude, id, "member-a", []domain.AnchoredUsageSlot{slot}, [][2]int{{0, last + 1}}); err != nil {
			t.Fatal(err)
		}
	}
	return fixture, local
}

// auditTestOpenUsage answers the output tokens of member-a that count for
// another reader, per session as the fixture gave each its own bit.
func auditTestOpenUsage(t *testing.T, fixture *remoteGitTestFixture) int64 {
	t.Helper()
	slots, err := fixture.storage.SumTokenUsage(context.Background(), domain.TokenUsageQuery{Uploader: "member-a", From: usageTestNow.Add(-time.Hour), To: usageTestNow.Add(24 * time.Hour), OpenOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	for _, slot := range slots {
		total += slot.Tokens
	}
	return total
}

// The audit lists, per repository, the sessions a branch push opened, what
// of them no range that counts covers, the sessions spawned where only such a
// range opened, and the pushes of the branches those ranges name. Without
// its switches it changes nothing, and only the server's own context may ask.
func TestThePublicationAuditListsWhatBranchPushesOpenedAndWritesNothing(t *testing.T) {
	fixture, _ := auditTestFamily(t)
	service, repo := fixture.service, fixture.repo
	if _, err := service.AuditBranchPushPublications(anchoredActor("member-a"), AnchoredPublicationAuditOptions{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a member's audit: %v", err)
	}
	before, err := fixture.storage.ListAnchoredPublications(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	revision, err := fixture.storage.RepositoryRevision(systemTestContext(), repo)
	if err != nil {
		t.Fatal(err)
	}
	usage := auditTestOpenUsage(t, fixture)
	if usage != 1+1<<4+1<<8+1<<12 {
		t.Fatalf("usage open before the audit: %x", usage)
	}

	audit, err := service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if audit.Reopened || audit.UsageRefreshed || len(audit.Repos) != 1 || audit.Repos[0].Repo != repo || len(audit.Repos[0].Reopened) != 0 {
		t.Fatalf("audit: %+v", audit)
	}
	listed := audit.Repos[0]
	if len(listed.Sessions) != 2 || listed.Sessions[0].SessionID != "child-in-segment" || listed.Sessions[1].SessionID != "parent" {
		t.Fatalf("sessions a branch push opened: %+v", listed.Sessions)
	}
	parent := listed.Sessions[1]
	if parent.Uploader != "member-a" || len(parent.Ranges) != 1 || parent.Ranges[0].Branch != "topic" || parent.Ranges[0].FirstOrdinal != 2 || parent.Ranges[0].LastOrdinal != 3 ||
		!reflect.DeepEqual(parent.HiddenRecords, [][2]int{{2, 4}}) {
		t.Fatalf("the parent: %+v", parent)
	}
	if child := listed.Sessions[0]; !reflect.DeepEqual(child.HiddenRecords, [][2]int{{0, 2}}) || child.Ranges[0].Branch != "worktree-agent" {
		t.Fatalf("the child a push of its own branch opened: %+v", child)
	}
	if len(listed.Children) != 2 || listed.Children[0].SessionID != "child-in-part" || listed.Children[1].SessionID != "grandchild" {
		t.Fatalf("children resting on hidden records: %+v", listed.Children)
	}
	for _, child := range listed.Children {
		if !child.SpawnStored || !reflect.DeepEqual(child.HiddenRecords, [][2]int{{0, 2}}) || child.Uploader != "member-a" {
			t.Fatalf("a child resting on hidden records: %+v", child)
		}
	}
	if child := listed.Children[0]; child.Parent != "parent" || child.SpawnOrdinal != 3 {
		t.Fatalf("the child spawned in the hidden part: %+v", child)
	}
	if len(listed.Pushes) != 1 || listed.Pushes[0].Branch != "topic" || listed.Pushes[0].SeenAt.IsZero() || listed.Pushes[0].CommittedAt == nil {
		t.Fatalf("the pushes of the branches named: %+v", listed.Pushes)
	}

	// Nothing was written.
	after, err := fixture.storage.ListAnchoredPublications(context.Background(), repo)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("publications after the audit: %+v %v", after, err)
	}
	if again, err := fixture.storage.RepositoryRevision(systemTestContext(), repo); err != nil || again != revision {
		t.Fatalf("the revision moved: %v %v", again, err)
	}
	if got := auditTestOpenUsage(t, fixture); got != usage {
		t.Fatalf("usage open after the audit: %x, before %x", got, usage)
	}
	// One repository named, and one that holds nothing a branch push opened.
	if one, err := service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{Repo: repo}); err != nil || len(one.Repos) != 1 {
		t.Fatalf("the repository named: %+v %v", one, err)
	}
	if _, err := service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{Repo: hh("missing")}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a repository that is not stored: %v", err)
	}
}

// --reopen runs the rule once, which gives the child spawned at a point a
// commit opens its spawned range back; --refresh-usage computes the usage
// open flags again from what counts. Neither takes anything stored away.
func TestThePublicationAuditReopensAndRefreshesUsage(t *testing.T) {
	fixture, _ := auditTestFamily(t)
	service, repo := fixture.service, fixture.repo
	bob := anchoredActor("member-b")
	if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child-in-segment"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the child before --reopen: %v", err)
	}
	audit, err := service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{Reopen: true, At: remoteGitTestTime(200)})
	if err != nil {
		t.Fatal(err)
	}
	listed := audit.Repos[0]
	if !audit.Reopened || audit.UsageRefreshed || !reflect.DeepEqual(listed.Reopened, []string{"claude/child-in-segment"}) {
		t.Fatalf("what --reopen says: %+v", audit)
	}
	// What is hidden is told after the run: the child is open again, and
	// still listed for its branch-push range, of which nothing is hidden.
	if len(listed.Sessions) != 2 || listed.Sessions[0].SessionID != "child-in-segment" || len(listed.Sessions[0].HiddenRecords) != 0 ||
		len(listed.Children) != 2 || !reflect.DeepEqual(listed.Sessions[1].HiddenRecords, [][2]int{{2, 4}}) {
		t.Fatalf("the audit after --reopen: %+v", listed)
	}
	stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "child-in-segment")
	if err != nil || len(stored) != 2 || stored[0].By.Kind != domain.AnchoredPublishedByBranchPush || stored[1].By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent", AtRecord: "x", AtOrdinal: 1}) ||
		!stored[1].At.Equal(remoteGitTestTime(200)) {
		t.Fatalf("what is stored of the child after --reopen: %+v %v", stored, err)
	}
	if child, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child-in-segment"); err != nil || child.Body.Uncommitted == nil {
		t.Fatalf("the child after --reopen: %+v %v", child.Body, err)
	}
	// The run computed the child's flag again; the others keep what the
	// earlier server computed until --refresh-usage.
	if got := auditTestOpenUsage(t, fixture); got != 1+1<<4+1<<8+1<<12 {
		t.Fatalf("usage open after --reopen: %x", got)
	}
	audit, err = service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{RefreshUsage: true})
	if err != nil || !audit.UsageRefreshed || audit.Reopened {
		t.Fatalf("--refresh-usage: %+v %v", audit, err)
	}
	// Only the child spawned in the pushed segment still counts.
	if got := auditTestOpenUsage(t, fixture); got != 1<<12 {
		t.Fatalf("usage open after --refresh-usage: %x", got)
	}
	for _, id := range []string{"parent", "child-in-part", "grandchild"} {
		if stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, id); err != nil || len(stored) == 0 {
			t.Fatalf("what is stored of %s after the audit: %+v %v", id, stored, err)
		}
	}
}

// A repository whose documents a client published as manifest roots
// requires that identity of every writer. The operator's command gives the
// audit only the server's own account; the audit declares what this server
// reads, as its read of the Git hosting provider does, so that each switch
// writes there as on any other repository.
func TestThePublicationAuditWritesToARepositoryThatRequiresRootDocuments(t *testing.T) {
	fixture, _ := auditTestFamily(t)
	service, repo := fixture.service, fixture.repo
	if !slices.Contains(service.DocumentIdentitiesSupported(), domain.DocumentIdentityRootV1) {
		t.Fatalf("the fixture's server reads no manifest roots: %v", service.DocumentIdentitiesSupported())
	}
	if err := fixture.storage.RequireDocumentIdentity(systemTestContext(), repo, domain.DocumentIdentityRootV1); err != nil {
		t.Fatal(err)
	}
	audit, err := service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{Reopen: true, At: remoteGitTestTime(200)})
	if err != nil || !audit.Reopened || !reflect.DeepEqual(audit.Repos[0].Reopened, []string{"claude/child-in-segment"}) {
		t.Fatalf("--reopen: %+v %v", audit, err)
	}
	audit, err = service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{RefreshUsage: true})
	if err != nil || !audit.UsageRefreshed {
		t.Fatalf("--refresh-usage: %+v %v", audit, err)
	}
	if got := auditTestOpenUsage(t, fixture); got != 1<<12 {
		t.Fatalf("usage open after --refresh-usage: %x", got)
	}
	// The account is still the server's own and no other: a member's
	// context is refused before anything is declared for it.
	if _, err := service.AuditBranchPushPublications(inbound.WithDocumentIdentities(anchoredActor("member-a"), service.DocumentIdentitiesSupported()),
		AnchoredPublicationAuditOptions{Reopen: true}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a member's audit declaring manifest roots: %v", err)
	}
}

// Usage a CLI reports is counted for other readers by what counts of the
// session's ranges: neither a session only a branch push opened, nor one
// spawned where only such a range opened, counts for anyone but its uploader.
func TestUsageOfAHiddenSessionCountsForNobodyElse(t *testing.T) {
	fixture, _ := auditTestFamily(t)
	service, repo := fixture.service, fixture.repo
	alice := anchoredActor("member-a")
	for index, id := range []string{"grandchild", "child-in-segment"} {
		session, err := fixture.storage.GetAnchoredSession(context.Background(), repo, domain.ProviderClaude, id)
		if err != nil {
			t.Fatal(err)
		}
		slot := domain.AnchoredUsageSlot{At: usageTestNow.Add(time.Duration(index+2) * time.Hour), FirstOrdinal: 0, LastOrdinal: 1, Output: int64(1) << (4 * (index + 2)), Messages: 1}
		if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, id, domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: session.BodyHash, Slots: []domain.AnchoredUsageSlot{slot}}); err != nil {
			t.Fatal(err)
		}
	}
	// The parent and the child in its part keep the flags the earlier server
	// stored until they are computed again.
	if got := auditTestOpenUsage(t, fixture); got != 1+1<<4 {
		t.Fatalf("usage open after it was reported again: %x", got)
	}
}

// A spawned range an earlier server stored that a report cut again kept at
// the point it counted at counts no more by itself, and hides nothing: the
// range kept covers it. The audit does not list its session among those
// spawned where only a branch push opened.
func TestThePublicationAuditLeavesOutASpawnedRangeKeptAtItsPoint(t *testing.T) {
	fixture, _ := auditTestFamily(t)
	service, repo := fixture.service, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	at := remoteGitTestTime(100)
	anchoredStorePublication(t, fixture, "child-in-segment",
		domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "worktree-agent"}},
		domain.AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, At: at, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent"}})
	// A run that could not read the parent sends no spawn point.
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Sub: true, Parent: "parent",
		Uncommitted: &domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "s1", Last: "s2", FirstOrdinal: 0, LastOrdinal: 1}, Unplaced: true, Places: []domain.AnchoredPlace{}}}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "child-in-segment", body); err != nil {
		t.Fatal(err)
	}
	if stored, err := fixture.storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "child-in-segment"); err != nil || len(stored) != 3 ||
		stored[2].By != (domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedBySpawn, Parent: "parent", AtRecord: "x", AtOrdinal: 1}) {
		t.Fatalf("what is stored of the child cut again: %+v %v", stored, err)
	}
	if _, err := service.GetAnchoredSession(bob, repo, domain.ProviderClaude, "child-in-segment"); err != nil {
		t.Fatalf("another member reads the child cut again: %v", err)
	}
	audit, err := service.AuditBranchPushPublications(systemTestContext(), AnchoredPublicationAuditOptions{})
	if err != nil {
		t.Fatal(err)
	}
	listed := audit.Repos[0]
	if len(listed.Sessions) != 2 || listed.Sessions[0].SessionID != "child-in-segment" || len(listed.Sessions[0].HiddenRecords) != 0 {
		t.Fatalf("sessions a branch push opened: %+v", listed.Sessions)
	}
	if len(listed.Children) != 2 || listed.Children[0].SessionID != "child-in-part" || listed.Children[1].SessionID != "grandchild" {
		t.Fatalf("children resting on hidden records: %+v", listed.Children)
	}
}
