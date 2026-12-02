package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Billing on a hosted CXTHub: the plans an account buys from a payment
// provider, what a plan entitles the spaces the account owns to, and the state
// of a provider subscription as this server last read it from the provider.
//
// Amounts never come from a client. A checkout names a tier, an interval and
// a number of people; the server turns the people into the provider quantity
// and picks the provider plan, which holds the price. The prices below are the
// ones those provider plans are created with, and the server reads every
// configured plan back from the provider and refuses a checkout on one whose
// prices differ from these (BillingPlanKey.Schedule).

// TiB is a tebibyte.
const TiB int64 = 1 << 40

// BillingOperatorAlertBytes is the storage of one space above which the
// operator is told: until conversation documents move to object storage, a
// space that holds more costs more to keep in the database than Unlimited
// earns.
const BillingOperatorAlertBytes = 300 * GiB

type BillingTier string

const (
	BillingTierFree      BillingTier = "free"
	BillingTierBasic     BillingTier = "basic"
	BillingTierPro       BillingTier = "pro"
	BillingTierUnlimited BillingTier = "unlimited"
)

// rank orders tiers by what they give; a space owned by several accounts
// takes the best entitlement among its owners.
func (t BillingTier) rank() int {
	switch t {
	case BillingTierBasic:
		return 1
	case BillingTierPro:
		return 2
	case BillingTierUnlimited:
		return 3
	}
	return 0
}

type BillingInterval string

const (
	BillingMonthly BillingInterval = "monthly"
	BillingAnnual  BillingInterval = "annual"
)

func (i BillingInterval) Valid() bool { return i == BillingMonthly || i == BillingAnnual }

// BillingPlanTerms is what one paid tier sells: the quantity a provider
// subscription carries, how many people a unit of it covers, and the storage
// it entitles each space of its owner to.
type BillingPlanTerms struct {
	Tier BillingTier `json:"tier"`
	// Unit is what the provider quantity counts: "seat" (one person) or
	// "bundle" (ten people, Unlimited).
	Unit           string `json:"unit"`
	SeatsPerUnit   int    `json:"seats_per_unit"`
	IncludedSeats  int    `json:"included_seats"`
	MinQuantity    int    `json:"min_quantity"`
	MaxQuantity    int    `json:"max_quantity"`
	StorageBytes   int64  `json:"storage_bytes"`
	StoragePerUnit bool   `json:"storage_per_unit"`
	// UnlimitedSeats is a tier that gives write access to any number of
	// people: Free (user decision, 2026-12-02).
	UnlimitedSeats bool `json:"unlimited_seats,omitempty"`
}

// FreeTerms is what an account without an entitling subscription has: any
// number of people with write access, and 1 GiB in each space it owns.
var FreeTerms = BillingPlanTerms{Tier: BillingTierFree, Unit: "seat", SeatsPerUnit: 1, MinQuantity: 1, MaxQuantity: 1, StorageBytes: GiB, UnlimitedSeats: true}

var billingTerms = map[BillingTier]BillingPlanTerms{
	// Basic: one person included, up to five.
	BillingTierBasic: {Tier: BillingTierBasic, Unit: "seat", SeatsPerUnit: 1, IncludedSeats: 1, MinQuantity: 1, MaxQuantity: 5, StorageBytes: 10 * GiB},
	// Pro: three people included, no fixed maximum; the bound only keeps a
	// quantity a provider accepts.
	BillingTierPro: {Tier: BillingTierPro, Unit: "seat", SeatsPerUnit: 1, IncludedSeats: 3, MinQuantity: 3, MaxQuantity: 1000, StorageBytes: 100 * GiB},
	// Unlimited: bundles of ten people; each bundle adds 1 TiB of fair use.
	BillingTierUnlimited: {Tier: BillingTierUnlimited, Unit: "bundle", SeatsPerUnit: 10, IncludedSeats: 10, MinQuantity: 1, MaxQuantity: 100, StorageBytes: TiB, StoragePerUnit: true},
}

// BillingTerms answers the terms of a paid tier.
func BillingTerms(tier BillingTier) (BillingPlanTerms, bool) {
	t, ok := billingTerms[tier]
	return t, ok
}

// Seats is how many people a quantity covers.
func (t BillingPlanTerms) Seats(quantity int) int { return quantity * t.SeatsPerUnit }

// Storage is what a quantity entitles each owned space to.
func (t BillingPlanTerms) Storage(quantity int) int64 {
	if t.StoragePerUnit {
		return int64(quantity) * t.StorageBytes
	}
	return t.StorageBytes
}

// QuantityForSeats is the provider quantity that covers a number of people:
// never below what the tier includes, refused above what it allows.
func (t BillingPlanTerms) QuantityForSeats(seats int) (int, error) {
	if seats < 1 {
		return 0, fmt.Errorf("%w: seats must be at least 1", ErrValidation)
	}
	q := (seats + t.SeatsPerUnit - 1) / t.SeatsPerUnit
	q = max(q, t.MinQuantity)
	if q > t.MaxQuantity {
		return 0, fmt.Errorf("%w: %s covers at most %d people", ErrValidation, t.Tier, t.Seats(t.MaxQuantity))
	}
	return q, nil
}

// BillingPriceTier is one step of a tiered price: each unit from First to
// Last costs Cents. Last 0 means the step has no upper end.
type BillingPriceTier struct {
	First int   `json:"first"`
	Last  int   `json:"last"`
	Cents int64 `json:"cents"`
}

// BillingCyclePrice is the price of one billing cycle. A free cycle has no
// price; a fixed one charges FixedCents for every unit; a tiered one charges
// each unit at the price of its own step.
type BillingCyclePrice struct {
	Free       bool               `json:"free,omitempty"`
	FixedCents int64              `json:"fixed_cents,omitempty"`
	Tiers      []BillingPriceTier `json:"tiers,omitempty"`
}

// Total is what the cycle charges for a quantity, in cents.
func (p BillingCyclePrice) Total(quantity int) int64 {
	if p.Free || quantity <= 0 {
		return 0
	}
	if len(p.Tiers) == 0 {
		return int64(quantity) * p.FixedCents
	}
	var total int64
	for _, tier := range p.Tiers {
		last := tier.Last
		if last == 0 || last > quantity {
			last = quantity
		}
		if last >= tier.First {
			total += int64(last-tier.First+1) * tier.Cents
		}
	}
	return total
}

func (p BillingCyclePrice) scaled(numerator, denominator int64) BillingCyclePrice {
	out := BillingCyclePrice{Free: p.Free, FixedCents: p.FixedCents * numerator / denominator}
	for _, tier := range p.Tiers {
		out.Tiers = append(out.Tiers, BillingPriceTier{First: tier.First, Last: tier.Last, Cents: tier.Cents * numerator / denominator})
	}
	return out
}

// BillingSchedule is a plan's billing cycles: an optional trial cycle, which
// runs once, then the regular cycle, which repeats until cancelled.
type BillingSchedule struct {
	Trial   *BillingCyclePrice `json:"trial,omitempty"`
	Regular BillingCyclePrice  `json:"regular"`
	// Flat is a plan without a quantity: its prices are for the people the
	// tier includes (BillingPlanKey.Flat).
	Flat bool `json:"flat,omitempty"`
}

var monthlyPrices = map[BillingTier]BillingCyclePrice{
	// The first person $12, persons two to five $8 each.
	BillingTierBasic: {Tiers: []BillingPriceTier{{First: 1, Last: 1, Cents: 1200}, {First: 2, Last: 5, Cents: 800}}},
	// Persons one to three $8 each ($24 together), from the fourth $12 each.
	BillingTierPro: {Tiers: []BillingPriceTier{{First: 1, Last: 3, Cents: 800}, {First: 4, Cents: 1200}}},
	// $97 for each bundle of ten people.
	BillingTierUnlimited: {FixedCents: 9700},
}

// annualPromotionPercent is the share of the annual price the launch
// promotion takes off the first year.
var annualPromotionPercent = map[BillingTier]int64{BillingTierBasic: 30, BillingTierPro: 40, BillingTierUnlimited: 40}

// AnnualPromotionPercent answers the first-year discount of a tier's annual
// launch promotion.
func AnnualPromotionPercent(tier BillingTier) int64 { return annualPromotionPercent[tier] }

// promotionSeatCap is the most people a subscription may cover while its
// promotion period runs (BillingSubscription.InPromotion): people added then
// cost nothing until the renewal. Unlimited has no cap of its own.
var promotionSeatCap = map[BillingTier]int{BillingTierBasic: 5, BillingTierPro: 10}

// PromotionSeatCap answers the most people a tier covers during a promotion
// period, 0 when only the tier's own maximum applies.
func PromotionSeatCap(tier BillingTier) int { return promotionSeatCap[tier] }

// BillingPlanKey names one of the provider plans: three paid tiers, monthly or
// annual, with or without the launch promotion. The promotion is a first
// month free on a monthly plan and a first year at a discount on an annual
// one, over the whole subscription including the extra people.
type BillingPlanKey struct {
	Tier     BillingTier     `json:"tier"`
	Interval BillingInterval `json:"interval"`
	Promo    bool            `json:"promo"`
}

// BillingPlanKeys lists the twelve provider plans.
func BillingPlanKeys() []BillingPlanKey {
	var keys []BillingPlanKey
	for _, tier := range []BillingTier{BillingTierBasic, BillingTierPro, BillingTierUnlimited} {
		for _, interval := range []BillingInterval{BillingMonthly, BillingAnnual} {
			for _, promo := range []bool{true, false} {
				keys = append(keys, BillingPlanKey{Tier: tier, Interval: interval, Promo: promo})
			}
		}
	}
	return keys
}

// EnvName is the configuration variable that holds the plan's provider ID,
// for example PAYPAL_PLAN_PRO_ANNUAL_PROMO.
func (k BillingPlanKey) EnvName() string {
	kind := "REGULAR"
	if k.Promo {
		kind = "PROMO"
	}
	return "PAYPAL_PLAN_" + strings.ToUpper(string(k.Tier)) + "_" + strings.ToUpper(string(k.Interval)) + "_" + kind
}

func (k BillingPlanKey) String() string { return k.EnvName() }

// Flat says whether a plan is sold for the people its tier includes, without
// a quantity: the first-year offers of Basic and Pro annual (one and three
// people). PayPal takes no tiered price in a trial cycle, so these two hold a
// fixed price for their included people. Adding people to a subscription on
// one moves it to the tier's regular annual plan with the new quantity
// (BillingService.ChangeSeats): the people are added at once, nothing more is
// charged for the rest of the first year, and from the renewal everyone is
// charged at the regular price.
func (k BillingPlanKey) Flat() bool {
	return k.Promo && k.Interval == BillingAnnual && (k.Tier == BillingTierBasic || k.Tier == BillingTierPro)
}

// Schedule answers the prices the provider plan must hold.
func (k BillingPlanKey) Schedule() BillingSchedule {
	regular := monthlyPrices[k.Tier]
	if k.Interval == BillingAnnual {
		regular = regular.scaled(10, 1)
	}
	if k.Flat() {
		terms := billingTerms[k.Tier]
		total := BillingCyclePrice{FixedCents: regular.Total(terms.IncludedSeats)}
		trial := total.scaled(100-annualPromotionPercent[k.Tier], 100)
		return BillingSchedule{Trial: &trial, Regular: total, Flat: true}
	}
	s := BillingSchedule{Regular: regular}
	if k.Promo {
		trial := BillingCyclePrice{Free: true}
		if k.Interval == BillingAnnual {
			trial = regular.scaled(100-annualPromotionPercent[k.Tier], 100)
		}
		s.Trial = &trial
	}
	return s
}

// BillingPromotion is the launch promotion: checkouts up to and including
// Until use the promotion plans, an account's first paid subscription only.
type BillingPromotion struct {
	Until time.Time
}

// DefaultBillingPromotionUntil is when the launch promotion ends unless
// BILLING_PROMO_UNTIL says otherwise.
var DefaultBillingPromotionUntil = time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)

func (p BillingPromotion) Active(now time.Time) bool { return !now.After(p.Until) }

// BillingStatus is a provider subscription status, as PayPal names them.
type BillingStatus string

const (
	BillingApprovalPending BillingStatus = "APPROVAL_PENDING"
	BillingApproved        BillingStatus = "APPROVED"
	BillingActive          BillingStatus = "ACTIVE"
	BillingSuspended       BillingStatus = "SUSPENDED"
	BillingCancelled       BillingStatus = "CANCELLED"
	BillingExpired         BillingStatus = "EXPIRED"
)

func (s BillingStatus) Valid() bool {
	switch s {
	case BillingApprovalPending, BillingApproved, BillingActive, BillingSuspended, BillingCancelled, BillingExpired:
		return true
	}
	return false
}

// BillingProviderPayPal is the only provider.
const BillingProviderPayPal = "paypal"

// BillingSubscription is one provider subscription of an account, as this
// server last read it from the provider. CurrentPeriodEnd is the end of the
// period paid for (or of the trial): the provider's next billing time while
// the subscription is active, kept as it was when the subscription is
// cancelled, so that a cancelled subscription keeps its tier until then.
type BillingSubscription struct {
	AccountID        string          `json:"-"`
	Provider         string          `json:"provider"`
	SubscriptionID   string          `json:"subscription_id"`
	PlanID           string          `json:"-"`
	Tier             BillingTier     `json:"tier"`
	Interval         BillingInterval `json:"interval"`
	Quantity         int             `json:"quantity"`
	Status           BillingStatus   `json:"status"`
	CurrentPeriodEnd *time.Time      `json:"current_period_end"`
	Promo            bool            `json:"promo"`
	ActivatedAt      *time.Time      `json:"activated_at"`
	// PromoEndsAt is the end of the promotion period of a subscription that
	// was activated on a promotion plan: its first renewal. It stays when the
	// subscription moves to a regular plan.
	PromoEndsAt *time.Time `json:"promo_ends_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// Key answers the plan key the subscription is on.
func (s BillingSubscription) Key() BillingPlanKey {
	return BillingPlanKey{Tier: s.Tier, Interval: s.Interval, Promo: s.Promo}
}

// Seats is how many people the subscription covers: its tier's included
// people on a flat plan, else what its quantity covers.
func (s BillingSubscription) Seats() int {
	terms := billingTerms[s.Tier]
	if s.Key().Flat() {
		return terms.IncludedSeats
	}
	return terms.Seats(s.Quantity)
}

// InPromotion says whether the subscription's promotion period runs at now.
func (s BillingSubscription) InPromotion(now time.Time) bool {
	return s.PromoEndsAt != nil && now.Before(*s.PromoEndsAt)
}

// Entitles says whether the subscription grants its tier now: while active,
// and after a cancellation until the end of the period paid for. A suspended
// (payment failed) or expired subscription grants nothing.
func (s BillingSubscription) Entitles(now time.Time) bool {
	switch s.Status {
	case BillingActive:
		return true
	case BillingCancelled:
		return s.CurrentPeriodEnd != nil && now.Before(*s.CurrentPeriodEnd)
	}
	return false
}

// BillingEntitlement is what an account's best entitling subscription gives
// each space the account owns.
type BillingEntitlement struct {
	Tier     BillingTier `json:"tier"`
	Quantity int         `json:"quantity"`
	// Seats is how many people may have write access; with UnlimitedSeats
	// (Free) it is 0 and there is no limit.
	Seats          int    `json:"seats"`
	UnlimitedSeats bool   `json:"unlimited_seats,omitempty"`
	StorageBytes   int64  `json:"storage_bytes"`
	SubscriptionID string `json:"subscription_id,omitempty"`
}

// FreeEntitlement is the entitlement of an account without an entitling
// subscription.
func FreeEntitlement() BillingEntitlement {
	return BillingEntitlement{Tier: BillingTierFree, Quantity: 1, UnlimitedSeats: true, StorageBytes: FreeTerms.StorageBytes}
}

// Covers says whether the entitlement gives write access to a number of
// people.
func (e BillingEntitlement) Covers(people int) bool { return e.UnlimitedSeats || people <= e.Seats }

// Better says whether e gives more than o: a higher tier, then more
// storage, then more people.
func (e BillingEntitlement) Better(o BillingEntitlement) bool {
	if e.Tier.rank() != o.Tier.rank() {
		return e.Tier.rank() > o.Tier.rank()
	}
	if e.StorageBytes != o.StorageBytes {
		return e.StorageBytes > o.StorageBytes
	}
	return e.Seats > o.Seats
}

// BestEntitlement answers the best entitlement among subscriptions, Free when
// none entitles.
func BestEntitlement(subscriptions []BillingSubscription, now time.Time) BillingEntitlement {
	best := FreeEntitlement()
	for _, s := range subscriptions {
		terms, ok := BillingTerms(s.Tier)
		if !ok || !s.Entitles(now) || s.Quantity < 1 {
			continue
		}
		quantity := s.Quantity
		if s.Key().Flat() {
			quantity = terms.MinQuantity
		}
		e := BillingEntitlement{Tier: s.Tier, Quantity: quantity, Seats: s.Seats(), StorageBytes: terms.Storage(quantity), SubscriptionID: s.SubscriptionID}
		if e.Better(best) {
			best = e
		}
	}
	return best
}

// StoragePolicy is the storage policy the entitlement puts on each owned
// space. Paid tiers cap storage at what they include; nothing is metered for
// later charge.
func (e BillingEntitlement) StoragePolicy() StoragePolicy {
	return StoragePolicy{Plan: string(e.Tier), IncludedBytes: e.StorageBytes}
}

// BillingCheckout is what a signed-in account asks to buy.
type BillingCheckout struct {
	Tier     BillingTier     `json:"tier"`
	Interval BillingInterval `json:"interval"`
	Seats    int             `json:"seats"`
}

// Quantity validates the checkout and answers the provider quantity.
func (c BillingCheckout) Quantity() (int, error) {
	terms, ok := BillingTerms(c.Tier)
	if !ok {
		return 0, fmt.Errorf("%w: tier must be basic, pro or unlimited", ErrValidation)
	}
	if !c.Interval.Valid() {
		return 0, fmt.Errorf("%w: interval must be monthly or annual", ErrValidation)
	}
	return terms.QuantityForSeats(c.Seats)
}

// BillingSpace is one space an account owns, with the storage policy on it
// and what it holds.
type BillingSpace struct {
	NamespaceID  string `json:"namespace_id"`
	Slug         string `json:"slug"`
	Kind         string `json:"kind"`
	Plan         string `json:"plan"`
	CurrentBytes int64  `json:"current_bytes"`
	LimitBytes   int64  `json:"limit_bytes"`
	State        string `json:"state"`
}

// BillingSeatPool is a set of spaces whose people with write access count
// against one plan: the spaces billed to an account, or one organization
// billed to nobody (its creator is no longer an owner), which has Free.
type BillingSeatPool struct {
	Account     string
	Namespace   string
	Entitlement BillingEntitlement
}

// BillingSeatUsage is how many people hold write access in the spaces an
// account owns, against what its entitlement covers.
type BillingSeatUsage struct {
	Used  int `json:"used"`
	Limit int `json:"limit"`
	// Unlimited is a plan without a limit on people (Free); Limit is 0.
	Unlimited bool `json:"unlimited,omitempty"`
}

var (
	// ErrBillingUnavailable answers every billing request on a server without
	// a complete payment configuration (503 billing_unavailable).
	ErrBillingUnavailable = errors.New("billing is not available on this server")
	// ErrBillingProvider is a failure of the payment provider (502
	// billing_provider_unavailable). It never carries the provider's answer.
	ErrBillingProvider = errors.New("the payment provider did not answer; try again shortly")
	// ErrBillingPlanUnverified refuses a checkout on a configured plan whose
	// prices the provider did not confirm (503 billing_plan_unverified).
	ErrBillingPlanUnverified = errors.New("this plan is not available right now")
	// ErrSubscriptionExists refuses a second checkout while one subscription
	// is active (409 subscription_exists).
	ErrSubscriptionExists = errors.New("this account already has an active subscription; change its people or cancel it first")
	// ErrBillingConsentRequired refuses adding people to a subscription on a
	// first-year offer until the subscriber has accepted that the regular
	// price applies from the renewal (428 consent_required).
	ErrBillingConsentRequired = errors.New("adding people ends the first-year offer: from the renewal every person is charged at the regular annual price; accept that to continue")
	// ErrSeatLimit refuses giving write access to one more person than the
	// owner's plan covers (402 seat_limit). People who already have access
	// keep it.
	ErrSeatLimit = errors.New("the plan of this space's owner covers no more people with write access")
)

// BillingOverview is what the billing page shows an account: its plan, the
// subscription behind it, its people and the storage of each space it owns.
type BillingOverview struct {
	Entitlement BillingEntitlement `json:"entitlement"`
	// Subscription is the subscription that entitles, or else the latest one
	// that was ever active; nil when the account never had one.
	Subscription *BillingSubscription `json:"subscription"`
	// NextBillingAt is when an active subscription is charged next.
	NextBillingAt *time.Time `json:"next_billing_at"`
	// EndsAt is when a cancelled subscription stops entitling.
	EndsAt *time.Time `json:"ends_at"`
	// PendingApproval is a subscription created by a checkout and not yet
	// approved at the provider.
	PendingApproval   bool             `json:"pending_approval"`
	Seats             BillingSeatUsage `json:"seats"`
	Spaces            []BillingSpace   `json:"spaces"`
	PromotionEligible bool             `json:"promotion_eligible"`
	PromotionUntil    time.Time        `json:"promotion_until"`
}

// BillingCatalog is the public price list: the four tiers, what each sells,
// and the regular and launch promotion prices of each paid one.
type BillingCatalog struct {
	PromotionUntil  time.Time            `json:"promotion_until"`
	PromotionActive bool                 `json:"promotion_active"`
	Plans           []BillingCatalogPlan `json:"plans"`
}

type BillingCatalogPlan struct {
	Terms BillingPlanTerms `json:"terms"`
	// Monthly and Annual are the regular schedules; MonthlyPromotion and
	// AnnualPromotion the launch promotion ones. All are nil on Free.
	Monthly                *BillingSchedule `json:"monthly"`
	Annual                 *BillingSchedule `json:"annual"`
	MonthlyPromotion       *BillingSchedule `json:"monthly_promotion"`
	AnnualPromotion        *BillingSchedule `json:"annual_promotion"`
	AnnualPromotionPercent int64            `json:"annual_promotion_percent"`
	Available              bool             `json:"available"`
}

// BillingRedirect answers a request that the subscriber finishes at the
// provider: ApproveURL is where the browser goes.
type BillingRedirect struct {
	SubscriptionID string `json:"subscription_id"`
	ApproveURL     string `json:"approve_url"`
}

// ErrBillingWebhookUnverified refuses a webhook delivery the provider did not
// sign for this server (400 webhook_unverified).
var ErrBillingWebhookUnverified = errors.New("the webhook delivery could not be verified")
