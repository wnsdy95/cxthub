package http

import (
	"bufio"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Over the API: the enterprise's owner pages its audit log, and exports it as
// JSON lines one page at a time by following X-Next-Cursor until it is empty.
// A member of the enterprise and a stranger read neither.
func TestEnterpriseAuditExportOverHTTP(t *testing.T) {
	ts := newTestServer(t)
	defer ts.Close()
	const ownerToken, memberToken, strangerToken = "dev:audit-owner@t.io:Owner", "dev:audit-member@t.io:Member", "dev:audit-stranger@t.io:Stranger"
	var enterprise domain.Enterprise
	if code := doJSONAs(t, ownerToken, http.MethodPost, ts.URL+"/api/v1/enterprises", map[string]any{"name": "Audit Group", "slug": "audit-group"}, &enterprise); code != http.StatusOK {
		t.Fatalf("enterprise: %d", code)
	}
	var member domain.User
	if code := doJSONAs(t, memberToken, http.MethodGet, ts.URL+"/api/v1/me", nil, &member); code != http.StatusOK || member.ID == "" {
		t.Fatalf("member: %d %+v", code, member)
	}
	if code := doJSONAs(t, ownerToken, http.MethodPut, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/members/"+member.ID, map[string]any{"role": "member"}, nil); code != http.StatusOK {
		t.Fatalf("add member: %d", code)
	}
	for _, name := range []string{"Audit Group 2", "Audit Group 3"} {
		if code := doJSONAs(t, ownerToken, http.MethodPatch, ts.URL+"/api/v1/enterprises/"+enterprise.ID, map[string]any{"name": name}, nil); code != http.StatusOK {
			t.Fatalf("rename: %d", code)
		}
	}
	var all domain.EnterpriseAuditPage
	if code := doJSONAs(t, ownerToken, http.MethodGet, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/audit/page", nil, &all); code != http.StatusOK || len(all.Events) < 4 || all.NextCursor != "" {
		t.Fatalf("page: %d %d %q", code, len(all.Events), all.NextCursor)
	}
	var exported []domain.EnterpriseAuditEvent
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > len(all.Events) {
			t.Fatal("the export never ends")
		}
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/audit/export?limit=1&cursor="+cursor, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+ownerToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/x-ndjson" || resp.Header.Get("Cache-Control") != "no-store" {
			resp.Body.Close()
			t.Fatalf("export: %d %q %q", resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Cache-Control"))
		}
		lines := bufio.NewScanner(resp.Body)
		n := 0
		for lines.Scan() {
			var e domain.EnterpriseAuditEvent
			if err = json.Unmarshal(lines.Bytes(), &e); err != nil {
				t.Fatalf("line %q: %v", lines.Text(), err)
			}
			exported = append(exported, e)
			n++
		}
		resp.Body.Close()
		if n != 1 {
			t.Fatalf("a page of one held %d lines", n)
		}
		cursor = resp.Header.Get("X-Next-Cursor")
		if cursor == "" {
			break
		}
	}
	if len(exported) != len(all.Events) {
		t.Fatalf("exported %d of %d", len(exported), len(all.Events))
	}
	for n := range exported {
		if exported[n].ID != all.Events[n].ID {
			t.Fatalf("export order differs at %d", n)
		}
	}
	for who, token := range map[string]string{"a member": memberToken, "a stranger": strangerToken} {
		for _, path := range []string{"/audit/page", "/audit/export"} {
			if code := doJSONAs(t, token, http.MethodGet, ts.URL+"/api/v1/enterprises/"+enterprise.ID+path, nil, nil); code != http.StatusForbidden {
				t.Fatalf("%s read %s: %d", who, path, code)
			}
		}
	}
	for _, query := range []string{"?limit=0", "?limit=501", "?limit=x", "?cursor=malformed"} {
		if code := doJSONAs(t, ownerToken, http.MethodGet, ts.URL+"/api/v1/enterprises/"+enterprise.ID+"/audit/export"+query, nil, nil); code != http.StatusUnprocessableEntity {
			t.Fatalf("export%s: %d", query, code)
		}
	}
}
