//go:build postgres

package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 0183 stops, changing nothing, while a Basic or Pro subscription at the
// earlier prices is live, and otherwise lets billing put Pro on a space for
// any whole number of seats.
func TestPGBillingSeatsMigrationWaitsForEarlierSubscriptions(test *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	storage, err := NewPostgresStore(ctx, rootProjectionIsolatedDSN(test, ctx))
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(storage.Close)
	const bundle = "../../../../schemas/db/migrations"
	earlier := test.TempDir()
	entries, err := os.ReadDir(bundle)
	if err != nil {
		test.Fatal(err)
	}
	// pending counts the migrations from 0183 on, which the bundle applies
	// once 0183 may run: 0183 and every later one.
	pending := 0
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" {
			continue
		}
		if entry.Name() >= "0183" {
			pending++
			continue
		}
		raw, err := os.ReadFile(filepath.Join(bundle, entry.Name()))
		if err != nil {
			test.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(earlier, entry.Name()), raw, 0600); err != nil {
			test.Fatal(err)
		}
	}
	if n, err := storage.ApplyMigrations(ctx, earlier); err != nil || n != 182 {
		test.Fatal("migrate a fresh database to 0182", n, err)
	}
	_, namespace := rootPGRepo(test, ctx, storage)
	exec := func(statement string, arguments ...any) error {
		_, err := storage.pool.Exec(ctx, statement, arguments...)
		return err
	}
	subscribe := func(id, kind, subject, tier, status string, periodEnd, createdAt time.Time) {
		test.Helper()
		if err := exec(`INSERT INTO billing_subscriptions(provider,subscription_id,subject_kind,subject_id,created_by,plan_id,tier,billing_interval,quantity,status,current_period_end,promo,created_at,updated_at)
 VALUES('paypal',$1,$2,$3,'payer','P-EARLIER',$4,'monthly',1,$5,$6,false,$7,$7)`, id, kind, subject, tier, status, periodEnd, createdAt); err != nil {
			test.Fatal(err)
		}
	}
	now := time.Now().UTC()
	past, future := now.Add(-time.Hour), now.Add(30*24*time.Hour)
	// What does not hold 0183: an Enterprise subscription, a Pro one that
	// ended, and a checkout abandoned long ago.
	subscribe("I-ENTERPRISE", "enterprise", "enterprise-1", "enterprise", "ACTIVE", future, past)
	subscribe("I-ENDED", "namespace", namespace, "pro", "CANCELLED", past, past)
	subscribe("I-ABANDONED", "repository", "repository-1", "basic", "APPROVAL_PENDING", past, now.Add(-4*24*time.Hour))
	// A Pro plan an enterprise's Enterprise plan ended (0182), which PayPal
	// may still hold cancelled with time left, or even active.
	subscribe("I-COVERED", "namespace", "space-4", "pro", "CANCELLED", future, past)
	subscribe("I-COVERED-ACTIVE", "namespace", "space-5", "pro", "ACTIVE", future, past)
	if err := exec(`UPDATE billing_subscriptions SET ended_at=$1 WHERE subscription_id IN ('I-COVERED','I-COVERED-ACTIVE')`, past); err != nil {
		test.Fatal(err)
	}
	live := []struct{ id, kind, subject, tier, status string }{
		{"I-ACTIVE", "namespace", namespace, "pro", "ACTIVE"},
		{"I-BASIC", "repository", "repository-2", "basic", "SUSPENDED"},
		{"I-PAID", "namespace", "space-2", "pro", "CANCELLED"},
		{"I-PENDING", "namespace", "space-3", "pro", "APPROVAL_PENDING"},
	}
	for _, s := range live {
		subscribe(s.id, s.kind, s.subject, s.tier, s.status, future, now)
		if _, err := storage.ApplyPublicMigrations(ctx, bundle); err == nil || !strings.Contains(err.Error(), "end it before 0183") {
			test.Fatalf("0183 with %s %s %s: %v", s.tier, s.status, s.id, err)
		}
		// The earlier function is in place: Pro at 100 GiB only.
		if err := exec(`SELECT cxt_billing_put_policy($1,'pro',10737418240)`, namespace); err == nil {
			test.Fatalf("0183 changed the function while %s was live", s.id)
		}
		if err := exec(`UPDATE billing_subscriptions SET status='EXPIRED', current_period_end=$2 WHERE subscription_id=$1`, s.id, past); err != nil {
			test.Fatal(err)
		}
	}
	if n, err := storage.ApplyPublicMigrations(ctx, bundle); err != nil || n != pending {
		test.Fatal("apply 0183 and the later migrations once the earlier subscriptions ended", n, pending, err)
	}
	if err := storage.VerifyMigrations(ctx, bundle); err != nil {
		test.Fatal("the migrated database must pass startup verification", err)
	}
	for _, refused := range []string{`NULL,10737418240`, `NULL,NULL`, `'pro',NULL`, `'basic',10737418240`, `'pro',0`, `'pro',5368709120`, `'pro',107374182400+1`, `'pro',10737418240*1001`, `'enterprise_pool',10737418240`} {
		if err := exec(`SELECT cxt_billing_put_policy($1,`+refused+`)`, namespace); err == nil {
			test.Fatalf("billing put %s on a space", refused)
		}
	}
	for _, seats := range []int64{1, 3, 1000} {
		if err := exec(`SELECT cxt_billing_put_policy($1,'pro',$2)`, namespace, seats*10737418240); err != nil {
			test.Fatalf("Pro for %d seats: %v", seats, err)
		}
		var plan string
		var included int64
		if err := storage.pool.QueryRow(ctx, `SELECT plan, included_bytes FROM storage_accounts WHERE namespace_id=$1`, namespace).Scan(&plan, &included); err != nil || plan != "pro" || included != seats*10737418240 {
			test.Fatalf("Pro for %d seats: %q %d %v", seats, plan, included, err)
		}
	}
	if err := exec(`SELECT cxt_billing_put_policy($1,NULL,0)`, namespace); err != nil {
		test.Fatal("measurement only", err)
	}
}
