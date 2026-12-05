//go:build postgres

package http

import (
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Basic of a repository that moves into a Pro organization stops renewing at
// PayPal and stays until the period paid for ends. A plan nothing covers
// keeps renewing.
func TestPGCoveredSubscriptionsStopRenewing(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	f.ids.SetRepositoryStoragePolicy(f.billing)
	alice, aliceToken := f.login("covered")
	now := time.Now().UTC()

	repo, err := f.ids.CreateRepository(f.ctx, alice, "covered-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	basic := f.subscribe(aliceToken, repositoryOf(repo.ID), "basic", "monthly", 0)
	proOrg, proSubject := f.organization(alice, "Pro Home")
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: proSubject, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	request, err := f.ids.RequestRepositoryTransfer(f.ctx, alice.ID, repo.ID, repo.OwnerNamespaceID, repo.Slug, proOrg.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.AcceptRepositoryTransfer(f.ctx, alice.ID, request.ID); err != nil {
		t.Fatal(err)
	}
	// A covered repository whose subscription PayPal does not know (a
	// sandbox one after the switch to live) has no renewal to stop, and does
	// not fail the pass.
	sandboxRepo, err := f.ids.CreateRepository(f.ctx, alice, "sandbox-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	sandbox := f.subscribe(aliceToken, repositoryOf(sandboxRepo.ID), "basic", "monthly", 0)
	moved, err := f.ids.RequestRepositoryTransfer(f.ctx, alice.ID, sandboxRepo.ID, sandboxRepo.OwnerNamespaceID, sandboxRepo.Slug, proOrg.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.AcceptRepositoryTransfer(f.ctx, alice.ID, moved.ID); err != nil {
		t.Fatal(err)
	}
	f.fake.Forget(sandbox)
	_, freeSubject := f.organization(alice, "Uncovered Org")
	alone := f.subscribe(aliceToken, freeSubject, "pro", "monthly", 0)

	if err := f.billing.StopCoveredRenewals(f.ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]domain.BillingStatus{basic: domain.BillingCancelled, alone: domain.BillingActive} {
		if got := f.fake.Subscription(id).Status; got != want {
			t.Fatalf("subscription %s at PayPal: %s, want %s", id, got, want)
		}
		stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
		if err != nil || stored.Status != want {
			t.Fatalf("subscription %s stored %+v %v", id, stored, err)
		}
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", sandbox); err != nil || stored.Status != domain.BillingActive {
		t.Fatalf("the unknown subscription %+v %v", stored, err)
	}
	// A cancelled plan still entitles its unit until its period ends.
	if space := f.mustSpace(aliceToken, repositoryOf(repo.ID)); space.Entitlement.Tier != domain.BillingTierBasic || space.EndsAt == nil {
		t.Fatalf("the covered repository's plan %+v", space)
	}
	if err := f.billing.StopCoveredRenewals(f.ctx); err != nil {
		t.Fatal(err)
	}
}

// An organization on Pro that joins an enterprise on Enterprise is on
// Enterprise at once: its own plan ends there and then, and the days of its
// period left are refunded from its last payment (ten days used of a month,
// the rest back). Nothing brings the plan back, and the organization is on
// Free once removed from the enterprise.
func TestPGEnterpriseCoverEndsAnOrganizationsPlanAndRefundsTheRest(t *testing.T) {
	f := newBillingPG(t, time.Time{})
	f.ids.SetRepositoryStoragePolicy(f.billing)
	alice, token := f.login("cover-refund")
	now := time.Now().UTC()
	org, orgSubject := f.organization(alice, "Joining Org")
	pro := f.subscribe(token, orgSubject, "pro", "monthly", 0)
	paid := f.fake.Pay(pro, 2400, now.Add(-10*24*time.Hour+time.Hour))
	if space := f.mustSpace(token, orgSubject); space.Entitlement.Tier != domain.BillingTierPro {
		t.Fatalf("before joining: %+v", space)
	}
	enterprise, err := f.ids.CreateEnterprise(f.ctx, alice, "Covering Group", "covering-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}, Bundles: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.RequestOrganizationJoin(f.ctx, alice.ID, enterprise.ID, org.Slug); err != nil {
		t.Fatal(err)
	}

	stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", pro)
	if err != nil || stored.EndedAt == nil || stored.Entitles(time.Now()) {
		t.Fatalf("the organization's plan after joining: %+v %v", stored, err)
	}
	space := f.mustSpace(token, orgSubject)
	if space.Entitlement.Tier != domain.BillingTierEnterprise || space.CoveredBy != domain.BillingTierEnterprise || space.Subscription != nil ||
		space.CoverageRefund == nil || space.CoverageRefund.State != domain.BillingRefundPending {
		t.Fatalf("the organization once joined: %+v", space)
	}

	if err := f.billing.SettleCoverageRefunds(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fake.Subscription(pro).Status; got != domain.BillingCancelled {
		t.Fatalf("the plan at PayPal: %s", got)
	}
	refund := f.mustSpace(token, orgSubject).CoverageRefund
	if refund == nil || refund.State != domain.BillingRefundRefunded || refund.PeriodStart == nil || refund.PeriodEnd == nil {
		t.Fatalf("the refund: %+v", refund)
	}
	total := int64((refund.PeriodEnd.Sub(*refund.PeriodStart) + 12*time.Hour) / (24 * time.Hour))
	if want := 2400 * (total - 10) / total; refund.RefundCents != want || refund.PaidCents != 2400 {
		t.Fatalf("refunded %d of %d, want %d (a period of %d days, ten used)", refund.RefundCents, refund.PaidCents, want, total)
	}
	if made := f.fake.RefundsOf(paid); len(made) != 1 || made[0].Cents != refund.RefundCents {
		t.Fatalf("refunds at PayPal: %+v", made)
	}

	// Again: nothing more is ended or refunded, and a read of the
	// subscription does not bring it back.
	if err := f.billing.EndCoveredPlans(f.ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.SettleCoverageRefunds(f.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.billing.Refresh(f.ctx, 50); err != nil {
		t.Fatal(err)
	}
	if made := f.fake.RefundsOf(paid); len(made) != 1 {
		t.Fatalf("refunded again: %+v", made)
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", pro); err != nil || stored.EndedAt == nil || stored.Entitles(time.Now()) {
		t.Fatalf("the ended plan after a read: %+v %v", stored, err)
	}

	// Removed from the enterprise, the organization is on Free.
	if err := f.ids.RemoveEnterpriseOrganization(f.ctx, alice.ID, enterprise.ID, org.ID); err != nil {
		t.Fatal(err)
	}
	if space := f.mustSpace(token, orgSubject); space.Entitlement.Tier != domain.BillingTierFree || space.CoveredBy != "" {
		t.Fatalf("the organization once removed: %+v", space)
	}
}

// After the switch to live, a sandbox subscription is unknown to PayPal: its
// cancellation answers 404. It has ended; nothing is refunded, retried or
// left to the operator, and the renewal pass does not fail on it.
func TestPGEnterpriseCoverOfASubscriptionPayPalDoesNotKnow(t *testing.T) {
	f := newBillingPG(t, time.Time{})
	f.ids.SetRepositoryStoragePolicy(f.billing)
	alice, token := f.login("cover-unknown")
	now := time.Now().UTC()
	org, orgSubject := f.organization(alice, "Sandbox Org")
	pro := f.subscribe(token, orgSubject, "pro", "monthly", 0)
	f.fake.Forget(pro)
	if err := f.billing.StopCoveredRenewals(f.ctx); err != nil {
		t.Fatalf("the renewal pass with an unknown subscription: %v", err)
	}
	enterprise, err := f.ids.CreateEnterprise(f.ctx, alice, "Live Group", "live-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}, Bundles: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.RequestOrganizationJoin(f.ctx, alice.ID, enterprise.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.StopCoveredRenewals(f.ctx); err != nil {
		t.Fatalf("the renewal pass with an unknown subscription: %v", err)
	}
	if err := f.billing.SettleCoverageRefunds(f.ctx); err != nil {
		t.Fatalf("the refund pass with an unknown subscription: %v", err)
	}
	attempts := func() int {
		t.Helper()
		var n int
		if err := f.db.QueryRow(f.ctx, `SELECT attempts FROM billing_coverage_refunds WHERE subscription_id=$1`, pro).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	refund := f.mustSpace(token, orgSubject).CoverageRefund
	if refund == nil || refund.State != domain.BillingRefundNone || attempts() != 1 {
		t.Fatalf("the refund of an unknown subscription: %+v", refund)
	}
	if err := f.billing.SettleCoverageRefunds(f.ctx); err != nil {
		t.Fatal(err)
	}
	if attempts() != 1 {
		t.Fatal("an unknown subscription was tried again")
	}
}

// What cannot be refunded at PayPal: nothing paid (a free first month) and a
// grant end with nothing to refund; a payment older than 180 days, or one
// PayPal refuses, is left to the operator. An organization that leaves before
// the pass is on Free all the same.
func TestPGEnterpriseCoverRefundsWhatPayPalCan(t *testing.T) {
	f := newBillingPG(t, time.Time{})
	f.ids.SetRepositoryStoragePolicy(f.billing)
	alice, token := f.login("cover-cases")
	now := time.Now().UTC()
	enterprise, err := f.ids.CreateEnterprise(f.ctx, alice, "Cases Group", "cases-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}, Bundles: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	join := func(name, interval string, pay func(string)) (domain.Organization, domain.BillingSubject) {
		t.Helper()
		org, subject := f.organization(alice, name)
		if interval == "grant" {
			if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: subject, Actor: "test-operator"}, now); err != nil {
				t.Fatal(err)
			}
		} else {
			id := f.subscribe(token, subject, "pro", interval, 0)
			if pay != nil {
				pay(id)
			}
		}
		if _, err := f.ids.RequestOrganizationJoin(f.ctx, alice.ID, enterprise.ID, org.Slug); err != nil {
			t.Fatal(err)
		}
		return org, subject
	}
	_, unpaid := join("Unpaid Org", "monthly", nil)
	_, granted := join("Granted Org", "grant", nil)
	_, old := join("Old Org", "annual", func(id string) { f.fake.Pay(id, 24000, now.Add(-200*24*time.Hour)) })
	var refused string
	_, refusing := join("Refused Org", "monthly", func(id string) { refused = f.fake.Pay(id, 2400, now.Add(-24*time.Hour)) })
	f.fake.RefuseRefunds[refused] = true
	leaving, leavingSubject := join("Leaving Org", "monthly", func(id string) { f.fake.Pay(id, 2400, now.Add(-24*time.Hour)) })
	if err := f.ids.RemoveEnterpriseOrganization(f.ctx, alice.ID, enterprise.ID, leaving.ID); err != nil {
		t.Fatal(err)
	}
	if space := f.mustSpace(token, leavingSubject); space.Entitlement.Tier != domain.BillingTierFree {
		t.Fatalf("an organization removed before the pass: %+v", space)
	}

	if err := f.billing.SettleCoverageRefunds(f.ctx); err != nil {
		t.Fatal(err)
	}
	for subject, want := range map[domain.BillingSubject]domain.BillingRefundState{unpaid: domain.BillingRefundNone, granted: domain.BillingRefundNone,
		old: domain.BillingRefundManual, refusing: domain.BillingRefundManual, leavingSubject: domain.BillingRefundRefunded} {
		space := f.mustSpace(token, subject)
		if space.CoverageRefund == nil || space.CoverageRefund.State != want {
			t.Fatalf("%s: %+v, want %s", space.Slug, space.CoverageRefund, want)
		}
	}
	if made := f.fake.RefundsOf(refused); len(made) != 0 {
		t.Fatalf("a refused refund was made: %+v", made)
	}
}
