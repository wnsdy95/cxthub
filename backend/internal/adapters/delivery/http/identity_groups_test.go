package http

import (
	"net/http"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Over the API without PostgreSQL: the enterprise's owners and admins read
// that there are no groups, others are refused, and nothing can be changed.
// No answer may be cached.
func TestIdentityGroupsOverHTTPWithoutPostgreSQL(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	const ownerToken, strangerToken = "dev:groups-owner@t.io:Owner", "dev:groups-stranger@t.io:Stranger"
	var enterprise domain.Enterprise
	if code := doJSONAs(t, ownerToken, http.MethodPost, ts.URL+"/api/v1/enterprises", map[string]any{"name": "Groups", "slug": "groups-enterprise"}, &enterprise); code != http.StatusOK {
		t.Fatalf("enterprise: %d", code)
	}
	base := ts.URL + "/api/v1/enterprises/" + enterprise.ID
	target := map[string]any{"organization_id": "org_1"}
	for _, call := range []struct {
		token, method, path string
		body                any
		want                int
	}{
		{ownerToken, http.MethodGet, "/groups", nil, http.StatusOK},
		{strangerToken, http.MethodGet, "/groups", nil, http.StatusForbidden},
		{ownerToken, http.MethodPost, "/groups/g/mapping-preview", target, http.StatusServiceUnavailable},
		{ownerToken, http.MethodPost, "/groups/g/mappings", target, http.StatusServiceUnavailable},
		{ownerToken, http.MethodGet, "/group-mappings/m/removal-preview", nil, http.StatusServiceUnavailable},
		{ownerToken, http.MethodDelete, "/group-mappings/m", nil, http.StatusServiceUnavailable},
		{ownerToken, http.MethodPost, "/group-changes/c/restore", nil, http.StatusServiceUnavailable},
		{ownerToken, http.MethodPost, "/group-stays", map[string]any{"organization_id": "org_1", "user_id": "u_1", "action": "keep"}, http.StatusServiceUnavailable},
		{ownerToken, http.MethodPost, "/group-stays", map[string]any{"organization_id": "org_1", "user_id": "u_1"}, http.StatusUnprocessableEntity},
	} {
		if code, cache := auditSinkCall(t, call.token, call.method, base+call.path, call.body); code != call.want || cache != "no-store" {
			t.Errorf("%s %s as %s: %d %q, want %d no-store", call.method, call.path, call.token, code, cache, call.want)
		}
	}
}
