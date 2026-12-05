package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// tokenActivityFixture is a person who uploaded sessions to six
// repositories, the people who look at that person's page, and a server.
type tokenActivityFixture struct {
	t        *testing.T
	ctx      context.Context
	storage  *store.FSStore
	identity *app.IdentityService
	service  *app.Service
	server   *httptest.Server
	profile  domain.User
	tokens   map[string]string // viewer name -> token ("" for anonymous)
	repos    map[string]domain.ContentHash
	records  map[string]domain.Repository
	slot     time.Time
}

// The kinds of session each repository holds, with what each counts: a
// session whose segment is open; one whose uncommitted part is open up to its
// second turn (two values: the open turn and the rest); one nothing of is
// open; an archived one; a sub session of the first, open with it.
var tokenActivityKinds = []string{"full", "partial-open", "partial-closed", "unpublished", "archived", "sub"}

var tokenActivityRepositories = []string{"public", "private", "joined", "org-public", "org-private", "unbound"}

// tokenActivityValue is the tokens one kind of session in one repository
// counts: a bit of its own, so that a total says which were counted.
func tokenActivityValue(repository, kind int) int64 {
	return int64(1) << (repository*len(tokenActivityKinds) + kind)
}

func newTokenActivityFixture(t *testing.T) *tokenActivityFixture {
	t.Helper()
	ctx := inbound.WithSystemActor(context.Background())
	storage := store.NewFSStore(t.TempDir())
	identity := app.NewIdentityService(auth.NewDevVerifier(), storage)
	service := app.NewService(storage, storage, storage)
	fixture := &tokenActivityFixture{t: t, ctx: ctx, storage: storage, identity: identity, service: service,
		tokens: map[string]string{"anonymous": ""}, repos: map[string]domain.ContentHash{}, records: map[string]domain.Repository{},
		slot: time.Now().UTC().Add(-48 * time.Hour).Truncate(15 * time.Minute)}
	users := map[string]domain.User{}
	for _, name := range []string{"profile", "outsider", "collaborator", "orgowner", "other"} {
		token := "dev:token-" + name + "@example.com:" + name
		user, err := identity.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		users[name], fixture.tokens[name] = user, token
	}
	fixture.profile = users["profile"]
	organization, err := identity.CreateOrganization(ctx, users["orgowner"], "Token organization", "token-org")
	if err != nil {
		t.Fatal(err)
	}
	for index, name := range tokenActivityRepositories {
		repo := domain.HashContent([]byte("token activity " + name))
		fixture.repos[name] = repo
		if name == "unbound" {
			if _, err := storage.PutRepo(ctx, domain.Repo{ID: repo}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		owner := users["profile"]
		repository := domain.Repository{ID: domain.NewID("ws_"), Name: name, Slug: name, Visibility: domain.VisibilityPrivate, CreatedAt: time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)}
		switch name {
		case "joined":
			owner = users["other"]
		case "org-public", "org-private":
			owner, repository.OwnerNamespaceID = users["orgowner"], organization.NamespaceID
		}
		repository.OwnerID, repository.OwnerUsername = owner.ID, owner.Username
		if strings.Contains(name, "public") {
			repository.Visibility = domain.VisibilityPublic
		}
		if err := storage.CreateRepository(ctx, repository); err != nil {
			t.Fatal(err)
		}
		members := map[string]domain.MemberRole{"profile": domain.RoleMember}
		if name == "private" {
			members["collaborator"] = domain.RoleViewer
		}
		if name == "joined" {
			members["collaborator"] = domain.RoleMember
		}
		for member, role := range members {
			if users[member].ID == owner.ID {
				continue
			}
			if err := storage.AddMember(ctx, domain.Membership{RepositoryID: repository.ID, UserID: users[member].ID, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := storage.PutRepo(ctx, domain.Repo{ID: repo, RepositoryID: repository.ID}); err != nil {
			t.Fatal(err)
		}
		fixture.records[name] = repository
		_ = index
	}
	for index, name := range tokenActivityRepositories {
		fixture.upload(index, name)
	}
	fixture.server = httptest.NewServer(NewServer(service, identity).Handler())
	t.Cleanup(fixture.server.Close)
	return fixture
}

// upload stores the sessions of one repository, their usage and what is
// open of them, and one session that is then removed.
func (f *tokenActivityFixture) upload(index int, name string) {
	t := f.t
	t.Helper()
	repo := f.repos[name]
	actor := inbound.WithRepositoryActor(context.Background(), f.profile.ID)
	segment := func(records int) []domain.AnchoredSegment {
		return []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: fmt.Sprint("m", records), FirstOrdinal: 0, LastOrdinal: records - 1},
			Commits: []domain.AnchoredCommit{{SHA: strings.Repeat("a", 40), Rule: domain.AnchoredLinkPrintedNumber}}}}
	}
	// The uncommitted part's second turn starts after the slot's first
	// record, and the part ends after the slot: the slot lies in the time
	// span of the report.
	first, second, ended := f.slot, f.slot.Add(5*time.Minute), f.slot.Add(10*time.Minute)
	// Each repository's sessions have identifiers of their own: one tool
	// session in two repositories counts once.
	key := func(kind string) string { return name + "-" + kind }
	sub := domain.AnchoredSessionBody{RuleVersion: 1, Scope: domain.AnchoredScopeFolder, Records: 1, Sub: true, Parent: key("full"), Segments: segment(1)}
	bodies := map[string]domain.AnchoredSessionBody{
		"full": {RuleVersion: 1, Scope: domain.AnchoredScopeFolder, Records: 2, Segments: segment(2)},
		"partial": {RuleVersion: 1, Scope: domain.AnchoredScopeFolder, Records: 4, Uncommitted: &domain.AnchoredUncommitted{
			AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m4", FirstOrdinal: 0, LastOrdinal: 3, StartedAt: &first, EndedAt: &ended},
			Turns:         []domain.AnchoredTurnMark{{FirstOrdinal: 0, StartedAt: &first}, {FirstOrdinal: 2, StartedAt: &second}},
			Places:        []domain.AnchoredPlace{{Worktree: "app", Branch: "main", Rule: domain.AnchoredPlaceRecorded}}}},
		"unpublished": {RuleVersion: 1, Scope: domain.AnchoredScopeFolder, Records: 1, Segments: segment(1)},
		"archived":    {RuleVersion: 1, Scope: domain.AnchoredScopeFolder, Records: 2, Segments: segment(2)},
		"sub":         sub,
		"removed":     {RuleVersion: 1, Scope: domain.AnchoredScopeFolder, Records: 1, Segments: segment(1)},
	}
	value := func(kind string) int64 {
		for position, candidate := range tokenActivityKinds {
			if candidate == kind {
				return tokenActivityValue(index, position)
			}
		}
		return 1 << 38
	}
	slots := map[string][]domain.AnchoredUsageSlot{
		"full":        {{At: f.slot, FirstOrdinal: 0, LastOrdinal: 1, Output: value("full"), Messages: 1}},
		"partial":     {{At: f.slot, FirstOrdinal: 0, LastOrdinal: 1, Output: value("partial-open"), Messages: 1}, {At: f.slot, FirstOrdinal: 2, LastOrdinal: 3, Output: value("partial-closed"), Messages: 1}},
		"unpublished": {{At: f.slot, FirstOrdinal: 0, LastOrdinal: 0, Output: value("unpublished"), Messages: 1}},
		"archived":    {{At: f.slot, FirstOrdinal: 0, LastOrdinal: 1, Output: value("archived"), Messages: 1}},
		"sub":         {{At: f.slot, FirstOrdinal: 0, LastOrdinal: 0, Output: value("sub"), Messages: 1}},
		"removed":     {{At: f.slot, FirstOrdinal: 0, LastOrdinal: 0, Output: value("removed"), Messages: 1}},
	}
	opened := map[string][2]int{"full": {0, 1}, "partial": {0, 1}, "archived": {0, 1}, "sub": {0, 0}, "removed": {0, 0}}
	for _, kind := range []string{"full", "partial", "unpublished", "archived", "sub", "removed"} {
		id := key(kind)
		body := bodies[kind].Canonical()
		hash, err := body.Hash()
		if err != nil {
			t.Fatal(err)
		}
		if name == "unbound" {
			// No account may upload to a repository bound to none; what
			// is stored there is never counted.
			at := time.Now().UTC()
			if err := f.storage.PutAnchoredSession(f.ctx, domain.AnchoredSession{RepoID: repo, Provider: domain.ProviderClaude, SessionID: id, Uploader: f.profile.ID,
				Revision: 1, BodyHash: hash, CreatedAt: at, UpdatedAt: at, Body: body}); err != nil {
				t.Fatal(err)
			}
			if _, err := f.storage.PutAnchoredSessionUsage(f.ctx, repo, domain.ProviderClaude, id, f.profile.ID, slots[kind], nil); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := f.service.PutAnchoredSession(actor, repo, domain.ProviderClaude, id, body); err != nil {
				t.Fatalf("%s/%s: %v", name, id, err)
			}
			if _, err := f.service.PutAnchoredSessionUsage(actor, repo, domain.ProviderClaude, id, domain.AnchoredSessionUsage{RuleVersion: 1, BodyHash: hash, Slots: slots[kind]}); err != nil {
				t.Fatalf("%s/%s usage: %v", name, id, err)
			}
		}
		if span, ok := opened[kind]; ok {
			publication := domain.AnchoredPublication{Provider: domain.ProviderClaude, SessionID: id, Ranges: []domain.AnchoredPublishedRange{{FirstOrdinal: span[0], LastOrdinal: span[1],
				At: time.Now().UTC(), By: domain.AnchoredPublicationReason{Kind: domain.AnchoredPublishedByCommit, Commit: strings.Repeat("a", 40)}}}}
			if err := f.storage.PutAnchoredPublication(f.ctx, repo, publication); err != nil {
				t.Fatal(err)
			}
		}
	}
	if name == "unbound" {
		if err := f.storage.SetAnchoredSessionArchive(f.ctx, repo, domain.ProviderClaude, key("archived"), &f.slot, f.profile.ID); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err := f.service.SetAnchoredSessionArchived(actor, repo, domain.ProviderClaude, key("archived"), true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.RemoveAnchoredSession(actor, repo, domain.ProviderClaude, key("removed")); err != nil {
		t.Fatal(err)
	}
}

// read asks for the profile's token activity as a viewer, and answers the
// status, the decoded answer and the raw body.
func (f *tokenActivityFixture) read(viewer, username, query string) (int, domain.TokenActivity, string) {
	t := f.t
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, f.server.URL+"/api/v1/public/users/"+username+"/token-activity"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token := f.tokens[viewer]; token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	var activity domain.TokenActivity
	if response.StatusCode == http.StatusOK {
		if err := json.Unmarshal(raw, &activity); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	return response.StatusCode, activity, string(raw)
}

// total is what a viewer is shown of the profile over the last week.
func (f *tokenActivityFixture) total(viewer string) int64 {
	f.t.Helper()
	status, activity, raw := f.read(viewer, f.profile.Username, "?tz=UTC&days=7")
	if status != http.StatusOK || activity.Days == nil || activity.TZ != "UTC" || activity.Measure != "output_tokens" {
		f.t.Fatalf("%s: %d %s", viewer, status, raw)
	}
	wantView := "open"
	if viewer == "profile" {
		wantView = "uploader"
	}
	if activity.View != wantView || activity.Hidden {
		f.t.Fatalf("%s: view %q hidden %v", viewer, activity.View, activity.Hidden)
	}
	var days int64
	for _, day := range activity.Days {
		days += day.Tokens
	}
	if days != activity.Total || (activity.Total > 0 && (len(activity.Days) != 1 || activity.Days[0].Date != f.slot.Format("2006-01-02"))) {
		f.t.Fatalf("%s: days %+v, total %d", viewer, activity.Days, activity.Total)
	}
	return activity.Total
}

// expected is the total the rule gives a viewer who may open the named
// repositories, counting whole sessions or only what is open.
func tokenActivityExpected(repositories []string, whole bool) int64 {
	kinds := map[string]bool{"full": true, "partial-open": true, "sub": true}
	if whole {
		kinds["partial-closed"], kinds["unpublished"] = true, true
	}
	var total int64
	for index, name := range tokenActivityRepositories {
		for _, allowed := range repositories {
			if allowed != name {
				continue
			}
			for position, kind := range tokenActivityKinds {
				if kinds[kind] {
					total += tokenActivityValue(index, position)
				}
			}
		}
	}
	return total
}

func TestTokenActivityCountsOnlyWhatEachViewerMayOpen(t *testing.T) {
	f := newTokenActivityFixture(t)
	public := []string{"public", "org-public"}
	for viewer, want := range map[string]int64{
		"anonymous":    tokenActivityExpected(public, false),
		"outsider":     tokenActivityExpected(public, false),
		"collaborator": tokenActivityExpected(append([]string{"private", "joined"}, public...), false),
		"orgowner":     tokenActivityExpected(append([]string{"org-private"}, public...), false),
		"other":        tokenActivityExpected(append([]string{"joined"}, public...), false),
		"profile":      tokenActivityExpected([]string{"public", "private", "joined", "org-public", "org-private"}, true),
	} {
		if got := f.total(viewer); got != want {
			t.Errorf("%s sees %b, want %b", viewer, got, want)
		}
	}

	// A public repository made private leaves the totals of those who may
	// no longer open it at the next read. What a reader who is not signed
	// in was answered is kept for a minute (see the application's tests), so
	// that reader is asked for another range here.
	repository := f.records["public"]
	repository.Visibility = domain.VisibilityPrivate
	if err := f.storage.CreateRepository(f.ctx, repository); err != nil {
		t.Fatal(err)
	}
	if _, cached, _ := f.read("anonymous", f.profile.Username, "?tz=UTC&days=7"); cached.Total != tokenActivityExpected(public, false) {
		t.Fatalf("the answer kept for a minute: %b", cached.Total)
	}
	if _, fresh, _ := f.read("anonymous", f.profile.Username, "?tz=UTC&days=6"); fresh.Total != tokenActivityExpected([]string{"org-public"}, false) {
		t.Fatalf("anonymous after the repository went private: %b", fresh.Total)
	}
	if got, want := f.total("outsider"), tokenActivityExpected([]string{"org-public"}, false); got != want {
		t.Fatalf("an outsider after the repository went private: %b, want %b", got, want)
	}
	// The profile user removed from a repository they joined loses it on
	// their own page; whoever may still open it still counts it.
	if err := f.storage.RemoveMember(f.ctx, f.records["joined"].ID, f.profile.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := f.total("profile"), tokenActivityExpected([]string{"public", "private", "org-public", "org-private"}, true); got != want {
		t.Fatalf("the profile user after leaving a repository: %b, want %b", got, want)
	}
	if got, want := f.total("collaborator"), tokenActivityExpected([]string{"private", "joined", "org-public"}, false); got != want {
		t.Fatalf("the collaborator after the profile user left: %b, want %b", got, want)
	}

	// A person with nothing counted gets empty lists, never null.
	status, activity, raw := f.read("anonymous", "token-outsider", "?days=3")
	if status != http.StatusOK || !strings.Contains(raw, `"days":[]`) || !strings.Contains(raw, `"hidden":false`) || activity.Total != 0 || activity.View != "open" {
		t.Fatalf("nothing counted: %d %s", status, raw)
	}
	// An unknown handle and an organization's are not found.
	for _, username := range []string{"nobody-here", "token-org"} {
		if status, _, raw := f.read("outsider", username, ""); status != http.StatusNotFound {
			t.Fatalf("%s: %d %s", username, status, raw)
		}
	}
	// An invalid range is a bad request; an unknown zone is answered in UTC.
	for _, query := range []string{"?days=0", "?days=372", "?days=x", "?to=2026-13-01", "?to=0001-01-01", "?to=" + time.Now().UTC().AddDate(0, 0, 3).Format("2006-01-02")} {
		if status, _, raw := f.read("profile", f.profile.Username, query); status != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", query, status, raw)
		}
	}
	if status, activity, raw := f.read("anonymous", f.profile.Username, "?tz=Not/AZone"); status != http.StatusOK || activity.TZ != "UTC" {
		t.Fatalf("an unknown zone: %d %s", status, raw)
	}
	if status, activity, raw := f.read("anonymous", f.profile.Username, "?tz=Asia/Seoul&days=1"); status != http.StatusOK || activity.TZ != "Asia/Seoul" || activity.From != activity.To {
		t.Fatalf("a zone: %d %s", status, raw)
	}
}

func TestTokenActivityCanBeHiddenFromOthers(t *testing.T) {
	f := newTokenActivityFixture(t)
	me := func(token string, method string, body any) map[string]any {
		t.Helper()
		var out map[string]any
		if code := doJSONAs(t, token, method, f.server.URL+"/api/v1/me", body, &out); code != http.StatusOK {
			t.Fatalf("%s /me: %d", method, code)
		}
		return out
	}
	if shown, ok := me(f.tokens["profile"], http.MethodGet, nil)["show_token_activity"].(bool); !ok || shown != domain.DefaultShowTokenActivity {
		t.Fatalf("the default setting: %v %v", shown, ok)
	}
	before := f.total("collaborator")
	updated := me(f.tokens["profile"], http.MethodPatch, map[string]any{"show_token_activity": false})
	if shown, ok := updated["show_token_activity"].(bool); !ok || shown {
		t.Fatalf("the setting after hiding: %v", updated)
	}
	if shown, ok := me(f.tokens["profile"], http.MethodGet, nil)["show_token_activity"].(bool); !ok || shown {
		t.Fatal("the setting was not kept")
	}
	for _, viewer := range []string{"anonymous", "outsider", "collaborator", "orgowner"} {
		status, activity, raw := f.read(viewer, f.profile.Username, "?days=7")
		if status != http.StatusOK || !activity.Hidden || activity.Total != 0 || !strings.Contains(raw, `"days":[]`) || activity.From == "" || activity.TZ != "UTC" {
			t.Fatalf("%s while hidden: %d %s", viewer, status, raw)
		}
	}
	if got, want := f.total("profile"), tokenActivityExpected([]string{"public", "private", "joined", "org-public", "org-private"}, true); got != want {
		t.Fatalf("the profile user's own page while hidden: %b, want %b", got, want)
	}
	// A login, which stores the account again, keeps the setting; another
	// preference changed alongside does too.
	if _, err := f.identity.Authenticate(f.ctx, f.tokens["profile"]); err != nil {
		t.Fatal(err)
	}
	updated = me(f.tokens["profile"], http.MethodPatch, map[string]any{"nickname": "Profile"})
	if shown, ok := updated["show_token_activity"].(bool); !ok || shown || updated["nickname"] != "Profile" {
		t.Fatalf("after a login and another preference: %v", updated)
	}
	// With the handle changed in the same request, the setting is kept too.
	updated = me(f.tokens["profile"], http.MethodPatch, map[string]any{"username": "profile-renamed", "show_token_activity": true})
	if shown, ok := updated["show_token_activity"].(bool); !ok || !shown || updated["username"] != "profile-renamed" {
		t.Fatalf("with the handle changed: %v", updated)
	}
	f.profile.Username = "profile-renamed"
	if got := f.total("collaborator"); got != before {
		t.Fatalf("shown again: %b, want %b", got, before)
	}
}

func TestSessionUsageRouteBelongsToTheUploader(t *testing.T) {
	f := newTokenActivityFixture(t)
	repo := f.repos["joined"]
	session, err := f.storage.GetAnchoredSession(f.ctx, repo, domain.ProviderClaude, "joined-full")
	if err != nil {
		t.Fatal(err)
	}
	usage := func(hash domain.ContentHash, output int64) map[string]any {
		return map[string]any{"rule_version": 1, "body_hash": hash, "slots": []map[string]any{{"at": f.slot.Format(time.RFC3339), "first_ordinal": 0, "last_ordinal": 1,
			"output": output, "input": 1, "cache_write": 0, "cache_read": 9, "messages": 2}}}
	}
	path := func(repo domain.ContentHash, session string) string {
		return f.server.URL + "/api/v1/repos/" + string(repo) + "/anchored-sessions/claude/" + session + "/usage"
	}
	var receipt struct {
		Stored int `json:"stored"`
	}
	if code := doJSONAs(t, f.tokens["profile"], http.MethodPut, path(repo, "joined-full"), usage(session.BodyHash, 3), &receipt); code != http.StatusOK || receipt.Stored != 1 {
		t.Fatalf("the uploader: %d %+v", code, receipt)
	}
	for name, test := range map[string]struct {
		token  string
		repo   domain.ContentHash
		id     string
		body   any
		status int
	}{
		"another member":           {token: f.tokens["collaborator"], repo: repo, id: "joined-full", body: usage(session.BodyHash, 3), status: http.StatusConflict},
		"a viewer":                 {token: f.tokens["collaborator"], repo: f.repos["private"], id: "joined-full", body: usage(session.BodyHash, 3), status: http.StatusForbidden},
		"nobody signed in":         {token: "", repo: repo, id: "joined-full", body: usage(session.BodyHash, 3), status: http.StatusUnauthorized},
		"a session not on server":  {token: f.tokens["profile"], repo: repo, id: "missing", body: usage(session.BodyHash, 3), status: http.StatusNotFound},
		"another report":           {token: f.tokens["profile"], repo: repo, id: "joined-full", body: usage(domain.HashContent([]byte("older")), 3), status: http.StatusConflict},
		"a count out of its bound": {token: f.tokens["profile"], repo: repo, id: "joined-full", body: usage(session.BodyHash, -1), status: http.StatusUnprocessableEntity},
		"an unknown field": {token: f.tokens["profile"], repo: repo, id: "joined-full", status: http.StatusBadRequest,
			body: map[string]any{"rule_version": 1, "body_hash": session.BodyHash, "slots": []any{}, "estimated": true}},
	} {
		if code := doJSONAs(t, test.token, http.MethodPut, path(test.repo, test.id), test.body, nil); code != test.status {
			t.Errorf("%s: %d, want %d", name, code, test.status)
		}
	}
	// Two JSON objects are refused.
	request, err := http.NewRequest(http.MethodPut, path(repo, "joined-full"), bytes.NewReader([]byte(`{"rule_version":1,"body_hash":"`+string(session.BodyHash)+`","slots":[]} {}`)))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+f.tokens["profile"])
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("two objects: %d", response.StatusCode)
	}
	// What the uploader sent is what counts: the joined repository's full
	// session now counts 3 for the profile user.
	want := tokenActivityExpected([]string{"public", "private", "joined", "org-public", "org-private"}, true) - tokenActivityValue(2, 0) + 3
	if got := f.total("profile"); got != want {
		t.Fatalf("after the upload: %b, want %b", got, want)
	}
}

// A signed-in viewer's reads are limited per minute, across every profile.
// Readers who are not signed in share the proxy's address and are answered
// from a minute's cache instead, so they are not limited one by one.
//
// The allowance refills one read for every minute/tokenActivityReads that
// passes, so on a slow machine a few more reads than the burst are admitted:
// the viewer must be refused no earlier than after the burst and no later
// than after the reads refilled while the test ran.
func TestTokenActivityReadsOfSignedInViewersAreLimited(t *testing.T) {
	f := newTokenActivityFixture(t)
	step := time.Minute / tokenActivityReads
	start := time.Now()
	limited := false
	for read := 0; !limited; read++ {
		if refilled := int(time.Since(start) / step); read > tokenActivityReads+refilled+1 {
			t.Fatalf("a signed-in viewer was not limited after %d reads in %v", read, time.Since(start))
		}
		username := f.profile.Username
		if read%2 == 1 {
			username = "token-other"
		}
		status, _, _ := f.read("outsider", username, "?days=1")
		switch status {
		case http.StatusTooManyRequests:
			if read < tokenActivityReads {
				t.Fatalf("limited after %d reads", read)
			}
			limited = true
		case http.StatusOK:
		default:
			t.Fatalf("read %d: %d", read, status)
		}
	}
	for read := 0; read <= tokenActivityReads; read++ {
		if status, _, _ := f.read("anonymous", f.profile.Username, "?days=1"); status != http.StatusOK {
			t.Fatalf("anonymous read %d: %d", read, status)
		}
	}
}
