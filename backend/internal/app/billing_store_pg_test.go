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

func namespaceSubject(id string) domain.BillingSubject {
	return domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: id}
}

// Billing puts its plans on spaces without an operator's plan, changes a
// space only when its plan changes, and never touches team or enterprise.
func TestPGBillingPoliciesLeaveOperatorPlans(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	_, operatedSpace := billingStoreUser(t, ids, "operated")
	if err := st.ConfigureStoragePolicy(ctx, operatedSpace.ID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "enterprise", IncludedBytes: 50 * domain.GiB, PayAsYouGo: true}, "test-operator", "enterprise contract"); err != nil {
		t.Fatal(err)
	}
	operated := namespaceSubject(operatedSpace.ID)
	if changed, err := st.ApplyBillingPolicies(ctx, &operated, time.Now()); err != nil || changed != 0 {
		t.Fatalf("billing changed an operator's plan: %d %v", changed, err)
	}
	usage, err := st.ReadStorageUsage(ctx, operatedSpace.ID, time.Now().Add(-time.Hour), time.Now())
	if err != nil || usage.Policy.Plan != "enterprise" {
		t.Fatalf("operator's plan %+v %v", usage.Policy, err)
	}

	_, freeSpace := billingStoreUser(t, ids, "free")
	free := namespaceSubject(freeSpace.ID)
	if changed, err := st.ApplyBillingPolicies(ctx, &free, time.Now()); err != nil || changed != 1 {
		t.Fatalf("first billing pass: %d %v", changed, err)
	}
	if changed, err := st.ApplyBillingPolicies(ctx, &free, time.Now()); err != nil || changed != 0 {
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

// A subscription keeps the space it was made for, its buyer, its activation
// and its paid period; a space has one active subscription; a provider event
// is processed once.
func TestPGBillingSubscriptionsAndEvents(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	alice, aliceSpace := billingStoreUser(t, ids, "sub-alice")
	_, bobSpace := billingStoreUser(t, ids, "sub-bob")
	now := time.Now().UTC().Truncate(time.Microsecond)
	end := now.Add(30 * 24 * time.Hour)
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: namespaceSubject(aliceSpace.ID), CreatedBy: alice.ID, PlanID: "P-TEST",
		Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingActive, CurrentPeriodEnd: &end, ActivatedAt: &now}
	if _, err := st.SaveBillingSubscription(ctx, sub); err != nil {
		t.Fatal(err)
	}
	taken := sub
	taken.Subject = namespaceSubject(bobSpace.ID)
	if _, err := st.SaveBillingSubscription(ctx, taken); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("another space took a subscription: %v", err)
	}
	enterpriseOnSpace := sub
	enterpriseOnSpace.SubscriptionID, enterpriseOnSpace.Tier, enterpriseOnSpace.Status = domain.NewID("I-"), domain.BillingTierEnterprise, domain.BillingApprovalPending
	if _, err := st.SaveBillingSubscription(ctx, enterpriseOnSpace); err == nil {
		t.Fatal("a space bought Enterprise from PayPal")
	}
	cancelled := sub
	cancelled.Status, cancelled.CurrentPeriodEnd, cancelled.ActivatedAt = domain.BillingCancelled, nil, nil
	saved, err := st.SaveBillingSubscription(ctx, cancelled)
	if err != nil || saved.CreatedBy != alice.ID || saved.CurrentPeriodEnd == nil || !saved.CurrentPeriodEnd.Equal(end) || saved.ActivatedAt == nil {
		t.Fatalf("cancellation kept %+v %v", saved, err)
	}
	// One active subscription per space, however two saves arrive.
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
	// Bob's space is untouched by Alice's subscription.
	if subs, err := st.ListBillingSubscriptions(ctx, namespaceSubject(bobSpace.ID)); err != nil || len(subs) != 0 {
		t.Fatalf("bob's space has %d subscriptions %v", len(subs), err)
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
	first, err := st.BillingStartedAt(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := st.BillingStartedAt(ctx, now.Add(time.Hour)); err != nil || !again.Equal(first) {
		t.Fatalf("billing start moved: %v %v", again, err)
	}
}

// Plans belong to spaces: a personal subscription is not an organization's,
// and an enterprise's grant is the shared storage of its organizations. An
// operator's grant is the subject's one active subscription until it is
// revoked.
func TestPGBillingPlansBelongToSpaces(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	owner, personal := billingStoreUser(t, ids, "spaces")
	org, err := ids.CreateOrganization(ctx, owner, "Spaces Org", "spaces-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	other, err := ids.CreateOrganization(ctx, owner, "Spaces Other", "spaces-other-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	enterprise, err := ids.CreateEnterprise(ctx, owner, "Spaces Group", "spaces-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := ids.LinkEnterpriseOrganization(ctx, owner.ID, enterprise.ID, org.ID, true); err != nil {
		t.Fatal(err)
	}
	plan := func(ns string) domain.StoragePolicy {
		t.Helper()
		usage, err := st.ReadStorageUsage(ctx, ns, time.Now().Add(-time.Hour), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return usage.Policy
	}
	now := time.Now().UTC()
	personalPro := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: namespaceSubject(personal.ID), CreatedBy: owner.ID, PlanID: "P-TEST",
		Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingActive, ActivatedAt: &now}
	if _, err := st.SaveBillingSubscription(ctx, personalPro); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApplyBillingPolicies(ctx, nil, now); err != nil {
		t.Fatal(err)
	}
	if p := plan(personal.ID); p.Plan != "pro" {
		t.Fatalf("personal space %+v", p)
	}
	for _, ns := range []string{org.NamespaceID, other.NamespaceID} {
		if p := plan(ns); p.Plan != "free" || p.IncludedBytes != domain.GiB {
			t.Fatalf("an organization took its owner's personal plan: %+v", p)
		}
	}

	found, err := st.BillingFindSubject(ctx, domain.BillingSubjectEnterprise, enterprise.Slug)
	if err != nil || found.Subject.ID != enterprise.ID || found.Name != "Spaces Group" {
		t.Fatalf("find enterprise %+v %v", found, err)
	}
	if found, err := st.BillingFindSubject(ctx, domain.BillingSubjectNamespace, org.Slug); err != nil || found.Subject.ID != org.NamespaceID || found.Kind != "organization" {
		t.Fatalf("find organization %+v %v", found, err)
	}
	if _, err := st.BillingFindSubject(ctx, domain.BillingSubjectNamespace, "no-such-space-"+domain.NewID("")[:6]); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("find nothing: %v", err)
	}
	grant, err := GrantBilling(ctx, st, BillingGrant{Subject: found.Subject, Bundles: 2, Actor: "test-operator"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if p := plan(org.NamespaceID); p.Plan != domain.StoragePlanEnterprisePool || p.IncludedBytes != 2*domain.TiB {
		t.Fatalf("organization of the enterprise %+v", p)
	}
	if p := plan(other.NamespaceID); p.Plan != "free" {
		t.Fatalf("an organization outside the enterprise %+v", p)
	}
	if _, err := GrantBilling(ctx, st, BillingGrant{Subject: found.Subject, Tier: domain.BillingTierEnterprise, Actor: "test-operator"}, now); !errors.Is(err, domain.ErrSubscriptionExists) {
		t.Fatalf("a second grant: %v", err)
	}
	people, err := st.BillingEnterprisePeople(ctx, enterprise.ID)
	if err != nil || people != 1 {
		t.Fatalf("enterprise people %d %v", people, err)
	}
	storage, err := st.BillingSubjectStorage(ctx, found.Subject)
	if err != nil || storage.Plan != domain.StoragePlanEnterprisePool || storage.LimitBytes != 2*domain.TiB {
		t.Fatalf("enterprise storage %+v %v", storage, err)
	}
	if _, err := RevokeBillingGrant(ctx, st, grant.SubscriptionID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if p := plan(org.NamespaceID); p.Plan != "free" {
		t.Fatalf("a revoked grant still holds %+v", p)
	}
	if _, err := RevokeBillingGrant(ctx, st, grant.SubscriptionID, now.Add(2*time.Second)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("revoked twice: %v", err)
	}
	// Grants follow the billing units: an organization is given Pro, an
	// enterprise Enterprise, a personal space nothing.
	if _, err := GrantBilling(ctx, st, BillingGrant{Subject: namespaceSubject(other.NamespaceID), Tier: domain.BillingTierEnterprise, Actor: "test-operator"}, now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("Enterprise granted to an organization: %v", err)
	}
	if _, err := GrantBilling(ctx, st, BillingGrant{Subject: found.Subject, Tier: domain.BillingTierPro, Actor: "test-operator"}, now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("Pro granted to an enterprise: %v", err)
	}
	if _, err := GrantBilling(ctx, st, BillingGrant{Subject: namespaceSubject(personal.ID), Actor: "test-operator"}, now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a plan granted to a personal space: %v", err)
	}
	if _, err := GrantBilling(ctx, st, BillingGrant{Subject: namespaceSubject("ns_missing_" + domain.NewID("")[:6]), Actor: "test-operator"}, now); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a grant to no space: %v", err)
	}
	proGrant, err := GrantBilling(ctx, st, BillingGrant{Subject: namespaceSubject(other.NamespaceID), Actor: "test-operator"}, now)
	if err != nil || proGrant.Tier != domain.BillingTierPro || proGrant.Quantity != 1 {
		t.Fatalf("Pro for an organization %+v %v", proGrant, err)
	}
	if p := plan(other.NamespaceID); p.Plan != "pro" || p.IncludedBytes != 100*domain.GiB {
		t.Fatalf("granted organization %+v", p)
	}
	if _, err := GrantBilling(ctx, st, BillingGrant{Subject: namespaceSubject(org.NamespaceID), Bundles: 2, Actor: "test-operator"}, now); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("Pro granted in bundles: %v", err)
	}
	described, err := st.BillingDescribeSubject(ctx, namespaceSubject(other.NamespaceID))
	if err != nil || described.Kind != "organization" || described.Slug != other.Slug {
		t.Fatalf("describe organization %+v %v", described, err)
	}
	created, err := st.BillingEnterpriseCreatedAt(ctx, enterprise.ID)
	if err != nil || created.Sub(enterprise.CreatedAt).Abs() > time.Second {
		t.Fatalf("enterprise created at %v %v (want %v)", created, err, enterprise.CreatedAt)
	}
}
