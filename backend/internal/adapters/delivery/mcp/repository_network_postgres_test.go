//go:build postgres

package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/delivery/clientaddress"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// A tool call on a repository of an enterprise whose IP allowlist leaves the
// caller's address out is refused with enterprise_ip_not_allowed and says
// why; inside the list, or on a public repository, it is answered. The MCP
// server determines the address under the same trusted-proxy rule as the
// API: a client cannot choose it with X-Forwarded-For.
func TestPGRepositoryNetworkMCP(t *testing.T) {
	dsn := os.Getenv("CXT_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable CXT_TEST_DSN")
	}
	ctx := systemTestContext()
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	if _, err = storage.ApplyMigrations(ctx, "../../../../../schemas/db/migrations"); err != nil {
		t.Fatal(err)
	}
	suffix := domain.NewID("")[:12]
	user := domain.User{ID: domain.NewID("u_"), Email: "mcp-ip-" + suffix + "@example.test", Name: "Reader", Username: "mcp-ip-" + suffix}
	identity := app.NewIdentityService(fixedVerifier{user: user}, storage)
	if _, _, err := identity.Login(ctx, "idp-token", "test"); err != nil {
		t.Fatal(err)
	}
	org, err := identity.CreateOrganization(ctx, user, "MCP Network", "mcp-network-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := identity.CreateOrganizationRepository(ctx, user, org.ID, "Sessions")
	if err != nil {
		t.Fatal(err)
	}
	e, err := identity.CreateEnterprise(ctx, user, "MCP Network", "mcp-network-ep-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	if err = identity.LinkEnterpriseOrganization(ctx, user.ID, e.ID, org.ID, true); err != nil {
		t.Fatal(err)
	}
	at := func(address string) context.Context {
		return inbound.WithClientAddress(systemTestContext(), netip.MustParseAddr(address))
	}
	if _, err = identity.ConfigureIPPolicy(at("203.0.113.5"), user.ID, e.ID, "", app.IPPolicyInput{Enabled: true, Entries: []domain.IPAllowlistEntry{{CIDR: "203.0.113.0/24"}, {CIDR: "2001:db8::/32"}}}); err != nil {
		t.Fatal(err)
	}
	repo := domain.Repo{ID: pageHash(9000), RepositoryID: repository.ID}
	server, err := NewServer(fakeContextBackend{repos: []domain.Repo{repo}}, identity, storage, "https://cxthub.test")
	if err != nil {
		t.Fatal(err)
	}
	server.SetAnchoredQueries(&sessionQueries{})
	call := func(ctx context.Context) error {
		raw, _ := json.Marshal(map[string]any{"repository": string(repo.ID)})
		_, err := server.runTool(ctx, user, "session_list", raw)
		return err
	}
	for _, address := range []string{"203.0.113.9", "2001:db8::1", "::ffff:203.0.113.9"} {
		if err := call(at(address)); err != nil {
			t.Fatalf("%s was refused: %v", address, err)
		}
	}
	for _, address := range []string{"192.0.2.1", "2001:db9::1", "::ffff:192.0.2.1"} {
		err := call(at(address))
		if err == nil || !strings.HasPrefix(err.Error(), "enterprise_ip_not_allowed: ") || !strings.Contains(err.Error(), netip.MustParseAddr(address).Unmap().String()) {
			t.Fatalf("%s: %v", address, err)
		}
	}
	if err := call(systemTestContext()); err == nil || !strings.HasPrefix(err.Error(), "enterprise_ip_not_allowed: ") {
		t.Fatalf("a call without an address: %v", err)
	}

	// The address comes from the trusted-proxy rule, through the server's
	// own middleware.
	resolvedWith := func(resolver clientaddress.Resolver, remote, webHeader string, forwarded ...string) context.Context {
		server.SetClientAddressResolver(resolver)
		var seen context.Context
		handler := server.withClientAddress(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r.Context() }))
		req := httptest.NewRequest("POST", "/mcp", nil)
		req.RemoteAddr = remote
		for _, value := range forwarded {
			req.Header.Add("X-Forwarded-For", value)
		}
		if webHeader != "" {
			req.Header.Set(clientaddress.WebProxyHeader, webHeader)
		}
		handler.ServeHTTP(httptest.NewRecorder(), req)
		return seen
	}
	resolved := func(resolver clientaddress.Resolver, remote string, forwarded ...string) context.Context {
		return resolvedWith(resolver, remote, "", forwarded...)
	}
	proxies, err := clientaddress.New(2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := call(resolved(clientaddress.Resolver{}, "192.0.2.1:5000", "203.0.113.9")); err == nil {
		t.Fatal("a direct client chose its address")
	}
	if err := call(resolved(proxies, "10.0.0.3:443", "203.0.113.9, 192.0.2.1, 100.64.0.1")); err == nil {
		t.Fatal("a client prepended an address before the proxies")
	}
	if err := call(resolved(proxies, "10.0.0.3:443", "203.0.113.9, 100.64.0.1")); err != nil {
		t.Fatalf("through the proxies: %v", err)
	}

	// Two paths: two proxies directly, three through the web's. A forged
	// header does not choose the larger count.
	webSecret := strings.Repeat("w", 32)
	twoPaths, err := proxies.WithWebProxy([]string{webSecret}, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		name, forwarded, header string
		allowed                 bool
	}{
		{"directly", "203.0.113.9, 100.64.0.1", "", true},
		{"through the web", "203.0.113.9, 198.51.100.20, 100.64.0.1", webSecret, true},
		{"prepending an address, directly", "203.0.113.9, 192.0.2.1, 100.64.0.1", "", false},
		{"prepending an address with a forged header", "203.0.113.9, 192.0.2.1, 100.64.0.1", strings.Repeat("x", 32), false},
	} {
		if err := call(resolvedWith(twoPaths, "10.0.0.3:443", check.header, check.forwarded)); (err == nil) != check.allowed {
			t.Fatalf("%s: %v", check.name, err)
		}
	}

	// A public repository is read from anywhere.
	public := domain.VisibilityPublic
	if _, err = identity.UpdateRepositorySettings(ctx, user.ID, repository.ID, app.RepositoryPatch{Visibility: &public}); err != nil {
		t.Fatal(err)
	}
	if err := call(at("192.0.2.1")); err != nil {
		t.Fatalf("a public repository from outside the list: %v", err)
	}
}
