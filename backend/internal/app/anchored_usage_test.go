package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// usageTestNow is the time the token activity reads of these tests are made
// at; the slots lie the day before.
var usageTestNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func usageTestSlot(minutes, first, last int, output int64) domain.AnchoredUsageSlot {
	return domain.AnchoredUsageSlot{At: usageTestNow.Add(-24*time.Hour + time.Duration(minutes)*time.Minute), FirstOrdinal: first, LastOrdinal: last,
		Output: output, Input: 1, CacheWrite: 1, CacheRead: 1, Messages: 1}
}

// usageTestUsers gives the fixture's accounts their handles.
func usageTestUsers(t *testing.T, storage *store.FSStore) {
	t.Helper()
	for id, handle := range map[string]string{"member-a": "alice", "member-b": "bob", "viewer": "vera", "outsider": "otto", "manager": "mona"} {
		if err := storage.UpsertUser(systemTestContext(), domain.User{ID: id, Email: handle + "@example.com", Name: handle, Username: handle, CreatedAt: usageTestNow}); err != nil {
			t.Fatal(err)
		}
	}
}

func usageTestActivity(t *testing.T, service *Service, viewer string) domain.TokenActivity {
	t.Helper()
	// The read is made at usageTestNow, not at the time the test runs: the
	// range it answers is counted back from "today". A test that moves its
	// own clock keeps it.
	if service.tokenActivityClock == nil {
		service.tokenActivityClock = func() time.Time { return usageTestNow }
	}
	activity, err := service.TokenActivity(context.Background(), "alice", viewer, domain.TokenActivityRequest{TZ: "UTC", Days: "7"})
	if err != nil {
		t.Fatal(err)
	}
	if activity.Days == nil || activity.Measure != domain.TokenActivityMeasure || activity.TZ != "UTC" || activity.To != "2026-11-30" || activity.From != "2026-11-24" {
		t.Fatalf("activity %+v", activity)
	}
	return activity
}

func TestSessionUsageBelongsToItsUploaderAndItsReport(t *testing.T) {
	service, storage, repo := anchoredSessionFixture(t)
	usageTestUsers(t, storage)
	alice, bob, viewer := anchoredActor("member-a"), anchoredActor("member-b"), anchoredActor("viewer")
	receipt, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", anchoredTestBody("m3"))
	if err != nil {
		t.Fatal(err)
	}
	revision, err := storage.RepositoryRevision(systemTestContext(), repo)
	if err != nil {
		t.Fatal(err)
	}
	usage := domain.AnchoredSessionUsage{RuleVersion: domain.AnchoredUsageRuleVersion, BodyHash: receipt.BodyHash,
		Slots: []domain.AnchoredUsageSlot{usageTestSlot(0, 0, 1, 100), usageTestSlot(0, 2, 2, 20)}}
	stored, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "session-1", usage)
	if err != nil || stored.Stored != 2 {
		t.Fatalf("the uploader's usage: %+v %v", stored, err)
	}
	// Usage is derived data: it moves no revision of the repository.
	if after, err := storage.RepositoryRevision(systemTestContext(), repo); err != nil || after != revision {
		t.Fatalf("the revision moved: %+v, before %+v: %v", after, revision, err)
	}
	for name, test := range map[string]struct {
		ctx       context.Context
		session   string
		usage     func(domain.AnchoredSessionUsage) domain.AnchoredSessionUsage
		refusedAs error
	}{
		"another member's usage":           {ctx: bob, session: "session-1", refusedAs: domain.ErrConflict},
		"a viewer's usage":                 {ctx: viewer, session: "session-1", refusedAs: domain.ErrForbidden},
		"usage of nobody signed in":        {ctx: context.Background(), session: "session-1", refusedAs: domain.ErrUnauthorized},
		"usage of a session not on server": {ctx: alice, session: "session-2", refusedAs: domain.ErrNotFound},
		"usage of another report": {ctx: alice, session: "session-1", refusedAs: domain.ErrConflict,
			usage: func(u domain.AnchoredSessionUsage) domain.AnchoredSessionUsage {
				u.BodyHash = domain.HashContent([]byte("older"))
				return u
			}},
		"usage of a record the report lacks": {ctx: alice, session: "session-1", refusedAs: domain.ErrValidation,
			usage: func(u domain.AnchoredSessionUsage) domain.AnchoredSessionUsage {
				u.Slots = []domain.AnchoredUsageSlot{usageTestSlot(0, 0, 3, 1)}
				return u
			}},
		"usage of another rule": {ctx: alice, session: "session-1", refusedAs: domain.ErrValidation,
			usage: func(u domain.AnchoredSessionUsage) domain.AnchoredSessionUsage { u.RuleVersion = 2; return u }},
	} {
		sent := usage
		if test.usage != nil {
			sent = test.usage(usage)
		}
		if _, err := service.PutAnchoredSessionUsage(test.ctx, repo, domain.ProviderClaude, test.session, sent); !errors.Is(err, test.refusedAs) {
			t.Errorf("%s: %v, want %v", name, err, test.refusedAs)
		}
	}
	if activity := usageTestActivity(t, service, "member-a"); activity.Total != 120 || activity.View != domain.TokenActivityViewUploader {
		t.Fatalf("after the refusals: %+v", activity)
	}
	// A report sent again with other content needs usage counted against it.
	replaced, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", anchoredTestBody("m3-later"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "session-1", usage); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("usage of the report before: %v", err)
	}
	usage.BodyHash, usage.Slots = replaced.BodyHash, usage.Slots[:1]
	if stored, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "session-1", usage); err != nil || stored.Stored != 1 {
		t.Fatalf("usage of the stored report: %+v %v", stored, err)
	}
	if activity := usageTestActivity(t, service, "member-a"); activity.Total != 100 || len(activity.Days) != 1 || activity.Days[0].Date != "2026-11-29" {
		t.Fatalf("after the replacement: %+v", activity)
	}
}

func TestTokenActivityCountsWhatTheViewerCanOpen(t *testing.T) {
	service, storage, repo := anchoredSessionFixture(t)
	service.tokenActivityClock = func() time.Time { return usageTestNow }
	usageTestUsers(t, storage)
	ctx := systemTestContext()
	alice := anchoredActor("member-a")
	report := func(id string, body domain.AnchoredSessionBody) domain.ContentHash {
		t.Helper()
		receipt, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body)
		if err != nil {
			t.Fatal(err)
		}
		return receipt.BodyHash
	}
	put := func(id string, hash domain.ContentHash, slots ...domain.AnchoredUsageSlot) {
		t.Helper()
		if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, id, domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: hash, Slots: slots}); err != nil {
			t.Fatal(err)
		}
	}
	open := func(id string, first, last int) {
		t.Helper()
		publication := domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: id, Ranges: []domain.AnchoredPublishedRange{{FirstOrdinal: first, LastOrdinal: last,
			At: usageTestNow, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: anchoredTestSHA("a")}}}}
		if err := storage.PutAnchoredPublication(ctx, repo, publication); err != nil {
			t.Fatal(err)
		}
	}
	// A session whose segment is open, and its sub session.
	parent := report("parent", anchoredTestBody("m3"))
	child := anchoredTestBody("c3")
	child.Sub, child.Parent = true, "parent"
	childHash := report("child", child)
	open("parent", 0, 1)
	// Usage sent after the segment opened: the open part counts for others.
	put("parent", parent, usageTestSlot(0, 0, 1, 100), usageTestSlot(15, 2, 2, 20))
	put("child", childHash, usageTestSlot(30, 0, 2, 3))
	total := func(viewer string) int64 { t.Helper(); return usageTestActivity(t, service, viewer).Total }
	if total("member-a") != 123 || total("member-b") != 100 || total("viewer") != 100 || total("outsider") != 0 || total("") != 0 {
		t.Fatalf("totals: alice %d, bob %d, vera %d, otto %d, anonymous %d", total("member-a"), total("member-b"), total("viewer"), total("outsider"), total(""))
	}
	if view := usageTestActivity(t, service, "member-b").View; view != domain.TokenActivityViewOpen {
		t.Fatalf("another member's view: %s", view)
	}
	// What opens later is counted from then on: the publication updates the
	// slots stored before it.
	open("child", 0, 2)
	if total("member-b") != 103 {
		t.Fatalf("after the sub session opened: %d", total("member-b"))
	}

	// Whoever manages the repository may archive a session; it and the
	// sessions it spawned leave its uploader's page, for every viewer.
	if err := storage.AddMember(ctx, domain.Membership{RepositoryID: usageTestRepository(t, storage, repo), UserID: "manager", Role: domain.RoleMaintainer, CreatedAt: usageTestNow}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetAnchoredSessionArchived(anchoredActor("manager"), repo, domain.ProviderClaude, "parent", true); err != nil {
		t.Fatal(err)
	}
	if total("member-a") != 0 || total("member-b") != 0 {
		t.Fatalf("after the parent was archived: alice %d, bob %d", total("member-a"), total("member-b"))
	}
	if _, err := service.SetAnchoredSessionArchived(alice, repo, domain.ProviderClaude, "parent", false); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetAnchoredSessionArchived(alice, repo, domain.ProviderClaude, "child", true); err != nil {
		t.Fatal(err)
	}
	if total("member-a") != 120 {
		t.Fatalf("after the sub session was archived: %d", total("member-a"))
	}

	// A member who leaves the private repository loses it, on their own page
	// too.
	if err := storage.RemoveMember(ctx, usageTestRepository(t, storage, repo), "member-a"); err != nil {
		t.Fatal(err)
	}
	if total("member-a") != 0 || total("member-b") != 100 {
		t.Fatalf("after alice left: alice %d, bob %d", total("member-a"), total("member-b"))
	}

	// Hidden from everyone else, still counted for alice herself.
	if err := storage.AddMember(ctx, domain.Membership{RepositoryID: usageTestRepository(t, storage, repo), UserID: "member-a", Role: domain.RoleMember, CreatedAt: usageTestNow}); err != nil {
		t.Fatal(err)
	}
	hidden := false
	if _, err := storage.UpdateUserPreferences(ctx, "member-a", domain.UserPreferencesPatch{ShowTokenActivity: &hidden}); err != nil {
		t.Fatal(err)
	}
	if activity := usageTestActivity(t, service, "member-b"); !activity.Hidden || activity.Total != 0 || len(activity.Days) != 0 {
		t.Fatalf("hidden from bob: %+v", activity)
	}
	if activity := usageTestActivity(t, service, "member-a"); activity.Hidden || activity.Total != 120 {
		t.Fatalf("alice's own: %+v", activity)
	}

	// Unknown handles and organizations are not found; a bad range is
	// invalid.
	if _, err := service.TokenActivity(context.Background(), "nobody", "", domain.TokenActivityRequest{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown handle: %v", err)
	}
	if _, err := NewIdentityService(nil, storage).CreateOrganization(ctx, domain.User{ID: "member-a", Email: "alice@example.com", Username: "alice"}, "Acme", "acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.TokenActivity(context.Background(), "acme", "", domain.TokenActivityRequest{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an organization: %v", err)
	}
	for _, request := range []domain.TokenActivityRequest{{To: "2026-12-02"}, {Days: "0"}, {Days: "372"}, {To: "yesterday"}} {
		if _, err := service.TokenActivity(context.Background(), "alice", "member-a", request); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("%+v: %v", request, err)
		}
	}
	// An unknown zone is answered in UTC.
	if activity, err := service.TokenActivity(context.Background(), "alice", "member-a", domain.TokenActivityRequest{TZ: "Mars/Base"}); err != nil || activity.TZ != "UTC" {
		t.Fatalf("an unknown zone: %+v %v", activity, err)
	}
}

func usageTestRepository(t *testing.T, storage *store.FSStore, repo domain.ContentHash) string {
	t.Helper()
	stored, err := storage.GetRepo(systemTestContext(), repo)
	if err != nil {
		t.Fatal(err)
	}
	return stored.RepositoryID
}

// One tool session that worked in two repositories is uploaded to both: its
// tokens count once, at the larger of the two, for every viewer.
func TestTokenActivityCountsASessionOfTwoRepositoriesOnce(t *testing.T) {
	service, storage, first := anchoredSessionFixture(t)
	service.tokenActivityClock = func() time.Time { return usageTestNow }
	usageTestUsers(t, storage)
	ctx := systemTestContext()
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: "second", OwnerID: "owner", Visibility: domain.VisibilityPrivate, CreatedAt: usageTestNow}
	if err := storage.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	for user, role := range map[string]domain.MemberRole{"member-a": domain.RoleMember, "member-b": domain.RoleViewer} {
		if err := storage.AddMember(ctx, domain.Membership{RepositoryID: repository.ID, UserID: user, Role: role, CreatedAt: usageTestNow}); err != nil {
			t.Fatal(err)
		}
	}
	second := hh(t.Name() + "/second")
	if _, err := storage.PutRepo(ctx, domain.Repo{ID: second, RepositoryID: repository.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	alice := anchoredActor("member-a")
	for repo, slots := range map[domain.ContentHash][]domain.AnchoredUsageSlot{
		first:  {usageTestSlot(0, 0, 1, 100), usageTestSlot(0, 2, 2, 50)},
		second: {usageTestSlot(0, 0, 2, 120), usageTestSlot(15, 2, 2, 7)},
	} {
		receipt, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", anchoredTestBody("m3"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "session-1", domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: receipt.BodyHash, Slots: slots}); err != nil {
			t.Fatal(err)
		}
	}
	if activity := usageTestActivity(t, service, "member-a"); activity.Total != 150+7 {
		t.Fatalf("the uploader's: %+v", activity)
	}
	// What is open differs between the two; each counts once.
	if err := storage.PutAnchoredPublication(ctx, second, domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: "session-1",
		Ranges: []domain.AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: 2, At: usageTestNow, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: anchoredTestSHA("a")}}}}); err != nil {
		t.Fatal(err)
	}
	if activity := usageTestActivity(t, service, "member-b"); activity.Total != 120+7 {
		t.Fatalf("another member's: %+v", activity)
	}
}

// What a reader who is not signed in was answered is kept for a minute; a
// person who hides their activity is hidden at once.
func TestTokenActivityOfReadersNotSignedInIsKeptForAMinute(t *testing.T) {
	service, storage, repo := anchoredSessionFixture(t)
	now := usageTestNow
	service.tokenActivityClock = func() time.Time { return now }
	usageTestUsers(t, storage)
	ctx := systemTestContext()
	repositoryID := usageTestRepository(t, storage, repo)
	repository, err := storage.GetRepository(ctx, repositoryID)
	if err != nil {
		t.Fatal(err)
	}
	repository.Visibility = domain.VisibilityPublic
	if err := storage.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	alice := anchoredActor("member-a")
	receipt, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", anchoredTestBody("m3"))
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.PutAnchoredPublication(ctx, repo, domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: "session-1",
		Ranges: []domain.AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: 2, At: now, By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: anchoredTestSHA("a")}}}}); err != nil {
		t.Fatal(err)
	}
	put := func(output int64) {
		t.Helper()
		if _, err := service.PutAnchoredSessionUsage(alice, repo, domain.ProviderClaude, "session-1", domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: receipt.BodyHash,
			Slots: []domain.AnchoredUsageSlot{usageTestSlot(0, 0, 2, output)}}); err != nil {
			t.Fatal(err)
		}
	}
	put(10)
	if total := usageTestActivity(t, service, "").Total; total != 10 {
		t.Fatalf("anonymous: %d", total)
	}
	put(20)
	if anonymous, signedIn := usageTestActivity(t, service, "").Total, usageTestActivity(t, service, "outsider").Total; anonymous != 10 || signedIn != 20 {
		t.Fatalf("within the minute: anonymous %d, signed in %d", anonymous, signedIn)
	}
	// Another zone or range is another answer.
	if activity, err := service.TokenActivity(context.Background(), "alice", "", domain.TokenActivityRequest{TZ: "Asia/Seoul", Days: "7"}); err != nil || activity.Total != 20 {
		t.Fatalf("anonymous in another zone: %+v %v", activity, err)
	}
	now = now.Add(tokenActivityCacheTTL)
	if total := usageTestActivity(t, service, "").Total; total != 20 {
		t.Fatalf("after the minute: %d", total)
	}
	hidden := false
	if _, err := storage.UpdateUserPreferences(ctx, "member-a", domain.UserPreferencesPatch{ShowTokenActivity: &hidden}); err != nil {
		t.Fatal(err)
	}
	if activity := usageTestActivity(t, service, ""); !activity.Hidden || activity.Total != 0 {
		t.Fatalf("hidden, within the minute: %+v", activity)
	}
}

func TestTokenActivityCacheIsBounded(t *testing.T) {
	var cache tokenActivityCache
	for index := 0; index < tokenActivityCacheEntries+10; index++ {
		cache.put(tokenActivityKey{user: "u", from: time.Unix(int64(index), 0).String()}, domain.TokenActivity{Total: int64(index)}, usageTestNow)
	}
	if len(cache.entries) > tokenActivityCacheEntries {
		t.Fatalf("%d entries", len(cache.entries))
	}
	// A cached answer is a copy: changing what was answered changes nothing kept.
	answer := domain.TokenActivity{Days: []domain.TokenActivityDay{{Date: "2026-11-30", Tokens: 1}}}
	cache.put(tokenActivityKey{user: "copy"}, answer, usageTestNow)
	answer.Days[0].Tokens = 9
	got, ok := cache.get(tokenActivityKey{user: "copy"}, usageTestNow)
	if !ok || got.Days[0].Tokens != 1 {
		t.Fatalf("cached %+v %v", got, ok)
	}
	got.Days[0].Tokens = 5
	if again, _ := cache.get(tokenActivityKey{user: "copy"}, usageTestNow); again.Days[0].Tokens != 1 {
		t.Fatal("a reader changed the cached answer")
	}
}
