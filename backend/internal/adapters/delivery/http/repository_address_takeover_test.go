package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// addressRequest sends a request as token, saying the repository ID came from
// the server when kept is true, and answers the status and the error body.
func addressRequest(t *testing.T, token, method, target string, body any, kept bool, out any) (int, string, string) {
	t.Helper()
	return originRequest(t, token, method, target, body, kept, "", out)
}

// originRequest is addressRequest from a clone connected through origin.
func originRequest(t *testing.T, token, method, target string, body any, kept bool, origin string, out any) (int, string, string) {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req, err := http.NewRequest(method, target, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if kept {
		req.Header.Set(repoIDSourceHeader, "server")
	}
	if origin != "" {
		req.Header.Set(repoOriginHeader, origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 {
		if out != nil {
			_ = json.NewDecoder(resp.Body).Decode(out)
		}
		return resp.StatusCode, "", ""
	}
	var failure struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&failure)
	return resp.StatusCode, failure.Error.Code, failure.Error.Message
}

// A repository renamed away from its first address keeps its clones until
// another repository takes that address over. Then a clone that derives the
// repository's ID from the old address is stopped, and told where the
// repository is to whoever may see it; the web and a cxt that keeps the ID the
// server gave it go on. A new repository at the old address needs a cxt that
// keeps the ID it is given.
func TestRepositoryAddressTakeoverOverHTTP(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	const owner, stranger = "dev:taker@t.io:Taker", "dev:stranger@t.io:Stranger"
	var created struct {
		ID            string `json:"id"`
		Slug          string `json:"slug"`
		OwnerUsername string `json:"owner_username"`
	}
	if code, _, msg := addressRequest(t, owner, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]any{"name": "api"}, false, &created); code != http.StatusOK {
		t.Fatalf("repository: %d %s", code, msg)
	}
	host := "https://cxthub.example/"
	first := host + created.OwnerUsername + "/" + created.Slug
	movedID := domain.HashContent([]byte(domain.NormalizeGitRemoteURL(first)))
	if code, _, msg := addressRequest(t, owner, http.MethodPost, ts.URL+"/api/v1/repos", domain.Repo{ID: movedID, RemoteURL: first}, false, nil); code != http.StatusOK {
		t.Fatalf("first connection: %d %s", code, msg)
	}
	if code, _, msg := addressRequest(t, owner, http.MethodPatch, ts.URL+"/api/v1/repositories/"+created.ID, map[string]any{"slug": "platform"}, false, nil); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, msg)
	}
	repo := ts.URL + "/api/v1/repos/" + string(movedID)
	if code, _, msg := addressRequest(t, owner, http.MethodGet, repo, nil, false, nil); code != http.StatusOK {
		t.Fatalf("an old clone before the takeover: %d %s", code, msg)
	}

	if code, kind, _ := addressRequest(t, owner, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]any{"name": "api"}, false, nil); code != http.StatusConflict || kind != "repository_address_in_use" {
		t.Fatalf("a repository at the old address: %d %s", code, kind)
	}
	var taker struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
	}
	if code, _, msg := addressRequest(t, owner, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]any{"name": "api", "take_over_address": true}, false, &taker); code != http.StatusOK || taker.Slug != created.Slug {
		t.Fatalf("taking the address over: %d %s %+v", code, msg, taker)
	}

	current := host + created.OwnerUsername + "/platform"
	code, kind, msg := addressRequest(t, owner, http.MethodGet, repo, nil, false, nil)
	if code != http.StatusConflict || kind != "repo_address_taken" || !strings.Contains(msg, current) {
		t.Fatalf("an old clone after the takeover: %d %s %s", code, kind, msg)
	}
	if code, _, msg := addressRequest(t, owner, http.MethodGet, repo, nil, true, nil); code != http.StatusOK {
		t.Fatalf("the web and a cxt that keeps the ID: %d %s", code, msg)
	}
	// A cxt that says the address it is connected through is held to it:
	// the moved repository's address now goes on, the taken one stops.
	if code, _, msg := originRequest(t, owner, http.MethodGet, repo, nil, false, current, nil); code != http.StatusOK {
		t.Fatalf("a clone connected through the address now: %d %s", code, msg)
	}
	if code, kind, msg := originRequest(t, owner, http.MethodGet, repo, nil, false, first, nil); code != http.StatusConflict || kind != "repo_address_taken" || !strings.Contains(msg, current) {
		t.Fatalf("a clone connected through the taken address: %d %s %s", code, kind, msg)
	}
	if code, kind, _ := originRequest(t, owner, http.MethodGet, repo, nil, false, "not a url", nil); code != http.StatusBadRequest {
		t.Fatalf("a clone that names no address: %d %s", code, kind)
	}
	if code, kind, _ := addressRequest(t, stranger, http.MethodGet, repo, nil, false, nil); code == http.StatusConflict || kind == "repo_address_taken" {
		t.Fatalf("someone who may not see the repository was told where it is: %d %s", code, kind)
	}
	if code, kind, _ := addressRequest(t, "", http.MethodGet, repo, nil, false, nil); code == http.StatusConflict {
		t.Fatalf("an anonymous request was told where the repository is: %d %s", code, kind)
	}

	connections := ts.URL + "/api/v1/repository-connections?remote_url="
	if code, kind, _ := addressRequest(t, owner, http.MethodGet, connections+url.QueryEscape(first), nil, false, nil); code != http.StatusConflict || kind != "client_update_required" {
		t.Fatalf("a cxt that derives the ID connects the new repository: %d %s", code, kind)
	}
	var connection struct {
		RepoID    domain.ContentHash `json:"repo_id"`
		RemoteURL string             `json:"remote_url"`
	}
	if code, _, msg := addressRequest(t, owner, http.MethodGet, connections+url.QueryEscape(first), nil, true, &connection); code != http.StatusOK || connection.RepoID == movedID || connection.RemoteURL != first {
		t.Fatalf("a cxt that keeps the ID connects the new repository: %d %s %+v", code, msg, connection)
	}
	if code, _, msg := addressRequest(t, owner, http.MethodGet, connections+url.QueryEscape(current), nil, true, &connection); code != http.StatusOK || connection.RepoID != movedID || connection.RemoteURL != current {
		t.Fatalf("a cxt that keeps the ID connects the moved repository: %d %s %+v", code, msg, connection)
	}
	if code, kind, _ := addressRequest(t, owner, http.MethodPost, ts.URL+"/api/v1/repos", domain.Repo{ID: movedID, RemoteURL: first}, false, nil); code != http.StatusConflict || kind != "repo_address_taken" {
		t.Fatalf("an old clone registered again: %d %s", code, kind)
	}
}
