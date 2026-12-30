// Command cxt-mcp serves remote read-only MCP and OAuth independently of cxtd.
// Both binaries use the same PostgreSQL database and public Vercel origin.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/mcpserver"
	"github.com/wnsdy95/cxthub/backend/internal/serverruntime"
	"github.com/wnsdy95/cxthub/backend/internal/telemetry"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: cxt-mcp serve [--addr :8908]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// serve starts error tracking once the environment file is read; all three calls do nothing unless
	// SENTRY_DSN is set.
	defer telemetry.Guard()
	err := serve(ctx, os.Args[2:])
	telemetry.CaptureException(err)
	telemetry.Flush()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cxt-mcp:", err)
		os.Exit(1)
	}
}

func serve(ctx context.Context, args []string) error {
	if err := serverruntime.LoadEnv(); err != nil {
		return err
	}
	telemetry.Init("cxt-mcp")
	addr := os.Getenv("CXT_MCP_ADDR")
	if addr == "" {
		addr = ":8908"
	}
	flags := flag.NewFlagSet("cxt-mcp serve", flag.ContinueOnError)
	flags.StringVar(&addr, "addr", addr, "HTTP bind address")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	// No FS fallback, including on loopback: API and MCP are separate processes
	// and must share transactional database state rather than a filesystem cache.
	if os.Getenv("CXT_POSTGRES_DSN") == "" {
		return fmt.Errorf("CXT_POSTGRES_DSN is required for the independent MCP server")
	}
	if os.Getenv("CXT_PUBLIC_URL") == "" {
		return fmt.Errorf("CXT_PUBLIC_URL must match the API's public frontend origin")
	}
	resourceOrigin := os.Getenv("CXT_MCP_PUBLIC_URL")
	if resourceOrigin == "" {
		resourceOrigin = os.Getenv("CXT_PUBLIC_URL")
	}
	resourceOrigin, err := serverruntime.PublicOrigin(addr, resourceOrigin)
	if err != nil {
		return fmt.Errorf("CXT_MCP_PUBLIC_URL: %w", err)
	}
	runtime, err := serverruntime.OpenMCP(ctx, addr, "", true)
	if err != nil {
		return err
	}
	defer runtime.Close()
	ctx = runtime.ProcessContext(ctx)
	// Every tool call on a repository reads the enterprise IP allowlists.
	missing, err := runtime.Identity.IPPolicyRightsMissing(ctx, false)
	if err != nil {
		return fmt.Errorf("check the IP allowlist rights: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the MCP server's database account lacks %s: run schemas/db/runtime_rights/0199.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0199)", strings.Join(missing, ", "))
	}
	if err := requireRestShareRights(ctx, runtime); err != nil {
		return err
	}
	handler, err := mcpserver.Handler(runtime, resourceOrigin)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "cxt-mcp: listening on %s (store=postgres, auth=%s)\n", addr, runtime.AuthMode)
	return serverruntime.Serve(ctx, addr, handler)
}

// requireRestShareRights refuses to start the MCP server while its database
// account may not read the table of migration 0217: every read of another
// person's session asks whether its author shows what is not pushed yet.
func requireRestShareRights(ctx context.Context, runtime *serverruntime.Runtime) error {
	missing, err := app.RestShareRightsMissing(ctx, runtime.Store, false)
	if err != nil {
		return fmt.Errorf("check the rights on who shows what is not pushed: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the MCP server's database account lacks %s: run schemas/db/runtime_rights/0217.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0217)", strings.Join(missing, ", "))
	}
	return nil
}
