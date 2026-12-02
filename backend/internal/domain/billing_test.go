package domain

import (
	"errors"
	"testing"
	"time"
)

func TestBillingPricesMatchThePublishedPlans(t *testing.T) {
	month := func(tier BillingTier, promo bool) BillingSchedule {
		return BillingPlanKey{Tier: tier, Interval: BillingMonthly, Promo: promo}.Schedule()
	}
	year := func(tier BillingTier, promo bool) BillingSchedule {
		return BillingPlanKey{Tier: tier, Interval: BillingAnnual, Promo: promo}.Schedule()
	}
	for _, tc := range []struct {
		name     string
		price    BillingCyclePrice
		quantity int
		cents    int64
	}{
		{"basic monthly", month(BillingTierBasic, false).Regular, 1, 1200},
		{"pro monthly", month(BillingTierPro, false).Regular, 1, 2400},
		{"enterprise monthly, two bundles", month(BillingTierEnterprise, false).Regular, 2, 38000},
		{"basic annual", year(BillingTierBasic, false).Regular, 1, 12000},
		{"pro annual", year(BillingTierPro, false).Regular, 1, 24000},
		{"enterprise annual", year(BillingTierEnterprise, false).Regular, 1, 190000},
		{"basic annual first year (30%)", *year(BillingTierBasic, true).Trial, 1, 8400},
		{"basic annual after the first year", year(BillingTierBasic, true).Regular, 1, 12000},
		{"pro annual first year (40%)", *year(BillingTierPro, true).Trial, 1, 14400},
		{"pro annual after the first year", year(BillingTierPro, true).Regular, 1, 24000},
		{"enterprise annual first year (40%)", *year(BillingTierEnterprise, true).Trial, 1, 114000},
		{"enterprise annual first year, three bundles", *year(BillingTierEnterprise, true).Trial, 3, 342000},
		{"monthly first month", *month(BillingTierPro, true).Trial, 1, 0},
		{"enterprise monthly first month", *month(BillingTierEnterprise, true).Trial, 4, 0},
	} {
		if got := tc.price.Total(tc.quantity); got != tc.cents {
			t.Errorf("%s: %d cents, want %d", tc.name, got, tc.cents)
		}
	}
	for _, key := range BillingPlanKeys() {
		s := key.Schedule()
		if (s.Trial != nil) != key.Promo {
			t.Errorf("%s: trial %v", key, s.Trial)
		}
		if key.Flat() != (key.Tier != BillingTierEnterprise) || s.Flat != key.Flat() {
			t.Errorf("%s flat %v", key, key.Flat())
		}
		if len(s.Regular.Tiers) != 0 || (s.Trial != nil && len(s.Trial.Tiers) != 0) {
			t.Errorf("%s has tiers, which PayPal refuses in a trial cycle", key)
		}
	}
	if got := month(BillingTierEnterprise, true).Regular.Total(1); got != 19000 {
		t.Fatalf("promotion changed the regular price: %d", got)
	}
	if AnnualPromotionPercent(BillingTierBasic) != 30 || AnnualPromotionPercent(BillingTierPro) != 40 || AnnualPromotionPercent(BillingTierEnterprise) != 40 {
		t.Fatal("annual promotion percentages")
	}
}

func TestBillingPlanKeysNameTwelvePlans(t *testing.T) {
	keys := BillingPlanKeys()
	if len(keys) != 12 {
		t.Fatalf("%d plans", len(keys))
	}
	seen := map[string]bool{}
	for _, k := range keys {
		seen[k.EnvName()] = true
	}
	if len(seen) != 12 || !seen["PAYPAL_PLAN_PRO_ANNUAL_PROMO"] || !seen["PAYPAL_PLAN_ENTERPRISE_MONTHLY_REGULAR"] || !seen["PAYPAL_PLAN_BASIC_MONTHLY_PROMO"] {
		t.Fatalf("plan names %v", seen)
	}
}

func TestBillingSubjects(t *testing.T) {
	ns := BillingSubject{Kind: BillingSubjectNamespace, ID: "ns_1"}
	ent := BillingSubject{Kind: BillingSubjectEnterprise, ID: "ent_1"}
	repo := BillingSubject{Kind: BillingSubjectRepository, ID: "ws_1"}
	for _, s := range []BillingSubject{ns, ent, repo} {
		parsed, ok := ParseBillingSubject(s.String())
		if !ok || parsed != s {
			t.Fatalf("%v round trip: %v %v", s, parsed, ok)
		}
	}
	for _, bad := range []string{"", "namespace:", "account:1", "namespace:a:b", "namespace:a b", "ns_1"} {
		if _, ok := ParseBillingSubject(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	if ns.Sells(BillingTierBasic) || !ns.Sells(BillingTierPro) || ns.Sells(BillingTierEnterprise) || ns.Sells(BillingTierFree) {
		t.Fatal("a namespace buys Pro alone")
	}
	if !repo.Sells(BillingTierBasic) || repo.Sells(BillingTierPro) || repo.Sells(BillingTierEnterprise) {
		t.Fatal("a repository buys Basic alone")
	}
	if !ent.Sells(BillingTierEnterprise) || ent.Sells(BillingTierPro) {
		t.Fatal("an enterprise buys Enterprise")
	}
}

func TestBillingCheckoutValidation(t *testing.T) {
	ns := BillingSubject{Kind: BillingSubjectNamespace, ID: "ns_1"}
	ent := BillingSubject{Kind: BillingSubjectEnterprise, ID: "ent_1"}
	repo := BillingSubject{Kind: BillingSubjectRepository, ID: "ws_1"}
	for _, tc := range []struct {
		checkout BillingCheckout
		valid    bool
	}{
		{BillingCheckout{Subject: repo, Tier: BillingTierBasic, Interval: BillingMonthly}, true},
		{BillingCheckout{Subject: ns, Tier: BillingTierBasic, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: repo, Tier: BillingTierPro, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: ns, Tier: BillingTierPro, Interval: BillingAnnual}, true},
		{BillingCheckout{Subject: ent, Tier: BillingTierEnterprise, Interval: BillingAnnual, Bundles: 3}, true},
		{BillingCheckout{Subject: ent, Tier: BillingTierEnterprise, Interval: BillingMonthly}, true},
		{BillingCheckout{Subject: ns, Tier: BillingTierPro, Interval: BillingMonthly, Bundles: 2}, false},
		{BillingCheckout{Subject: ns, Tier: BillingTierEnterprise, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: ent, Tier: BillingTierPro, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: ns, Tier: BillingTierFree, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: ns, Tier: BillingTierPro, Interval: "weekly"}, false},
		{BillingCheckout{Tier: BillingTierPro, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: ent, Tier: BillingTierEnterprise, Interval: BillingMonthly, Bundles: -1}, false},
	} {
		if err := tc.checkout.Validate(); (err == nil) != tc.valid || (err != nil && !errors.Is(err, ErrValidation)) {
			t.Errorf("%+v: %v", tc.checkout, err)
		}
	}
	terms, _ := BillingTerms(BillingTierEnterprise)
	for people, bundles := range map[int]int{0: 1, 1: 1, 10: 1, 11: 2, 20: 2, 95: 10} {
		if got := terms.QuantityFor(people); got != bundles {
			t.Errorf("%d people: %d bundles, want %d", people, got, bundles)
		}
	}
	basic, _ := BillingTerms(BillingTierBasic)
	if basic.QuantityFor(20) != 1 || basic.SeatsPerUnit != 0 {
		t.Fatal("Basic has no people limit: twenty people are one plan")
	}
}

func TestBillingEntitlementFollowsTheSubscriptionState(t *testing.T) {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	later := now.Add(48 * time.Hour)
	earlier := now.Add(-time.Hour)
	pro := BillingSubscription{Provider: BillingProviderPayPal, SubscriptionID: "I-PRO", Tier: BillingTierPro, Quantity: 1, Status: BillingActive, CurrentPeriodEnd: &later}
	if e := BestEntitlement([]BillingSubscription{pro}, now); e.Tier != BillingTierPro || e.StorageBytes != 100*GiB {
		t.Fatalf("active pro: %+v", e)
	}
	cancelled := pro
	cancelled.Status = BillingCancelled
	if e := BestEntitlement([]BillingSubscription{cancelled}, now); e.Tier != BillingTierPro {
		t.Fatalf("cancelled pro keeps its tier until the period ends: %+v", e)
	}
	cancelled.CurrentPeriodEnd = &earlier
	if e := BestEntitlement([]BillingSubscription{cancelled}, now); e != FreeEntitlement() {
		t.Fatalf("cancelled pro after the period: %+v", e)
	}
	for _, status := range []BillingStatus{BillingSuspended, BillingExpired, BillingApprovalPending, BillingApproved} {
		s := pro
		s.Status = status
		if e := BestEntitlement([]BillingSubscription{s}, now); e != FreeEntitlement() {
			t.Fatalf("%s entitles: %+v", status, e)
		}
	}
	enterprise := BillingSubscription{Provider: BillingProviderPayPal, SubscriptionID: "I-ENT", Tier: BillingTierEnterprise, Quantity: 2, Status: BillingActive}
	e := BestEntitlement([]BillingSubscription{pro, enterprise}, now)
	if e.Tier != BillingTierEnterprise || e.StorageBytes != 0 || e.SubscriptionID != "I-ENT" {
		t.Fatalf("best of two: %+v", e)
	}
	// Enterprise has no storage limit, and Free's limit is for one
	// repository: their spaces are only measured. Pro caps its organization.
	if p := e.StoragePolicy(); p != (StoragePolicy{}) {
		t.Fatalf("enterprise policy %+v", p)
	}
	if p := FreeEntitlement().StoragePolicy(); p != (StoragePolicy{}) {
		t.Fatalf("free policy %+v", p)
	}
	if p := BestEntitlement([]BillingSubscription{pro}, now).StoragePolicy(); p.Validate() != nil || p.Plan != "pro" || p.IncludedBytes != 100*GiB {
		t.Fatalf("pro policy %+v", p)
	}
	// An operator's grant entitles until it ends, without asking anyone.
	grant := BillingSubscription{Provider: BillingProviderOperator, SubscriptionID: "grant-1", Tier: BillingTierEnterprise, Quantity: 1, Status: BillingActive}
	if !grant.Entitles(now) {
		t.Fatal("a grant without an end entitles")
	}
	grant.CurrentPeriodEnd = &earlier
	if grant.Entitles(now) {
		t.Fatal("an ended grant entitles")
	}
	grant.CurrentPeriodEnd = &later
	if !grant.Entitles(now) {
		t.Fatal("a grant before its end does not entitle")
	}
}

func TestBillingStoragePolicies(t *testing.T) {
	for _, tc := range []struct {
		policy StoragePolicy
		valid  bool
	}{
		{StoragePolicy{Plan: "basic", IncludedBytes: 10 * GiB}, true},
		{StoragePolicy{Plan: "basic", IncludedBytes: 11 * GiB}, false},
		{StoragePolicy{Plan: "pro", IncludedBytes: 100 * GiB}, true},
		{StoragePolicy{Plan: "pro", IncludedBytes: 100 * GiB, PayAsYouGo: true}, false},
		{StoragePolicy{Plan: StoragePlanEnterprisePool, IncludedBytes: 3 * TiB}, true},
		{StoragePolicy{Plan: StoragePlanEnterprisePool, IncludedBytes: TiB + 1}, false},
		{StoragePolicy{Plan: StoragePlanEnterprisePool}, false},
		{StoragePolicy{Plan: "unlimited", IncludedBytes: TiB}, false},
		{StoragePolicy{Plan: "gold", IncludedBytes: GiB}, false},
	} {
		if err := tc.policy.Validate(); (err == nil) != tc.valid {
			t.Errorf("%+v: %v", tc.policy, err)
		}
	}
	// A space over its plan is read-only; existing context stays readable.
	u := StorageUsage{Policy: StoragePolicy{Plan: "pro", IncludedBytes: 100 * GiB}, CurrentBytes: 101 * GiB}
	u.ProjectState(time.Now())
	if u.State != "read_only" {
		t.Fatalf("over pro: %s", u.State)
	}
	terms, _ := BillingTerms(BillingTierEnterprise)
	if terms.StorageLimited || terms.Scope != BillingUnitEnterprise || FreeTerms.Scope != BillingUnitRepository || FreeTerms.StorageBytes != GiB {
		t.Fatalf("terms %+v free %+v", terms, FreeTerms)
	}
}

func TestBillingPromotionEndsAfterItsLastSecond(t *testing.T) {
	p := BillingPromotion{Until: DefaultBillingPromotionUntil}
	if !p.Active(DefaultBillingPromotionUntil) || p.Active(DefaultBillingPromotionUntil.Add(time.Second)) {
		t.Fatal("promotion bounds")
	}
}

func TestBillingUnitsBuyOneTierEach(t *testing.T) {
	for kind, want := range map[string]BillingTier{BillingUnitRepository: BillingTierBasic, BillingUnitOrganization: BillingTierPro, BillingUnitEnterprise: BillingTierEnterprise} {
		if got, ok := BillingUnitTier(kind); !ok || got != want {
			t.Errorf("%s buys %q %v, want %q", kind, got, ok, want)
		}
	}
	for _, kind := range []string{"user", "", "namespace"} {
		if got, ok := BillingUnitTier(kind); ok {
			t.Errorf("%q buys %q", kind, got)
		}
	}
}
