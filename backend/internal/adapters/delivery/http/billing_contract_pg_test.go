//go:build postgres

package http

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A custom contract: the operator records an enterprise's annual Enterprise
// plan paid by invoice (at least five bundles), which covers its
// organizations and refuses a checkout; records the invoices it sent by
// hand, due 30 days after they are issued; one unpaid 30 days past its due
// date freezes the enterprise's settings until it is paid, and nothing else.
// A renewal moves the term later and may agree on storage, which moves the
// operator's storage alert.
func TestPGBillingContract(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, token := f.login("contract-owner")
	enterprise, err := f.ids.CreateEnterprise(f.ctx, owner, "Contract Group", "contract-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	org, orgSubject := f.organization(owner, "Contract Org")
	if err := f.ids.LinkEnterpriseOrganization(f.ctx, owner.ID, enterprise.ID, org.ID, true); err != nil {
		t.Fatal(err)
	}
	subject := enterpriseOf(enterprise.ID)
	now := time.Now().UTC()
	year := now.Add(365 * 24 * time.Hour)
	valid := app.BillingContractInput{Subject: subject, Reference: "C-2026/001", Until: year, Actor: "test-operator"}
	for name, in := range map[string]app.BillingContractInput{
		"an organization":           {Subject: orgSubject, Reference: "C-1", Until: year, Actor: "test-operator"},
		"no reference":              {Subject: subject, Until: year, Actor: "test-operator"},
		"a reference with a space":  {Subject: subject, Reference: "C 1", Until: year, Actor: "test-operator"},
		"a term that has ended":     {Subject: subject, Reference: "C-1", Until: now.Add(-time.Hour), Actor: "test-operator"},
		"a term past three years":   {Subject: subject, Reference: "C-1", Until: now.Add(4 * 366 * 24 * time.Hour), Actor: "test-operator"},
		"negative agreed storage":   {Subject: subject, Reference: "C-1", Until: year, StorageBytes: -1, Actor: "test-operator"},
		"no operator":               {Subject: subject, Reference: "C-1", Until: year},
		"more bundles than allowed": {Subject: subject, Reference: "C-1", Until: year, Bundles: 101, Actor: "test-operator"},
	} {
		if _, _, err := app.RecordBillingContract(f.ctx, f.st, in, now); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("a contract for %s: %v", name, err)
		}
	}
	sub, contract, err := app.RecordBillingContract(f.ctx, f.st, valid, now)
	if err != nil {
		t.Fatal(err)
	}
	if sub.Provider != domain.BillingProviderOperator || sub.PlanID != domain.BillingPlanContract || sub.Interval != domain.BillingAnnual || sub.Tier != domain.BillingTierEnterprise ||
		sub.Quantity != domain.BillingContractMinBundles || sub.CurrentPeriodEnd == nil || contract.SubscriptionID != sub.SubscriptionID {
		t.Fatalf("contract %+v %+v", sub, contract)
	}
	if _, _, err := app.RecordBillingContract(f.ctx, f.st, valid, now); !errors.Is(err, domain.ErrSubscriptionExists) {
		t.Fatalf("a second contract: %v", err)
	}
	if status, out := f.checkout(token, subject, "enterprise", "annual", 5); status != http.StatusConflict || errorCode(out) != "subscription_exists" {
		t.Fatalf("checkout over a contract: %d %v", status, out)
	}
	s := f.mustSpace(token, subject)
	if s.Entitlement.Tier != domain.BillingTierEnterprise || s.Subscription == nil || s.Subscription.SubscriptionID != sub.SubscriptionID ||
		s.Contract == nil || s.Contract.Reference != "C-2026/001" || len(s.Contract.Unpaid) != 0 || !s.EnterpriseSettings.Open {
		t.Fatalf("contract overview %+v %+v %+v", s, s.Contract, s.EnterpriseSettings)
	}
	if covered := f.mustSpace(token, orgSubject); covered.CoveredBy != domain.BillingTierEnterprise {
		t.Fatalf("the organization of a contract %+v", covered)
	}

	// Invoices are recorded once they are issued, once each, and are due 30
	// days later.
	invoice := app.BillingInvoiceInput{SubscriptionID: sub.SubscriptionID, Reference: "INV-1", AmountCents: 1_140_000, IssuedAt: now.Add(-45 * 24 * time.Hour), Actor: "test-operator"}
	for name, bad := range map[string]app.BillingInvoiceInput{
		"issued tomorrow": {SubscriptionID: sub.SubscriptionID, Reference: "INV-0", AmountCents: 100, IssuedAt: now.Add(24 * time.Hour), Actor: "test-operator"},
		"of no amount":    {SubscriptionID: sub.SubscriptionID, Reference: "INV-0", IssuedAt: now, Actor: "test-operator"},
		"of no contract":  {SubscriptionID: "contract-none", Reference: "INV-0", AmountCents: 100, IssuedAt: now, Actor: "test-operator"},
	} {
		if _, err := app.RecordBillingInvoice(f.ctx, f.st, bad, now); err == nil {
			t.Fatalf("an invoice %s was recorded", name)
		}
	}
	pastDue, err := app.RecordBillingInvoice(f.ctx, f.st, invoice, now)
	if err != nil {
		t.Fatal(err)
	}
	if !pastDue.DueAt.Equal(pastDue.IssuedAt.Add(30*24*time.Hour)) || pastDue.PaidAt != nil {
		t.Fatalf("invoice %+v", pastDue)
	}
	if _, err := app.RecordBillingInvoice(f.ctx, f.st, invoice, now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the same invoice twice: %v", err)
	}
	// Past due, not yet 30 days past: the settings stay open.
	if err := f.billing.RequireEnterpriseSettings(f.ctx, enterprise.ID); err != nil {
		t.Fatalf("settings with an invoice 15 days past due: %v", err)
	}
	if s := f.mustSpace(token, subject); len(s.Contract.Unpaid) != 1 || !s.Contract.Unpaid[0].PastDue || s.Contract.Unpaid[0].Overdue || !s.EnterpriseSettings.Open {
		t.Fatalf("an invoice past due %+v %+v", s.Contract, s.EnterpriseSettings)
	}
	// 30 days past due: the settings freeze; sign-ins and the plan stay.
	invoice.Reference, invoice.IssuedAt = "INV-2", now.Add(-61*24*time.Hour)
	overdue, err := app.RecordBillingInvoice(f.ctx, f.st, invoice, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, enterprise.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("settings with an invoice 31 days past due: %v", err)
	}
	s = f.mustSpace(token, subject)
	if s.EnterpriseSettings.Open || s.EnterpriseSettings.Reason != "invoice_overdue" || s.Entitlement.Tier != domain.BillingTierEnterprise || len(s.Contract.Unpaid) != 2 {
		t.Fatalf("an overdue invoice %+v %+v", s.EnterpriseSettings, s.Contract)
	}
	if covered := f.mustSpace(token, orgSubject); covered.CoveredBy != domain.BillingTierEnterprise {
		t.Fatalf("an overdue invoice ended the organization's plan %+v", covered)
	}
	if _, err := app.PayBillingInvoice(f.ctx, f.st, overdue.ID, overdue.IssuedAt.Add(-time.Hour), "test-operator", now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("paid before it was issued: %v", err)
	}
	if _, err := app.PayBillingInvoice(f.ctx, f.st, overdue.ID, now.Add(time.Hour), "test-operator", now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("paid in the future: %v", err)
	}
	paid, err := app.PayBillingInvoice(f.ctx, f.st, overdue.ID, now, "test-operator", now)
	if err != nil || paid.PaidAt == nil || paid.PaidRecordedBy != "test-operator" {
		t.Fatalf("paid %+v %v", paid, err)
	}
	if _, err := app.PayBillingInvoice(f.ctx, f.st, overdue.ID, now, "test-operator", now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("paid twice: %v", err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, enterprise.ID); err != nil {
		t.Fatalf("settings once the overdue invoice is paid: %v", err)
	}

	// A renewal moves the term later, and may change the bundles and agree
	// on storage, which moves the operator's alert.
	if _, _, err := app.RenewBillingContract(f.ctx, f.st, app.BillingContractRenewal{SubscriptionID: sub.SubscriptionID, Until: year.Add(-24 * time.Hour), Actor: "test-operator"}, now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a renewal that ends the term earlier: %v", err)
	}
	agreed := 4096 * domain.GiB
	renewed, renewedContract, err := app.RenewBillingContract(f.ctx, f.st, app.BillingContractRenewal{SubscriptionID: sub.SubscriptionID, Until: year.Add(365 * 24 * time.Hour), Bundles: 7, StorageBytes: &agreed, Actor: "test-operator"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Quantity != 7 || renewed.CurrentPeriodEnd == nil || !renewed.CurrentPeriodEnd.After(year) || renewedContract.StorageBytes != agreed || renewedContract.Reference != "C-2026/001" {
		t.Fatalf("renewed %+v %+v", renewed, renewedContract)
	}
	if _, err := f.db.Exec(f.ctx, `SELECT cxt_storage_apply($1,'blob:contract-alert',$2,'test')`, org.NamespaceID, 3000*domain.GiB); err != nil {
		t.Fatal(err)
	}
	alertFor := func() (int64, bool) {
		alerts, err := f.st.BillingOperatorAlerts(f.ctx, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range alerts {
			if a.Subject == subject {
				return a.AlertBytes, true
			}
		}
		return 0, false
	}
	if at, alerted := alertFor(); alerted {
		t.Fatalf("an enterprise within its agreed storage was alerted at %d", at)
	}
	none := int64(0)
	if _, _, err := app.RenewBillingContract(f.ctx, f.st, app.BillingContractRenewal{SubscriptionID: sub.SubscriptionID, StorageBytes: &none, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if at, alerted := alertFor(); !alerted || at != 7*domain.EnterpriseAlertBytesPerBundle {
		t.Fatalf("without agreed storage the alert is the bundles': %d %v", at, alerted)
	}

	// A contract whose term has ended is not renewed: a new one is recorded.
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET current_period_end=now()-interval '1 minute' WHERE subscription_id=$1`, sub.SubscriptionID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := app.RenewBillingContract(f.ctx, f.st, app.BillingContractRenewal{SubscriptionID: sub.SubscriptionID, Until: year.Add(400 * 24 * time.Hour), Actor: "test-operator"}, time.Now().UTC()); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an ended contract renewed: %v", err)
	}
}
