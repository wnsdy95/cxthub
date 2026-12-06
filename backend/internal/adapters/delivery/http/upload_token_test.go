package http

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type uploadTokenFixture struct {
	server   *httptest.Server
	identity *app.IdentityService
	handler  *Server
	owner    string // the owner's sign-in token
	repo     domain.ContentHash
	repoPath string
}

func newUploadTokenFixture(t *testing.T) uploadTokenFixture {
	t.Helper()
	st := store.NewFSStore(t.TempDir())
	svc := app.NewService(st, st, st)
	identity := app.NewIdentityService(auth.NewDevVerifier(), st)
	delivery := NewServer(svc, identity)
	setServiceDocumentEventQueries(t, delivery, svc)
	server := httptest.NewServer(delivery.Handler())
	t.Cleanup(server.Close)
	const owner = "dev:upload-owner@t.io:Owner"
	var me struct {
		Username string `json:"username"`
	}
	if code := doJSONAs(t, owner, http.MethodGet, server.URL+"/api/v1/me", nil, &me); code != http.StatusOK {
		t.Fatal("me", code)
	}
	var repository struct {
		Slug string `json:"slug"`
	}
	if code := doJSONAs(t, owner, http.MethodPost, server.URL+"/api/v1/repositories", map[string]any{"name": "Uploads"}, &repository); code != http.StatusOK {
		t.Fatal("repository", code)
	}
	remote := "http://cxthub.test/" + me.Username + "/" + repository.Slug
	repo := repoIDForRemoteURLForTest(remote)
	if code := doJSONAs(t, owner, http.MethodPost, server.URL+"/api/v1/repos", map[string]any{"id": repo, "remote_url": remote, "default_branch": "main"}, nil); code != http.StatusOK {
		t.Fatal("repo", code)
	}
	return uploadTokenFixture{server: server, identity: identity, handler: delivery, owner: owner, repo: repo, repoPath: remote}
}

// request sends one request with the headers given, and answers its status
// and error code.
func (f uploadTokenFixture) request(t *testing.T, method, path string, body any, headers map[string]string) (int, string) {
	t.Helper()
	var reader io.Reader = http.NoBody
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, f.server.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &envelope)
	return resp.StatusCode, envelope.Error.Code
}

func (f uploadTokenFixture) createToken(t *testing.T, signIn, name string) app.CreatedUploadToken {
	t.Helper()
	var created app.CreatedUploadToken
	if code := doJSONAs(t, signIn, http.MethodPost, f.server.URL+"/api/v1/me/upload-tokens", map[string]string{"name": name}, &created); code != http.StatusOK {
		t.Fatal("create token", code)
	}
	if !domain.LooksLikeUploadToken(created.Secret) {
		t.Fatalf("the secret %q does not look like an upload token", created.Secret)
	}
	return created
}

// An upload token uploads as its account, with the account's role as it is
// at each request, and nothing else: no other route, no management of
// tokens, never in Authorization, and not at all once revoked.
func TestUploadTokenUploadsAndNothingElse(t *testing.T) {
	f := newUploadTokenFixture(t)
	created := f.createToken(t, f.owner, "Claude cloud: uploads")
	upload := map[string]string{UploadTokenHeader: created.Secret, uploadTokenMachineHeader: "cloud-box"}
	repo := "/api/v1/repos/" + url.PathEscape(string(f.repo))
	collector := map[string]any{"machine": "cloud-box", "pushes": []any{}}

	if code, kind := f.request(t, http.MethodPut, repo+"/collector", collector, upload); code != http.StatusOK {
		t.Fatalf("the collector report with an upload token: %d %s", code, kind)
	}
	if code, kind := f.request(t, http.MethodPost, repo+"/push/negotiate", map[string]any{"doc_haves": []string{}}, upload); code != http.StatusOK {
		t.Fatalf("a negotiation with an upload token: %d %s", code, kind)
	}
	if code, kind := f.request(t, http.MethodGet, "/api/v1/repository-connections?remote_url="+url.QueryEscape(f.repoPath), nil, upload); code != http.StatusOK {
		t.Fatalf("the address lookup with an upload token: %d %s", code, kind)
	}
	// Reads, settings, secrets, members and token management are refused.
	for _, refused := range []struct{ method, path string }{
		{http.MethodGet, repo},
		{http.MethodGet, repo + "/settings/claude"},
		{http.MethodGet, repo + "/secrets"},
		{http.MethodGet, repo + "/anchored-search?q=x"},
		{http.MethodGet, "/api/v1/me"},
		{http.MethodGet, "/api/v1/me/upload-tokens"},
		{http.MethodPost, "/api/v1/me/upload-tokens"},
		{http.MethodDelete, "/api/v1/me/upload-tokens/" + created.ID},
		{http.MethodPost, "/api/v1/repositories"},
		{http.MethodPost, "/api/v1/repos"},
	} {
		if code, kind := f.request(t, refused.method, refused.path, map[string]string{"name": "x"}, upload); code != http.StatusUnauthorized || kind != "upload_token_not_allowed" {
			t.Fatalf("%s %s with an upload token: %d %s", refused.method, refused.path, code, kind)
		}
	}
	// In Authorization it is no credential at all.
	if code, _ := f.request(t, http.MethodPut, repo+"/collector", collector, map[string]string{"Authorization": "Bearer " + created.Secret}); code != http.StatusUnauthorized {
		t.Fatalf("the upload token as a bearer: %d", code)
	}
	// With a signed-in Authorization the token is ignored: the sign-in decides.
	both := map[string]string{UploadTokenHeader: "cxt_up_wrong", "Authorization": "Bearer " + f.owner}
	if code, _ := f.request(t, http.MethodGet, repo+"/settings/claude", nil, both); code != http.StatusNoContent && code != http.StatusOK {
		t.Fatalf("a signed-in request that also carries an upload token: %d", code)
	}
	// Without the header the refusal is the generic one; with an unknown token
	// it names the upload token. A deploy is checked with the same request: a
	// generic 401 to a request that carried the header means a proxy dropped it.
	if code, kind := f.request(t, http.MethodPut, repo+"/collector", collector, nil); code != http.StatusUnauthorized || kind != "unauthenticated" {
		t.Fatalf("no credential: %d %s", code, kind)
	}
	if code, kind := f.request(t, http.MethodPut, repo+"/collector", collector, map[string]string{UploadTokenHeader: "cxt_up_bogus"}); code != http.StatusUnauthorized || kind != "upload_token_invalid" {
		t.Fatalf("a bogus upload token: %d %s", code, kind)
	}
	// An unknown token is refused on an upload route.
	if code, kind := f.request(t, http.MethodPut, repo+"/collector", collector, map[string]string{UploadTokenHeader: "placeholder"}); code != http.StatusUnauthorized || kind != "upload_token_invalid" {
		t.Fatalf("an unknown upload token: %d %s", code, kind)
	}

	// The list shows when it was used, and from where; never the secret.
	var listed []map[string]any
	if code := doJSONAs(t, f.owner, http.MethodGet, f.server.URL+"/api/v1/me/upload-tokens", nil, &listed); code != http.StatusOK || len(listed) != 1 {
		t.Fatal("list", code, listed)
	}
	if listed[0]["name"] != "Claude cloud: uploads" || listed[0]["last_machine"] != "cloud-box" || listed[0]["last_used_at"] == nil || listed[0]["token"] != nil || listed[0]["hash"] != nil {
		t.Fatalf("listed %+v", listed[0])
	}

	// Revoking takes effect at once.
	if code := doJSONAs(t, f.owner, http.MethodDelete, f.server.URL+"/api/v1/me/upload-tokens/"+created.ID, nil, nil); code != http.StatusOK {
		t.Fatal("revoke", code)
	}
	if code, kind := f.request(t, http.MethodPut, repo+"/collector", collector, upload); code != http.StatusUnauthorized || kind != "upload_token_invalid" {
		t.Fatalf("a revoked token: %d %s", code, kind)
	}
	if code := doJSONAs(t, f.owner, http.MethodDelete, f.server.URL+"/api/v1/me/upload-tokens/"+created.ID, nil, nil); code != http.StatusNotFound {
		t.Fatal("revoke twice", code)
	}
	audit, err := f.identity.AccountAudit(t.Context(), mustUserID(t, f.identity, f.owner))
	if err != nil {
		t.Fatal(err)
	}
	actions := []string{}
	for _, event := range audit {
		if event.ClientID == created.ID {
			actions = append(actions, event.Action)
		}
	}
	slices.Sort(actions)
	if !slices.Equal(actions, []string{domain.UploadTokenCreatedAudit, domain.UploadTokenRevokedAudit}) {
		t.Fatalf("audit %v", actions)
	}
}

func mustUserID(t *testing.T, identity *app.IdentityService, token string) string {
	t.Helper()
	user, err := identity.ResolveUser(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	return user.ID
}

// The token acts with its account's role now: once the account is no member,
// its token uploads nothing.
func TestUploadTokenFollowsTheAccountsRole(t *testing.T) {
	f := newUploadTokenFixture(t)
	const member = "dev:upload-member@t.io:Member"
	memberID := mustUserID(t, f.identity, member)
	repository := mustRepositoryID(t, f)
	owner := mustUserID(t, f.identity, f.owner)
	invite, err := f.identity.Invite(t.Context(), owner, repository, "", domain.RoleMember, 0)
	if err != nil {
		t.Fatal(err)
	}
	memberUser, _ := f.identity.ResolveUser(t.Context(), member)
	if _, err := f.identity.AcceptInvite(t.Context(), memberUser, invite.Token); err != nil {
		t.Fatal(err)
	}
	created := f.createToken(t, member, "CI")
	upload := map[string]string{UploadTokenHeader: created.Secret}
	path := "/api/v1/repos/" + url.PathEscape(string(f.repo)) + "/collector"
	collector := map[string]any{"pushes": []any{}}
	if code, kind := f.request(t, http.MethodPut, path, collector, upload); code != http.StatusOK {
		t.Fatalf("a member's token: %d %s", code, kind)
	}
	if err := f.identity.UpdateMemberRole(t.Context(), owner, repository, memberID, domain.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.request(t, http.MethodPut, path, collector, upload); code != http.StatusForbidden {
		t.Fatalf("a viewer's token: %d", code)
	}
	if err := f.identity.RemoveMember(t.Context(), owner, repository, memberID); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.request(t, http.MethodPut, path, collector, upload); code != http.StatusForbidden {
		t.Fatalf("a former member's token: %d", code)
	}
}

func mustRepositoryID(t *testing.T, f uploadTokenFixture) string {
	t.Helper()
	var repo domain.Repo
	if code := doJSONAs(t, f.owner, http.MethodGet, f.server.URL+"/api/v1/repos/"+url.PathEscape(string(f.repo)), nil, &repo); code != http.StatusOK || repo.RepositoryID == "" {
		t.Fatal("repo", code)
	}
	return repo.RepositoryID
}

// An account has at most domain.MaxLiveUploadTokens live tokens, and names
// them plainly.
func TestUploadTokenLimits(t *testing.T) {
	f := newUploadTokenFixture(t)
	if code := doJSONAs(t, f.owner, http.MethodPost, f.server.URL+"/api/v1/me/upload-tokens", map[string]string{"name": " "}, nil); code != http.StatusUnprocessableEntity {
		t.Fatal("an empty name", code)
	}
	if code := doJSONAs(t, f.owner, http.MethodPost, f.server.URL+"/api/v1/me/upload-tokens", map[string]string{"name": "a\x00b"}, nil); code != http.StatusUnprocessableEntity {
		t.Fatal("a control character", code)
	}
	user := mustUserID(t, f.identity, f.owner)
	var last app.CreatedUploadToken
	for range domain.MaxLiveUploadTokens {
		var err error
		if last, err = f.identity.CreateUploadToken(t.Context(), user, "token"); err != nil {
			t.Fatal(err)
		}
	}
	if code := doJSONAs(t, f.owner, http.MethodPost, f.server.URL+"/api/v1/me/upload-tokens", map[string]string{"name": "one more"}, nil); code != http.StatusConflict {
		t.Fatal("past the limit", code)
	}
	if err := f.identity.RevokeUploadToken(t.Context(), user, last.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.identity.CreateUploadToken(t.Context(), user, "after a revoke"); err != nil {
		t.Fatal(err)
	}
}

// Creating tokens is limited per account and hour.
func TestUploadTokenCreationIsRateLimited(t *testing.T) {
	f := newUploadTokenFixture(t)
	for i := range uploadTokenCreations {
		if code := doJSONAs(t, f.owner, http.MethodPost, f.server.URL+"/api/v1/me/upload-tokens", map[string]string{"name": "t"}, nil); code != http.StatusOK {
			t.Fatal("create", i, code)
		}
	}
	if code := doJSONAs(t, f.owner, http.MethodPost, f.server.URL+"/api/v1/me/upload-tokens", map[string]string{"name": "t"}, nil); code != http.StatusTooManyRequests {
		t.Fatal("past the hour's allowance", code)
	}
}

// An upload token reads only its own account's session reports.
func TestUploadTokenReadsOnlyItsOwnReports(t *testing.T) {
	sessions := []domain.AnchoredSessionSummary{
		{SessionID: "mine", Uploader: "u1"},
		{SessionID: "theirs", Uploader: "u2", Shared: true},
	}
	ctx := t.Context()
	if got := ownUploadedSessions(ctx, sessions); len(got) != 2 {
		t.Fatalf("a signed-in read was filtered: %v", got)
	}
	ctx = context.WithValue(context.WithValue(ctx, userCtxKey, domain.User{ID: "u1"}), uploadTokenCtxKey{}, true)
	if got := ownUploadedSessions(ctx, sessions); len(got) != 1 || got[0].SessionID != "mine" {
		t.Fatalf("an upload token read %v", got)
	}
}

var registeredRoute = regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+ /[^"]*)"`)

// registeredRoutes reads every route pattern this package registers, from its
// sources.
func registeredRoutes(t *testing.T) []string {
	t.Helper()
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range registeredRoute.FindAllSubmatch(raw, -1) {
			routes = append(routes, string(match[1]))
		}
	}
	if len(routes) < 150 {
		t.Fatalf("only %d routes were found; the pattern no longer matches how routes are registered", len(routes))
	}
	return routes
}

var routeWildcard = regexp.MustCompile(`\{([A-Za-z]+)(\.\.\.)?\}`)

// Every registered route refuses an upload token with 401
// upload_token_not_allowed, except the ones uploadTokenRoutes names. A route
// added later is closed until it is named there; this test fails if the gate
// lets a token through anywhere else.
func TestUploadTokenIsRefusedOnEveryOtherRoute(t *testing.T) {
	f := newUploadTokenFixture(t)
	created := f.createToken(t, f.owner, "walk")
	mux := f.handler.routes()
	routes := registeredRoutes(t)
	seen := map[string]bool{}
	for _, route := range routes {
		if seen[route] {
			t.Fatalf("route %s is registered twice", route)
		}
		seen[route] = true
	}
	for allowed := range uploadTokenRoutes {
		if !seen[allowed] {
			t.Fatalf("the allowlist names %s, which is not a registered route", allowed)
		}
	}
	for _, route := range routes {
		method, pattern, _ := strings.Cut(route, " ")
		path := routeWildcard.ReplaceAllStringFunc(pattern, func(wildcard string) string {
			switch name := routeWildcard.FindStringSubmatch(wildcard)[1]; name {
			case "repoID":
				return url.PathEscape(string(f.repo))
			case "provider":
				return "claude"
			default:
				return "x" + strings.ToLower(name)
			}
		})
		path = strings.TrimSuffix(path, "{$}")
		if _, matched := mux.Handler(httptest.NewRequest(method, path, nil)); matched != route {
			t.Fatalf("%s %s reaches %q, not %s", method, path, matched, route)
		}
		for _, credential := range []map[string]string{
			{UploadTokenHeader: created.Secret},
			{UploadTokenHeader: "placeholder"},
		} {
			code, kind := f.request(t, method, path, map[string]string{}, credential)
			if uploadTokenRoutes[route] {
				if kind == "upload_token_not_allowed" {
					t.Fatalf("%s is allowed but refused the token", route)
				}
				continue
			}
			if code != http.StatusUnauthorized || kind != "upload_token_not_allowed" {
				t.Fatalf("%s answered an upload token %d %q, not 401 upload_token_not_allowed", route, code, kind)
			}
		}
	}
}
