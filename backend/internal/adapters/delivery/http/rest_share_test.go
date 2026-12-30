package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Only the person, signed in on the web, reads and changes whether teammates
// read what is not pushed yet: whoever holds a CLI's sign-in, an upload token
// or an AI tool's cannot open the person's sessions with it.
func TestOnlyThePersonOnTheWebShowsWhatIsNotPushed(t *testing.T) {
	st := store.NewFSStore(t.TempDir())
	identity := app.NewIdentityService(auth.NewDevVerifier(), st)
	handler := NewServer(app.NewService(st, st, st), identity).Handler()
	ctx := context.Background()
	const alex, mina, sam = "dev:alex@example.test:Alex", "dev:mina@example.test:Mina", "dev:sam@example.test:Sam"
	// signIn answers the account and the cookie of a web sign-in.
	signIn := func(person string) (string, *http.Cookie) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/session", nil)
		request.Header.Set("Authorization", "Bearer "+person)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		var body struct{ User domain.User }
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &body) != nil || len(response.Result().Cookies()) != 1 {
			t.Fatalf("sign-in: %d %s", response.Code, response.Body)
		}
		return body.User.ID, response.Result().Cookies()[0]
	}
	owner, web := signIn(alex)
	viewer, viewerWeb := signIn(mina)
	_, strangerWeb := signIn(sam)
	repository := domain.Repository{ID: domain.NewID("ws_"), Name: "Shares", OwnerID: owner, Visibility: domain.VisibilityPrivate, CreatedAt: time.Now().UTC()}
	if err := st.CreateRepository(ctx, repository); err != nil {
		t.Fatal(err)
	}
	for user, role := range map[string]domain.MemberRole{owner: domain.RoleOwner, viewer: domain.RoleViewer} {
		if err := st.AddMember(ctx, domain.Membership{RepositoryID: repository.ID, UserID: user, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	repo := domain.HashContent([]byte("rest share"))
	if _, err := st.PutRepo(ctx, domain.Repo{ID: repo, RepositoryID: repository.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body string, with func(*http.Request)) (int, string) {
		t.Helper()
		request := httptest.NewRequest(method, "/api/v1/repos/"+string(repo)+path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		with(request)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code, strings.TrimSpace(response.Body.String())
	}
	cookie := func(held *http.Cookie) func(*http.Request) {
		return func(request *http.Request) {
			request.AddCookie(held)
			request.Header.Set("Origin", "http://example.com")
			request.Header.Set("X-Cxt-CSRF", "1")
		}
	}
	bearer := func(token string) func(*http.Request) {
		return func(request *http.Request) { request.Header.Set("Authorization", "Bearer "+token) }
	}
	state := func(method, body string) domain.RestShareState {
		t.Helper()
		code, answer := send(method, "/rest-share", body, cookie(web))
		var state domain.RestShareState
		if code != http.StatusOK || json.Unmarshal([]byte(answer), &state) != nil {
			t.Fatalf("%s %s: %d %s", method, body, code, answer)
		}
		return state
	}

	cli, err := identity.CreateCLIToken(ctx, owner, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	mcp, err := identity.IssueMCPTokenPair(ctx, owner, "client")
	if err != nil {
		t.Fatal(err)
	}
	upload, err := identity.CreateUploadToken(ctx, owner, "cloud")
	if err != nil {
		t.Fatal(err)
	}
	if code, answer := send(http.MethodGet, "/rest-share", "", cookie(web)); code != http.StatusOK || answer != `{"on":false}` {
		t.Fatalf("at first: %d %s", code, answer)
	}
	for name, caller := range map[string]struct {
		with func(*http.Request)
		code int
	}{
		"a CLI's sign-in":               {bearer(cli.Token), http.StatusForbidden},
		"a token of the sign-in system": {bearer(alex), http.StatusForbidden},
		"an AI tool's sign-in":          {bearer(mcp.AccessToken), http.StatusUnauthorized},
		"an upload token":               {func(request *http.Request) { request.Header.Set(UploadTokenHeader, upload.Secret) }, http.StatusUnauthorized},
		"nobody":                        {func(*http.Request) {}, http.StatusUnauthorized},
		"a viewer":                      {cookie(viewerWeb), http.StatusForbidden},
		"a stranger":                    {cookie(strangerWeb), http.StatusForbidden},
	} {
		for method, body := range map[string]string{http.MethodGet: "", http.MethodPut: `{"on":true}`} {
			if code, answer := send(method, "/rest-share", body, caller.with); code != caller.code {
				t.Errorf("%s %s: %d %s", method, name, code, answer)
			}
		}
	}
	if got := state(http.MethodGet, ""); got.On {
		t.Fatalf("a refused request turned it on: %+v", got)
	}
	for _, body := range []string{``, `{}`, `{"on":"yes"}`, `{"on":true,"since":"2020-01-01T00:00:00Z"}`, `{"on":true}{"on":false}`} {
		if code, answer := send(http.MethodPut, "/rest-share", body, cookie(web)); code != http.StatusBadRequest {
			t.Errorf("%q: %d %s", body, code, answer)
		}
	}

	// A CLI is told with every report whether teammates read it.
	report := func() string {
		t.Helper()
		body, err := json.Marshal(domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder})
		if err != nil {
			t.Fatal(err)
		}
		code, answer := send(http.MethodPut, "/anchored-sessions/claude/session-1", string(body), bearer(cli.Token))
		if code != http.StatusOK {
			t.Fatalf("a report: %d %s", code, answer)
		}
		return answer
	}
	if answer := report(); strings.Contains(answer, "rest_shown") {
		t.Errorf("a report before it is on: %s", answer)
	}
	before := time.Now()
	on := state(http.MethodPut, `{"on":true}`)
	if !on.On || on.Since == nil || on.Since.Before(before) || on.EndedAt != nil {
		t.Fatalf("turned on: %+v", on)
	}
	if again := state(http.MethodPut, `{"on":true}`); !again.On || !again.Since.Equal(*on.Since) {
		t.Errorf("turned on again: %+v", again)
	}
	if answer := report(); !strings.Contains(answer, `"rest_shown":true`) {
		t.Errorf("a report while it is on: %s", answer)
	}
	if off := state(http.MethodPut, `{"on":false}`); off.On || off.Since != nil || off.EndedAt != nil {
		t.Errorf("turned off: %+v", off)
	}
	if later := state(http.MethodPut, `{"on":true}`); !later.Since.After(*on.Since) {
		t.Errorf("turned on later: %+v", later)
	}

	// A change of the repository ends it, says so, and refuses it while it lasts.
	for name, change := range map[string]func(*domain.Repository){
		"public":   func(r *domain.Repository) { r.Visibility = domain.VisibilityPublic },
		"archived": func(r *domain.Repository) { r.Archived = true },
	} {
		state(http.MethodPut, `{"on":true}`)
		changed := repository
		change(&changed)
		if err := st.CreateRepository(ctx, changed); err != nil {
			t.Fatal(err)
		}
		if got := state(http.MethodGet, ""); got.On || got.EndedAt == nil || got.Since != nil {
			t.Errorf("%s: %+v", name, got)
		}
		if code, answer := send(http.MethodPut, "/rest-share", `{"on":true}`, cookie(web)); code != http.StatusConflict {
			t.Errorf("turned on while it is %s: %d %s", name, code, answer)
		}
		if err := st.CreateRepository(ctx, repository); err != nil {
			t.Fatal(err)
		}
	}
}
