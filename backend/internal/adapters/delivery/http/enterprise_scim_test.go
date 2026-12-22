package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// fakeSCIM serves SCIM from memory over the development identity service,
// to check the protocol layer: authentication, error format, bodies, ETags.
type fakeSCIM struct {
	*app.IdentityService
	enterprise string
	raw        string
	users      map[string]domain.SCIMUser
	patched    []domain.SCIMPatchOperation
	ifMatch    string
	group      domain.IdentityGroup
}

func (f *fakeSCIM) SCIMBaseURL(id string) string {
	return "https://cxthub.example.test/api/v1/scim/v2/enterprises/" + id
}
func (f *fakeSCIM) AuthenticateSCIM(_ context.Context, id, raw string) (domain.SCIMToken, error) {
	if id != f.enterprise || raw != f.raw {
		return domain.SCIMToken{}, domain.ErrUnauthorized
	}
	return domain.SCIMToken{ID: "scimtok_" + strings.Repeat("0", 32), EnterpriseID: id}, nil
}
func (f *fakeSCIM) ListSCIMUsers(_ context.Context, _ domain.SCIMToken, filter domain.SCIMFilter, start, count int) ([]domain.SCIMUser, int, error) {
	var out []domain.SCIMUser
	for _, u := range f.users {
		if filter.Attribute == "" || filter.Attribute == "username" && strings.EqualFold(u.UserName, filter.Value) {
			out = append(out, u)
		}
	}
	return out, len(out), nil
}
func (f *fakeSCIM) GetSCIMUser(_ context.Context, _ domain.SCIMToken, id string) (domain.SCIMUser, error) {
	u, ok := f.users[id]
	if !ok {
		return u, domain.ErrNotFound
	}
	return u, nil
}
func (f *fakeSCIM) CreateSCIMUser(_ context.Context, token domain.SCIMToken, in domain.SCIMUser) (domain.SCIMUser, error) {
	for _, u := range f.users {
		if strings.EqualFold(u.UserName, in.UserName) {
			return domain.SCIMUser{}, &domain.SCIMError{Status: 409, Type: "uniqueness", Detail: "taken"}
		}
	}
	in.ID, in.EnterpriseID, in.Version, in.CreatedAt, in.UpdatedAt = "scimu_"+strings.Repeat("1", 32), token.EnterpriseID, 1, time.Unix(0, 0).UTC(), time.Unix(0, 0).UTC()
	f.users[in.ID] = in
	return in, nil
}
func (f *fakeSCIM) ReplaceSCIMUser(ctx context.Context, token domain.SCIMToken, id, ifMatch string, in domain.SCIMUser) (domain.SCIMUser, error) {
	return f.PatchSCIMUser(ctx, token, id, ifMatch, nil)
}
func (f *fakeSCIM) PatchSCIMUser(_ context.Context, _ domain.SCIMToken, id, ifMatch string, ops []domain.SCIMPatchOperation) (domain.SCIMUser, error) {
	u, ok := f.users[id]
	if !ok {
		return u, domain.ErrNotFound
	}
	f.ifMatch, f.patched = ifMatch, ops
	if !u.MatchesETag(ifMatch) {
		return u, domain.ErrSCIMPrecondition
	}
	next, err := domain.ApplySCIMPatch(u, ops)
	if err != nil {
		return u, err
	}
	next.Version++
	f.users[id] = next
	return next, nil
}
func (f *fakeSCIM) DeleteSCIMUser(_ context.Context, _ domain.SCIMToken, id, _ string) error {
	if _, ok := f.users[id]; !ok {
		return domain.ErrNotFound
	}
	delete(f.users, id)
	return nil
}
func (f *fakeSCIM) GetSCIMView(context.Context, string, string) (domain.SCIMView, error) {
	return domain.SCIMView{}, nil
}
func (f *fakeSCIM) CreateSCIMToken(context.Context, string, string, string) (app.SCIMTokenCreated, error) {
	return app.SCIMTokenCreated{}, nil
}
func (f *fakeSCIM) RevokeSCIMToken(context.Context, string, string, string) error { return nil }
func (f *fakeSCIM) GetSCIMJoin(context.Context, string, string) (app.SCIMJoin, error) {
	return app.SCIMJoin{}, nil
}

func scimCall(t *testing.T, token, method, url, contentType, body string, header ...string) (int, http.Header, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s %s: %d %q", method, url, resp.StatusCode, raw)
		}
	}
	return resp.StatusCode, resp.Header, out
}

// The SCIM service answers SCIM: a token of the enterprise is required for
// every resource, discovery included; errors carry the SCIM error schema,
// status and scimType; bodies are SCIM or plain JSON of at most 64 KiB; a
// created identity has its Location and ETag, and If-Match reaches the
// service.
func TestSCIMServiceOverHTTP(t *testing.T) {
	st := store.NewFSStore(t.TempDir())
	idSvc := app.NewIdentityService(auth.NewDevVerifier(), st)
	enterprise := "ep_" + strings.Repeat("a", 32)
	fake := &fakeSCIM{IdentityService: idSvc, enterprise: enterprise, raw: domain.SCIMTokenPrefix + strings.Repeat("b", 64), users: map[string]domain.SCIMUser{}}
	ts := httptest.NewServer(NewServer(app.NewService(st, st, st), fake).Handler())
	defer ts.Close()
	base := ts.URL + "/api/v1/scim/v2/enterprises/" + enterprise
	const scimJSON = "application/scim+json"
	scimError := func(t *testing.T, status int, h http.Header, body map[string]any, want int, scimType string) {
		t.Helper()
		schemas, _ := body["schemas"].([]any)
		if status != want || body["status"] != strconv.Itoa(want) || len(schemas) != 1 || schemas[0] != domain.SCIMSchemaError ||
			!strings.HasPrefix(h.Get("Content-Type"), scimJSON) || (scimType != "" && body["scimType"] != scimType) {
			t.Fatalf("want a SCIM %d %s, got %d %v %v", want, scimType, status, h, body)
		}
	}
	for _, path := range []string{"/Users", "/ServiceProviderConfig", "/Schemas", "/ResourceTypes", "/Groups", "/Bulk"} {
		status, h, body := scimCall(t, "", http.MethodGet, base+path, "", "")
		scimError(t, status, h, body, http.StatusUnauthorized, "")
		if !strings.HasPrefix(h.Get("WWW-Authenticate"), "Bearer") {
			t.Fatalf("%s without WWW-Authenticate", path)
		}
	}
	status, h, body := scimCall(t, fake.raw, http.MethodGet, ts.URL+"/api/v1/scim/v2/enterprises/ep_"+strings.Repeat("c", 32)+"/Users", "", "")
	scimError(t, status, h, body, http.StatusUnauthorized, "")
	status, h, body = scimCall(t, fake.raw, http.MethodGet, base+"/Bulk", "", "")
	scimError(t, status, h, body, http.StatusNotFound, "")
	status, _, body = scimCall(t, fake.raw, http.MethodGet, base+"/ServiceProviderConfig", "", "")
	if status != 200 || body["patch"].(map[string]any)["supported"] != true || body["bulk"].(map[string]any)["supported"] != false || body["etag"].(map[string]any)["supported"] != true {
		t.Fatalf("service provider config %d %v", status, body)
	}
	if status, _, body = scimCall(t, fake.raw, http.MethodGet, base+"/Schemas/"+domain.SCIMSchemaUser, "", ""); status != 200 || body["id"] != domain.SCIMSchemaUser {
		t.Fatalf("schema %d %v", status, body)
	}
	if status, _, body = scimCall(t, fake.raw, http.MethodGet, base+"/ResourceTypes/User", "", ""); status != 200 || body["endpoint"] != "/Users" {
		t.Fatalf("resource type %d %v", status, body)
	}

	user := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"ada@idp.example.test","externalId":"00u1","active":true}`
	status, h, body = scimCall(t, fake.raw, http.MethodPost, base+"/Users", "text/plain", user)
	scimError(t, status, h, body, http.StatusUnsupportedMediaType, "")
	status, h, body = scimCall(t, fake.raw, http.MethodPost, base+"/Users", scimJSON, `{"userName":"x","externalId":"y","displayName":"`+strings.Repeat("a", domain.SCIMMaxBody)+`"}`)
	scimError(t, status, h, body, http.StatusRequestEntityTooLarge, "")
	status, h, body = scimCall(t, fake.raw, http.MethodPost, base+"/Users", scimJSON, `{"userName":"x"}`)
	scimError(t, status, h, body, http.StatusBadRequest, "invalidValue")
	status, h, body = scimCall(t, fake.raw, http.MethodPost, base+"/Users", scimJSON, `{`)
	scimError(t, status, h, body, http.StatusBadRequest, "invalidSyntax")
	status, h, body = scimCall(t, fake.raw, http.MethodPost, base+"/Users", scimJSON+"; charset=utf-8", user)
	if status != http.StatusCreated || h.Get("ETag") != `W/"1"` || h.Get("Location") != "https://cxthub.example.test/api/v1/scim/v2/enterprises/"+enterprise+"/Users/scimu_"+strings.Repeat("1", 32) ||
		body["userName"] != "ada@idp.example.test" || body["meta"].(map[string]any)["version"] != `W/"1"` || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("create %d %v %v", status, h, body)
	}
	id := body["id"].(string)
	status, h, body = scimCall(t, fake.raw, http.MethodPost, base+"/Users", "application/json", strings.Replace(user, "ada@", "ADA@", 1))
	scimError(t, status, h, body, http.StatusConflict, "uniqueness")

	status, h, body = scimCall(t, fake.raw, http.MethodGet, base+`/Users?filter=userName+eq+%22ADA%40idp.example.test%22&startIndex=0&count=500`, "", "")
	if status != 200 || body["totalResults"].(float64) != 1 || body["startIndex"].(float64) != 1 || len(body["Resources"].([]any)) != 1 {
		t.Fatalf("list %d %v", status, body)
	}
	status, h, body = scimCall(t, fake.raw, http.MethodGet, base+`/Users?filter=displayName+co+%22a%22`, "", "")
	scimError(t, status, h, body, http.StatusBadRequest, "invalidFilter")

	patch := `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`
	status, h, body = scimCall(t, fake.raw, http.MethodPatch, base+"/Users/"+id, scimJSON, patch, "If-Match", `W/"9"`)
	scimError(t, status, h, body, http.StatusPreconditionFailed, "")
	if fake.ifMatch != `W/"9"` {
		t.Fatalf("If-Match did not reach the service: %q", fake.ifMatch)
	}
	status, h, body = scimCall(t, fake.raw, http.MethodPatch, base+"/Users/"+id, scimJSON, patch, "If-Match", `W/"1"`)
	if status != 200 || body["active"] != false || h.Get("ETag") != `W/"2"` {
		t.Fatalf("patch %d %v %v", status, h, body)
	}
	status, h, body = scimCall(t, fake.raw, http.MethodPatch, base+"/Users/"+id, scimJSON, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"remove","path":"userName"}]}`)
	scimError(t, status, h, body, http.StatusBadRequest, "mutability")
	if status, _, _ = scimCall(t, fake.raw, http.MethodDelete, base+"/Users/"+id, "", ""); status != http.StatusNoContent {
		t.Fatalf("delete %d", status)
	}
	status, h, body = scimCall(t, fake.raw, http.MethodGet, base+"/Users/"+id, "", "")
	scimError(t, status, h, body, http.StatusNotFound, "")
	// A browser's session cookie authenticates nothing here.
	req, _ := http.NewRequest(http.MethodGet, base+"/Users", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: fake.raw})
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a cookie: %v %v", resp, err)
	} else {
		resp.Body.Close()
	}
}
