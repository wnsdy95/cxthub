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
		{"basic monthly, one writer", month(BillingTierBasic, false).Regular, 1, 600},
		{"basic monthly, three writers", month(BillingTierBasic, false).Regular, 3, 1800},
		{"basic annual", year(BillingTierBasic, false).Regular, 1, 6000},
		{"basic annual first year (30%)", *year(BillingTierBasic, true).Trial, 1, 4200},
		{"basic annual first year, two writers", *year(BillingTierBasic, true).Trial, 2, 8400},
		{"basic annual after the first year", year(BillingTierBasic, true).Regular, 1, 6000},
		{"basic monthly first month", *month(BillingTierBasic, true).Trial, 3, 0},
		{"basic monthly after the first month", month(BillingTierBasic, true).Regular, 1, 600},
		{"pro monthly, one writer", month(BillingTierPro, false).Regular, 1, 800},
		{"pro monthly, five writers", month(BillingTierPro, false).Regular, 5, 4000},
		{"enterprise monthly, two bundles", month(BillingTierEnterprise, false).Regular, 2, 38000},
		{"pro annual", year(BillingTierPro, false).Regular, 1, 8000},
		{"enterprise annual", year(BillingTierEnterprise, false).Regular, 1, 190000},
		{"pro annual first year (30%)", *year(BillingTierPro, true).Trial, 1, 5600},
		{"pro annual first year, four writers", *year(BillingTierPro, true).Trial, 4, 22400},
		{"pro annual after the first year", year(BillingTierPro, true).Regular, 1, 8000},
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
		if len(s.Regular.Tiers) != 0 || (s.Trial != nil && len(s.Trial.Tiers) != 0) {
			t.Errorf("%s has tiers, which PayPal refuses in a trial cycle", key)
		}
	}
	if got := month(BillingTierEnterprise, true).Regular.Total(1); got != 19000 {
		t.Fatalf("promotion changed the regular price: %d", got)
	}
	if AnnualPromotionPercent(BillingTierBasic) != 30 || AnnualPromotionPercent(BillingTierPro) != 30 || AnnualPromotionPercent(BillingTierEnterprise) != 40 {
		t.Fatal("annual promotion percentages")
	}
}

// Twelve plans: Basic's, Pro's and Enterprise's; Basic's alone are optional.
func TestBillingPlanKeysNameTwelvePlans(t *testing.T) {
	keys := BillingPlanKeys()
	if len(keys) != 12 {
		t.Fatalf("%d plans", len(keys))
	}
	seen := map[string]bool{}
	for _, k := range keys {
		seen[k.EnvName()] = true
		if k.Optional() != (k.Tier == BillingTierBasic) {
			t.Fatalf("%s optional %v", k, k.Optional())
		}
	}
	if len(seen) != 12 || !seen["PAYPAL_PLAN_PRO_ANNUAL_PROMO"] || !seen["PAYPAL_PLAN_ENTERPRISE_MONTHLY_REGULAR"] || !seen["PAYPAL_PLAN_BASIC_MONTHLY_PROMO"] ||
		!seen["PAYPAL_PLAN_BASIC_ANNUAL_REGULAR"] {
		t.Fatalf("plan names %v", seen)
	}
	basic, ok := BillingTerms(BillingTierBasic)
	if !ok || basic.Unit != "seat" || basic.Scope != BillingScopeRepository || basic.StorageBytes != 10*GiB || basic.StoragePerUnit || !basic.StorageLimited {
		t.Fatalf("basic terms %+v", basic)
	}
	// 10 GiB for the repository, whatever its seats.
	for _, seats := range []int{1, 3, 50} {
		if basic.Storage(seats) != 10*GiB {
			t.Fatalf("%d seats: %d bytes", seats, basic.Storage(seats))
		}
	}
	for people, seats := range map[int]int{0: 1, 1: 1, 4: 4, 1200: 1000} {
		if got := basic.QuantityFor(people); got != seats {
			t.Errorf("%d writers: %d seats, want %d", people, got, seats)
		}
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
	for _, bad := range []string{"", "namespace:", "account:1", "namespace:a:b", "namespace:a b", "ns_1", "repository:"} {
		if _, ok := ParseBillingSubject(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	if ns.Sells(BillingTierBasic) || !ns.Sells(BillingTierPro) || ns.Sells(BillingTierEnterprise) || ns.Sells(BillingTierFree) {
		t.Fatal("a namespace buys Pro alone")
	}
	if !ent.Sells(BillingTierEnterprise) || ent.Sells(BillingTierPro) {
		t.Fatal("an enterprise buys Enterprise")
	}
	if !repo.Sells(BillingTierBasic) || repo.Sells(BillingTierPro) || repo.Sells(BillingTierEnterprise) {
		t.Fatal("a repository buys Basic alone")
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
		{BillingCheckout{Subject: ns, Tier: BillingTierBasic, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: repo, Tier: BillingTierBasic, Interval: BillingMonthly}, true},
		{BillingCheckout{Subject: repo, Tier: BillingTierBasic, Interval: BillingAnnual, Quantity: 4}, true},
		{BillingCheckout{Subject: repo, Tier: BillingTierPro, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: repo, Tier: BillingTierBasic, Interval: BillingMonthly, Quantity: -1}, false},
		{BillingCheckout{Subject: ns, Tier: BillingTierPro, Interval: BillingAnnual}, true},
		{BillingCheckout{Subject: ns, Tier: BillingTierPro, Interval: BillingMonthly, Quantity: 7}, true},
		{BillingCheckout{Subject: ent, Tier: BillingTierEnterprise, Interval: BillingAnnual, Quantity: 3}, true},
		{BillingCheckout{Subject: ent, Tier: BillingTierEnterprise, Interval: BillingMonthly}, true},
		{BillingCheckout{Subject: ns, Tier: BillingTierEnterprise, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: ent, Tier: BillingTierPro, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: ns, Tier: BillingTierFree, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: ns, Tier: BillingTierPro, Interval: "weekly"}, false},
		{BillingCheckout{Tier: BillingTierPro, Interval: BillingMonthly}, false},
		{BillingCheckout{Subject: ent, Tier: BillingTierEnterprise, Interval: BillingMonthly, Quantity: -1}, false},
		{BillingCheckout{Subject: ns, Tier: BillingTierPro, Interval: BillingMonthly, Quantity: -2}, false},
	} {
		if err := tc.checkout.Validate(); (err == nil) != tc.valid || (err != nil && !errors.Is(err, ErrValidation)) {
			t.Errorf("%+v: %v", tc.checkout, err)
		}
	}
	terms, _ := BillingTerms(BillingTierEnterprise)
	for people, bundles := range map[int]int{0: 1, 1: 1, 10: 1, 11: 2, 20: 2, 95: 10, 1500: 100} {
		if got := terms.QuantityFor(people); got != bundles {
			t.Errorf("%d people: %d bundles, want %d", people, got, bundles)
		}
	}
	// A contract counts every person, past PayPal's 100 bundles.
	for people, bundles := range map[int]int{0: 1, 95: 10, 1000: 100, 1001: 101, 1500: 150, 10001: 1001} {
		if got := terms.PeopleQuantity(people); got != bundles {
			t.Errorf("%d people under a contract: %d bundles, want %d", people, got, bundles)
		}
	}
	pro, _ := BillingTerms(BillingTierPro)
	for people, seats := range map[int]int{0: 1, 1: 1, 3: 3, 20: 20, 1000: 1000, 1500: 1000} {
		if got := pro.QuantityFor(people); got != seats {
			t.Errorf("%d writers: %d seats, want %d", people, got, seats)
		}
	}
	for seats, storage := range map[int]int64{1: 10 * GiB, 3: 30 * GiB, 25: 250 * GiB} {
		if got := pro.Storage(seats); got != storage {
			t.Errorf("%d seats: %d bytes, want %d", seats, got, storage)
		}
	}
}

func TestBillingEntitlementFollowsTheSubscriptionState(t *testing.T) {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	later := now.Add(48 * time.Hour)
	earlier := now.Add(-time.Hour)
	pro := BillingSubscription{Provider: BillingProviderPayPal, SubscriptionID: "I-PRO", Tier: BillingTierPro, Quantity: 3, Status: BillingActive, CurrentPeriodEnd: &later}
	if e := BestEntitlement([]BillingSubscription{pro}, now); e.Tier != BillingTierPro || e.StorageBytes != 30*GiB || e.Quantity != 3 {
		t.Fatalf("active pro: %+v", e)
	}
	// Basic: 10 GiB for its repository, whatever its seats; it puts nothing
	// on a space.
	basic := BillingSubscription{Provider: BillingProviderPayPal, SubscriptionID: "I-BASIC", Tier: BillingTierBasic, Quantity: 3, Status: BillingActive, CurrentPeriodEnd: &later}
	be := BestEntitlement([]BillingSubscription{basic}, now)
	if be.Tier != BillingTierBasic || be.StorageBytes != 10*GiB || be.Quantity != 3 {
		t.Fatalf("basic entitles: %+v", be)
	}
	if p := be.StoragePolicy(); p != (StoragePolicy{}) {
		t.Fatalf("basic puts %+v on a space", p)
	}
	if p := RepositoryStoragePolicy(RepositoryNotCovered, be, false); p.Plan != RepositoryStorageBasic || p.IncludedBytes != 10*GiB || p.Validate() != nil {
		t.Fatalf("basic repository policy %+v", p)
	}
	if p := RepositoryStoragePolicy(RepositoryNotCovered, FreeEntitlement(), false); p.Plan != RepositoryStorageFree || p.IncludedBytes != GiB {
		t.Fatalf("free repository policy %+v", p)
	}
	for _, cover := range []RepositoryStorageCover{RepositoryCoveredBySpace, RepositoryCoveredByOperator} {
		if p := RepositoryStoragePolicy(cover, be, false); p != (StoragePolicy{}) {
			t.Fatalf("covered repository policy %+v", p)
		}
	}
	if p := RepositoryStoragePolicy(RepositoryLikeBasic, FreeEntitlement(), false); p.Plan != RepositoryStorageBasic || p.IncludedBytes != 10*GiB {
		t.Fatalf("beside a Basic in a trial: %+v", p)
	}
	// A public repository is free with no storage limit, with or without a
	// Basic subscription and whatever covers it.
	for _, cover := range []RepositoryStorageCover{RepositoryNotCovered, RepositoryCoveredBySpace, RepositoryCoveredByOperator, RepositoryLikeBasic} {
		for _, own := range []BillingEntitlement{FreeEntitlement(), be} {
			if p := RepositoryStoragePolicy(cover, own, true); p != (StoragePolicy{}) {
				t.Fatalf("public repository policy %+v (cover %d, own %s)", p, cover, own.Tier)
			}
		}
	}
	if e := BestEntitlement([]BillingSubscription{basic, pro}, now); e.Tier != BillingTierPro {
		t.Fatalf("pro gives more than basic: %+v", e)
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
	// repository: their spaces are only measured. Pro caps its space.
	if p := e.StoragePolicy(); p != (StoragePolicy{}) {
		t.Fatalf("enterprise policy %+v", p)
	}
	if p := FreeEntitlement().StoragePolicy(); p != (StoragePolicy{}) {
		t.Fatalf("free policy %+v", p)
	}
	if p := BestEntitlement([]BillingSubscription{pro}, now).StoragePolicy(); p.Validate() != nil || p.Plan != "pro" || p.IncludedBytes != 30*GiB {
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

// A trial gives its plan until its end, is told from a grant and from what is
// paid for, and is never what lasts.
func TestBillingTrialEntitlement(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	end := now.Add(14 * 24 * time.Hour)
	trial := BillingSubscription{Provider: BillingProviderOperator, SubscriptionID: "trial-1", PlanID: BillingPlanTrial, Tier: BillingTierPro, Interval: BillingMonthly,
		Quantity: 1, Status: BillingActive, CurrentPeriodEnd: &end}
	subs := []BillingSubscription{trial}
	if e := BestEntitlement(subs, end.Add(-time.Second)); e.Tier != BillingTierPro || e.StorageBytes != 10*GiB || e.SubscriptionID != "trial-1" || !e.Trial {
		t.Fatalf("before the end: %+v", e)
	}
	for _, at := range []time.Time{end, end.Add(time.Second)} {
		if e := BestEntitlement(subs, at); e != FreeEntitlement() {
			t.Fatalf("at %s: %+v", at, e)
		}
	}
	if e := LastingEntitlement(subs, now); e != FreeEntitlement() || len(subs) != 1 || !subs[0].IsPlanTrial() {
		t.Fatalf("a trial lasts: %+v, of %+v", e, subs)
	}
	grant, paid := trial, trial
	grant.SubscriptionID, grant.PlanID = "grant-1", "operator"
	paid.SubscriptionID, paid.Provider = "I-PRO", BillingProviderPayPal
	for _, s := range []BillingSubscription{grant, paid} {
		if s.IsPlanTrial() {
			t.Fatalf("no trial: %+v", s)
		}
		// Of two that give the same, the one that is no trial counts,
		// whatever their order.
		for _, both := range [][]BillingSubscription{{trial, s}, {s, trial}} {
			if e := BestEntitlement(both, now); e.SubscriptionID != s.SubscriptionID || e.Trial {
				t.Fatalf("best of a trial and %s: %+v", s.SubscriptionID, e)
			}
		}
	}
	more := trial
	more.Quantity = 3
	if e := BestEntitlement([]BillingSubscription{paid, more}, now); !e.Trial || e.StorageBytes != 30*GiB {
		t.Fatalf("a trial that gives more: %+v", e)
	}
	if e := LastingEntitlement([]BillingSubscription{paid, more}, now); e.SubscriptionID != "I-PRO" {
		t.Fatalf("what lasts beside it: %+v", e)
	}
}

func TestBillingTrialStorage(t *testing.T) {
	for _, tc := range []struct{ included, own, want int64 }{
		{10 * GiB, 0, 10 * GiB},
		{10 * GiB, 3 * GiB, 10 * GiB},
		{10 * GiB, 10 * GiB, 10 * GiB},
		{10 * GiB, 11 * GiB, 20 * GiB},
		{50 * GiB, 21 * GiB, 50 * GiB},
		// The most a space on Pro can have.
		{10 * GiB, 10_001 * GiB, 10_000 * GiB},
	} {
		got := TrialStorage(tc.included, tc.own)
		if got != tc.want || (StoragePolicy{Plan: "pro", IncludedBytes: got}).Validate() != nil {
			t.Errorf("a trial of %d GiB with %d GiB of its own: %d GiB, want %d", tc.included/GiB, tc.own/GiB, got/GiB, tc.want/GiB)
		}
	}
}

func TestBillingStoragePolicies(t *testing.T) {
	for _, tc := range []struct {
		policy StoragePolicy
		valid  bool
	}{
		{StoragePolicy{Plan: "basic", IncludedBytes: 10 * GiB}, true},
		{StoragePolicy{Plan: "basic", IncludedBytes: 11 * GiB}, false},
		{StoragePolicy{Plan: "basic", IncludedBytes: 20 * GiB}, false},
		{StoragePolicy{Plan: "pro", IncludedBytes: 10 * GiB}, true},
		{StoragePolicy{Plan: "pro", IncludedBytes: 100 * GiB}, true},
		{StoragePolicy{Plan: "pro", IncludedBytes: 15 * GiB}, false},
		{StoragePolicy{Plan: "pro"}, false},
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
	pro, _ := BillingTerms(BillingTierPro)
	if terms.StorageLimited || terms.Scope != BillingScopeEnterprise || FreeTerms.Scope != BillingScopeRepository || FreeTerms.StorageBytes != GiB ||
		pro.Scope != BillingScopeSpace || !pro.StoragePerUnit || pro.Unit != "seat" {
		t.Fatalf("terms %+v pro %+v free %+v", terms, pro, FreeTerms)
	}
}

func TestBillingPromotionEndsAfterItsLastSecond(t *testing.T) {
	p := BillingPromotion{Until: DefaultBillingPromotionUntil}
	if !p.Active(DefaultBillingPromotionUntil) || p.Active(DefaultBillingPromotionUntil.Add(time.Second)) {
		t.Fatal("promotion bounds")
	}
}

// A repository buys Basic, a personal space and an organization Pro, an
// enterprise Enterprise.
func TestBillingKindsBuyOneTierEach(t *testing.T) {
	for kind, want := range map[string]BillingTier{"repository": BillingTierBasic, "user": BillingTierPro, "organization": BillingTierPro, "enterprise": BillingTierEnterprise} {
		if got, ok := BillingKindTier(kind); !ok || got != want {
			t.Errorf("%s buys %q %v, want %q", kind, got, ok, want)
		}
	}
	for _, kind := range []string{"", "namespace", "team"} {
		if got, ok := BillingKindTier(kind); ok {
			t.Errorf("%q buys %q", kind, got)
		}
	}
}

func TestBillingNextPayment(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	at := func(years, months, days int) *time.Time { v := now.AddDate(years, months, days); return &v }
	paypal := func(tier BillingTier, interval BillingInterval, promo bool, quantity int, activated, next *time.Time) BillingSubscription {
		return BillingSubscription{Provider: BillingProviderPayPal, Tier: tier, Interval: interval, Promo: promo, Quantity: quantity, Status: BillingActive, ActivatedAt: activated, CurrentPeriodEnd: next}
	}
	with := func(s BillingSubscription, change func(*BillingSubscription)) BillingSubscription {
		change(&s)
		return s
	}
	monthly := paypal(BillingTierPro, BillingMonthly, false, 5, at(0, -3, 0), at(0, 0, 9))
	for _, tc := range []struct {
		name string
		sub  BillingSubscription
		want int64
	}{
		{"monthly seats", monthly, 5 * 800},
		{"annual seats", paypal(BillingTierBasic, BillingAnnual, false, 2, at(0, -3, 0), at(0, 9, 0)), 2 * 6000},
		{"annual bundles", paypal(BillingTierEnterprise, BillingAnnual, false, 3, at(0, 0, 0), at(1, 0, 0)), 3 * 190000},
		// The free month and the discounted year were the first cycle: what
		// comes next is the regular price.
		{"the free month", paypal(BillingTierPro, BillingMonthly, true, 5, at(0, 0, -20), at(0, 0, 11)), 5 * 800},
		{"the discounted year", paypal(BillingTierPro, BillingAnnual, true, 5, at(0, -2, 0), at(0, 10, 0)), 5 * 8000},
		{"long after the promotion", paypal(BillingTierPro, BillingMonthly, true, 5, at(-1, 0, 0), at(0, 0, 1)), 5 * 800},
		// A billing time at the activation may be the promotional charge.
		{"the discounted year not charged yet", paypal(BillingTierPro, BillingAnnual, true, 5, at(0, 0, 0), at(0, 0, 1)), 0},
		{"a promotion without an activation", paypal(BillingTierPro, BillingAnnual, true, 5, nil, at(0, 10, 0)), 0},
		{"no billing time", with(monthly, func(s *BillingSubscription) { s.CurrentPeriodEnd = nil }), 0},
		{"a billing time gone by", with(monthly, func(s *BillingSubscription) { s.CurrentPeriodEnd = at(0, 0, -1) }), 0},
		{"cancelled", with(monthly, func(s *BillingSubscription) { s.Status = BillingCancelled }), 0},
		{"suspended", with(monthly, func(s *BillingSubscription) { s.Status = BillingSuspended }), 0},
		{"ended by its enterprise's plan", with(monthly, func(s *BillingSubscription) { s.EndedAt = at(0, 0, -1) }), 0},
		{"an operator's grant", with(monthly, func(s *BillingSubscription) { s.Provider = BillingProviderOperator }), 0},
	} {
		if got, ok := tc.sub.NextRegularPayment(now); got != tc.want || ok != (tc.want > 0) {
			t.Errorf("%s: %d %v, want %d", tc.name, got, ok, tc.want)
		}
	}
}
