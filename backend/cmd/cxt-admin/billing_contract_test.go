//go:build postgres

package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestBillingContractOptions(t *testing.T) {
	const until = "2027-12-31T00:00:00Z"
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"--enterprise", "group", "--reference", "C-1", "--until", until, "--actor", "operator"}, true},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--until", until, "--bundles", "6", "--storage-gib", "2048", "--actor", "operator", "--apply"}, true},
		{[]string{"--enterprise", "group", "--list"}, true},
		{[]string{"--renew", "contract-1", "--until", until, "--actor", "operator", "--apply"}, true},
		{[]string{"--renew", "contract-1", "--storage-gib", "0", "--actor", "operator"}, true},
		{[]string{"--invoice", "contract-1", "--reference", "INV-1", "--amount", "11400.00", "--issued", until, "--actor", "operator"}, true},
		{[]string{"--paid", "inv_1", "--actor", "operator", "--apply"}, true},
		{[]string{"--paid", "inv_1", "--at", until, "--actor", "operator"}, true},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--actor", "operator"}, false},
		{[]string{"--enterprise", "group", "--until", until, "--actor", "operator"}, false},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--until", until}, false},
		{[]string{"--enterprise", "group", "--list", "--apply"}, false},
		{[]string{"--enterprise", "group", "--list", "--reference", "C-1"}, false},
		{[]string{"--list"}, false},
		{[]string{"--renew", "contract-1", "--actor", "operator"}, false},
		{[]string{"--renew", "contract-1", "--invoice", "contract-1", "--actor", "operator"}, false},
		{[]string{"--invoice", "contract-1", "--reference", "INV-1", "--amount", "100", "--actor", "operator"}, false},
		{[]string{"--invoice", "contract-1", "--reference", "INV-1", "--amount", "100", "--issued", until, "--bundles", "5", "--actor", "operator"}, false},
		{[]string{"--paid", "inv_1", "--reference", "INV-1", "--actor", "operator"}, false},
		{[]string{"--renew", "contract-1", "--at", until, "--until", until, "--actor", "operator"}, false},
		{[]string{"--renew", "contract-1", "--amount", "1", "--until", until, "--actor", "operator"}, false},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--until", until, "--bundles", "-1", "--actor", "operator"}, false},
		{[]string{"--actor", "operator"}, false},
		{[]string{"--paid", "inv_1", "--actor", "operator", "extra"}, false},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--from", until, "--until", until, "--actor", "operator"}, true},
		{[]string{"--renew", "contract-1", "--from", until, "--until", until, "--actor", "operator"}, false},
		{[]string{"--end", "contract-1", "--actor", "operator", "--apply"}, true},
		{[]string{"--end", "contract-1", "--until", until, "--actor", "operator"}, false},
		{[]string{"--void", "inv_1", "--actor", "operator", "--apply"}, true},
		{[]string{"--void", "inv_1", "--at", until, "--actor", "operator"}, false},
		{[]string{"--void", "inv_1", "--paid", "inv_1", "--actor", "operator"}, false},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--until", until, "--bundles", "1000", "--actor", "operator"}, true},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--until", until, "--bundles", "1001", "--actor", "operator"}, false},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--until", until, "--storage-gib", "1048576", "--actor", "operator"}, true},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--until", until, "--storage-gib", "1048577", "--actor", "operator"}, false},
		{[]string{"--enterprise", "group", "--reference", "C-1", "--until", until, "--storage-gib", "9223372036854775807", "--actor", "operator"}, false},
	} {
		_, err := parseBillingContractOptions(tc.args, "")
		if (err == nil) != tc.ok {
			t.Errorf("%v: %v", tc.args, err)
		}
		if err != nil && !strings.Contains(err.Error(), "billing-contract") {
			t.Errorf("%v: error without the command's usage: %v", tc.args, err)
		}
	}
	if _, err := parseBillingContractOptions([]string{"-h"}, ""); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	o, err := parseBillingContractOptions([]string{"--renew", "contract-1", "--until", until, "--actor", "operator"}, "")
	if err != nil || o.storageSet || o.directory != "schemas/db/migrations" || o.apply {
		t.Fatalf("defaults %+v %v", o, err)
	}
}

func TestParseUSDCents(t *testing.T) {
	for amount, want := range map[string]int64{"11400": 1_140_000, "11400.00": 1_140_000, "1.05": 105, "1900.5": -1, "0": -1, "-5": -1, "1e3": -1, "1,900": -1, "01": -1, "": -1} {
		got, err := parseUSDCents(amount)
		if want < 0 {
			if err == nil {
				t.Errorf("%q read as %d", amount, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%q: %d %v, want %d", amount, got, err, want)
		}
	}
}

// The command records a contract only with --apply, lists it with its
// history, records an invoice, refuses what --apply would refuse already in
// the dry run, records the payment and a void, renews the term and ends it.
func TestBillingContractPGCommand(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("CXT_TEST_DSN"))
	if dsn == "" {
		t.Skip("CXT_TEST_DSN unset; requires a disposable local PostgreSQL fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	if _, err := storage.ApplyMigrations(ctx, "../../../schemas/db/migrations"); err != nil {
		t.Fatal(err)
	}
	ids := app.NewIdentityService(auth.NewDevVerifier(), storage)
	owner, _, err := ids.Login(ctx, "dev:"+domain.NewID("contract-")+"@example.test", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	enterprise, err := ids.CreateEnterprise(ctx, owner, "Command Group", "command-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	stamp := func(at time.Time) string { return at.Format(time.RFC3339) }
	run := func(o billingContractOptions) (billingContractAnswer, string, error) {
		t.Helper()
		return billingContract(ctx, storage, o, now)
	}
	record := billingContractOptions{enterprise: enterprise.Slug, reference: "C-7", until: stamp(now.AddDate(1, 0, 1)), actor: "test-operator"}
	answer, done, err := run(record)
	if err != nil || done != "recorded" || answer.Applied || answer.Contract == nil || answer.Subscription.Quantity != domain.BillingContractMinBundles {
		t.Fatalf("dry run %+v %q %v", answer, done, err)
	}
	if subs, err := storage.ListBillingSubscriptions(ctx, answer.Subject.Subject); err != nil || len(subs) != 0 {
		t.Fatalf("the dry run stored %+v %v", subs, err)
	}
	short := record
	short.until = stamp(now.AddDate(0, 11, 0))
	if _, _, err := run(short); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("the dry run of a term shorter than a year: %v", err)
	}
	record.apply = true
	answer, _, err = run(record)
	if err != nil || !answer.Applied {
		t.Fatalf("apply %+v %v", answer, err)
	}
	id := answer.Subscription.SubscriptionID
	record.apply, record.reference = false, "C-8"
	if _, _, err := run(record); err == nil {
		t.Fatal("the dry run of a second contract passed")
	}
	invoice := billingContractOptions{invoice: id, reference: "INV-7", amount: "11400.00", issued: stamp(now.Add(-time.Hour)), actor: "test-operator", apply: true}
	answer, _, err = run(invoice)
	if err != nil || answer.Invoice == nil || answer.Invoice.AmountCents != 1_140_000 || len(answer.Warnings) != 0 {
		t.Fatalf("invoice %+v %v", answer, err)
	}
	invoiceID := answer.Invoice.ID
	late := billingContractOptions{invoice: id, reference: "INV-8", amount: "100", issued: stamp(now.Add(-61 * 24 * time.Hour)), actor: "test-operator"}
	if answer, _, err = run(late); err != nil || len(answer.Warnings) != 1 {
		t.Fatalf("the dry run of an invoice already overdue %+v %v", answer, err)
	}
	for name, o := range map[string]billingContractOptions{
		"an unknown invoice": {paid: domain.NewID("inv_"), actor: "test-operator"},
		"paid in the future": {paid: invoiceID, at: stamp(now.Add(time.Hour)), actor: "test-operator"},
		"paid before issue":  {paid: invoiceID, at: stamp(now.Add(-48 * time.Hour)), actor: "test-operator"},
		"an unreadable --at": {paid: invoiceID, at: "yesterday", actor: "test-operator"},
	} {
		if _, _, err := run(o); err == nil {
			t.Fatalf("--paid of %s passed", name)
		}
	}
	if paid, done, err := run(billingContractOptions{paid: invoiceID, actor: "test-operator"}); err != nil || done != "paid" || paid.Invoice.PaidAt != nil {
		t.Fatalf("the dry run of a payment %+v %v", paid, err)
	}
	paid, _, err := run(billingContractOptions{paid: invoiceID, actor: "test-operator", apply: true})
	if err != nil || paid.Invoice == nil || paid.Invoice.PaidAt == nil {
		t.Fatalf("paid %+v %v", paid, err)
	}
	for name, o := range map[string]billingContractOptions{
		"paid again (dry run)": {paid: invoiceID, actor: "test-operator"},
		"paid again":           {paid: invoiceID, actor: "test-operator", apply: true},
		"voided once paid":     {void: invoiceID, actor: "test-operator", apply: true},
	} {
		if _, _, err := run(o); err == nil {
			t.Fatalf("%s passed", name)
		}
	}
	late.apply = true
	if answer, _, err = run(late); err != nil {
		t.Fatal(err)
	}
	if voided, done, err := run(billingContractOptions{void: answer.Invoice.ID, actor: "test-operator", apply: true}); err != nil || done != "voided" || voided.Invoice.VoidedAt == nil {
		t.Fatalf("voided %+v %v", voided, err)
	}
	renewed, done, err := run(billingContractOptions{renew: id, until: stamp(now.AddDate(2, 0, 0)), bundles: 6, actor: "test-operator", apply: true})
	if err != nil || done != "renewed" || renewed.Subscription.Quantity != 6 || renewed.Before.Bundles != 5 || renewed.After.Bundles != 6 {
		t.Fatalf("renew %+v %v", renewed, err)
	}
	if ended, done, err := run(billingContractOptions{end: id, actor: "test-operator", apply: true}); err != nil || done != "ended" || ended.Subscription.Status != domain.BillingCancelled {
		t.Fatalf("end %+v %v", ended, err)
	}
	listed, done, err := run(billingContractOptions{enterprise: enterprise.Slug, list: true})
	if err != nil || done != "" || len(listed.Contracts) != 1 || listed.Contracts[0].SubscriptionID != id || len(listed.Contracts[0].Events) != 7 || listed.People == nil {
		t.Fatalf("list %+v %v", listed, err)
	}
}
