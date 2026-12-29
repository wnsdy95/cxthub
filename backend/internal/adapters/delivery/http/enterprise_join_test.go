package http

import (
	"net/http"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Over the API: an enterprise asks an organization to join and the
// organization accepts; the organization's page is not found to anyone
// outside it, for it has no public repository; the enterprise's owner reads
// each organization's usage and removes an organization, which the
// organization's owner cannot.
func TestEnterpriseJoinOverHTTP(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	const orgToken, headToken, strangerToken = "dev:org-owner@t.io:Org", "dev:head@t.io:Head", "dev:stranger@t.io:Stranger"
	var org domain.Organization
	if code := doJSONAs(t, orgToken, http.MethodPost, ts.URL+"/api/v1/organizations", map[string]any{"name": "Joining", "slug": "joining-org"}, &org); code != http.StatusOK {
		t.Fatalf("organization: %d", code)
	}
	var enterprise domain.Enterprise
	if code := doJSONAs(t, headToken, http.MethodPost, ts.URL+"/api/v1/enterprises", map[string]any{"name": "Head Group", "slug": "head-group"}, &enterprise); code != http.StatusOK {
		t.Fatalf("enterprise: %d", code)
	}
	var asked app.EnterpriseJoinView
	if code := doJSONAs(t, headToken, http.MethodPost, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/join-requests", map[string]any{"organization": org.Slug}, &asked); code != http.StatusOK || asked.Status != "pending" {
		t.Fatalf("ask: %d %+v", code, asked)
	}
	var joins app.EnterpriseJoins
	if code := doJSONAs(t, orgToken, http.MethodGet, ts.URL+"/api/v1/me/enterprise-join-requests", nil, &joins); code != http.StatusOK || len(joins.Incoming) != 1 || !joins.Incoming[0].CanAnswer {
		t.Fatalf("incoming: %d %+v", code, joins)
	}
	if code := doJSONAs(t, strangerToken, http.MethodPost, ts.URL+"/api/v1/enterprise-join-requests/"+asked.ID+"/accept", nil, nil); code != http.StatusNotFound {
		t.Fatalf("a stranger accepted: %d", code)
	}
	var accepted app.EnterpriseJoinView
	if code := doJSONAs(t, orgToken, http.MethodPost, ts.URL+"/api/v1/enterprise-join-requests/"+asked.ID+"/accept", nil, &accepted); code != http.StatusOK || accepted.Status != "accepted" {
		t.Fatalf("accept: %d %+v", code, accepted)
	}
	for who, token := range map[string]string{"a visitor": "", "a stranger": strangerToken, "the enterprise's owner before joining": headToken} {
		if code := doJSONAs(t, token, http.MethodGet, ts.URL+"/api/v1/public/organizations/"+org.Slug, nil, nil); code != http.StatusNotFound {
			t.Fatalf("%s opened the organization: %d", who, code)
		}
		if code := doJSONAs(t, token, http.MethodGet, ts.URL+"/api/v1/public/namespaces/"+org.Slug, nil, nil); code != http.StatusNotFound {
			t.Fatalf("%s opened the organization's address: %d", who, code)
		}
	}
	if code := doJSONAs(t, orgToken, http.MethodGet, ts.URL+"/api/v1/public/namespaces/"+org.Slug, nil, nil); code != http.StatusOK {
		t.Fatalf("the owner opened the organization's address: %d", code)
	}
	var usage []domain.EnterpriseOrganizationUsage
	if code := doJSONAs(t, headToken, http.MethodGet, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/organization-usage", nil, &usage); code != http.StatusOK || len(usage) != 1 || usage[0].Slug != org.Slug {
		t.Fatalf("usage: %d %+v", code, usage)
	}
	if code := doJSONAs(t, orgToken, http.MethodGet, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/organization-usage", nil, nil); code != http.StatusForbidden {
		t.Fatalf("the organization's owner read the usage: %d", code)
	}
	// The enterprise's owner joins the organization themselves, and then opens it.
	if code := doJSONAs(t, orgToken, http.MethodPost, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/organizations/"+org.ID+"/join", map[string]any{"role": "member"}, nil); code != http.StatusForbidden {
		t.Fatalf("the organization's owner used the enterprise's join: %d", code)
	}
	if code := doJSONAs(t, headToken, http.MethodPost, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/organizations/"+org.ID+"/join", map[string]any{"role": "member"}, nil); code != http.StatusOK {
		t.Fatalf("the enterprise's owner joined: %d", code)
	}
	if code := doJSONAs(t, headToken, http.MethodGet, ts.URL+"/api/v1/public/namespaces/"+org.Slug, nil, nil); code != http.StatusOK {
		t.Fatalf("the enterprise's owner opened the organization after joining: %d", code)
	}
	if code := doJSONAs(t, orgToken, http.MethodDelete, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/organizations/"+org.ID, nil, nil); code != http.StatusForbidden {
		t.Fatalf("the organization's owner removed it: %d", code)
	}
	if code := doJSONAs(t, headToken, http.MethodDelete, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/organizations/"+org.ID, nil, nil); code != http.StatusOK {
		t.Fatalf("the enterprise's owner removed it: %d", code)
	}
}
