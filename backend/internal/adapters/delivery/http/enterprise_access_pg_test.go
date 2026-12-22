//go:build postgres

package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/delivery/mcp"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/federation"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// accessOIDC signs in the configured subject at once, with amr ["pwd"].
type accessOIDC struct{}

func (accessOIDC) Authorize(_ context.Context, c outbound.OIDCSettings, state, _, _ string) (string, error) {
	return c.Issuer + "/authorize?state=" + state, nil
}
func (accessOIDC) Exchange(_ context.Context, c outbound.OIDCSettings, _, _, _ string, _ time.Time) (outbound.FederationProof, error) {
	now := time.Now().UTC()
	return outbound.FederationProof{Issuer: c.Issuer, Subject: "access-subject", AuthenticatedAt: now, ExpiresAt: now.Add(time.Hour), AMR: []string{"pwd"}}, nil
}

// Require SSO over the real API and MCP handlers, against PostgreSQL: the
// browser that verified passes; a CLI token and an MCP access token are
// refused with the stable code and verification page until they are
// approved; an upload token is always refused.
func TestPGRequireSSOOverRESTCLIAndMCP(t *testing.T) {
	dsn := os.Getenv("CXT_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated test DSN required")
	}
	ctx := context.Background()
	st, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err = st.ApplyMigrations(ctx, "../../../../../schemas/db/migrations"); err != nil {
		t.Fatal(err)
	}
	resolver := &domainHTTPResolver{}
	vault, err := federation.NewVault(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32))))
	if err != nil {
		t.Fatal(err)
	}
	ids := app.NewIdentityService(auth.NewDevVerifier(), st).WithDomainResolver(resolver).WithOIDC(accessOIDC{}, vault, "https://cxthub.example.test")
	owner, browser, err := ids.Login(ctx, "dev:"+domain.NewID("access")+"@example.test", "Access test")
	if err != nil {
		t.Fatal(err)
	}
	suffix := domain.NewID("")[:10]
	e, err := ids.CreateEnterprise(ctx, owner, "Access", "access-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	org, err := ids.CreateOrganization(ctx, owner, "Access Org", "access-org-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	if err = ids.LinkEnterpriseOrganization(ctx, owner.ID, e.ID, org.ID, true); err != nil {
		t.Fatal(err)
	}
	repository, err := ids.CreateOrganizationRepository(ctx, owner, org.ID, "governed")
	if err != nil {
		t.Fatal(err)
	}
	repo := domain.HashContent([]byte("access-http-" + suffix))
	if _, err = st.PutRepo(ctx, domain.Repo{ID: repo, RepositoryID: repository.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	d, err := ids.RequestEnterpriseDomain(ctx, owner.ID, e.ID, suffix+".example.test", "")
	if err != nil {
		t.Fatal(err)
	}
	resolver.challenge = d.Challenge
	if _, err = ids.VerifyEnterpriseDomain(ctx, owner.ID, e.ID, d.Domain, d.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = ids.ConfigureOIDC(ctx, owner.ID, e.ID, app.OIDCConnectionInput{Domain: d.Domain, Issuer: "https://idp.example.test", ClientID: "client", ClientSecret: "synthetic-client-secret", AuthMethod: "client_secret_basic"}); err != nil {
		t.Fatal(err)
	}
	auth, err := ids.BeginOIDC(ctx, owner.ID, e.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	authURL, _ := url.Parse(auth.URL)
	if _, err = ids.CompleteOIDC(ctx, browser.Token, authURL.Query().Get("state"), "code"); err != nil {
		t.Fatal(err)
	}
	recovery, err := ids.GetOwnerRecovery(ctx, owner.ID, e.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := ids.PrepareOwnerRecovery(ctx, owner.ID, e.ID, browser.Token, recovery.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err = ids.ConfirmOwnerRecovery(ctx, owner.ID, e.ID, browser.Token, prepared.Revision, prepared.Code); err != nil {
		t.Fatal(err)
	}
	cli, err := ids.CreateCLIToken(ctx, owner.ID, "terminal")
	if err != nil {
		t.Fatal(err)
	}
	const mcpOrigin = "https://mcp.cxthub.example.test"
	pair, err := ids.IssueMCPTokenPair(ctx, owner.ID, "access-mcp", mcpOrigin+"/mcp")
	if err != nil {
		t.Fatal(err)
	}
	upload, err := ids.CreateUploadToken(ctx, owner.ID, "hooks")
	if err != nil {
		t.Fatal(err)
	}
	contentService := app.NewService(st, st, st)
	handler := NewServer(contentService, ids).Handler()
	call := func(method, path, token string, body any, header map[string]string) (int, map[string]any) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = strings.NewReader(string(raw))
		}
		req := httptest.NewRequest(method, path, reader)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		var out map[string]any
		_ = json.Unmarshal(res.Body.Bytes(), &out)
		return res.Code, out
	}
	refusal := func(status int, out map[string]any, code string) {
		t.Helper()
		e2, _ := out["error"].(map[string]any)
		details, _ := e2["details"].(map[string]any)
		if status != http.StatusForbidden || e2["code"] != code || details["verify_path"] != "/enterprises/"+e.Slug+"?tab=identity" || details["enterprise"] != e.Slug {
			t.Fatalf("want 403 %s, got %d %v", code, status, out)
		}
	}
	paths := []string{"/api/v1/repos/" + string(repo), "/api/v1/repositories/" + repository.ID + "/members"}
	for _, p := range paths {
		if status, out := call("GET", p, cli.Token, nil, nil); status != 200 {
			t.Fatal("before the policy", p, status, out)
		}
	}
	status, view := call("GET", "/api/v1/enterprises/"+e.ID+"/access-policy", browser.Token, nil, nil)
	policy, _ := view["policy"].(map[string]any)
	if status != 200 || policy["require_sso"] != false || view["recovery_ready"] != true {
		t.Fatal("policy view", status, view)
	}
	revision, _ := policy["revision"].(string)
	if status, out := call("PUT", "/api/v1/enterprises/"+e.ID+"/access-policy", cli.Token, map[string]any{"revision": revision, "require_sso": true}, nil); status != http.StatusForbidden {
		t.Fatal("an unapproved CLI token activated the policy", status, out)
	}
	// The verified browser's amr is ["pwd"]: an MFA policy would lock it out.
	if status, out := call("PUT", "/api/v1/enterprises/"+e.ID+"/access-policy", browser.Token, map[string]any{"revision": revision, "require_sso": true, "require_mfa": true, "accepted_amr": []string{"mfa"}}, nil); status != http.StatusForbidden || out["error"].(map[string]any)["code"] != "enterprise_mfa_required" {
		t.Fatal("activated an MFA policy the owner fails", status, out)
	}
	if status, out := call("PUT", "/api/v1/enterprises/"+e.ID+"/access-policy", browser.Token, map[string]any{"revision": revision, "require_sso": true}, nil); status != 200 {
		t.Fatal("activation", status, out)
	}
	for _, p := range paths {
		if status, out := call("GET", p, browser.Token, nil, nil); status != 200 {
			t.Fatal("verified browser refused", p, status, out)
		}
		status, out := call("GET", p, cli.Token, nil, nil)
		refusal(status, out, "enterprise_sso_required")
	}
	status, out := call("PUT", "/api/v1/repos/"+string(repo)+"/worktrees", "", map[string]any{}, map[string]string{UploadTokenHeader: upload.Secret, uploadTokenMachineHeader: "machine-1"})
	refusal(status, out, "enterprise_sso_required")
	// A deleted repository is under the same policy: a credential it refuses
	// sees that it is there, not who had access, and decides nothing.
	spare, err := ids.CreateOrganizationRepository(ctx, owner, org.ID, "spare")
	if err != nil {
		t.Fatal(err)
	}
	if err := ids.DeleteRepository(ctx, owner.ID, spare.ID, org.Slug+"/"+spare.Slug); err != nil {
		t.Fatal(err)
	}
	deletion := func(token string) map[string]any {
		t.Helper()
		status, out := call("GET", "/api/v1/deletions", token, nil, nil)
		listed, _ := out["deletions"].([]any)
		if status != 200 || len(listed) != 1 {
			t.Fatal("the deletions", status, out)
		}
		return listed[0].(map[string]any)
	}
	refused, seen := deletion(cli.Token), deletion(browser.Token)
	if people, _ := refused["people"].([]any); refused["access_refused"] != true || len(people) != 0 {
		t.Fatal("an unapproved CLI token sees", refused)
	}
	if people, _ := seen["people"].([]any); seen["access_refused"] != false || len(people) == 0 {
		t.Fatal("the verified browser sees", seen)
	}
	deletionPath := "/api/v1/deletions/" + seen["id"].(string)
	for _, c := range []struct {
		method, path string
		body         map[string]any
	}{{"POST", "/restore", map[string]any{}}, {"DELETE", "", map[string]any{"confirm": seen["name"]}}, {"DELETE", "/legal-holds", nil}} {
		status, out := call(c.method, deletionPath+c.path, cli.Token, c.body, nil)
		refusal(status, out, "enterprise_sso_required")
	}
	if status, out := call("POST", deletionPath+"/restore", browser.Token, map[string]any{}, nil); status != 200 {
		t.Fatal("the verified browser restores", status, out)
	}
	assurances, err := ids.GetCredentialAssurances(ctx, owner.ID, e.ID, browser.Token)
	if err != nil || assurances.BrowserProof == nil {
		t.Fatal(assurances, err)
	}

	mcpServer, err := mcp.NewServerWithOrigins(contentService, ids, st, "https://cxthub.example.test", mcpOrigin)
	if err != nil {
		t.Fatal(err)
	}
	mcpCall := func() string {
		t.Helper()
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"session_list","arguments":{"repository":"` + repository.OwnerUsername + `/` + repository.Slug + `"}}}`
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		res := httptest.NewRecorder()
		mcpServer.Handler().ServeHTTP(res, req)
		if res.Code != 200 {
			t.Fatal("MCP", res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	if got := mcpCall(); !strings.Contains(got, `"isError":true`) || !strings.Contains(got, "requires single sign-on") || !strings.Contains(got, "/enterprises/"+e.Slug+"?tab=identity") {
		t.Fatal("unapproved MCP connection read the repository", got)
	}
	for _, c := range assurances.Credentials {
		if err := ids.ApproveCredential(ctx, owner.ID, e.ID, browser.Token, c.ID, *assurances.BrowserProof); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range paths {
		if status, out := call("GET", p, cli.Token, nil, nil); status != 200 {
			t.Fatal("approved CLI refused", p, status, out)
		}
	}
	if got := mcpCall(); strings.Contains(got, "requires single sign-on") {
		t.Fatal("approved MCP connection refused", got)
	}
	status, out = call("PUT", "/api/v1/repos/"+string(repo)+"/worktrees", "", map[string]any{}, map[string]string{UploadTokenHeader: upload.Secret, uploadTokenMachineHeader: "machine-1"})
	refusal(status, out, "enterprise_sso_required")
}
