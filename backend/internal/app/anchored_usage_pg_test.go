//go:build postgres

package app

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// usageSpansHoldPG runs held once, inside a usage upload's repository write,
// right after the upload read what is open of the session.
type usageSpansHoldPG struct {
	*store.PostgresStore
	held func()
}

func (storage *usageSpansHoldPG) GetAnchoredPublication(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) ([]domain.AnchoredPublishedRange, error) {
	ranges, err := storage.PostgresStore.GetAnchoredPublication(ctx, repo, provider, sessionID)
	if held := storage.held; held != nil && err == nil {
		storage.held = nil
		held()
	}
	return ranges, err
}

// A usage upload and the read of the provider that opens the session both
// write inside the repository's write, which holds the repository's lock. The
// read is started while the upload holds what was open before the push: it
// must wait for the upload, so that the publication it then stores computes
// the open flag of the uploaded slots again. Were the upload not held by the
// lock, the read would store its publication first and the upload would then
// write its slots as closed.
func TestPGSessionUsageAndPublicationAreSerialized(t *testing.T) {
	_, storage, repo := remoteGitPG(t)
	ctx := systemTestContext()
	wait, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// The upload and the read each have a store of their own, named, so that
	// the observer can see which waits for which.
	uploads, uploadsName := authorityScopePeer(t, wait)
	reads, readsName := authorityScopePeer(t, wait)
	observer := authorityScopeObserver(t, wait)
	hold := &usageSpansHoldPG{PostgresStore: uploads}
	service := NewService(hold, hold, hold)
	suffix := domain.NewID("")[:10]
	users := map[string]string{}
	for _, name := range []string{"owner", "member-a"} {
		user := domain.User{ID: domain.NewID("u_"), Username: name + "-" + suffix, Email: name + suffix + "@example.test", Name: "Test"}
		if err := storage.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
		users[name] = user.ID
	}
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: "usage-" + suffix, OwnerID: users["owner"], Visibility: domain.VisibilityPrivate, CreatedAt: time.Now().UTC()}
	if err := storage.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	if err := storage.AddMember(ctx, domain.Membership{RepositoryID: repository.ID, UserID: users["member-a"], Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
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
	worker, err := NewRemoteGitSync(RemoteGitSyncConfig{Metadata: reads, Blobs: reads, Repositories: reads, Reader: provider})
	if err != nil {
		t.Fatal(err)
	}
	clock := remoteGitTestTime(100000)
	worker.now = func() time.Time { return clock }
	if err := worker.SyncRemoteGit(context.Background(), repo); err != nil {
		t.Fatal(err)
	}

	alice := anchoredActor(users["member-a"])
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
	receipt, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body)
	if err != nil {
		t.Fatal(err)
	}
	at := clock.Truncate(15 * time.Minute)
	usage := domain.AnchoredSessionUsage{RuleVersion: domain.AnchoredUsageRuleVersion, BodyHash: receipt.BodyHash, Slots: []domain.AnchoredUsageSlot{
		{At: at, FirstOrdinal: 0, LastOrdinal: 0, Output: 1, Messages: 1},
		{At: at, FirstOrdinal: 1, LastOrdinal: 1, Output: 10, Messages: 1},
		{At: at, FirstOrdinal: 2, LastOrdinal: 2, Output: 100, Messages: 1},
	}}
	open := func() int64 {
		t.Helper()
		slots, err := storage.SumTokenUsage(context.Background(), domain.TokenUsageQuery{Uploader: users["member-a"], From: at.Add(-time.Hour), To: at.Add(time.Hour),
			Repos: []domain.ContentHash{repo}, OpenOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		var total int64
		for _, slot := range slots {
			total += slot.Tokens
		}
		return total
	}
	if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "session-1", usage); err != nil {
		t.Fatal(err)
	}
	if got := open(); got != 1 {
		t.Fatalf("open before the push: %d", got)
	}

	// The local commit is pushed on main. The uploader's CLI sends the usage
	// again, and once the upload has read what is open, still only the first
	// record, the server reads the push. The push opens the second segment;
	// the part after the last commit, on main too, stays closed.
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{pushed}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	clock = clock.Add(5 * time.Minute)
	if err := storage.RequestRemoteGitSync(context.Background(), repo, clock); err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	started := false
	hold.held = func() {
		started = true
		go func() { read <- worker.SyncRemoteGit(context.Background(), repo) }()
		// The read must wait on a lock the upload holds; a read that ends
		// first was not held by the upload's write.
		authorityScopeBlocked(t, wait, observer, readsName, uploadsName, "", read)
	}
	if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "session-1", usage); err != nil || !started {
		t.Fatalf("the upload during the read: started %v: %v", started, err)
	}
	if err := authorityScopeDone(t, wait, read); err != nil {
		t.Fatal(err)
	}
	ranges, err := storage.GetAnchoredPublication(context.Background(), repo, domain.ProviderClaude, "session-1")
	if err != nil || len(domain.PublishedOrdinals(ranges)) != 1 || domain.PublishedOrdinals(ranges)[0] != [2]int{0, 2} {
		t.Fatalf("open after the push: %v %v", domain.PublishedOrdinals(ranges), err)
	}
	if got := open(); got != 11 {
		t.Fatalf("open slots after the upload and the read that waited for it: %d", got)
	}
	// A later upload computes the same from the stored publication.
	if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "session-1", usage); err != nil {
		t.Fatal(err)
	}
	if got := open(); got != 11 {
		t.Fatalf("open slots after another upload: %d", got)
	}
}
