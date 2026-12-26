//go:build postgres

package http

import (
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Basic of a repository that a plan above it comes to cover (it moves into
// an organization on Pro, its personal space buys Pro, or its organization
// joins an enterprise on Enterprise) stops renewing at PayPal and stays until
// the period paid for ends, with nothing refunded; the repository's storage
// follows the covering plan at once. A plan nothing covers keeps renewing.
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
	// A repository of an organization that joins an enterprise on
	// Enterprise.
	entOrg, _ := f.organization(alice, "Joining Org")
	entRepo, err := f.ids.CreateOrganizationRepository(f.ctx, alice, entOrg.ID, "joining-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	joining := f.subscribe(aliceToken, repositoryOf(entRepo.ID), "basic", "monthly", 0)
	// A repository of an organization with nothing above it keeps renewing.
	keptOrg, _ := f.organization(alice, "Kept Org")
	keptRepo, err := f.ids.CreateOrganizationRepository(f.ctx, alice, keptOrg.ID, "kept-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	kept := f.subscribe(aliceToken, repositoryOf(keptRepo.ID), "basic", "annual", 0)
	if err := f.billing.StopCoveredRenewals(f.ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fake.Subscription(joining).Status; got != domain.BillingActive {
		t.Fatalf("a repository nothing covers yet stopped renewing: %s", got)
	}
	enterprise, err := f.ids.CreateEnterprise(f.ctx, alice, "Covering Group", "covering-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: enterpriseOf(enterprise.ID), Quantity: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.ids.LinkEnterpriseOrganization(f.ctx, alice.ID, enterprise.ID, entOrg.ID, true); err != nil {
		t.Fatal(err)
	}
	// A personal repository whose space then buys Pro.
	personalRepo, err := f.ids.CreateRepository(f.ctx, alice, "upgraded-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	upgraded := f.subscribe(aliceToken, repositoryOf(personalRepo.ID), "basic", "monthly", 0)
	if plan, _ := f.repositoryPlan(personalRepo.ID); plan != "basic" {
		t.Fatalf("the personal repository on Basic has %q", plan)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: personalSpace(t, f.overview(aliceToken)).Subject, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if plan, _ := f.repositoryPlan(personalRepo.ID); plan != "" {
		t.Fatalf("a repository its space's Pro covers keeps its own limit %q", plan)
	}

	if err := f.billing.StopCoveredRenewals(f.ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]domain.BillingStatus{basic: domain.BillingCancelled, joining: domain.BillingCancelled, upgraded: domain.BillingCancelled,
		alone: domain.BillingActive, kept: domain.BillingActive} {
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
	// A cancelled plan still entitles its unit until its period ends, and
	// nothing is refunded.
	for _, subject := range []domain.BillingSubject{repositoryOf(repo.ID), repositoryOf(entRepo.ID), repositoryOf(personalRepo.ID)} {
		if space := f.mustSpace(aliceToken, subject); space.Entitlement.Tier != domain.BillingTierBasic || space.EndsAt == nil || space.CoveredBy == "" || space.CoverageRefund != nil {
			t.Fatalf("the covered repository's plan %+v", space)
		}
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
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}, Quantity: 1, Actor: "test-operator"}, now); err != nil {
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

	// A pass claims what it settles: another process's pass at the same
	// time does not take it too.
	claim := func() bool {
		t.Helper()
		claimed, err := f.st.PendingCoverageRefunds(f.ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range claimed {
			if r.SubscriptionID == pro {
				return true
			}
		}
		return false
	}
	if !claim() || claim() {
		t.Fatal("a pending refund was not claimed once")
	}
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_coverage_refunds SET claimed_until=NULL WHERE subscription_id=$1`, pro); err != nil {
		t.Fatal(err)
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
	if _, err := f.ids.RemoveEnterpriseOrganization(f.ctx, alice.ID, enterprise.ID, org.ID); err != nil {
		t.Fatal(err)
	}
	if space := f.mustSpace(token, orgSubject); space.Entitlement.Tier != domain.BillingTierFree || space.CoveredBy != "" {
		t.Fatalf("the organization once removed: %+v", space)
	}
}

// billingIn is billing as a server set to one PayPal environment runs it,
// against the same stand-in and database.
func billingIn(t *testing.T, f *billingPG, env string) *app.BillingService {
	t.Helper()
	client, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: f.fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	billing, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: paypaltest.Plans(), ReturnURL: "https://cxthub.test/settings/billing", EnterpriseGrace: app.DefaultEnterpriseGrace, Environment: env})
	if err != nil {
		t.Fatal(err)
	}
	return billing
}

// recordEnvironment records a subscription's PayPal environment, as a server
// of this release does, or as the operator does once for the earlier ones.
func recordEnvironment(t *testing.T, f *billingPG, id, env string) {
	t.Helper()
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET paypal_env=$2 WHERE subscription_id=$1`, id, env); err != nil {
		t.Fatal(err)
	}
}

// A checkout records its PayPal environment at once, so that one nobody ever
// approves is known as live or sandbox too.
func TestPGCheckoutRecordsItsEnvironment(t *testing.T) {
	f := newBillingPG(t, time.Time{})
	alice, _ := f.login("checkout-env")
	for _, env := range []string{"sandbox", "live"} {
		_, subject := f.organization(alice, "Checkout "+env)
		billing := billingIn(t, f, env)
		if mismatched, err := billing.VerifyPlans(f.ctx); err != nil || len(mismatched) != 0 {
			t.Fatalf("plans: %v %v", mismatched, err)
		}
		out, err := billing.Checkout(f.ctx, alice.ID, domain.BillingCheckout{Subject: subject, Tier: domain.BillingTierPro, Interval: domain.BillingMonthly})
		if err != nil {
			t.Fatal(err)
		}
		var got, status string
		if err := f.db.QueryRow(f.ctx, `SELECT COALESCE(paypal_env, ''), status FROM billing_subscriptions WHERE subscription_id=$1`, out.SubscriptionID).Scan(&got, &status); err != nil {
			t.Fatal(err)
		}
		if got != env || status != string(domain.BillingApprovalPending) {
			t.Errorf("a checkout in %s: environment %q, status %s", env, got, status)
		}
	}
}

// A coverage refund whose cancellation PayPal answers 404, read again and
// still unknown, is settled with nothing to refund only by billing that
// runs in live, for a subscription recorded as made in the sandbox. Anything
// else, a live subscription seen by billing set to sandbox by mistake
// included, is left to the operator, once: it may still be charged.
func TestPGEnterpriseCoverOfASubscriptionPayPalDoesNotKnow(t *testing.T) {
	f := newBillingPG(t, time.Time{})
	f.ids.SetRepositoryStoragePolicy(f.billing)
	alice, token := f.login("cover-unknown")
	now := time.Now().UTC()
	sandbox, live := billingIn(t, f, "sandbox"), billingIn(t, f, "live")
	enterprise, err := f.ids.CreateEnterprise(f.ctx, alice, "Live Group", "live-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}, Quantity: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	join := func(name, env string) (domain.BillingSubject, string) {
		t.Helper()
		org, subject := f.organization(alice, name)
		id := f.subscribe(token, subject, "pro", "monthly", 0)
		recordEnvironment(t, f, id, env)
		f.fake.Forget(id)
		if _, err := f.ids.RequestOrganizationJoin(f.ctx, alice.ID, enterprise.ID, org.Slug); err != nil {
			t.Fatal(err)
		}
		return subject, id
	}
	attempts := func(id string) int {
		t.Helper()
		var n int
		if err := f.db.QueryRow(f.ctx, `SELECT attempts FROM billing_coverage_refunds WHERE subscription_id=$1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	settle := func(billing *app.BillingService) {
		t.Helper()
		if _, err := f.db.Exec(f.ctx, `UPDATE billing_coverage_refunds SET claimed_until=NULL`); err != nil {
			t.Fatal(err)
		}
		if err := billing.SettleCoverageRefunds(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	state := func(subject domain.BillingSubject) domain.BillingRefundState {
		t.Helper()
		refund := f.mustSpace(token, subject).CoverageRefund
		if refund == nil {
			t.Fatal("no refund")
		}
		return refund.State
	}
	// Billing set to sandbox by mistake: a live subscription's refund is not
	// given up.
	misread, misreadID := join("Live Org", "live")
	settle(sandbox)
	if got := state(misread); got != domain.BillingRefundManual || attempts(misreadID) != 1 {
		t.Fatalf("a live subscription's refund, by billing in sandbox: %s", got)
	}
	// In sandbox, PayPal not knowing one of its own is not explained.
	lost, lostID := join("Lost Org", "sandbox")
	settle(sandbox)
	if got := state(lost); got != domain.BillingRefundManual || attempts(lostID) != 1 {
		t.Fatalf("a sandbox subscription unknown to the sandbox: %s", got)
	}
	// Once billing runs in live, a sandbox subscription is settled with
	// nothing to refund, once.
	moved, movedID := join("Sandbox Org", "sandbox")
	settle(live)
	if got := state(moved); got != domain.BillingRefundNone || attempts(movedID) != 1 {
		t.Fatalf("a sandbox subscription, by billing in live: %s", got)
	}
	settle(live)
	if attempts(movedID) != 1 {
		t.Fatal("a sandbox subscription was tried again")
	}
}

// Billing in live ends a subscription recorded as made in the sandbox only
// once live PayPal answers that it does not know it; billing in sandbox
// never ends a live one, and a subscription with no recorded environment is
// never ended. A refresh that finds a subscription unknown records the read
// and goes on to the others.
func TestPGBillingEndsSandboxSubscriptionsOnlyInLive(t *testing.T) {
	f := newBillingPG(t, time.Time{})
	owner, token := f.login("other-env")
	subscribe := func(name, env string, forget bool) (domain.BillingSubject, string) {
		t.Helper()
		_, space := f.organization(owner, name)
		id := f.subscribe(token, space, "pro", "monthly", 0)
		if env != "" {
			recordEnvironment(t, f, id, env)
		}
		if forget {
			f.fake.Forget(id)
		}
		return space, id
	}
	liveSpace, liveID := subscribe("Live Space", "live", true)
	gone, goneID := subscribe("Sandbox Gone", "sandbox", true)
	known, knownID := subscribe("Sandbox Known", "sandbox", false)
	unrecorded, unrecordedID := subscribe("Unrecorded", "", true)
	sandbox, live := billingIn(t, f, "sandbox"), billingIn(t, f, "live")
	entitles := func(id string) bool {
		t.Helper()
		stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
		if err != nil {
			t.Fatal(err)
		}
		return stored.EndedAt == nil && stored.Entitles(time.Now())
	}
	if err := sandbox.EndOtherEnvironments(f.ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{liveID, goneID, knownID, unrecordedID} {
		if !entitles(id) {
			t.Fatalf("billing in sandbox ended %s", id)
		}
	}
	if err := live.EndOtherEnvironments(f.ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{liveID: true, goneID: false, knownID: true, unrecordedID: true} {
		if entitles(id) != want {
			t.Fatalf("after billing in live, %s entitles: %v, want %v", id, !want, want)
		}
	}
	if s := f.mustSpace(token, gone); s.Entitlement.Tier == domain.BillingTierPro {
		t.Fatalf("the space kept the ended sandbox plan: %+v", s.Entitlement)
	}
	for _, space := range []domain.BillingSubject{liveSpace, known, unrecorded} {
		if s := f.mustSpace(token, space); s.Entitlement.Tier != domain.BillingTierPro {
			t.Fatalf("a space lost a plan billing may not end: %+v", s.Entitlement)
		}
	}
	// A refresh that finds one unknown records the read.
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET updated_at=now()-interval '7 hours' WHERE subscription_id=$1`, unrecordedID); err != nil {
		t.Fatal(err)
	}
	before, err := f.st.GetBillingSubscription(f.ctx, "paypal", unrecordedID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.Refresh(f.ctx, 50); err != nil {
		t.Fatal(err)
	}
	if after, err := f.st.GetBillingSubscription(f.ctx, "paypal", unrecordedID); err != nil || !after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("an unknown subscription was not recorded as read: %+v %v", after, err)
	}
}

// A launch promotion had on a subscription recorded as made in the sandbox
// charged nobody: billing in live counts it neither for the account that
// bought it, nor for its PayPal payer, nor for its space, while billing in
// sandbox still does.
func TestPGLivePromotionLeavesOutSandboxSubscriptions(t *testing.T) {
	until := time.Now().Add(30 * 24 * time.Hour)
	f := newBillingPG(t, until)
	alice, token := f.login("promo-env")
	_, bought := f.organization(alice, "Sandbox Promo")
	id := f.subscribe(token, bought, "pro", "monthly", 0)
	stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
	if err != nil || !stored.Promo || stored.ActivatedAt == nil || stored.PayerID == "" {
		t.Fatalf("the promotion subscription %+v %v", stored, err)
	}
	recordEnvironment(t, f, id, "sandbox")
	in := func(env string) *app.BillingService {
		t.Helper()
		client, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: f.fake.URL})
		if err != nil {
			t.Fatal(err)
		}
		billing, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: paypaltest.Plans(), Promotion: domain.BillingPromotion{Until: until}, ReturnURL: "https://cxthub.test/settings/billing", EnterpriseGrace: app.DefaultEnterpriseGrace, Environment: env})
		if err != nil {
			t.Fatal(err)
		}
		return billing
	}
	for env, had := range map[string]bool{"sandbox": true, "live": false} {
		if used, err := f.st.BillingPromotionUsed(f.ctx, alice.ID, "", env); err != nil || used != had {
			t.Fatalf("billing in %s: the account had the promotion %v %v, want %v", env, used, err, had)
		}
		if used, err := f.st.BillingPromotionUsedByPayer(f.ctx, stored.PayerID, "", env); err != nil || used != had {
			t.Fatalf("billing in %s: the payer had the promotion %v %v, want %v", env, used, err, had)
		}
		overview, err := in(env).Overview(f.ctx, alice.ID)
		if err != nil {
			t.Fatal(err)
		}
		if p := personalSpace(t, overview); p.PromotionEligible == had {
			t.Fatalf("billing in %s: the personal space is eligible %v", env, p.PromotionEligible)
		}
		if s, ok := space(overview, bought); !ok || s.PromotionEligible == had {
			t.Fatalf("billing in %s: the space that bought it is eligible %v (%v)", env, s.PromotionEligible, ok)
		}
	}
	// A subscription recorded as a live one counts in live.
	recordEnvironment(t, f, id, "live")
	if used, err := f.st.BillingPromotionUsed(f.ctx, alice.ID, "", "live"); err != nil || !used {
		t.Fatalf("a live promotion was not counted in live: %v %v", used, err)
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
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}, Quantity: 1, Actor: "test-operator"}, now); err != nil {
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
	if _, err := f.ids.RemoveEnterpriseOrganization(f.ctx, alice.ID, enterprise.ID, leaving.ID); err != nil {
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
