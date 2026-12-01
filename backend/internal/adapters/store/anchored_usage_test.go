package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// anchoredUsageStores is what the usage contract needs of a store: sessions,
// what is open of them, their usage, and the repositories they belong to.
type anchoredUsageStores interface {
	outbound.AnchoredSessionStore
	outbound.AnchoredPublicationStore
	outbound.AnchoredUsageStore
	UpsertUser(context.Context, domain.User) error
	CreateRepository(context.Context, domain.Repository) error
	PutRepo(context.Context, domain.Repo) (domain.Repo, error)
}

func usageStoreTime(minutes int) time.Time {
	return time.Date(2031, 1, 2, 3, 0, 0, 0, time.UTC).Add(time.Duration(minutes) * time.Minute)
}

// checkAnchoredUsagePersistence is the contract both stores keep for the token
// usage of sessions. suffix keeps its accounts and repositories apart from
// those of any other run against the same database.
func checkAnchoredUsagePersistence(t *testing.T, ctx context.Context, storage anchoredUsageStores, suffix string) {
	t.Helper()
	owner := domain.User{ID: "u_" + suffix, Email: suffix + "@example.com", Name: "Owner", Username: "owner-" + suffix, CreatedAt: usageStoreTime(0)}
	if err := storage.UpsertUser(ctx, owner); err != nil {
		t.Fatal(err)
	}
	uploader, other := "uploader-"+suffix, "other-"+suffix
	bind := func(name string, visibility domain.Visibility) domain.ContentHash {
		t.Helper()
		repo := domain.HashContent([]byte(suffix + "/" + name))
		stored := domain.Repo{ID: repo}
		if visibility != "" {
			repository := domain.Repository{ID: domain.NewID("ws_"), Name: name + "-" + suffix, Slug: name + "-" + suffix, OwnerID: owner.ID,
				OwnerUsername: owner.Username, Visibility: visibility, CreatedAt: usageStoreTime(0)}
			if err := storage.CreateRepository(ctx, repository); err != nil {
				t.Fatal(err)
			}
			stored.RepositoryID = repository.ID
		}
		if _, err := storage.PutRepo(ctx, stored); err != nil {
			t.Fatal(err)
		}
		return repo
	}
	a, b, c := bind("public", domain.VisibilityPublic), bind("private", domain.VisibilityPrivate), bind("unbound", "")
	session := func(repo domain.ContentHash, id, by string, records int, parent string) {
		t.Helper()
		commits := make([]string, records)
		for index := range commits {
			commits[index] = anchoredStoreSHA(string(rune('a' + index)))
		}
		stored := anchoredStoreSession(t, repo, domain.ProviderClaude, id, by, commits...)
		if parent != "" {
			stored.Body.Sub, stored.Body.Parent = true, parent
			stored.Body = stored.Body.Canonical()
			hash, err := stored.Body.Hash()
			if err != nil {
				t.Fatal(err)
			}
			stored.BodyHash = hash
		}
		if err := storage.PutAnchoredSession(ctx, stored); err != nil {
			t.Fatal(err)
		}
	}
	slot := func(minutes, first, last int, output int64) domain.AnchoredUsageSlot {
		return domain.AnchoredUsageSlot{At: usageStoreTime(minutes), FirstOrdinal: first, LastOrdinal: last, Output: output, Input: 1, CacheWrite: 2, CacheRead: 3, Messages: 1}
	}
	put := func(repo domain.ContentHash, id, by string, open [][2]int, slots ...domain.AnchoredUsageSlot) {
		t.Helper()
		stored, err := storage.PutAnchoredSessionUsage(ctx, repo, domain.ProviderClaude, id, by, slots, open)
		if err != nil || stored != len(slots) {
			t.Fatalf("usage of %s: %d %v", id, stored, err)
		}
	}
	window := domain.TokenUsageQuery{Uploader: uploader, From: usageStoreTime(-60), To: usageStoreTime(60)}
	sum := func(change func(*domain.TokenUsageQuery)) map[int]int64 {
		t.Helper()
		query := window
		if change != nil {
			change(&query)
		}
		slots, err := storage.SumTokenUsage(ctx, query)
		if err != nil || slots == nil {
			t.Fatalf("sum %+v: %v %v", query, slots, err)
		}
		out := map[int]int64{}
		for index, slot := range slots {
			if index > 0 && !slots[index-1].At.Before(slot.At) {
				t.Fatalf("slots out of order: %+v", slots)
			}
			out[int(slot.At.Sub(usageStoreTime(0))/time.Minute)] = slot.Tokens
		}
		return out
	}
	expect := func(what string, got map[int]int64, want map[int]int64) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %v, want %v", what, got, want)
		}
	}

	// Usage belongs to a stored session.
	if _, err := storage.PutAnchoredSessionUsage(ctx, a, domain.ProviderClaude, "missing", uploader, []domain.AnchoredUsageSlot{slot(0, 0, 0, 1)}, nil); err == nil {
		t.Fatal("usage of a session that is not stored was taken")
	}
	session(a, "s1", uploader, 4, "")
	session(b, "s1", uploader, 4, "")
	// A chain of three: the child's grandparent holds no usage of its own.
	session(a, "grand", uploader, 1, "")
	session(a, "parent", uploader, 2, "grand")
	session(a, "child", uploader, 1, "parent")
	session(c, "loose", uploader, 1, "")
	session(a, "theirs", other, 1, "")
	put(a, "s1", uploader, nil, slot(0, 0, 1, 100), slot(0, 2, 3, 50), slot(15, 2, 3, 7))
	// The same session uploaded to a second repository, counted there with
	// every record.
	put(b, "s1", uploader, nil, slot(0, 0, 3, 200))
	put(a, "parent", uploader, nil, slot(15, 0, 1, 1000))
	put(a, "child", uploader, nil, slot(15, 0, 0, 10))
	put(c, "loose", uploader, nil, slot(0, 0, 0, 3))
	put(a, "theirs", other, nil, slot(0, 0, 0, 5))

	repos, err := storage.ListTokenUsageRepos(ctx, uploader, window.From, window.To)
	want := []domain.ContentHash{a, b, c}
	sortedHashes(want)
	if err != nil || !reflect.DeepEqual(repos, want) {
		t.Fatalf("repositories with usage: %v %v", repos, err)
	}
	if repos, err := storage.ListTokenUsageRepos(ctx, uploader, usageStoreTime(-120), usageStoreTime(-60)); err != nil || repos == nil || len(repos) != 0 {
		t.Fatalf("repositories with usage before it: %#v %v", repos, err)
	}

	// A session counts once across repositories, at the larger sum.
	expect("all", sum(nil), map[int]int64{0: 200 + 3, 15: 7 + 1000 + 10})
	expect("one repository", sum(func(q *domain.TokenUsageQuery) { q.Repos = []domain.ContentHash{a} }), map[int]int64{0: 150, 15: 1017})
	expect("no repository", sum(func(q *domain.TokenUsageQuery) { q.Repos = []domain.ContentHash{} }), map[int]int64{})
	expect("public repositories", sum(func(q *domain.TokenUsageQuery) { q.PublicOnly = true }), map[int]int64{0: 150, 15: 1017})
	expect("the window's end is not in it", sum(func(q *domain.TokenUsageQuery) { q.To = usageStoreTime(15) }), map[int]int64{0: 203})
	expect("another account", sum(func(q *domain.TokenUsageQuery) { q.Uploader = other }), map[int]int64{0: 5})

	// An archived session is not counted, nor a session any of whose
	// ancestors is.
	archive := func(repo domain.ContentHash, id string, archived bool) {
		t.Helper()
		var at *time.Time
		by := ""
		if archived {
			when := usageStoreTime(30)
			at, by = &when, "manager"
		}
		if err := storage.SetAnchoredSessionArchive(ctx, repo, domain.ProviderClaude, id, at, by); err != nil {
			t.Fatal(err)
		}
	}
	archive(a, "parent", true)
	expect("parent archived", sum(nil), map[int]int64{0: 203, 15: 7})
	archive(a, "parent", false)
	archive(a, "child", true)
	expect("child archived", sum(nil), map[int]int64{0: 203, 15: 1007})
	archive(a, "child", false)
	archive(a, "grand", true)
	expect("grandparent archived", sum(nil), map[int]int64{0: 203, 15: 7})
	archive(a, "grand", false)
	expect("grandparent restored", sum(nil), map[int]int64{0: 203, 15: 1017})
	archive(b, "s1", true)
	expect("one of the session's repositories archived", sum(nil), map[int]int64{0: 150 + 3, 15: 1017})
	archive(b, "s1", false)

	// Nothing is open until a publication opens it; then what lies in it is.
	open := func(q *domain.TokenUsageQuery) { q.OpenOnly = true }
	expect("nothing open", sum(open), map[int]int64{})
	published := func(first, last int) domain.AnchoredPublishedRange {
		return domain.AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, At: usageStoreTime(20),
			By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: anchoredStoreSHA("a")}}
	}
	first := domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: "s1", Ranges: []domain.AnchoredPublishedRange{published(0, 1)}}
	if err := storage.PutAnchoredPublication(ctx, a, first); err != nil {
		t.Fatal(err)
	}
	expect("the first segments open", sum(open), map[int]int64{0: 100})
	first.Ranges = append(first.Ranges, published(2, 3))
	if err := storage.PutAnchoredPublication(ctx, a, first); err != nil {
		t.Fatal(err)
	}
	expect("all of it open", sum(open), map[int]int64{0: 150, 15: 7})
	// The open slots of one repository against all of another's: still the
	// larger of the two, as each reader counts them.
	expect("all of the other repository's", sum(func(q *domain.TokenUsageQuery) { q.OpenOnly = true; q.Repos = []domain.ContentHash{a, b} }), map[int]int64{0: 150, 15: 7})

	// A replacement computes open from the spans given, and replaces every
	// slot of the session.
	put(a, "s1", uploader, [][2]int{{0, 1}}, slot(0, 0, 0, 1), slot(0, 1, 3, 2))
	expect("replaced, open in part", sum(open), map[int]int64{0: 1})
	expect("replaced", sum(func(q *domain.TokenUsageQuery) { q.Repos = []domain.ContentHash{a} }), map[int]int64{0: 3, 15: 1010})
	put(a, "s1", uploader, domain.PublishedOrdinals(first.Ranges), slot(0, 0, 0, 1), slot(0, 1, 3, 2))
	expect("replaced, all open", sum(open), map[int]int64{0: 3})

	// A slot is open only when all of it lies in one open span: not one that
	// runs past the end of a span, nor one that starts before a span, nor one
	// that covers two spans and the gap between them. Each slot has a count
	// of its own, so the total names any slot counted that should not be.
	// These slots lie outside the window above.
	session(a, "straddle", uploader, 6, "")
	later := func(q *domain.TokenUsageQuery) {
		q.OpenOnly, q.From, q.To = true, usageStoreTime(180), usageStoreTime(300)
	}
	straddling := []domain.AnchoredUsageSlot{slot(240, 0, 0, 1), slot(240, 1, 2, 20), slot(240, 3, 4, 300), slot(240, 5, 5, 4000),
		slot(255, 0, 5, 50000), slot(270, 4, 5, 600000)}
	put(a, "straddle", uploader, nil, straddling...)
	expect("straddling slots, nothing open", sum(later), map[int]int64{})
	// Records 0 and 1 are open, and 4 and 5: the spans [0, 2) and [4, 6).
	twoSpans := domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: "straddle", Ranges: []domain.AnchoredPublishedRange{published(0, 1), published(4, 5)}}
	if err := storage.PutAnchoredPublication(ctx, a, twoSpans); err != nil {
		t.Fatal(err)
	}
	expect("straddling slots, opened by the publication", sum(later), map[int]int64{240: 1 + 4000, 270: 600000})
	put(a, "straddle", uploader, domain.PublishedOrdinals(twoSpans.Ranges), straddling...)
	expect("straddling slots, opened by the upload", sum(later), map[int]int64{240: 1 + 4000, 270: 600000})
	// A range a branch push opened is stored and opens no slot: here it
	// would join the two spans into one.
	hidden := twoSpans
	hidden.Ranges = append(append([]domain.AnchoredPublishedRange{}, twoSpans.Ranges...), domain.AnchoredPublishedRange{FirstOrdinal: 2, LastOrdinal: 3, At: usageStoreTime(20),
		By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByBranchPush, Branch: "main"}})
	if err := storage.PutAnchoredPublication(ctx, a, hidden); err != nil {
		t.Fatal(err)
	}
	expect("straddling slots beside a branch-push range", sum(later), map[int]int64{240: 1 + 4000, 270: 600000})
	// The flags are computed again from the spans the application gives.
	if err := storage.RefreshAnchoredUsageOpen(ctx, a, domain.ProviderClaude, "straddle", [][2]int{{0, 6}}); err != nil {
		t.Fatal(err)
	}
	expect("straddling slots, all refreshed open", sum(later), map[int]int64{240: 4321, 255: 50000, 270: 600000})
	if err := storage.RefreshAnchoredUsageOpen(ctx, a, domain.ProviderClaude, "straddle", nil); err != nil {
		t.Fatal(err)
	}
	expect("straddling slots, refreshed closed", sum(later), map[int]int64{})
	if err := storage.RefreshAnchoredUsageOpen(ctx, a, domain.ProviderClaude, "straddle", domain.PublishedOrdinals(twoSpans.Ranges)); err != nil {
		t.Fatal(err)
	}
	expect("straddling slots, refreshed as published", sum(later), map[int]int64{240: 1 + 4000, 270: 600000})
	if err := storage.RefreshAnchoredUsageOpen(ctx, a, domain.ProviderClaude, "no-usage", [][2]int{{0, 1}}); err != nil {
		t.Fatalf("refreshing a session without usage: %v", err)
	}
	if err := storage.RefreshAnchoredUsageOpen(ctx, a, "other", "straddle", nil); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("refreshing a session of no tool: %v", err)
	}
	expect("straddling slots, to the uploader", sum(func(q *domain.TokenUsageQuery) { later(q); q.OpenOnly = false }),
		map[int]int64{240: 4321, 255: 50000, 270: 600000})

	// Removing a session removes its usage; usage of no slots is none.
	if err := storage.DeleteAnchoredSession(ctx, a, domain.ProviderClaude, "s1"); err != nil {
		t.Fatal(err)
	}
	expect("session removed", sum(func(q *domain.TokenUsageQuery) { q.Repos = []domain.ContentHash{a} }), map[int]int64{15: 1010})
	put(a, "parent", uploader, nil)
	expect("usage of no slots", sum(func(q *domain.TokenUsageQuery) { q.Repos = []domain.ContentHash{a} }), map[int]int64{15: 10})
	if _, err := storage.SumTokenUsage(ctx, domain.TokenUsageQuery{From: window.From, To: window.To}); err == nil {
		t.Fatal("usage of nobody was added up")
	}
	if _, err := storage.PutAnchoredSessionUsage(ctx, a, domain.ProviderClaude, "child", " ", nil, nil); err == nil {
		t.Fatal("usage without its uploader was taken")
	}
}

func sortedHashes(hashes []domain.ContentHash) {
	for index := 1; index < len(hashes); index++ {
		for at := index; at > 0 && hashes[at] < hashes[at-1]; at-- {
			hashes[at], hashes[at-1] = hashes[at-1], hashes[at]
		}
	}
}

func TestFSAnchoredUsagePersistence(t *testing.T) {
	checkAnchoredUsagePersistence(t, context.Background(), NewFSStore(t.TempDir()), "fs")
}

// checkTokenActivitySettingPersistence is the contract both stores keep for
// the token activity setting: nil until set, unchanged by storing the user,
// changed only as a preference.
func checkTokenActivitySettingPersistence(t *testing.T, ctx context.Context, storage interface {
	outbound.RepositoryStore
	outbound.UserPreferencesStore
}, suffix string) {
	t.Helper()
	user := domain.User{ID: "u_setting_" + suffix, Email: "setting-" + suffix + "@example.com", Name: "Setting", Username: "setting-" + suffix, CreatedAt: usageStoreTime(0)}
	if err := storage.UpsertUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	read := func() (domain.User, domain.User) {
		t.Helper()
		byID, err := storage.GetUser(ctx, user.ID)
		if err != nil {
			t.Fatal(err)
		}
		byName, err := storage.GetUserByUsername(ctx, user.Username)
		if err != nil {
			t.Fatal(err)
		}
		return byID, byName
	}
	byID, byName := read()
	if byID.ShowTokenActivity != nil || byName.ShowTokenActivity != nil || !byID.TokenActivityShown() {
		t.Fatalf("a new user's setting: %+v %+v", byID.ShowTokenActivity, byName.ShowTokenActivity)
	}
	hidden := !domain.DefaultShowTokenActivity
	updated, err := storage.UpdateUserPreferences(ctx, user.ID, domain.UserPreferencesPatch{ShowTokenActivity: &hidden})
	if err != nil || updated.TokenActivityShown() != hidden {
		t.Fatalf("setting the preference: %+v %v", updated, err)
	}
	byID, byName = read()
	if byID.TokenActivityShown() != hidden || byName.TokenActivityShown() != hidden {
		t.Fatal("the preference was not stored")
	}
	// Storing the user again, as a login does, from a value that does not
	// carry the setting, leaves it as it is.
	renamed := user
	renamed.Name = "Renamed"
	if err := storage.UpsertUser(ctx, renamed); err != nil {
		t.Fatal(err)
	}
	if byID, _ = read(); byID.TokenActivityShown() != hidden || byID.Name != "Renamed" {
		t.Fatalf("storing the user changed the setting: %+v", byID)
	}
	nickname := "nick"
	if updated, err := storage.UpdateUserPreferences(ctx, user.ID, domain.UserPreferencesPatch{Nickname: &nickname}); err != nil || updated.TokenActivityShown() != hidden {
		t.Fatalf("another preference changed the setting: %+v %v", updated, err)
	}
	shown := domain.DefaultShowTokenActivity
	if _, err := storage.UpdateUserPreferences(ctx, user.ID, domain.UserPreferencesPatch{ShowTokenActivity: &shown}); err != nil {
		t.Fatal(err)
	}
	if byID, _ = read(); byID.TokenActivityShown() != shown || !strings.HasPrefix(byID.Username, "setting-") {
		t.Fatalf("setting it back: %+v", byID)
	}
}

func TestFSTokenActivitySettingPersistence(t *testing.T) {
	checkTokenActivitySettingPersistence(t, context.Background(), NewFSStore(t.TempDir()), "fs")
}
