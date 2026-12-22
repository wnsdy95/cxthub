package mcpserver

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/delivery/clientaddress"
	"github.com/wnsdy95/cxthub/backend/internal/serverruntime"
)

// The MCP server reads the same proxy settings as the API: an invalid one
// stops startup without being repeated, and the operator's probe is answered
// for either path.
func TestMCPReadsTheProxySettings(test *testing.T) {
	for name, value := range map[string]string{
		"CXT_POSTGRES_DSN": "", "CXT_AUTH": "dev", "CXT_PUBLIC_URL": "https://cxthub.example",
		"CXT_MEMORY_READ_REPOS": "", "CXT_CONVERSATION_ROOT_PUBLICATION": "false",
		"CXT_LEGACY_BYTE_RANGE_PUBLICATION": "false", "CXT_LEGACY_DERIVED_BYTE_PUBLICATION": "false",
		"CXT_MCP_USAGE_LOG_KEY": "", "CXT_TRUSTED_PROXY_HOPS": "2", "CXT_TRUSTED_PROXY_CIDRS": "",
	} {
		test.Setenv(name, value)
	}
	runtime, err := serverruntime.OpenMCP(test.Context(), "127.0.0.1:0", test.TempDir(), false)
	if err != nil {
		test.Fatal(err)
	}
	defer runtime.Close()
	short, secret, token := strings.Repeat("s", 31), strings.Repeat("w", 32), strings.Repeat("p", 32)

	test.Setenv("CXT_WEB_PROXY_SECRET", short)
	if _, err := Handler(runtime, "https://mcp.example.test"); err == nil || strings.Contains(err.Error(), short) || !strings.Contains(err.Error(), "CXT_WEB_PROXY_SECRET") {
		test.Fatalf("a short secret: %v", err)
	}

	test.Setenv("CXT_WEB_PROXY_SECRET", secret)
	test.Setenv("CXT_WEB_PROXY_HOPS", "3")
	test.Setenv("CXT_PROXY_PROBE_TOKEN", token)
	handler, err := Handler(runtime, "https://mcp.example.test")
	if err != nil {
		test.Fatal(err)
	}
	for _, check := range []struct{ name, forwarded, header, want string }{
		{"direct", "192.0.2.1, 203.0.113.5, 100.64.0.1", "", `"client_address":"203.0.113.5"`},
		{"web", "203.0.113.5, 198.51.100.20, 100.64.0.1", secret, `"client_address":"203.0.113.5"`},
		{"direct with a forged header", "192.0.2.1, 203.0.113.5, 100.64.0.1", short, `"client_address":""`},
	} {
		request := httptest.NewRequest("GET", "/mcp", nil)
		request.RemoteAddr = "10.0.0.2:443"
		request.Header.Set("X-Forwarded-For", check.forwarded)
		request.Header.Set(clientaddress.ProbeHeader, token)
		if check.header != "" {
			request.Header.Set(clientaddress.WebProxyHeader, check.header)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != 200 || !strings.Contains(response.Body.String(), check.want) {
			test.Errorf("%s: %d %s", check.name, response.Code, response.Body)
		}
	}
}
