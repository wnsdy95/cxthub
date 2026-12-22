package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func (f *fakeSCIM) ListSCIMGroups(_ context.Context, _ domain.SCIMToken, filter domain.SCIMFilter, start, count int, members bool) ([]domain.IdentityGroup, int, error) {
	if f.group.ID == "" || filter.Attribute == "displayname" && !strings.EqualFold(f.group.DisplayName, filter.Value) {
		return nil, 0, nil
	}
	g, _ := f.GetSCIMGroup(context.Background(), domain.SCIMToken{}, f.group.ID, members)
	return []domain.IdentityGroup{g}, 1, nil
}
func (f *fakeSCIM) GetSCIMGroup(_ context.Context, _ domain.SCIMToken, id string, members bool) (domain.IdentityGroup, error) {
	if id == "" || f.group.ID != id {
		return domain.IdentityGroup{}, domain.ErrNotFound
	}
	g := f.group
	if !members {
		g.Members = nil
	}
	return g, nil
}
func (f *fakeSCIM) CreateSCIMGroup(_ context.Context, token domain.SCIMToken, in domain.SCIMGroupInput) (domain.IdentityGroup, error) {
	f.group = in.Apply(domain.IdentityGroup{ID: "idgrp_" + strings.Repeat("1", 32), EnterpriseID: token.EnterpriseID, Members: []string{}, Version: 1, CreatedAt: time.Unix(0, 0), UpdatedAt: time.Unix(0, 0)})
	return f.group, nil
}
func (f *fakeSCIM) ReplaceSCIMGroup(_ context.Context, _ domain.SCIMToken, id, ifMatch string, in domain.SCIMGroupInput) (domain.IdentityGroup, error) {
	return f.changeGroup(id, ifMatch, in.Apply(f.group), nil)
}
func (f *fakeSCIM) PatchSCIMGroup(_ context.Context, _ domain.SCIMToken, id, ifMatch string, ops []domain.SCIMPatchOperation) (domain.IdentityGroup, error) {
	next, err := domain.ApplySCIMGroupPatch(f.group, ops)
	return f.changeGroup(id, ifMatch, next, err)
}
func (f *fakeSCIM) changeGroup(id, ifMatch string, next domain.IdentityGroup, err error) (domain.IdentityGroup, error) {
	if f.group.ID != id {
		return next, domain.ErrNotFound
	}
	if !f.group.MatchesETag(ifMatch) {
		return next, domain.ErrSCIMPrecondition
	}
	if err != nil {
		return next, err
	}
	next.Version++
	f.group = next
	return next, nil
}
func (f *fakeSCIM) DeleteSCIMGroup(_ context.Context, _ domain.SCIMToken, id, ifMatch string) error {
	_, err := f.changeGroup(id, ifMatch, domain.IdentityGroup{}, nil)
	return err
}

// Groups over HTTP: the resource with its Location and ETag; members left
// out where the request says so, in every answer; If-Match; a body larger
// than a User's; and discovery that names both resources.
func TestSCIMGroupsOverHTTP(t *testing.T) {
	st := store.NewFSStore(t.TempDir())
	idSvc := app.NewIdentityService(auth.NewDevVerifier(), st)
	enterprise := "ep_" + strings.Repeat("a", 32)
	fake := &fakeSCIM{IdentityService: idSvc, enterprise: enterprise, raw: domain.SCIMTokenPrefix + strings.Repeat("b", 64), users: map[string]domain.SCIMUser{}}
	ts := httptest.NewServer(NewServer(app.NewService(st, st, st), fake).Handler())
	defer ts.Close()
	base := ts.URL + "/api/v1/scim/v2/enterprises/" + enterprise
	const scimJSON = "application/scim+json"
	call := func(method, path, body string, header ...string) (int, http.Header, map[string]any) {
		t.Helper()
		return scimCall(t, fake.raw, method, base+path, scimJSON, body, header...)
	}
	user := "scimu_" + strings.Repeat("1", 32)
	// 1,000 members with their names: more than a User's body may hold.
	large := `{"displayName":"Engineering","externalId":"e1","members":[` + strings.TrimSuffix(strings.Repeat(`{"value":"`+user+`","display":"`+strings.Repeat("a", 60)+`"},`, 1000), ",") + `]}`
	if len(large) <= domain.SCIMMaxBody {
		t.Fatal("the body is not larger than a User's")
	}
	status, h, body := call(http.MethodPost, "/Groups", large)
	id, _ := body["id"].(string)
	location := "https://cxthub.example.test/api/v1/scim/v2/enterprises/" + enterprise + "/Groups/" + id
	members, _ := body["members"].([]any)
	if status != http.StatusCreated || h.Get("Location") != location || h.Get("ETag") != `W/"1"` || body["displayName"] != "Engineering" || body["externalId"] != "e1" ||
		len(members) != 1 || members[0].(map[string]any)["value"] != user || body["meta"].(map[string]any)["resourceType"] != "Group" {
		t.Fatalf("create %d %v %v", status, h, body)
	}
	if status, _, body = call(http.MethodPost, "/Groups", `{"displayName":"`+strings.Repeat("a", domain.SCIMMaxGroupBody)+`"}`); status != http.StatusRequestEntityTooLarge || !strings.Contains(body["detail"].(string), "1048576") {
		t.Fatalf("a body over the limit: %d %v", status, body)
	}
	// Entra's lookups.
	for _, path := range []string{"/Groups/" + id + "?excludedAttributes=members", "/Groups?excludedAttributes=members&filter=displayName+eq+%22engineering%22"} {
		status, _, body = call(http.MethodGet, path, "")
		if list, ok := body["Resources"].([]any); ok && len(list) == 1 {
			body = list[0].(map[string]any)
		}
		if _, held := body["members"]; status != 200 || held || body["id"] != id {
			t.Fatalf("%s: %d %v", path, status, body)
		}
	}
	if status, _, body = call(http.MethodGet, "/Groups?filter=displayName+eq+%22none%22", ""); status != 200 || body["totalResults"] != 0.0 || len(body["Resources"].([]any)) != 0 {
		t.Fatalf("no match %d %v", status, body)
	}
	if status, _, body = call(http.MethodGet, "/Groups?filter=userName+eq+%22a%22", ""); status != 400 || body["scimType"] != "invalidFilter" {
		t.Fatalf("a filter on another attribute %d %v", status, body)
	}
	if status, _, body = call(http.MethodPut, "/Groups/"+id+"?attributes=displayName", `{"displayName":"Platform"}`, "If-Match", `W/"1"`); status != 200 || body["displayName"] != "Platform" || body["members"] != nil || len(fake.group.Members) != 1 {
		t.Fatalf("a rename %d %v", status, body)
	}
	patch := `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Remove","path":"members","value":[{"value":"` + user + `"}]}]}`
	if status, _, _ = call(http.MethodPatch, "/Groups/"+id, patch, "If-Match", `W/"1"`); status != http.StatusPreconditionFailed {
		t.Fatalf("a stale ETag %d", status)
	}
	if status, h, body = call(http.MethodPatch, "/Groups/"+id, patch, "If-Match", `W/"2"`); status != 200 || h.Get("ETag") != `W/"3"` || len(body["members"].([]any)) != 0 {
		t.Fatalf("patch %d %v %v", status, h, body)
	}
	if status, _, _ = call(http.MethodDelete, "/Groups/"+id, "", "If-Match", `W/"2"`); status != http.StatusPreconditionFailed {
		t.Fatalf("a stale delete %d", status)
	}
	if status, _, _ = call(http.MethodDelete, "/Groups/"+id, ""); status != http.StatusNoContent {
		t.Fatalf("delete %d", status)
	}
	if status, _, _ = call(http.MethodGet, "/Groups/"+id, ""); status != http.StatusNotFound {
		t.Fatalf("a deleted group %d", status)
	}
	for _, path := range []string{"/ResourceTypes", "/Schemas"} {
		if status, _, body = call(http.MethodGet, path, ""); status != 200 || body["totalResults"] != 2.0 || len(body["Resources"].([]any)) != 2 {
			t.Fatalf("%s %d %v", path, status, body)
		}
	}
	if status, _, body = call(http.MethodGet, "/ResourceTypes/Group", ""); status != 200 || body["endpoint"] != "/Groups" {
		t.Fatalf("resource type %d %v", status, body)
	}
	if status, _, body = call(http.MethodGet, "/Schemas/"+domain.SCIMSchemaGroup, ""); status != 200 || body["id"] != domain.SCIMSchemaGroup {
		t.Fatalf("schema %d %v", status, body)
	}
}
