//go:build postgres

package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// runtimeStorageRights are the rights the server's runtime account holds on
// the storage tables in production (read from the schema of 2026-12-02): it
// may change only what is measured, never a policy.
var runtimeStorageRights = []string{
	"GRANT INSERT (namespace_id) ON storage_accounts TO %s",
	"GRANT UPDATE (reconciled_at, reconcile_after, current_bytes, changed_at, last_tx, tx_start_bytes, tx_reconcile) ON storage_accounts TO %s",
	"GRANT INSERT, UPDATE, DELETE ON storage_usage_objects TO %s",
	"GRANT INSERT (namespace_id, delta_bytes, bytes_after, included_bytes, payg, plan, reason, object_key, occurred_at) ON storage_usage_ledger TO %s",
	"GRANT USAGE ON SEQUENCE storage_usage_ledger_seq_seq TO %s",
	// What the rights scripts of 0161 to 0173 give an account that writes
	// repos, on the tables billing writes.
	"GRANT INSERT ON repos TO %s",
	"GRANT INSERT, UPDATE ON billing_subscriptions, billing_state TO %s",
	"GRANT INSERT, UPDATE, DELETE ON billing_events TO %s",
}

// Billing puts its policies on spaces as the server's runtime account, which
// may not write a policy itself: through cxt_billing_put_policy, once
// runtime_rights/0175.sql gave it the function (0183 replaced its body and
// kept that right). The function takes only billing's own policies, Pro at
// 10 GiB for each of 1 to 1,000 seats, and leaves an operator's plan alone.
func TestPGBillingPoliciesAsTheRuntimeAccount(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	dsn := collaborationDSN(t)
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close) // after the cleanup of the role below

	role := domain.NewID("cxt_runtime_test_")
	quoted := pgx.Identifier{role}.Sanitize()
	if _, err := db.Exec(ctx, "CREATE ROLE "+quoted+" NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, drop := range []string{"DROP OWNED BY ", "DROP ROLE "} {
			if _, err := db.Exec(ctx, drop+quoted); err != nil {
				t.Errorf("%s%s: %v", drop, quoted, err)
			}
		}
	})
	for _, grant := range append([]string{"GRANT USAGE ON SCHEMA public TO %s", "GRANT SELECT ON ALL TABLES IN SCHEMA public TO %s"}, runtimeStorageRights...) {
		if _, err := db.Exec(ctx, strings.ReplaceAll(grant, "%s", quoted)); err != nil {
			t.Fatalf("%s: %v", grant, err)
		}
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	runtime, err := store.NewPostgresStore(ctx, dsn+separator+"role="+role)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	owner, _ := billingStoreUser(t, ids, "runtime-owner")
	org, err := ids.CreateOrganization(ctx, owner, "Runtime Org", "runtime-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	operated, err := ids.CreateOrganization(ctx, owner, "Runtime Team", "runtime-team-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ConfigureStoragePolicy(ctx, operated.NamespaceID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 5 * domain.GiB}, "test-operator", "team contract"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, ns := range []string{org.NamespaceID, operated.NamespaceID} {
		pro := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: namespaceSubject(ns), CreatedBy: owner.ID, PlanID: "P-TEST",
			Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Quantity: 3, Status: domain.BillingActive, ActivatedAt: &now}
		if _, err := st.SaveBillingSubscription(ctx, pro); err != nil {
			t.Fatal(err)
		}
	}
	subject := namespaceSubject(org.NamespaceID)
	plan := func(ns string) domain.StoragePolicy {
		t.Helper()
		usage, err := st.ReadStorageUsage(ctx, ns, time.Now().Add(-time.Hour), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return usage.Policy
	}

	// The runtime account may not write a policy, and before the rights
	// script may not call the function either.
	if _, err := runtime.ApplyBillingPolicies(ctx, &subject, now); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("billing before the rights script: %v", err)
	}
	conn, err := pgxpool.New(ctx, dsn+separator+"role="+role)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(ctx, `UPDATE storage_accounts SET plan='pro', included_bytes=107374182400 WHERE namespace_id=$1`, org.NamespaceID); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("the runtime account wrote a policy: %v", err)
	}

	script, err := os.ReadFile("../../../schemas/db/runtime_rights/0175.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, string(script)); err != nil {
		t.Fatal(err)
	}
	if changed, err := runtime.ApplyBillingPolicies(ctx, &subject, now); err != nil || changed != 1 {
		t.Fatalf("billing as the runtime account: %d %v", changed, err)
	}
	if p := plan(org.NamespaceID); p.Plan != "pro" || p.IncludedBytes != 30*domain.GiB {
		t.Fatalf("organization on Pro %+v", p)
	}
	if changed, err := runtime.ApplyBillingPolicies(ctx, &subject, now); err != nil || changed != 0 {
		t.Fatalf("a second pass: %d %v", changed, err)
	}
	// An operator's plan stays, whatever the subscription.
	operatedSubject := namespaceSubject(operated.NamespaceID)
	if changed, err := runtime.ApplyBillingPolicies(ctx, &operatedSubject, now); err != nil || changed != 0 {
		t.Fatalf("billing over an operator's plan: %d %v", changed, err)
	}
	if p := plan(operated.NamespaceID); p.Plan != "team" {
		t.Fatalf("operator's plan %+v", p)
	}
	// The function takes billing's own policies only.
	for _, bad := range []struct {
		plan     any
		included int64
	}{{"team", 5 * domain.GiB}, {"pro", 15 * domain.GiB}, {"pro", 0}, {"pro", 1001 * 10 * domain.GiB}, {"basic", 10 * domain.GiB},
		{nil, domain.GiB}, {nil, 100 * domain.GiB}, {"enterprise", 50 * domain.GiB}} {
		var changed bool
		err := conn.QueryRow(ctx, `SELECT cxt_billing_put_policy($1, $2, $3)`, org.NamespaceID, bad.plan, bad.included).Scan(&changed)
		if err == nil || !strings.Contains(err.Error(), "no such storage policy") {
			t.Fatalf("policy %v %d: %v", bad.plan, bad.included, err)
		}
	}
	var changed bool
	if err := conn.QueryRow(ctx, `SELECT cxt_billing_put_policy($1, NULL, 0)`, "ns_missing_"+domain.NewID("")[:6]).Scan(&changed); err == nil || !strings.Contains(err.Error(), "no such space") {
		t.Fatalf("a policy for no space: %v", err)
	}
	// The change is in the ledger.
	usage, err := st.ReadStorageUsage(ctx, org.NamespaceID, time.Now().Add(-time.Hour), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	billed := 0
	for _, e := range usage.Entries {
		if e.Reason == "policy.billing" {
			billed++
		}
	}
	if billed != 1 {
		t.Fatalf("ledger records %d billing changes, want 1", billed)
	}
}
