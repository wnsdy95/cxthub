//go:build postgres

package app

import (
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func billingStoreUser(t *testing.T, ids *IdentityService, name string) (domain.User, domain.Namespace) {
	t.Helper()
	ctx := systemTestContext()
	u, _, err := ids.Login(ctx, "dev:"+domain.NewID(name+"-")+"@example.test", name)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := ids.ensurePersonalNamespace(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	return u, ns
}

// Billing puts its plans on spaces without an operator's plan, changes a
// space only when its plan changes, and never touches team or enterprise.
func TestPGBillingPoliciesLeaveOperatorPlans(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	operated, operatedSpace := billingStoreUser(t, ids, "operated")
	if err := st.ConfigureStoragePolicy(ctx, operatedSpace.ID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "enterprise", IncludedBytes: 50 * domain.GiB, PayAsYouGo: true}, "test-operator", "enterprise contract"); err != nil {
		t.Fatal(err)
	}
	if changed, err := st.ApplyBillingPolicies(ctx, operated.ID, time.Now()); err != nil || changed != 0 {
		t.Fatalf("billing changed an operator's plan: %d %v", changed, err)
	}
	usage, err := st.ReadStorageUsage(ctx, operatedSpace.ID, time.Now().Add(-time.Hour), time.Now())
	if err != nil || usage.Policy.Plan != "enterprise" {
		t.Fatalf("operator's plan %+v %v", usage.Policy, err)
	}

	free, freeSpace := billingStoreUser(t, ids, "free")
	if changed, err := st.ApplyBillingPolicies(ctx, free.ID, time.Now()); err != nil || changed != 1 {
		t.Fatalf("first billing pass: %d %v", changed, err)
	}
	if changed, err := st.ApplyBillingPolicies(ctx, free.ID, time.Now()); err != nil || changed != 0 {
		t.Fatalf("a second pass changed an unchanged space: %d %v", changed, err)
	}
	usage, err = st.ReadStorageUsage(ctx, freeSpace.ID, time.Now().Add(-time.Hour), time.Now())
	if err != nil || usage.Policy.Plan != "free" || usage.Policy.IncludedBytes != domain.GiB {
		t.Fatalf("free plan %+v %v", usage.Policy, err)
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

// An organization's space may be given a plan; team stays an organization's
// plan.
func TestPGStoragePolicyOnOrganizationSpaces(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	owner, personal := billingStoreUser(t, ids, "org-policy")
	org, err := ids.CreateOrganization(ctx, owner, "Policy Org", "policy-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ConfigureStoragePolicy(ctx, org.NamespaceID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 5 * domain.GiB}, "test-operator", "team contract"); err != nil {
		t.Fatalf("team on an organization: %v", err)
	}
	if err := st.ConfigureStoragePolicy(ctx, personal.ID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 5 * domain.GiB}, "test-operator", "team on a person"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("team on a personal space: %v", err)
	}
	if err := st.ConfigureStoragePolicy(ctx, personal.ID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "pro", IncludedBytes: 100 * domain.GiB}, "test-operator", "pro by hand"); err != nil {
		t.Fatalf("pro on a personal space: %v", err)
	}
}

// A subscription keeps the account it was made for, its activation and its
// paid period; a provider event is processed once.
func TestPGBillingSubscriptionsAndEvents(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	alice, _ := billingStoreUser(t, ids, "sub-alice")
	bob, _ := billingStoreUser(t, ids, "sub-bob")
	now := time.Now().UTC().Truncate(time.Microsecond)
	end := now.Add(30 * 24 * time.Hour)
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), AccountID: alice.ID, PlanID: "P-TEST", Tier: domain.BillingTierPro,
		Interval: domain.BillingMonthly, Quantity: 3, Status: domain.BillingActive, CurrentPeriodEnd: &end, ActivatedAt: &now}
	if _, err := st.SaveBillingSubscription(ctx, sub); err != nil {
		t.Fatal(err)
	}
	taken := sub
	taken.AccountID = bob.ID
	if _, err := st.SaveBillingSubscription(ctx, taken); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("another account took a subscription: %v", err)
	}
	cancelled := sub
	cancelled.Status, cancelled.CurrentPeriodEnd, cancelled.ActivatedAt = domain.BillingCancelled, nil, nil
	saved, err := st.SaveBillingSubscription(ctx, cancelled)
	if err != nil || saved.AccountID != alice.ID || saved.CurrentPeriodEnd == nil || !saved.CurrentPeriodEnd.Equal(end) || saved.ActivatedAt == nil {
		t.Fatalf("cancellation kept %+v %v", saved, err)
	}
	// One active subscription per account, however two saves arrive.
	second := sub
	second.SubscriptionID, second.Status, second.CurrentPeriodEnd, second.ActivatedAt = domain.NewID("I-"), domain.BillingActive, &end, &now
	reactivated := sub
	reactivated.Status = domain.BillingActive
	if _, err := st.SaveBillingSubscription(ctx, reactivated); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBillingSubscription(ctx, second); !errors.Is(err, domain.ErrSubscriptionExists) {
		t.Fatalf("a second active subscription: %v", err)
	}
	second.Status = domain.BillingCancelled
	if _, err := st.SaveBillingSubscription(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := st.ClearBillingPeriod(ctx, domain.BillingProviderPayPal, second.SubscriptionID); err != nil {
		t.Fatal(err)
	}
	if cleared, err := st.GetBillingSubscription(ctx, domain.BillingProviderPayPal, second.SubscriptionID); err != nil || cleared.CurrentPeriodEnd != nil || cleared.ActivatedAt != nil || cleared.Entitles(time.Now()) {
		t.Fatalf("a refused subscription keeps a period: %+v %v", cleared, err)
	}
	if err := st.ClearBillingPeriod(ctx, domain.BillingProviderPayPal, sub.SubscriptionID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the period of an active subscription was cleared: %v", err)
	}
	event := domain.NewID("WH-")
	if fresh, err := st.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event, "BILLING.SUBSCRIPTION.RE-ACTIVATED", sub.SubscriptionID); err != nil || !fresh {
		t.Fatalf("first event %v %v", fresh, err)
	}
	if fresh, err := st.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event, "BILLING.SUBSCRIPTION.RE-ACTIVATED", sub.SubscriptionID); err != nil || fresh {
		t.Fatalf("repeated event %v %v", fresh, err)
	}
	if _, err := st.PruneBillingEvents(ctx, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if seen, err := st.BillingEventRecorded(ctx, domain.BillingProviderPayPal, event); err != nil || seen {
		t.Fatalf("pruned event %v %v", seen, err)
	}
}
