package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/serverruntime"
)

func TestMCPNeverFallsBackToFilesystem(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("CXT_ENV_FILE", os.DevNull)
	t.Setenv("CXT_POSTGRES_DSN", "")
	t.Setenv("CXT_AUTH", "dev")
	t.Setenv("CXT_PUBLIC_URL", "http://localhost:5173")
	t.Setenv("CXT_DATA", filepath.Join(dir, "must-not-create"))
	err := serve(context.Background(), []string{"--addr", "127.0.0.1:8908"})
	if err == nil || !strings.Contains(err.Error(), "CXT_POSTGRES_DSN") {
		t.Fatalf("missing DSN: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("MCP touched the filesystem: %v, %v", entries, err)
	}
}

func TestInvalidMCPPublicOriginFailsBeforeDatabaseConnection(t *testing.T) {
	t.Setenv("CXT_ENV_FILE", os.DevNull)
	t.Setenv("CXT_POSTGRES_DSN", "invalid-database-sentinel")
	t.Setenv("CXT_PUBLIC_URL", "https://cxthub.io")
	for _, origin := range []string{"http://mcp.cxthub.io", "https://mcp.cxthub.io/mcp", "https://user:secret@mcp.cxthub.io"} {
		t.Setenv("CXT_MCP_PUBLIC_URL", origin)
		err := serve(context.Background(), []string{"--addr", ":8908"})
		if err == nil || !strings.Contains(err.Error(), "CXT_MCP_PUBLIC_URL") {
			t.Fatalf("invalid resource origin did not fail first: %v", err)
		}
	}
}

type restShareRights struct {
	store.Store
	missing []string
}

func (r restShareRights) RestShareRightsMissing(_ context.Context, write bool) ([]string, error) {
	if write {
		return nil, nil
	}
	return r.missing, nil
}

// The MCP server has no service that writes: it asks its store. It refuses to
// start while its account may not read who shows what is not pushed.
func TestMCPRefusesToStartWithoutTheRestShareRights(t *testing.T) {
	err := requireRestShareRights(t.Context(), &serverruntime.Runtime{Store: restShareRights{missing: []string{"SELECT on rest_shares"}}})
	if err == nil || !strings.Contains(err.Error(), "SELECT on rest_shares") || !strings.Contains(err.Error(), "runtime_rights/0217.sql") {
		t.Fatalf("missing rights: %v", err)
	}
	if err := requireRestShareRights(t.Context(), &serverruntime.Runtime{Store: restShareRights{}}); err != nil {
		t.Fatalf("every right: %v", err)
	}
}
