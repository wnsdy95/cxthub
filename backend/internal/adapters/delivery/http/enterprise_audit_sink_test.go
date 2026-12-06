package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// auditSinkCall sends a request and answers its status and Cache-Control.
func auditSinkCall(t *testing.T, token, method, url string, body any) (int, string) {
	t.Helper()
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, url, &payload)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Cache-Control")
}

// Over the API: only the enterprise's owners change its audit sink or test
// it, and its owners and admins read it; a member or a stranger is refused
// before anything else, even where the server cannot keep a sink. No answer
// may be cached, and a burst of changes is cut short.
func TestEnterpriseAuditSinkOverHTTP(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	const ownerToken, adminToken, memberToken, strangerToken = "dev:sink-owner@t.io:Owner", "dev:sink-admin@t.io:Admin", "dev:sink-member@t.io:Member", "dev:sink-stranger@t.io:Stranger"
	var enterprise domain.Enterprise
	if code := doJSONAs(t, ownerToken, http.MethodPost, ts.URL+"/api/v1/enterprises", map[string]any{"name": "Sink Group", "slug": "sink-group"}, &enterprise); code != http.StatusOK {
		t.Fatalf("enterprise: %d", code)
	}
	for token, role := range map[string]string{adminToken: "admin", memberToken: "member"} {
		var user domain.User
		if code := doJSONAs(t, token, http.MethodGet, ts.URL+"/api/v1/me", nil, &user); code != http.StatusOK || user.ID == "" {
			t.Fatalf("me: %d %+v", code, user)
		}
		if code := doJSONAs(t, ownerToken, http.MethodPut, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/members/"+user.ID, map[string]any{"role": role}, nil); code != http.StatusOK {
			t.Fatalf("add %s: %d", role, code)
		}
	}
	sink := ts.URL + "/api/v1/enterprises/" + enterprise.ID + "/audit-sink"
	put := map[string]any{"url": "https://siem.example.test/intake"}
	for _, call := range []struct {
		token, method, url string
		body               any
		want               int
	}{
		{ownerToken, http.MethodGet, sink, nil, http.StatusOK},
		{adminToken, http.MethodGet, sink, nil, http.StatusOK},
		{memberToken, http.MethodGet, sink, nil, http.StatusForbidden},
		{strangerToken, http.MethodGet, sink, nil, http.StatusForbidden},
		{adminToken, http.MethodPut, sink, put, http.StatusForbidden},
		{strangerToken, http.MethodPut, sink, put, http.StatusForbidden},
		{adminToken, http.MethodPost, sink + "/remove", map[string]any{"revision": ""}, http.StatusForbidden},
		{strangerToken, http.MethodPost, sink + "/test", nil, http.StatusForbidden},
		{adminToken, http.MethodPost, sink + "/test", nil, http.StatusForbidden},
		// This server keeps no sink (no identity encryption key, no
		// PostgreSQL): the owner learns it.
		{ownerToken, http.MethodPut, sink, put, http.StatusServiceUnavailable},
		{ownerToken, http.MethodPost, sink + "/test", nil, http.StatusServiceUnavailable},
	} {
		code, cache := auditSinkCall(t, call.token, call.method, call.url, call.body)
		if code != call.want || cache != "no-store" {
			t.Fatalf("%s %s as %s: %d %q, want %d no-store", call.method, call.url, call.token, code, cache, call.want)
		}
	}
	// Ten changes a minute; one owner has used one above.
	limited := false
	for range 10 {
		if code, _ := auditSinkCall(t, ownerToken, http.MethodPut, sink, put); code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("eleven changes in a minute were all accepted")
	}
}
