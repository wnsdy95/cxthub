package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type contextRepoIDEntry struct {
	ID            string             `json:"id"`
	EffectiveRole string             `json:"effective_role"`
	ContextRepoID domain.ContentHash `json:"context_repo_id"`
}

// The content id goes to whoever GET /repos?repository= answers it to, and to
// nobody else: a member, and everybody once the repository is public.
func TestRepositoryAnswersNameTheContentToItsReadersOnly(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	const outsider = "dev:content-outsider@example.com"
	var me struct {
		Username string `json:"username"`
	}
	doJSON(t, http.MethodGet, ts.URL+"/api/v1/me", nil, &me)
	doJSONAs(t, outsider, http.MethodGet, ts.URL+"/api/v1/me", nil, nil)
	create := func(name string) (id, slug string) {
		t.Helper()
		var made domain.Repository
		if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]any{"name": name}, &made); code != http.StatusOK {
			t.Fatalf("create %s: %d", name, code)
		}
		return made.ID, made.Slug
	}
	full, slug := create("full")
	empty, emptySlug := create("empty")
	remoteURL := "http://cxthub.test/" + me.Username + "/" + slug
	repoID := repoIDForRemoteURLForTest(remoteURL)
	if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repos", map[string]any{"id": repoID, "remote_url": remoteURL, "default_branch": "main"}, nil); code != http.StatusOK {
		t.Fatalf("register content: %d", code)
	}

	var listed []contextRepoIDEntry
	if code := doJSON(t, http.MethodGet, ts.URL+"/api/v1/repositories", nil, &listed); code != http.StatusOK || len(listed) != 2 {
		t.Fatalf("list: %d %+v", code, listed)
	}
	for _, entry := range listed {
		want := map[string]domain.ContentHash{full: repoID, empty: ""}[entry.ID]
		if entry.ContextRepoID != want {
			t.Errorf("listed %s names content %q, want %q", entry.ID, entry.ContextRepoID, want)
		}
	}

	address := func(slug string) string {
		return ts.URL + "/api/v1/public/repositories/" + url.PathEscape(me.Username) + "/" + url.PathEscape(slug)
	}
	read := func(token, slug string) (int, domain.ContentHash) {
		t.Helper()
		var entry contextRepoIDEntry
		code := doJSONAs(t, token, http.MethodGet, address(slug), nil, &entry)
		return code, entry.ContextRepoID
	}
	for _, token := range []string{"", outsider} {
		if code, id := read(token, slug); code != http.StatusNotFound || id != "" {
			t.Errorf("a private repository answered %d with content %q to %q", code, id, token)
		}
	}
	for _, id := range []string{full, empty} {
		if code := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/repositories/"+url.PathEscape(id), map[string]any{"visibility": "public"}, nil); code != http.StatusOK {
			t.Fatalf("make public: %d", code)
		}
	}
	for _, token := range []string{"", outsider} {
		if code, id := read(token, slug); code != http.StatusOK || id != repoID {
			t.Errorf("a public repository answered %d with content %q to %q", code, id, token)
		}
		if code, id := read(token, emptySlug); code != http.StatusOK || id != "" {
			t.Errorf("a repository without content answered %d with content %q to %q", code, id, token)
		}
	}
}

// contextRepoIDBackend records what the server asks for, and can fail.
type contextRepoIDBackend struct {
	Backend
	asked [][]string
	err   error
}

func (b *contextRepoIDBackend) RepoIDsByRepository(_ context.Context, ids []string) (map[string]domain.ContentHash, error) {
	b.asked = append(b.asked, ids)
	out := map[string]domain.ContentHash{}
	for _, id := range ids {
		out[id] = domain.HashContent([]byte(id))
	}
	return out, b.err
}

type contextRepoIDIdentity struct {
	IdentityBackend
	roles map[string]domain.MemberRole
}

func (i *contextRepoIDIdentity) ListRepositories(context.Context, string) ([]domain.Repository, error) {
	return []domain.Repository{{ID: "one"}, {ID: "none"}, {ID: "two"}}, nil
}
func (i *contextRepoIDIdentity) RoleOf(_ context.Context, id, _ string) (domain.MemberRole, bool) {
	role, ok := i.roles[id]
	return role, ok
}
func (i *contextRepoIDIdentity) CanTransferOwnership(context.Context, string, string) bool {
	return false
}

// One read however long the list, never for a repository the caller has no
// role in, and a failed read leaves the ids out instead of failing the list.
func TestRepositoryListReadsContentIDsOnceForReadersOnly(t *testing.T) {
	list := func(backend *contextRepoIDBackend) []contextRepoIDEntry {
		t.Helper()
		server := &Server{b: backend, id: &contextRepoIDIdentity{roles: map[string]domain.MemberRole{"one": domain.RoleViewer, "two": domain.RoleOwner}}}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/repositories", nil)
		server.listRepositories(w, r.WithContext(context.WithValue(r.Context(), userCtxKey, domain.User{ID: "reader"})))
		var out []contextRepoIDEntry
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || len(out) != 3 {
			t.Fatalf("list: %d %+v", w.Code, out)
		}
		return out
	}
	backend := &contextRepoIDBackend{}
	out := list(backend)
	if len(backend.asked) != 1 || len(backend.asked[0]) != 2 || backend.asked[0][0] != "one" || backend.asked[0][1] != "two" {
		t.Errorf("content ids were asked for %v, want one read of one and two", backend.asked)
	}
	if out[0].ContextRepoID == "" || out[1].ContextRepoID != "" || out[2].ContextRepoID == "" {
		t.Errorf("content ids: %+v", out)
	}
	for _, entry := range list(&contextRepoIDBackend{err: errors.New("unreachable")}) {
		if entry.ContextRepoID != "" {
			t.Errorf("a failed read named content: %+v", entry)
		}
	}
}
