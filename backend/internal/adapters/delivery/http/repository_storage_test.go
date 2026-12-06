package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// repositoryStorageIdentity answers a repository's storage, and nothing else
// of the identity backend.
type repositoryStorageIdentity struct {
	IdentityBackend
	out  domain.RepositoryStorage
	err  error
	seen []string
}

func (f *repositoryStorageIdentity) RepositoryStorage(_ context.Context, actor, repository string) (domain.RepositoryStorage, error) {
	f.seen = append(f.seen, actor+" "+repository)
	return f.out, f.err
}

func getRepositoryStorageAs(server *Server, user string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/repositories/ws_storage/storage", nil)
	request.SetPathValue("repositoryID", "ws_storage")
	request = request.WithContext(context.WithValue(request.Context(), userCtxKey, domain.User{ID: user}))
	response := httptest.NewRecorder()
	server.getRepositoryStorage(response, request)
	return response
}

// GET /repositories/{id}/storage answers the repository's storage as the
// identity backend gives it to the signed-in account, 403 to an account that
// is not one of its owners, and 503 on a server that does not report
// storage.
func TestRepositoryStorageRoute(t *testing.T) {
	owner := &repositoryStorageIdentity{out: domain.RepositoryStorage{Scope: domain.RepositoryStorageShared, BillingStorage: domain.BillingStorage{Plan: "pro", State: "active"}, RepositoryBytes: 4}}
	response := getRepositoryStorageAs(&Server{id: owner}, "u_owner")
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || response.Code != http.StatusOK {
		t.Fatalf("an owner: %d %s", response.Code, response.Body)
	}
	if body["scope"] != "space" || body["space_visible"] != false || body["repository_bytes"] != float64(4) || body["can_upgrade"] != false {
		t.Fatalf("an owner who may not read the space: %v", body)
	}
	if _, ok := body["NamespaceID"]; ok || len(owner.seen) != 1 || owner.seen[0] != "u_owner ws_storage" {
		t.Fatalf("asked %v, answered %v", owner.seen, body)
	}
	if response := getRepositoryStorageAs(&Server{id: &repositoryStorageIdentity{err: domain.ErrForbidden}}, "u_other"); response.Code != http.StatusForbidden {
		t.Fatalf("an account that does not own the repository: %d %s", response.Code, response.Body)
	}
	for name, server := range map[string]*Server{
		"a backend that reports no storage":     {id: struct{ IdentityBackend }{}},
		"a store that keeps no storage account": {id: &repositoryStorageIdentity{err: domain.ErrUsageUnavailable}},
	} {
		if response := getRepositoryStorageAs(server, "u_owner"); response.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: %d %s", name, response.Code, response.Body)
		}
	}
}
