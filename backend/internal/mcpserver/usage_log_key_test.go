package mcpserver

import (
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/serverruntime"
)

// The key of the usage line's caller pseudonym is optional, and a key that is
// set but too short stops startup without being named in the error.
func TestMCPReadsTheUsageLogKey(test *testing.T) {
	for name, value := range map[string]string{
		"CXT_POSTGRES_DSN": "", "CXT_AUTH": "dev", "CXT_PUBLIC_URL": "https://cxthub.example",
		"CXT_MEMORY_READ_REPOS": "", "CXT_CONVERSATION_ROOT_PUBLICATION": "false",
		"CXT_LEGACY_BYTE_RANGE_PUBLICATION": "false", "CXT_LEGACY_DERIVED_BYTE_PUBLICATION": "false",
	} {
		test.Setenv(name, value)
	}
	runtime, err := serverruntime.OpenMCP(test.Context(), "127.0.0.1:0", test.TempDir(), false)
	if err != nil {
		test.Fatal(err)
	}
	defer runtime.Close()
	short := strings.Repeat("s", 31)
	for value, works := range map[string]bool{"": true, strings.Repeat("k", 32): true, short: false} {
		test.Setenv("CXT_MCP_USAGE_LOG_KEY", value)
		handler, err := Handler(runtime, "https://mcp.example.test")
		if works != (err == nil && handler != nil) {
			test.Errorf("a key of %d characters: %v", len(value), err)
		}
		if err != nil && (strings.Contains(err.Error(), short) || !strings.Contains(err.Error(), "CXT_MCP_USAGE_LOG_KEY")) {
			test.Errorf("the error: %v", err)
		}
	}
}
