//go:build postgres

package http

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

var repoRoute = regexp.MustCompile(`HandleFunc\("([A-Z]+) (/api/v1/repos/\{repoID\}[^"]*)"`)

// A deleted repository keeps its content for three months, and nobody reaches
// it meanwhile, even when it was public: every route under its content ID
// refuses its owner, another account and a reader who is not signed in.
func TestPGDeletedRepositoryIsOutOfReachDuringItsGrace(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(-time.Hour))
	owner, ownerToken := f.login("grace-owner")
	_, otherToken := f.login("grace-other")
	name := "grace-" + domain.NewID("")[:8]
	repository, err := f.ids.CreateRepository(f.ctx, owner, name)
	if err != nil {
		t.Fatal(err)
	}
	public := domain.VisibilityPublic
	if _, err := f.ids.UpdateRepositorySettings(f.ctx, owner.ID, repository.ID, app.RepositoryPatch{Visibility: &public}); err != nil {
		t.Fatal(err)
	}
	address := "https://cxthub.test/" + owner.Username + "/" + repository.Slug
	repo := domain.HashContent([]byte(domain.NormalizeGitRemoteURL(address)))
	connect := map[string]any{"id": string(repo), "remote_url": address, "default_branch": "main"}
	if status, out := f.call("POST", "/api/v1/repos", ownerToken, connect, nil); status/100 != 2 {
		t.Fatalf("connecting a clone: %d %v", status, out)
	}
	for _, token := range []string{ownerToken, otherToken, ""} {
		if status, out := f.call("GET", "/api/v1/repos/"+string(repo), token, nil, nil); status != http.StatusOK {
			t.Fatalf("before the deletion: %d %v", status, out)
		}
	}
	if status, out := f.deleteSpace("/api/v1/repositories/"+repository.ID, ownerToken, owner.Username+"/"+repository.Slug); status != http.StatusNoContent {
		t.Fatalf("deletion: %d %v", status, out)
	}
	if _, err := f.st.GetRepo(f.ctx, repo); err != nil {
		t.Fatalf("the content store is not kept: %v", err)
	}

	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fill := strings.NewReplacer("{repoID}", string(repo), "{provider}", "claude", "{sessionID}", "s", "{sha}", strings.Repeat("a", 40), "{kind}", "claude")
	routes := 0
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		text, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, route := range repoRoute.FindAllStringSubmatch(string(text), -1) {
			routes++
			path := regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(fill.Replace(route[2]), "x")
			for reader, token := range map[string]string{"its owner": ownerToken, "another account": otherToken, "nobody": ""} {
				var body any
				if route[1] != "GET" {
					body = map[string]any{}
				}
				status, out := f.call(route[1], path, token, body, nil)
				if status < 400 || status >= 500 || route[1] == "GET" && status != http.StatusNotFound && status != http.StatusForbidden && status != http.StatusUnauthorized {
					t.Errorf("%s %s as %s: %d %v", route[1], route[2], reader, status, out)
				}
			}
		}
	}
	if routes < 40 {
		t.Fatalf("only %d routes were found", routes)
	}
	for _, token := range []string{ownerToken, otherToken} {
		req := httptest.NewRequest("GET", "/api/v1/repos", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		f.handler.ServeHTTP(res, req)
		if res.Code != http.StatusOK || strings.Contains(res.Body.String(), string(repo)) {
			t.Errorf("the list of content stores: %d %s", res.Code, res.Body.String())
		}
	}

	// A new repository at the same address does not lead to the old content:
	// the clone's old ID is refused, and the server gives the new one an ID of
	// its own.
	again, err := f.ids.CreateRepository(f.ctx, owner, name)
	if err != nil || again.Slug != repository.Slug {
		t.Fatalf("the name again: %+v %v", again, err)
	}
	advice := "to connect this clone to it, run cxt update, then cxt remote remove origin, then cxt setup " + address
	for token, advised := range map[string]bool{ownerToken: true, otherToken: false} {
		for path, body := range map[string]any{"/api/v1/repos": connect, "/api/v1/repos/" + string(repo) + "/push/negotiate": map[string]any{}} {
			status, out := f.call("POST", path, token, body, nil)
			if status/100 != 4 {
				t.Fatalf("the old clone took the deleted repository's ID: %d %v", status, out)
			}
			if advised && status != http.StatusNotFound || strings.Contains(fmt.Sprint(out), advice) != advised {
				t.Errorf("POST %s, the new repository's owner %v: %d %v", path, advised, status, out)
			}
		}
	}
	connection, err := f.ids.ResolveKeptRepositoryConnection(f.ctx, owner.ID, address)
	if err != nil || connection.RepoID != domain.AssignedRepoID(again.ID, domain.NormalizeGitRemoteURL(address)) {
		t.Fatalf("the new repository's ID: %+v %v", connection, err)
	}
	connect["id"] = string(connection.RepoID)
	if status, out := f.call("POST", "/api/v1/repos", ownerToken, connect, http.Header{"X-Cxt-Repo-Id-Source": {"server"}}); status/100 != 2 {
		t.Fatalf("connecting the new repository: %d %v", status, out)
	}

	// Restored under another name, the old one has its content back under its
	// own ID, and the new one keeps its ID and its address.
	deletions, err := f.ids.ListDeletions(f.ctx, owner.ID)
	if err != nil || len(deletions) != 1 {
		t.Fatalf("the owner's deletions: %+v %v", deletions, err)
	}
	if _, err := f.ids.RestoreDeletion(f.ctx, owner.ID, deletions[0].ID, map[string]string{repository.ID: name + "-old"}, nil); err != nil {
		t.Fatal(err)
	}
	for id, workspace := range map[domain.ContentHash]string{repo: repository.ID, connection.RepoID: again.ID} {
		if stored, err := f.st.GetRepo(f.ctx, id); err != nil || stored.RepositoryID != workspace {
			t.Errorf("the content store %s: %+v %v, want that of %s", id, stored, err, workspace)
		}
		// The old one is public again, the new one private.
		for token, want := range map[string]bool{ownerToken: true, otherToken: id == repo} {
			if status, out := f.call("GET", "/api/v1/repos/"+string(id), token, nil, http.Header{"X-Cxt-Repo-Id-Source": {"server"}}); (status == http.StatusOK) != want {
				t.Errorf("GET %s, want it %v: %d %v", id, want, status, out)
			}
		}
	}
	// The old clone still names the address the new one has now: it is told
	// where its repository is.
	if status, out := f.call("GET", "/api/v1/repos/"+string(repo), ownerToken, nil, nil); status != http.StatusConflict || !strings.Contains(fmt.Sprint(out), address+"-old") {
		t.Errorf("the old clone: %d %v", status, out)
	}
	for at, want := range map[string]domain.ContentHash{address: connection.RepoID, address + "-old": repo} {
		if resolved, err := f.ids.ResolveKeptRepositoryConnection(f.ctx, owner.ID, at); err != nil || resolved.RepoID != want {
			t.Errorf("%s leads to %+v %v, want %s", at, resolved, err, want)
		}
	}
}
