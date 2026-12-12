package http

import (
	"net/http"
	"net/url"
	"testing"
)

// The Git origin lookup answers only a signed-in person, and lists nothing
// for an origin no repository of theirs is connected to.
func TestRepositoryConnectionsForGitOriginOverHTTP(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	target := ts.URL + "/api/v1/repository-connections/by-git-origin?git_origin=" + url.QueryEscape("https://github.com/acme/api.git")
	if code, _, _ := addressRequest(t, "", http.MethodGet, target, nil, false, nil); code != http.StatusUnauthorized {
		t.Fatalf("without a login: %d", code)
	}
	var out struct {
		Connections []map[string]any `json:"connections"`
	}
	if code, _, msg := addressRequest(t, "dev:origin@t.io:Origin", http.MethodGet, target, nil, false, &out); code != http.StatusOK || out.Connections == nil || len(out.Connections) != 0 {
		t.Fatalf("a person with no repository: %d %s %+v", code, msg, out)
	}
	if code, _, _ := addressRequest(t, "dev:origin@t.io:Origin", http.MethodGet, ts.URL+"/api/v1/repository-connections/by-git-origin", nil, false, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("without an origin: %d", code)
	}
}
