package http

import (
	"net/http"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A transfer goes through the API as a request the recipient answers: the
// recipient sees it in its list, the asker cannot accept it, and only the
// recipient's acceptance moves the repository. The old immediate route is
// gone.
func TestRepositoryTransferRequestsOverHTTP(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	const askerToken, recipientToken = "dev:asker@t.io:Asker", "dev:recipient@t.io:Recipient"
	var asker, recipient domain.User
	if code := doJSONAs(t, askerToken, http.MethodGet, ts.URL+"/api/v1/me", nil, &asker); code != http.StatusOK {
		t.Fatalf("me: %d", code)
	}
	if code := doJSONAs(t, recipientToken, http.MethodGet, ts.URL+"/api/v1/me", nil, &recipient); code != http.StatusOK {
		t.Fatalf("me: %d", code)
	}
	var repo domain.Repository
	if code := doJSONAs(t, askerToken, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]any{"name": "Moving"}, &repo); code != http.StatusOK {
		t.Fatalf("create: %d", code)
	}
	body := map[string]any{"expected_namespace_id": repo.OwnerNamespaceID, "expected_slug": repo.Slug, "destination": recipient.Username}
	if code := doJSONAs(t, askerToken, http.MethodPost, ts.URL+"/api/v1/repositories/"+repo.ID+"/transfer-namespace", body, nil); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Fatalf("the immediate transfer route still answers: %d", code)
	}
	if code := doJSONAs(t, recipientToken, http.MethodPost, ts.URL+"/api/v1/repositories/"+repo.ID+"/transfer-requests", body, nil); code != http.StatusForbidden {
		t.Fatalf("the recipient asked for someone else's repository: %d", code)
	}
	var request app.RepositoryTransferView
	if code := doJSONAs(t, askerToken, http.MethodPost, ts.URL+"/api/v1/repositories/"+repo.ID+"/transfer-requests", body, &request); code != http.StatusOK || request.Status != "pending" {
		t.Fatalf("request: %d %+v", code, request)
	}
	if code := doJSONAs(t, askerToken, http.MethodPost, ts.URL+"/api/v1/repositories/"+repo.ID+"/transfer-requests", body, nil); code != http.StatusConflict {
		t.Fatalf("second open request: %d", code)
	}
	var pending struct {
		Request *app.RepositoryTransferView `json:"request"`
	}
	if code := doJSONAs(t, askerToken, http.MethodGet, ts.URL+"/api/v1/repositories/"+repo.ID+"/transfer-request", nil, &pending); code != http.StatusOK || pending.Request == nil || pending.Request.ID != request.ID || !pending.Request.CanCancel {
		t.Fatalf("the repository's request: %d %+v", code, pending.Request)
	}
	if code := doJSONAs(t, recipientToken, http.MethodGet, ts.URL+"/api/v1/repositories/"+repo.ID+"/transfer-request", nil, nil); code != http.StatusForbidden {
		t.Fatalf("the recipient read the repository's request before owning it: %d", code)
	}
	var lists app.RepositoryTransfers
	if code := doJSONAs(t, recipientToken, http.MethodGet, ts.URL+"/api/v1/me/repository-transfers", nil, &lists); code != http.StatusOK || len(lists.Incoming) != 1 || !lists.Incoming[0].CanAnswer {
		t.Fatalf("recipient's list: %d %+v", code, lists)
	}
	for _, action := range []string{"accept", "decline"} {
		if code := doJSONAs(t, askerToken, http.MethodPost, ts.URL+"/api/v1/repository-transfers/"+request.ID+"/"+action, nil, nil); code != http.StatusForbidden {
			t.Fatalf("the asker could %s: %d", action, code)
		}
	}
	if code := doJSONAs(t, recipientToken, http.MethodPost, ts.URL+"/api/v1/repository-transfers/"+request.ID+"/cancel", nil, nil); code != http.StatusForbidden {
		t.Fatalf("the recipient could cancel: %d", code)
	}
	var moved domain.Repository
	if code := doJSONAs(t, recipientToken, http.MethodPost, ts.URL+"/api/v1/repository-transfers/"+request.ID+"/accept", nil, &moved); code != http.StatusOK || moved.ID != repo.ID || moved.OwnerUsername != recipient.Username {
		t.Fatalf("accept: %d %+v", code, moved)
	}
	if code := doJSONAs(t, recipientToken, http.MethodPost, ts.URL+"/api/v1/repository-transfers/"+request.ID+"/accept", nil, nil); code != http.StatusConflict {
		t.Fatalf("accepted twice: %d", code)
	}
}
