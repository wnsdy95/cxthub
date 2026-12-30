package http

import (
	"net/http"
	"testing"
)

// The file store keeps no consent to advertising: it refuses one instead of
// losing it, changes nothing else then, and tells the account of none.
func TestFileStoreRefusesAConsentToAdvertising(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	var refused map[string]any
	if code := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/me", map[string]any{"nickname": "Alex", "marketing_consent": true}, &refused); code != http.StatusConflict {
		t.Fatalf("a consent: %d %v", code, refused)
	}
	var me map[string]any
	if code := doJSON(t, http.MethodGet, ts.URL+"/api/v1/me", nil, &me); code != http.StatusOK {
		t.Fatalf("me: %d", code)
	}
	if _, told := me["marketing_consent"]; told || me["nickname"] != nil {
		t.Fatalf("the account after it: %v", me)
	}
}
