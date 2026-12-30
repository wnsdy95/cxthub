//go:build postgres

// cxt-admin is an operator-only provisioning tool. It is not part of the client
// CLI or the MCP surface; access requires the deployment's database credential.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runMigrations(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "identity-keys" {
		return runIdentityKeys(os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "convert-root-docs" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runConvertRootDocs(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "publications" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runPublications(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "repo-address" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runRepoAddress(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "deletion" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runDeletion(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "billing-pause" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runBillingPause(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "account" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runAccount(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "billing-grant" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runBillingGrant(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "billing-trials" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runBillingTrials(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "billing-contract" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runBillingContract(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "document-storage-check" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runDocumentStorageCheck(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "document-move" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runDocumentMove(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "document-orphans" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runDocumentOrphans(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	if len(os.Args) > 1 && os.Args[1] == "export-anchored-session" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return runExportAnchoredSession(ctx, os.Args[2:], os.Stdout, os.Stderr)
	}
	ns := flag.String("namespace", "", "immutable namespace ID")
	policyFile := flag.String("policy", "", "JSON StoragePolicy file")
	operation := flag.String("operation", "", "stable idempotency ID; reuse when retrying")
	expected := flag.Int64("expect", -1, "expected policy revision")
	actor := flag.String("actor", "", "operator identity for audit")
	reason := flag.String("reason", "", "provisioning reason for audit")
	apply := flag.Bool("apply", false, "apply after reviewing the dry-run output")
	flag.Parse()
	if *policyFile == "" || domain.ValidateNamespaceID(*ns) != nil {
		return fmt.Errorf("namespace and policy file are required")
	}
	f, err := os.Open(*policyFile)
	if err != nil {
		return err
	}
	defer f.Close()
	var p domain.StoragePolicy
	dec := json.NewDecoder(io.LimitReader(f, 16<<10))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&p); err != nil {
		return err
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return fmt.Errorf("policy must be one JSON object")
	}
	if err = p.Validate(); err != nil {
		return err
	}
	dsn := os.Getenv("CXT_POSTGRES_DSN")
	if dsn == "" {
		return fmt.Errorf("CXT_POSTGRES_DSN is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		return fmt.Errorf("database connection failed")
	}
	defer st.Close()
	now := time.Now().UTC()
	before, err := st.ReadStorageUsage(ctx, *ns, now.Add(-time.Hour), now)
	if err != nil {
		return err
	}
	if *apply {
		if *operation == "" || *actor == "" || *reason == "" || *expected < 0 {
			return fmt.Errorf("apply requires operation, actor, reason, and expected revision")
		}
		if err = st.ConfigureStoragePolicy(ctx, *ns, *operation, *expected, p, *actor, *reason); err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Applied         bool                 `json:"applied"`
		Namespace       string               `json:"namespace"`
		CurrentRevision int64                `json:"previous_revision"`
		CurrentBytes    int64                `json:"current_bytes"`
		Policy          domain.StoragePolicy `json:"requested_policy"`
	}{*apply, *ns, before.PolicyRevision, before.CurrentBytes, p})
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
