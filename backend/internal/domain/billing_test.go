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
		{"basic one person", month(BillingTierBasic, false).Regular, 1, 1200},
		{"basic five people", month(BillingTierBasic, false).Regular, 5, 1200 + 4*800},
		{"pro three people", month(BillingTierPro, false).Regular, 3, 2400},
		{"pro four people", month(BillingTierPro, false).Regular, 4, 3600},
		{"pro seventeen people", month(BillingTierPro, false).Regular, 17, 19200},
		{"pro eighteen people", month(BillingTierPro, false).Regular, 18, 20400},
		{"unlimited two bundles", month(BillingTierUnlimited, false).Regular, 2, 19400},
		{"basic annual", year(BillingTierBasic, false).Regular, 2, 12000 + 8000},
		{"pro annual", year(BillingTierPro, false).Regular, 3, 24000},
		{"unlimited annual", year(BillingTierUnlimited, false).Regular, 1, 97000},
		// The Basic and Pro first-year offers are flat: one price for the
		// included people, charged with no quantity.
		{"basic annual first year", *year(BillingTierBasic, true).Trial, 1, 8400},
		{"basic annual after the first year", year(BillingTierBasic, true).Regular, 1, 12000},
		{"pro annual first year", *year(BillingTierPro, true).Trial, 1, 14400},
		{"pro annual after the first year", year(BillingTierPro, true).Regular, 1, 24000},
		{"unlimited annual first year", *year(BillingTierUnlimited, true).Trial, 1, 58200},
		{"monthly first month", *month(BillingTierPro, true).Trial, 7, 0},
	} {
		if got := tc.price.Total(tc.quantity); got != tc.cents {
			t.Errorf("%s: %d cents, want %d", tc.name, got, tc.cents)
		}
	}
	if month(BillingTierBasic, false).Trial != nil || year(BillingTierPro, false).Trial != nil {
		t.Fatal("a regular plan has a trial cycle")
	}
	if got := month(BillingTierUnlimited, true).Regular.Total(1); got != 9700 {
		t.Fatalf("promotion changed the regular price: %d", got)
	}
	for _, key := range BillingPlanKeys() {
		want := key.Promo && key.Interval == BillingAnnual && key.Tier != BillingTierUnlimited
		if key.Flat() != want || key.Schedule().Flat != want {
			t.Errorf("%s flat %v", key, key.Flat())
		}
	}
	if s := year(BillingTierPro, true); len(s.Regular.Tiers) != 0 || len(s.Trial.Tiers) != 0 {
		t.Fatal("a flat plan has tiers, which PayPal refuses in a trial cycle")
	}
}

func TestBillingFlatOfferCoversItsIncludedPeople(t *testing.T) {
	now := time.Now()
	end := now.Add(300 * 24 * time.Hour)
	flat := BillingSubscription{Tier: BillingTierPro, Interval: BillingAnnual, Promo: true, Quantity: 1, Status: BillingActive, PromoEndsAt: &end}
	if flat.Seats() != 3 || !flat.InPromotion(now) {
		t.Fatalf("flat pro: %d seats, in promotion %v", flat.Seats(), flat.InPromotion(now))
	}
	if e := BestEntitlement([]BillingSubscription{flat}, now); e.Seats != 3 || e.Quantity != 3 || e.StorageBytes != 100*GiB {
		t.Fatalf("flat pro entitlement %+v", e)
	}
	moved := flat
	moved.Promo, moved.Quantity = false, 7
	if moved.Seats() != 7 || !moved.InPromotion(now) {
		t.Fatal("a subscription moved to the regular plan keeps its promotion period and counts its quantity")
	}
	if PromotionSeatCap(BillingTierPro) != 10 || PromotionSeatCap(BillingTierBasic) != 5 || PromotionSeatCap(BillingTierUnlimited) != 0 {
		t.Fatal("promotion caps")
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
	if len(seen) != 12 || !seen["PAYPAL_PLAN_PRO_ANNUAL_PROMO"] || !seen["PAYPAL_PLAN_UNLIMITED_MONTHLY_REGULAR"] {
		t.Fatalf("plan names %v", seen)
	}
}

func TestBillingCheckoutQuantity(t *testing.T) {
	for _, tc := range []struct {
		checkout BillingCheckout
		quantity int
		invalid  bool
	}{
		{BillingCheckout{Tier: BillingTierBasic, Interval: BillingMonthly, Seats: 1}, 1, false},
		{BillingCheckout{Tier: BillingTierBasic, Interval: BillingAnnual, Seats: 5}, 5, false},
		{BillingCheckout{Tier: BillingTierBasic, Interval: BillingMonthly, Seats: 6}, 0, true},
		// Pro includes three people: fewer still buys three.
		{BillingCheckout{Tier: BillingTierPro, Interval: BillingMonthly, Seats: 1}, 3, false},
		{BillingCheckout{Tier: BillingTierPro, Interval: BillingMonthly, Seats: 17}, 17, false},
		// Unlimited counts bundles of ten.
		{BillingCheckout{Tier: BillingTierUnlimited, Interval: BillingMonthly, Seats: 1}, 1, false},
		{BillingCheckout{Tier: BillingTierUnlimited, Interval: BillingMonthly, Seats: 11}, 2, false},
		{BillingCheckout{Tier: BillingTierUnlimited, Interval: BillingAnnual, Seats: 20}, 2, false},
		{BillingCheckout{Tier: BillingTierFree, Interval: BillingMonthly, Seats: 1}, 0, true},
		{BillingCheckout{Tier: BillingTierPro, Interval: "weekly", Seats: 3}, 0, true},
		{BillingCheckout{Tier: BillingTierPro, Interval: BillingMonthly, Seats: 0}, 0, true},
	} {
		q, err := tc.checkout.Quantity()
		if tc.invalid {
			if !errors.Is(err, ErrValidation) {
				t.Errorf("%+v: %v, want a validation error", tc.checkout, err)
			}
			continue
		}
		if err != nil || q != tc.quantity {
			t.Errorf("%+v: %d %v, want %d", tc.checkout, q, err, tc.quantity)
		}
	}
}

func TestBillingEntitlementFollowsTheSubscriptionState(t *testing.T) {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	later := now.Add(48 * time.Hour)
	earlier := now.Add(-time.Hour)
	pro := BillingSubscription{SubscriptionID: "I-PRO", Tier: BillingTierPro, Quantity: 4, Status: BillingActive, CurrentPeriodEnd: &later}
	if e := BestEntitlement([]BillingSubscription{pro}, now); e.Tier != BillingTierPro || e.Seats != 4 || e.StorageBytes != 100*GiB {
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
	unlimited := BillingSubscription{SubscriptionID: "I-UNL", Tier: BillingTierUnlimited, Quantity: 2, Status: BillingActive}
	e := BestEntitlement([]BillingSubscription{pro, unlimited}, now)
	if e.Tier != BillingTierUnlimited || e.Seats != 20 || e.StorageBytes != 2*TiB || e.SubscriptionID != "I-UNL" {
		t.Fatalf("best of two: %+v", e)
	}
	if p := e.StoragePolicy(); p.Validate() != nil || p.Plan != "unlimited" || p.IncludedBytes != 2*TiB {
		t.Fatalf("unlimited policy %+v", p)
	}
	if p := FreeEntitlement().StoragePolicy(); p.Validate() != nil || p.Plan != "free" || p.IncludedBytes != GiB {
		t.Fatalf("free policy %+v", p)
	}
	if free := FreeEntitlement(); !free.Covers(1000) || !free.UnlimitedSeats {
		t.Fatal("Free limits the people with write access")
	}
	if e := BestEntitlement([]BillingSubscription{pro}, now); e.Covers(5) || !e.Covers(4) {
		t.Fatalf("pro for four covers %+v", e)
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
		{StoragePolicy{Plan: "unlimited", IncludedBytes: 3 * TiB}, true},
		{StoragePolicy{Plan: "unlimited", IncludedBytes: TiB + 1}, false},
		{StoragePolicy{Plan: "unlimited"}, false},
		{StoragePolicy{Plan: "gold", IncludedBytes: GiB}, false},
	} {
		if err := tc.policy.Validate(); (err == nil) != tc.valid {
			t.Errorf("%+v: %v", tc.policy, err)
		}
	}
	// A space over its plan is read-only; existing context stays readable.
	u := StorageUsage{Policy: FreeEntitlement().StoragePolicy(), CurrentBytes: 2 * GiB}
	u.ProjectState(time.Now())
	if u.State != "read_only" {
		t.Fatalf("over free: %s", u.State)
	}
}

func TestBillingPromotionEndsAfterItsLastSecond(t *testing.T) {
	p := BillingPromotion{Until: DefaultBillingPromotionUntil}
	if !p.Active(DefaultBillingPromotionUntil) || p.Active(DefaultBillingPromotionUntil.Add(time.Second)) {
		t.Fatal("promotion bounds")
	}
}
