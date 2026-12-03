package http

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// One account creates at most repositoryCreations repositories an hour,
// personal and organization repositories together: Free includes 1 GiB for
// each repository. Another account has its own allowance.
func TestRepositoryCreationIsLimitedPerAccount(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	const maker, other = "dev:maker@t.io:Maker", "dev:other@t.io:Other"
	var org domain.Organization
	if code := doJSONAs(t, maker, http.MethodPost, ts.URL+"/api/v1/organizations", map[string]any{"name": "Makers", "slug": "makers-limit"}, &org); code != http.StatusOK {
		t.Fatalf("organization: %d", code)
	}
	for i := 0; i < repositoryCreations; i++ {
		url, body := ts.URL+"/api/v1/repositories", map[string]any{"name": fmt.Sprintf("personal-%d", i)}
		if i%2 == 1 {
			url, body = ts.URL+"/api/v1/organizations/"+org.ID+"/repositories", map[string]any{"name": fmt.Sprintf("team-%d", i)}
		}
		if code := doJSONAs(t, maker, http.MethodPost, url, body, nil); code != http.StatusOK {
			t.Fatalf("repository %d: %d", i, code)
		}
	}
	if code := doJSONAs(t, maker, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]any{"name": "one-too-many"}, nil); code != http.StatusTooManyRequests {
		t.Fatalf("a personal repository past the allowance: %d", code)
	}
	if code := doJSONAs(t, maker, http.MethodPost, ts.URL+"/api/v1/organizations/"+org.ID+"/repositories", map[string]any{"name": "team-too-many"}, nil); code != http.StatusTooManyRequests {
		t.Fatalf("an organization repository past the allowance: %d", code)
	}
	if code := doJSONAs(t, other, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]any{"name": "elsewhere"}, nil); code != http.StatusOK {
		t.Fatalf("another account's repository: %d", code)
	}
}
