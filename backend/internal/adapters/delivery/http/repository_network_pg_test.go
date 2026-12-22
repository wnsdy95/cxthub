//go:build postgres

package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/delivery/clientaddress"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// An enterprise's IP allowlist at the REST boundary: repository routes of
// the role guard and signed-in routes naming a repository answer 403
// enterprise_ip_not_allowed outside the list; a client cannot choose its
// address with X-Forwarded-For, under either trusted-proxy rule; reads a
// public repository grants to everyone are not restricted.
func TestPGRepositoryNetworkREST(t *testing.T) {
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
	ids := app.NewIdentityService(auth.NewDevVerifier(), st).WithIPDenialAudit()
	suffix := domain.NewID("")[:12]
	owner, session, err := ids.Login(ctx, "dev:ip-owner-"+suffix+"@example.test", "IP test")
	if err != nil {
		t.Fatal(err)
	}
	org, err := ids.CreateOrganization(ctx, owner, "Network", "network-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := ids.CreateOrganizationRepository(ctx, owner, org.ID, "Guarded")
	if err != nil {
		t.Fatal(err)
	}
	e, err := ids.CreateEnterprise(ctx, owner, "Network", "network-ep-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	if err = ids.LinkEnterpriseOrganization(ctx, owner.ID, e.ID, org.ID, true); err != nil {
		t.Fatal(err)
	}
	repo := domain.ContentHash(domain.HashContent([]byte("ip-allowlist-" + suffix)))
	if _, err = st.PutRepo(ctx, domain.Repo{ID: repo, RepositoryID: repository.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(app.NewService(st, st, st), ids)
	direct := server.Handler()
	behindProxies, err := clientaddress.New(2, nil)
	if err != nil {
		t.Fatal(err)
	}
	type answer struct {
		status int
		code   string
		body   map[string]any
	}
	call := func(handler http.Handler, method, path, remote string, forwarded []string, token string, body any) answer {
		t.Helper()
		var reader *strings.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = strings.NewReader(string(raw))
		} else {
			reader = strings.NewReader("")
		}
		req := httptest.NewRequest(method, path, reader)
		req.RemoteAddr = remote
		for _, value := range forwarded {
			req.Header.Add("X-Forwarded-For", value)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		out := answer{status: res.Code}
		_ = json.Unmarshal(res.Body.Bytes(), &out.body)
		if envelope, ok := out.body["error"].(map[string]any); ok {
			out.code, _ = envelope["code"].(string)
		}
		return out
	}
	const office, home = "203.0.113.5:40000", "192.0.2.1:40000"
	policyPath := "/api/v1/enterprises/" + e.ID + "/ip-allowlist"

	// The view says which address the server sees for this browser.
	got := call(direct, "GET", policyPath, office, []string{"198.51.100.1"}, session.Token, nil)
	if got.status != 200 || got.body["current_address"] != "203.0.113.5" || got.body["available"] != true {
		t.Fatalf("view %d %v", got.status, got.body)
	}
	// The lockout guard answers 409 with its own code.
	if got = call(direct, "PUT", policyPath, home, nil, session.Token, map[string]any{"enabled": true, "entries": []map[string]string{{"cidr": "203.0.113.0/24"}}}); got.status != 409 || got.code != "ip_allowlist_lockout" {
		t.Fatalf("lockout %d %v", got.status, got.body)
	}
	if got = call(direct, "PUT", policyPath, office, nil, session.Token, map[string]any{"enabled": true, "entries": []map[string]string{{"cidr": "0.0.0.0/0"}}}); got.status != 422 || got.code != "ip_allowlist_allow_all" {
		t.Fatalf("allow all %d %v", got.status, got.body)
	}
	got = call(direct, "PUT", policyPath, office, nil, session.Token, map[string]any{"enabled": true, "entries": []map[string]string{{"cidr": "203.0.113.0/24"}, {"cidr": "2001:db8::/32"}}})
	if got.status != 200 || got.body["enabled"] != true {
		t.Fatalf("save %d %v", got.status, got.body)
	}

	repoPath := "/api/v1/repos/" + string(repo)
	membersPath := "/api/v1/repositories/" + repository.ID + "/members"
	for _, check := range []struct {
		name      string
		handler   http.Handler
		remote    string
		forwarded []string
		allowed   bool
	}{
		{"the office, directly", direct, office, nil, true},
		{"IPv6 in the list, directly", direct, "[2001:db8::7]:40000", nil, true},
		{"IPv4-mapped IPv6 of the office, directly", direct, "[::ffff:203.0.113.5]:40000", nil, true},
		{"home, directly", direct, home, nil, false},
		{"home claiming the office without trusted proxies", direct, home, []string{"203.0.113.5"}, false},
		{"the office through two proxies", nil, "10.1.2.3:443", []string{"203.0.113.5, 100.64.0.9"}, true},
		{"the office through two proxies, IPv6", nil, "10.1.2.3:443", []string{"[2001:db8::9]:5000", "100.64.0.9"}, true},
		{"home prepending the office before the proxies", nil, "10.1.2.3:443", []string{"203.0.113.5, 192.0.2.1, 100.64.0.9"}, false},
		{"home sending the header past the proxies", nil, "192.0.2.1:443", []string{"203.0.113.5, 100.64.0.9"}, false},
		{"a chain shorter than the proxies", nil, "10.1.2.3:443", []string{"203.0.113.5"}, false},
		{"a forwarded entry that is not an address", nil, "10.1.2.3:443", []string{"office, 100.64.0.9"}, false},
	} {
		handler := check.handler
		if handler == nil {
			server.SetClientAddressResolver(behindProxies)
			handler = server.Handler()
		}
		for _, path := range []string{repoPath, membersPath} {
			got := call(handler, "GET", path, check.remote, check.forwarded, session.Token, nil)
			if check.allowed && got.status != 200 {
				t.Fatalf("%s, %s: %d %v", check.name, path, got.status, got.body)
			}
			if !check.allowed && (got.status != 403 || got.code != "enterprise_ip_not_allowed") {
				t.Fatalf("%s, %s: %d %v", check.name, path, got.status, got.body)
			}
		}
		server.SetClientAddressResolver(clientaddress.Resolver{})
	}
	// Two paths: two proxies directly, three through the web's.
	webSecret := strings.Repeat("w", 32)
	twoPaths, err := behindProxies.WithWebProxy([]string{webSecret}, 3)
	if err != nil {
		t.Fatal(err)
	}
	server.SetClientAddressResolver(twoPaths)
	both := server.Handler()
	for _, check := range []struct {
		name, forwarded, header string
		allowed                 bool
	}{
		{"the office, directly", "203.0.113.5, 100.64.0.9", "", true},
		{"the office through the web", "203.0.113.5, 198.51.100.20, 100.64.0.9", webSecret, true},
		{"home prepending the office, directly", "203.0.113.5, 192.0.2.1, 100.64.0.9", "", false},
		{"home prepending the office with a forged header, directly", "203.0.113.5, 192.0.2.1, 100.64.0.9", strings.Repeat("x", 32), false},
		{"home prepending the office, through the web", "203.0.113.5, 192.0.2.1, 198.51.100.20, 100.64.0.9", webSecret, false},
	} {
		req := httptest.NewRequest("GET", repoPath, nil)
		req.RemoteAddr = "10.1.2.3:443"
		req.Header.Set("X-Forwarded-For", check.forwarded)
		req.Header.Set("Authorization", "Bearer "+session.Token)
		if check.header != "" {
			req.Header.Set(clientaddress.WebProxyHeader, check.header)
		}
		res := httptest.NewRecorder()
		both.ServeHTTP(res, req)
		if want := map[bool]int{true: 200, false: 403}[check.allowed]; res.Code != want {
			t.Fatalf("%s: %d %s", check.name, res.Code, res.Body)
		}
	}
	server.SetClientAddressResolver(clientaddress.Resolver{})
	// Writes are refused before the body is read.
	if got = call(direct, "PUT", repoPath+"/branch-ids", home, nil, session.Token, map[string]any{}); got.status != 403 || got.code != "enterprise_ip_not_allowed" {
		t.Fatalf("a write from home %d %v", got.status, got.body)
	}
	message, _ := got.body["error"].(map[string]any)["message"].(string)
	if !strings.Contains(message, "192.0.2.1") || !strings.Contains(message, "IP allowlist") {
		t.Fatalf("the refusal does not say why: %q", message)
	}
	// Each refusal of one account and address is recorded once.
	events, err := ids.ListEnterpriseAudit(ctx, owner.ID, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	denied := 0
	for _, event := range events {
		if event.Action == "enterprise.ip_allowlist.denied" {
			denied++
			if _, err := netip.ParseAddr(event.TargetID); err != nil && event.TargetID != "unknown" {
				t.Fatalf("a refusal names %q", event.TargetID)
			}
		}
	}
	if denied == 0 || denied > 3 {
		t.Fatalf("refusals recorded %d times", denied)
	}

	// A deleted repository is restored and deleted for good from the office
	// only, and at home the list does not say who had access to it.
	spare, err := ids.CreateOrganizationRepository(ctx, owner, org.ID, "Spare")
	if err != nil {
		t.Fatal(err)
	}
	if err = ids.DeleteRepository(ctx, owner.ID, spare.ID, org.Slug+"/"+spare.Slug); err != nil {
		t.Fatal(err)
	}
	got = call(direct, "GET", "/api/v1/deletions", home, nil, session.Token, nil)
	listed, _ := got.body["deletions"].([]any)
	if got.status != 200 || len(listed) != 1 {
		t.Fatalf("the deletions from home: %d %v", got.status, got.body)
	}
	deleted := listed[0].(map[string]any)
	if people, _ := deleted["people"].([]any); deleted["access_refused"] != true || len(people) != 0 {
		t.Fatalf("from home the list shows %v", deleted)
	}
	deletionPath := "/api/v1/deletions/" + deleted["id"].(string)
	if got = call(direct, "DELETE", deletionPath, home, nil, session.Token, map[string]any{"confirm": deleted["name"]}); got.status != 403 || got.code != "enterprise_ip_not_allowed" {
		t.Fatalf("deleted for good from home: %d %v", got.status, got.body)
	}
	if got = call(direct, "POST", deletionPath+"/restore", home, nil, session.Token, map[string]any{}); got.status != 403 || got.code != "enterprise_ip_not_allowed" {
		t.Fatalf("restored from home: %d %v", got.status, got.body)
	}
	if got = call(direct, "POST", deletionPath+"/restore", office, nil, session.Token, map[string]any{}); got.status != 200 {
		t.Fatalf("restored from the office: %d %v", got.status, got.body)
	}

	// A public repository is read by anyone from anywhere; its writes are
	// still restricted.
	public := domain.VisibilityPublic
	if _, err = ids.UpdateRepositorySettings(ctx, owner.ID, repository.ID, app.RepositoryPatch{Visibility: &public}); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", session.Token} {
		if got = call(direct, "GET", repoPath, home, nil, token, nil); got.status != 200 {
			t.Fatalf("a public read from home (signed in %v): %d %v", token != "", got.status, got.body)
		}
	}
	if got = call(direct, "PUT", repoPath+"/branch-ids", home, nil, session.Token, map[string]any{}); got.status != 403 || got.code != "enterprise_ip_not_allowed" {
		t.Fatalf("a public repository's write from home %d %v", got.status, got.body)
	}
}
