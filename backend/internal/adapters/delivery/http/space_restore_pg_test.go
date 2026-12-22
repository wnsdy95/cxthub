//go:build postgres

package http

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Over the web API: a deleted repository answers nobody, its owner alone
// sees it in the list, cannot delete it for good yet, and has it back whole
// after a restore, beside a new repository that took its name.
func TestPGDeletionsOverTheAPI(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, token := f.login("restore-owner")
	_, stranger := f.login("restore-other")
	repo, err := f.ids.CreateRepository(f.ctx, owner, "restored-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	call := func(token, method, path, body string, want int, out any) string {
		t.Helper()
		request := httptest.NewRequestWithContext(f.ctx, method, "/api/v1"+path, strings.NewReader(body))
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		f.handler.ServeHTTP(response, request)
		raw := response.Body.Bytes()
		if response.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, response.Code, raw, want)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
		return string(raw)
	}
	name := repo.OwnerUsername + "/" + repo.Slug
	call(token, "DELETE", "/repositories/"+repo.ID, `{"confirm":"`+name+`"}`, 204, nil)
	call(token, "GET", "/repositories/"+repo.ID+"/members", "", 403, nil)
	var listed struct {
		Deletions []app.DeletionView `json:"deletions"`
	}
	call(stranger, "GET", "/deletions", "", 200, &listed)
	if len(listed.Deletions) != 0 {
		t.Fatalf("someone else sees %+v", listed)
	}
	call(token, "GET", "/deletions", "", 200, &listed)
	if len(listed.Deletions) != 1 || listed.Deletions[0].Name != name || listed.Deletions[0].State != "waiting" {
		t.Fatalf("the owner sees %+v", listed)
	}
	path := "/deletions/" + listed.Deletions[0].ID
	call("", "GET", "/deletions", "", 401, nil)
	call(stranger, "POST", path+"/restore", `{}`, 404, nil)
	call(stranger, "DELETE", path, `{"confirm":"`+name+`"}`, 404, nil)
	if got := call(token, "DELETE", path, `{"confirm":"`+name+`"}`, 409, nil); !strings.Contains(got, "deletion_too_early") {
		t.Fatal(got)
	}
	if _, err := f.ids.CreateRepository(f.ctx, owner, repo.Slug); err != nil {
		t.Fatal("the name is not free", err)
	}
	if got := call(token, "POST", path+"/restore", `{}`, 409, nil); !strings.Contains(got, "deletion_name_taken") {
		t.Fatal(got)
	}
	call(token, "POST", path+"/restore", `{"names":{"`+repo.ID+`":"`+repo.Slug+`-old"}}`, 200, nil)
	call(token, "GET", "/repositories/"+repo.ID+"/members", "", 200, nil)
	call(token, "DELETE", path+"/legal-holds", "", 404, nil)
	call(token, "GET", "/deletions", "", 200, &listed)
	if len(listed.Deletions) != 0 {
		t.Fatalf("after the restore: %+v", listed)
	}
}
