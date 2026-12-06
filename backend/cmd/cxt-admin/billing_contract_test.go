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

// The command records a contract only with --apply, lists it, records an
// invoice and its payment, and renews the term.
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
	until := now.Add(365 * 24 * time.Hour).Format(time.RFC3339)
	record := billingContractOptions{enterprise: enterprise.Slug, reference: "C-7", until: until, actor: "test-operator"}
	answer, done, err := billingContract(ctx, storage, record, now)
	if err != nil || done != "recorded" || answer.Applied || answer.Contract == nil || answer.Subscription.Quantity != domain.BillingContractMinBundles {
		t.Fatalf("dry run %+v %q %v", answer, done, err)
	}
	if subs, err := storage.ListBillingSubscriptions(ctx, answer.Subject.Subject); err != nil || len(subs) != 0 {
		t.Fatalf("the dry run stored %+v %v", subs, err)
	}
	record.apply = true
	answer, _, err = billingContract(ctx, storage, record, now)
	if err != nil || !answer.Applied {
		t.Fatalf("apply %+v %v", answer, err)
	}
	id := answer.Subscription.SubscriptionID
	listed, done, err := billingContract(ctx, storage, billingContractOptions{enterprise: enterprise.Slug, list: true}, now)
	if err != nil || done != "" || len(listed.Contracts) != 1 || listed.Contracts[0].SubscriptionID != id || listed.People == nil || *listed.People != 0 {
		t.Fatalf("list %+v %v", listed, err)
	}
	invoice := billingContractOptions{invoice: id, reference: "INV-7", amount: "11400.00", issued: now.Add(-time.Hour).Format(time.RFC3339), actor: "test-operator", apply: true}
	answer, _, err = billingContract(ctx, storage, invoice, now)
	if err != nil || answer.Invoice == nil || answer.Invoice.AmountCents != 1_140_000 {
		t.Fatalf("invoice %+v %v", answer, err)
	}
	paid, _, err := billingContract(ctx, storage, billingContractOptions{paid: answer.Invoice.ID, actor: "test-operator", apply: true}, now)
	if err != nil || paid.Invoice == nil || paid.Invoice.PaidAt == nil {
		t.Fatalf("paid %+v %v", paid, err)
	}
	later := now.Add(2 * 365 * 24 * time.Hour).Format(time.RFC3339)
	renewed, done, err := billingContract(ctx, storage, billingContractOptions{renew: id, until: later, bundles: 6, actor: "test-operator", apply: true}, now)
	if err != nil || done != "renewed" || renewed.Subscription.Quantity != 6 {
		t.Fatalf("renew %+v %v", renewed, err)
	}
}
