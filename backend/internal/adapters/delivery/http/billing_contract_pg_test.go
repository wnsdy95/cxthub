//go:build postgres

package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// contractFixture is an enterprise with one organization, for contracts.
type contractFixture struct {
	*billingPG
	owner      domain.User
	token      string
	enterprise domain.Enterprise
	subject    domain.BillingSubject
	org        domain.Organization
	orgSubject domain.BillingSubject
}

func newContractFixture(t *testing.T) contractFixture {
	t.Helper()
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
	return contractFixture{billingPG: f, owner: owner, token: token, enterprise: enterprise, subject: enterpriseOf(enterprise.ID), org: org, orgSubject: orgSubject}
}

func (f contractFixture) record(t *testing.T, reference string, now time.Time) app.BillingContractPlan {
	t.Helper()
	plan, err := app.RecordBillingContract(f.ctx, f.st, app.BillingContractInput{Subject: f.subject, Reference: reference, Until: now.AddDate(1, 0, 0), Actor: "operator-a"}, now)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func (f contractFixture) actions(t *testing.T, id string) []string {
	t.Helper()
	events, err := f.st.ListBillingContractEvents(f.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Action+":"+e.Actor)
	}
	return out
}

func (f contractFixture) audited(t *testing.T) map[string]int {
	t.Helper()
	events, err := f.st.ListEnterpriseAudit(f.ctx, f.enterprise.ID, 500)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, e := range events {
		if strings.HasPrefix(e.Action, "enterprise.contract.") && strings.HasPrefix(e.ActorID, "operator:") {
			out[e.Action]++
		}
	}
	return out
}

// A custom contract: the operator records an enterprise's annual Enterprise
// plan paid by invoice (5 to 1000 bundles, at least twelve months), which
// covers its organizations and refuses a checkout; records the invoices it
// sent by hand, due 30 days after they are issued; one owed 30 days past its
// due date freezes the enterprise's settings until it is paid or voided, and
// nothing else. Every change is in the contract's history and the
// enterprise's audit log.
func TestPGBillingContract(t *testing.T) {
	f := newContractFixture(t)
	now := time.Now().UTC()
	year := now.AddDate(1, 0, 0)
	for name, in := range map[string]app.BillingContractInput{
		"an organization":             {Subject: f.orgSubject, Reference: "C-1", Until: year, Actor: "operator-a"},
		"no reference":                {Subject: f.subject, Until: year, Actor: "operator-a"},
		"a reference with a space":    {Subject: f.subject, Reference: "C 1", Until: year, Actor: "operator-a"},
		"a term shorter than a year":  {Subject: f.subject, Reference: "C-1", Until: year.Add(-24 * time.Hour), Actor: "operator-a"},
		"a term that began too early": {Subject: f.subject, Reference: "C-1", From: now.Add(-40 * 24 * time.Hour), Until: year, Actor: "operator-a"},
		"a term that begins later":    {Subject: f.subject, Reference: "C-1", From: now.Add(time.Hour), Until: year.Add(time.Hour), Actor: "operator-a"},
		"a term past three years":     {Subject: f.subject, Reference: "C-1", Until: now.Add(4 * 366 * 24 * time.Hour), Actor: "operator-a"},
		"negative agreed storage":     {Subject: f.subject, Reference: "C-1", Until: year, StorageBytes: -1, Actor: "operator-a"},
		"no operator":                 {Subject: f.subject, Reference: "C-1", Until: year},
		"more than 1000 bundles":      {Subject: f.subject, Reference: "C-1", Until: year, Bundles: 1001, Actor: "operator-a"},
	} {
		if _, err := app.RecordBillingContract(f.ctx, f.st, in, now); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("a contract with %s: %v", name, err)
		}
	}
	// A term that began 20 days ago lasts twelve months from then; past
	// PayPal's 100 bundles a contract may hold up to 1000.
	began := now.Add(-20 * 24 * time.Hour)
	plan, err := app.RecordBillingContract(f.ctx, f.st, app.BillingContractInput{Subject: f.subject, Reference: "C-2026/001", From: began, Until: began.AddDate(1, 0, 0), Bundles: 150, Actor: "operator-a"}, now)
	if err != nil {
		t.Fatal(err)
	}
	sub, contract := plan.Subscription, plan.Contract
	if sub.Provider != domain.BillingProviderOperator || sub.PlanID != domain.BillingPlanContract || sub.Interval != domain.BillingAnnual || sub.Tier != domain.BillingTierEnterprise ||
		sub.Quantity != 150 || sub.CurrentPeriodEnd == nil || !contract.TermStart.Equal(began.UTC()) {
		t.Fatalf("contract %+v %+v", sub, contract)
	}
	if _, err := app.RecordBillingContract(f.ctx, f.st, app.BillingContractInput{Subject: f.subject, Reference: "C-2", Until: year, Actor: "operator-a"}, now); !errors.Is(err, domain.ErrSubscriptionExists) {
		t.Fatalf("a second contract: %v", err)
	}
	if status, out := f.checkout(f.token, f.subject, "enterprise", "annual", 5); status != http.StatusConflict || errorCode(out) != "subscription_exists" {
		t.Fatalf("checkout over a contract: %d %v", status, out)
	}
	if _, err := app.RevokeBillingGrant(f.ctx, f.st, sub.SubscriptionID, now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("billing-grant --revoke of a contract: %v", err)
	}
	s := f.mustSpace(f.token, f.subject)
	if s.Entitlement.Tier != domain.BillingTierEnterprise || s.Subscription == nil || s.Subscription.SubscriptionID != sub.SubscriptionID ||
		s.Contract == nil || s.Contract.Reference != "C-2026/001" || len(s.Invoices) != 0 || !s.EnterpriseSettings.Open {
		t.Fatalf("contract overview %+v %+v %+v", s, s.Contract, s.EnterpriseSettings)
	}
	if covered := f.mustSpace(f.token, f.orgSubject); covered.CoveredBy != domain.BillingTierEnterprise {
		t.Fatalf("the organization of a contract %+v", covered)
	}

	// Invoices are recorded once they are issued, once each, and are due 30
	// days later; one that is already past due is recorded with a warning.
	invoice := app.BillingInvoiceInput{SubscriptionID: sub.SubscriptionID, Reference: "INV-1", AmountCents: 1_140_000, IssuedAt: now.Add(-45 * 24 * time.Hour), Actor: "operator-b"}
	for name, bad := range map[string]app.BillingInvoiceInput{
		"issued tomorrow":             {SubscriptionID: sub.SubscriptionID, Reference: "INV-0", AmountCents: 100, IssuedAt: now.Add(24 * time.Hour), Actor: "operator-b"},
		"issued long before the term": {SubscriptionID: sub.SubscriptionID, Reference: "INV-0", AmountCents: 100, IssuedAt: began.AddDate(-1, 0, -2), Actor: "operator-b"},
		"of no amount":                {SubscriptionID: sub.SubscriptionID, Reference: "INV-0", IssuedAt: now, Actor: "operator-b"},
		"of no contract":              {SubscriptionID: "contract-none", Reference: "INV-0", AmountCents: 100, IssuedAt: now, Actor: "operator-b"},
	} {
		if _, err := app.RecordBillingInvoice(f.ctx, f.st, bad, now); err == nil {
			t.Fatalf("an invoice %s was recorded", name)
		}
	}
	pastDue, err := app.RecordBillingInvoice(f.ctx, f.st, invoice, now)
	if err != nil {
		t.Fatal(err)
	}
	if !pastDue.Invoice.DueAt.Equal(pastDue.Invoice.IssuedAt.Add(30*24*time.Hour)) || len(pastDue.Warnings) != 1 || !strings.Contains(pastDue.Warnings[0], "past its due date") {
		t.Fatalf("invoice %+v", pastDue)
	}
	if _, err := app.RecordBillingInvoice(f.ctx, f.st, invoice, now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the same invoice twice: %v", err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, f.enterprise.ID); err != nil {
		t.Fatalf("settings with an invoice 15 days past due: %v", err)
	}
	if s := f.mustSpace(f.token, f.subject); len(s.Invoices) != 1 || !s.Invoices[0].PastDue || s.Invoices[0].Overdue || s.Invoices[0].Contract != "C-2026/001" || !s.EnterpriseSettings.Open {
		t.Fatalf("an invoice past due %+v %+v", s.Invoices, s.EnterpriseSettings)
	}
	// 30 days past due: the settings freeze; sign-ins and the plan stay.
	invoice.Reference, invoice.IssuedAt = "INV-2", now.Add(-61*24*time.Hour)
	overdue, err := app.RecordBillingInvoice(f.ctx, f.st, invoice, now)
	if err != nil || len(overdue.Warnings) != 1 || !strings.Contains(overdue.Warnings[0], "freezes") {
		t.Fatalf("an invoice recorded overdue %+v %v", overdue, err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, f.enterprise.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("settings with an invoice 31 days past due: %v", err)
	}
	s = f.mustSpace(f.token, f.subject)
	if s.EnterpriseSettings.Open || s.EnterpriseSettings.Reason != "invoice_overdue" || s.Entitlement.Tier != domain.BillingTierEnterprise || len(s.Invoices) != 2 {
		t.Fatalf("an overdue invoice %+v %+v", s.EnterpriseSettings, s.Invoices)
	}
	if covered := f.mustSpace(f.token, f.orgSubject); covered.CoveredBy != domain.BillingTierEnterprise {
		t.Fatalf("an overdue invoice ended the organization's plan %+v", covered)
	}
	for name, at := range map[string]time.Time{"before it was issued": overdue.Invoice.IssuedAt.Add(-time.Hour), "in the future": now.Add(time.Hour)} {
		if _, err := app.PayBillingInvoice(f.ctx, f.st, overdue.Invoice.ID, at, "operator-b", now); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("paid %s: %v", name, err)
		}
	}
	paid, err := app.PayBillingInvoice(f.ctx, f.st, overdue.Invoice.ID, now, "operator-b", now)
	if err != nil || paid.PaidAt == nil || paid.PaidRecordedBy != "operator-b" {
		t.Fatalf("paid %+v %v", paid, err)
	}
	for name, err := range map[string]error{
		"paid twice": func() error {
			_, err := app.PayBillingInvoice(f.ctx, f.st, overdue.Invoice.ID, now, "operator-b", now)
			return err
		}(),
		"voided after paid": func() error {
			_, err := app.VoidBillingInvoice(f.ctx, f.st, overdue.Invoice.ID, "operator-b", now)
			return err
		}(),
		"an unknown invoice": func() error {
			_, err := app.PayBillingInvoice(f.ctx, f.st, domain.NewID("inv_"), now, "operator-b", now)
			return err
		}(),
	} {
		if err == nil {
			t.Fatalf("%s was recorded", name)
		}
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, f.enterprise.ID); err != nil {
		t.Fatalf("settings once the overdue invoice is paid: %v", err)
	}
	// A voided invoice is owed no more: it neither shows nor freezes.
	invoice.Reference = "INV-3"
	sentInError, err := app.RecordBillingInvoice(f.ctx, f.st, invoice, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, f.enterprise.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("settings with a second overdue invoice: %v", err)
	}
	if _, err := app.VoidBillingInvoice(f.ctx, f.st, sentInError.Invoice.ID, "operator-c", now); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, f.enterprise.ID); err != nil {
		t.Fatalf("settings once the overdue invoice is voided: %v", err)
	}
	if s := f.mustSpace(f.token, f.subject); len(s.Invoices) != 1 || s.Invoices[0].Reference != "INV-1" {
		t.Fatalf("invoices after a payment and a void %+v", s.Invoices)
	}

	// A renewal just before the end moves the term later, may change the
	// bundles and agree on storage, which moves the operator's alert.
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET current_period_end=now()+interval '1 minute' WHERE subscription_id=$1`, sub.SubscriptionID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.RenewBillingContract(f.ctx, f.st, app.BillingContractRenewal{SubscriptionID: sub.SubscriptionID, Until: now.Add(-time.Hour), Actor: "operator-c"}, now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a renewal that ends the term earlier: %v", err)
	}
	agreed := 4096 * domain.GiB
	renewed, err := app.RenewBillingContract(f.ctx, f.st, app.BillingContractRenewal{SubscriptionID: sub.SubscriptionID, Until: year.AddDate(1, 0, 0), Bundles: 7, StorageBytes: &agreed, Actor: "operator-c"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Subscription.Quantity != 7 || !renewed.Subscription.CurrentPeriodEnd.After(year) || renewed.Contract.StorageBytes != agreed || renewed.Before.Bundles != 150 || renewed.After.Bundles != 7 {
		t.Fatalf("renewed %+v", renewed)
	}
	if _, err := f.db.Exec(f.ctx, `SELECT cxt_storage_apply($1,'blob:contract-alert',$2,'test')`, f.org.NamespaceID, 3000*domain.GiB); err != nil {
		t.Fatal(err)
	}
	alertFor := func() (int64, bool, bool) {
		alerts, err := f.st.BillingOperatorAlerts(f.ctx, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range alerts {
			if a.Subject == f.subject {
				return a.AlertBytes, a.Contract, true
			}
		}
		return 0, false, false
	}
	if at, _, alerted := alertFor(); alerted {
		t.Fatalf("an enterprise within its agreed storage was alerted at %d", at)
	}
	none := int64(0)
	if _, err := app.RenewBillingContract(f.ctx, f.st, app.BillingContractRenewal{SubscriptionID: sub.SubscriptionID, StorageBytes: &none, Actor: "operator-c"}, now); err != nil {
		t.Fatal(err)
	}
	if at, onContract, alerted := alertFor(); !alerted || !onContract || at != 7*domain.EnterpriseAlertBytesPerBundle {
		t.Fatalf("without agreed storage the alert is the bundles': %d %v %v", at, onContract, alerted)
	}

	// Ending the contract: the organizations are no longer covered, the
	// invoices still owed stay on the billing page, and one may still be
	// recorded for the ended contract.
	ended, err := app.EndBillingContract(f.ctx, f.st, sub.SubscriptionID, "operator-d", now)
	if err != nil || ended.Subscription.Status != domain.BillingCancelled || ended.Before.Status != string(domain.BillingActive) {
		t.Fatalf("ended %+v %v", ended, err)
	}
	if _, err := app.EndBillingContract(f.ctx, f.st, sub.SubscriptionID, "operator-d", now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("ended twice: %v", err)
	}
	s = f.mustSpace(f.token, f.subject)
	if s.Entitlement.Tier == domain.BillingTierEnterprise || len(s.Invoices) != 1 || s.EnterpriseSettings.Open {
		t.Fatalf("after the end %+v %+v %+v", s.Entitlement, s.Invoices, s.EnterpriseSettings)
	}
	if covered := f.mustSpace(f.token, f.orgSubject); covered.CoveredBy != "" {
		t.Fatalf("the organization is still covered after the end %+v", covered)
	}
	invoice.Reference, invoice.IssuedAt = "INV-FINAL", now
	if _, err := app.RecordBillingInvoice(f.ctx, f.st, invoice, now); err != nil {
		t.Fatalf("an invoice of an ended contract: %v", err)
	}

	// The history holds every change and who made it; the enterprise's
	// audit log every change of what it may do.
	got := f.actions(t, sub.SubscriptionID)
	want := []string{"recorded:operator-a", "invoice_recorded:operator-b", "invoice_recorded:operator-b", "invoice_paid:operator-b", "invoice_recorded:operator-b",
		"invoice_voided:operator-c", "renewed:operator-c", "renewed:operator-c", "ended:operator-d", "invoice_recorded:operator-b"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("history\n%v\nwant\n%v", got, want)
	}
	audited := f.audited(t)
	for action, n := range map[string]int{"enterprise.contract.recorded": 1, "enterprise.contract.renewed": 2, "enterprise.contract.ended": 1,
		"enterprise.contract.invoice_recorded": 4, "enterprise.contract.invoice_paid": 1, "enterprise.contract.invoice_voided": 1} {
		if audited[action] != n {
			t.Fatalf("audit %v", audited)
		}
	}
}

// A contract whose term has passed is marked ended, keeping its end, by the
// billing pass or by the next contract recorded, which replaces it.
func TestPGBillingContractAfterItsTerm(t *testing.T) {
	f := newContractFixture(t)
	now := time.Now().UTC()
	first := f.record(t, "C-OLD", now)
	end := now.Add(-time.Hour).Truncate(time.Microsecond)
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET current_period_end=$2 WHERE subscription_id=$1`, first.Subscription.SubscriptionID, end); err != nil {
		t.Fatal(err)
	}
	if _, err := app.RenewBillingContract(f.ctx, f.st, app.BillingContractRenewal{SubscriptionID: first.Subscription.SubscriptionID, Until: now.AddDate(1, 0, 0), Actor: "operator-a"}, now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an ended contract renewed: %v", err)
	}
	dry, err := app.PlanBillingContract(f.ctx, f.st, app.BillingContractInput{Subject: f.subject, Reference: "C-NEW", Until: now.AddDate(1, 0, 0), Actor: "operator-a"}, now)
	if err != nil || len(dry.Expire) != 1 || len(dry.Warnings) != 1 {
		t.Fatalf("the dry run of a new contract %+v %v", dry, err)
	}
	second := f.record(t, "C-NEW", now)
	old, err := f.st.GetBillingSubscription(f.ctx, domain.BillingProviderOperator, first.Subscription.SubscriptionID)
	if err != nil || old.Status != domain.BillingExpired || old.CurrentPeriodEnd == nil || !old.CurrentPeriodEnd.Equal(end) {
		t.Fatalf("the ended contract %+v %v", old, err)
	}
	if s := f.mustSpace(f.token, f.subject); s.Contract == nil || s.Contract.Reference != "C-NEW" || s.Subscription.SubscriptionID != second.Subscription.SubscriptionID {
		t.Fatalf("the new contract %+v", s.Contract)
	}
	// Its history and the audit log say it ended, and who marked it.
	ended := func(id, eventActor, auditActor string) {
		t.Helper()
		events, err := f.st.ListBillingContractEvents(f.ctx, id)
		if err != nil || len(events) == 0 {
			t.Fatalf("history of %s %+v %v", id, events, err)
		}
		last := events[len(events)-1]
		var before, after domain.BillingContractTerms
		if err := json.Unmarshal(last.Before, &before); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(last.After, &after); err != nil {
			t.Fatal(err)
		}
		if last.Action != domain.BillingContractEnded || last.Actor != eventActor || before.Status != string(domain.BillingActive) || after.Status != string(domain.BillingExpired) {
			t.Fatalf("the ended event of %s: %s by %s, %s to %s", id, last.Action, last.Actor, before.Status, after.Status)
		}
		log, err := f.st.ListEnterpriseAudit(f.ctx, f.enterprise.ID, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range log {
			if e.Action == "enterprise.contract.ended" && e.TargetID == id && e.ActorID == auditActor {
				return
			}
		}
		t.Fatalf("no enterprise.contract.ended of %s by %s in %+v", id, auditActor, log)
	}
	ended(first.Subscription.SubscriptionID, "operator-a", "operator:operator-a")
	// An invoice of the earlier contract still freezes the settings.
	if _, err := app.RecordBillingInvoice(f.ctx, f.st, app.BillingInvoiceInput{SubscriptionID: first.Subscription.SubscriptionID, Reference: "INV-OLD", AmountCents: 100,
		IssuedAt: now.Add(-61 * 24 * time.Hour), Actor: "operator-a"}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, f.enterprise.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("settings with an earlier contract's overdue invoice: %v", err)
	}
	if s := f.mustSpace(f.token, f.subject); len(s.Invoices) != 1 || s.Invoices[0].Contract != "C-OLD" || !s.Invoices[0].Overdue {
		t.Fatalf("the earlier contract's invoice on the billing page %+v", s.Invoices)
	}
	// The billing pass marks a contract past its term ended.
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET current_period_end=$2 WHERE subscription_id=$1`, second.Subscription.SubscriptionID, end); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.ExpireStaleGrants(f.ctx); err != nil {
		t.Fatal(err)
	}
	if again, err := f.st.GetBillingSubscription(f.ctx, domain.BillingProviderOperator, second.Subscription.SubscriptionID); err != nil || again.Status != domain.BillingExpired || !again.CurrentPeriodEnd.Equal(end) {
		t.Fatalf("after the pass %+v %v", again, err)
	}
	ended(second.Subscription.SubscriptionID, "system", "system")
	// The earlier contract's overdue invoice freezes the settings even in
	// the grace of an enterprise from before billing; voided, the grace
	// opens them.
	if _, err := f.db.Exec(f.ctx, `UPDATE enterprises SET record=jsonb_set(record,'{created_at}',to_jsonb('2020-01-01T00:00:00Z'::text)) WHERE id=$1`, f.enterprise.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, f.enterprise.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("settings in the grace with an overdue invoice: %v", err)
	}
	if s := f.mustSpace(f.token, f.subject); s.EnterpriseSettings.Open || s.EnterpriseSettings.Reason != "invoice_overdue" {
		t.Fatalf("the billing page in the grace with an overdue invoice %+v", s.EnterpriseSettings)
	}
	owed, err := f.st.ListBillingSubjectInvoices(f.ctx, f.subject)
	if err != nil {
		t.Fatal(err)
	}
	for _, invoice := range owed {
		if invoice.Open() {
			if _, err := app.VoidBillingInvoice(f.ctx, f.st, invoice.ID, "operator-a", now); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, f.enterprise.ID); err != nil {
		t.Fatalf("settings in the grace once the invoice is voided: %v", err)
	}
	if err := f.billing.InvoiceAlerts(f.ctx); err != nil {
		t.Fatal(err)
	}
}

// A contract does not overlap a PayPal subscription that may still collect:
// active, approved, suspended, or a checkout that may still be approved.
// One cancelled but paid until a date, or a checkout older than 72 hours, is
// allowed, with a warning.
func TestPGBillingContractRefusesPayPalOverlap(t *testing.T) {
	f := newContractFixture(t)
	now := time.Now().UTC()
	in := app.BillingContractInput{Subject: f.subject, Reference: "C-1", Until: now.AddDate(1, 0, 0), Actor: "operator-a"}
	paid := now.Add(20 * 24 * time.Hour)
	for _, c := range []struct {
		status  domain.BillingStatus
		created time.Time
		refused bool
	}{
		{domain.BillingSuspended, now, true},
		{domain.BillingApproved, now, true},
		{domain.BillingApprovalPending, now.Add(-time.Hour), true},
		{domain.BillingApprovalPending, now.Add(-80 * time.Hour), false},
		{domain.BillingCancelled, now.Add(-10 * 24 * time.Hour), false},
	} {
		id := "I-" + strings.ToUpper(domain.NewID("")[:12])
		sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: id, Subject: f.subject, CreatedBy: f.owner.ID, PlanID: "P-TEST",
			Tier: domain.BillingTierEnterprise, Interval: domain.BillingMonthly, Quantity: 1, Status: c.status, CreatedAt: c.created, UpdatedAt: c.created}
		if c.status == domain.BillingCancelled {
			activated := c.created
			sub.ActivatedAt, sub.CurrentPeriodEnd = &activated, &paid
		}
		if _, err := f.st.SaveBillingSubscription(f.ctx, sub); err != nil {
			t.Fatal(err)
		}
		plan, err := app.PlanBillingContract(f.ctx, f.st, in, now)
		if c.refused != errors.Is(err, domain.ErrSubscriptionExists) {
			t.Fatalf("a contract over a %s PayPal subscription: %v", c.status, err)
		}
		// A checkout past the 72 hours is allowed with a warning: approved
		// late, PayPal would charge it.
		if c.status == domain.BillingApprovalPending && !c.refused && (len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "refund that payment")) {
			t.Fatalf("no warning about an old checkout: %+v", plan.Warnings)
		}
		if c.status == domain.BillingCancelled && (len(plan.Warnings) != 2 || !strings.Contains(plan.Warnings[1], "paid until")) {
			t.Fatalf("no warning about a cancelled, paid subscription: %+v", plan.Warnings)
		}
		if c.refused {
			if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET status='CANCELLED', current_period_end=NULL WHERE subscription_id=$1`, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := app.RecordBillingContract(f.ctx, f.st, in, now); err != nil {
		t.Fatalf("a contract after a cancelled, paid subscription: %v", err)
	}
}

// contractPeople answers a number of people for every subject, as an
// enterprise with that many writers would.
type contractPeople struct {
	*store.PostgresStore
	people int
}

func (c contractPeople) BillingPeople(context.Context, domain.BillingSubject) (int, error) {
	return c.people, nil
}

// A contract counts every person, past PayPal's 100 bundles: 1,500 people
// need 150 bundles whatever --bundles says below that, and more than 10,000
// people need more than a contract holds, when recorded or renewed.
func TestPGBillingContractCountsEveryPerson(t *testing.T) {
	f := newContractFixture(t)
	now := time.Now().UTC()
	many := contractPeople{PostgresStore: f.st, people: 1500}
	in := app.BillingContractInput{Subject: f.subject, Reference: "C-MANY", Until: now.AddDate(1, 0, 0), Actor: "operator-a"}
	for bundles, want := range map[int]int{0: 150, 120: 150, 200: 200} {
		in.Bundles = bundles
		plan, err := app.PlanBillingContract(f.ctx, many, in, now)
		if err != nil || plan.Subscription.Quantity != want {
			t.Fatalf("--bundles %d for 1500 people: %d %v, want %d", bundles, plan.Subscription.Quantity, err, want)
		}
	}
	in.Bundles = 0
	if _, err := app.PlanBillingContract(f.ctx, contractPeople{PostgresStore: f.st, people: 10_001}, in, now); !errors.Is(err, domain.ErrValidation) || !strings.Contains(err.Error(), "1001 bundles") {
		t.Fatalf("a contract for 10,001 people: %v", err)
	}
	in.Bundles = 120
	plan, err := app.RecordBillingContract(f.ctx, f.st, in, now)
	if err != nil || plan.Subscription.Quantity != 120 {
		t.Fatalf("record %d %v", plan.Subscription.Quantity, err)
	}
	renewal := app.BillingContractRenewal{SubscriptionID: plan.Subscription.SubscriptionID, Actor: "operator-a"}
	if change, err := app.PlanBillingContractRenewal(f.ctx, many, renewal, now); err != nil || change.Subscription.Quantity != 150 {
		t.Fatalf("a renewal for 1500 people: %d %v", change.Subscription.Quantity, err)
	}
	if _, err := app.PlanBillingContractRenewal(f.ctx, contractPeople{PostgresStore: f.st, people: 10_001}, renewal, now); !errors.Is(err, domain.ErrValidation) || !strings.Contains(err.Error(), "1001 bundles") {
		t.Fatalf("a renewal for 10,001 people: %v", err)
	}
}
