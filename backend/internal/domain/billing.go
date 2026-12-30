package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Billing on a hosted CXTHub (user decisions, 2026-12-05 and 2026-12-06,
// replacing those of 2026-12-02): four plans, bought through PayPal
// subscriptions, each attached to a repository, a space or an enterprise
// account, not to the person who paid.
//
//   - Free: $0, 1 GiB for each private repository, any number of
//     repositories, no limit for a space as a whole. A public repository is
//     free with no storage limit at all (user decision, 2026-12-13), so open
//     source costs nothing: fair use, watched by the operator alert below,
//     never refused. One upload's own size limit still applies, and a
//     repository made private again has Free's 1 GiB again.
//   - Basic: $6 a month or $60 a year for each writer of one repository:
//     10 GiB for the repository, whatever its seats.
//   - Pro: $8 a month or $80 a year for each writer of one space (a personal
//     space or an organization): 10 GiB for each seat, shared by the space's
//     repositories.
//   - Enterprise: per bundle of ten people, $190 a month or $1,900 a year,
//     for one enterprise account: its organizations, any number of
//     repositories, no storage limit, and the enterprise settings.
//
// Basic, Pro and Enterprise count people: the people with write access to
// the repository, in the space, or across the enterprise's organizations,
// each once. Basic is not sold for a public repository, which is already
// free, and Pro and Enterprise leave out a person whose only write access is
// to public repositories. A checkout buys at least the seats
// (or bundles) that cover them. People beyond what was bought are never
// refused: before the next payment the owners are asked to approve the
// quantity that covers them. Storage is counted by repository for Free's
// 1 GiB and Basic's 10 GiB (RepositoryStoragePolicy), and by space for Pro's 10 GiB a seat
// (BillingEntitlement.StoragePolicy). A public repository counts toward
// neither: its space's sum leaves it out (migration 0204).
//
// Amounts never come from a client. A checkout names a space, a tier and an
// interval (and at least the quantity its people need); the server picks the
// provider plan, which holds the price. The prices below are the ones those
// plans are created with, and the server reads every configured plan back from
// the provider and refuses a checkout on one whose prices differ
// (BillingPlanKey.Schedule).

// TiB is a tebibyte.
const TiB int64 = 1 << 40

// FreeSpaceAlertBytes is what the Free and public repositories of a space
// without a paid plan may hold together, counted once, before the operator
// is told (at most once a day for each space): someone may be spreading what
// they store over many repositories, each within Free's 1 GiB, or storing a
// lot in public repositories, which have no limit. It is no limit: nothing
// is refused.
const FreeSpaceAlertBytes = 10 * GiB

// EnterpriseAlertBytesPerBundle is what an enterprise may hold for each
// bundle before the operator is told, to offer a custom contract: about what
// a bundle's payment covers in storage. It is no limit: nothing is refused.
const EnterpriseAlertBytesPerBundle = 400 * GiB

type BillingTier string

const (
	BillingTierFree BillingTier = "free"
	// BillingTierBasic is a repository's plan, sold by seat since 2026-12-06.
	// The fixed-price Basic of 2026-12-02 was never live; 0183 refused to run
	// while one was.
	BillingTierBasic      BillingTier = "basic"
	BillingTierPro        BillingTier = "pro"
	BillingTierEnterprise BillingTier = "enterprise"
)

// rank orders tiers by what they give.
func (t BillingTier) rank() int {
	switch t {
	case BillingTierBasic:
		return 1
	case BillingTierPro:
		return 2
	case BillingTierEnterprise:
		return 3
	}
	return 0
}

// StoragePlanEnterprisePool is the storage plan 0173 put on the
// organizations of an enterprise on Enterprise, the enterprise's bundles of
// storage held together. Enterprise has no storage limit since 0174; billing
// replaces the plan with measurement only, and writes it no more.
const StoragePlanEnterprisePool = "enterprise_pool"

type BillingInterval string

const (
	BillingMonthly BillingInterval = "monthly"
	BillingAnnual  BillingInterval = "annual"
)

func (i BillingInterval) Valid() bool { return i == BillingMonthly || i == BillingAnnual }

// BillingSubjectKind is what a subscription is attached to.
type BillingSubjectKind string

const (
	// BillingSubjectNamespace is a personal space or an organization.
	BillingSubjectNamespace BillingSubjectKind = "namespace"
	// BillingSubjectEnterprise is an enterprise account.
	BillingSubjectEnterprise BillingSubjectKind = "enterprise"
	// BillingSubjectRepository is one repository (repositories.id).
	BillingSubjectRepository BillingSubjectKind = "repository"
)

// BillingSubject is the space a subscription belongs to. Its String form is
// the provider's custom_id, which the server sets at checkout.
type BillingSubject struct {
	Kind BillingSubjectKind `json:"kind"`
	ID   string             `json:"id"`
}

func (s BillingSubject) Valid() bool {
	return (s.Kind == BillingSubjectNamespace || s.Kind == BillingSubjectEnterprise || s.Kind == BillingSubjectRepository) && s.ID != "" && len(s.ID) <= 100 && !strings.ContainsAny(s.ID, ": \t\n")
}

func (s BillingSubject) String() string { return string(s.Kind) + ":" + s.ID }

// ParseBillingSubject reads a subject from its String form.
func ParseBillingSubject(v string) (BillingSubject, bool) {
	kind, id, ok := strings.Cut(v, ":")
	s := BillingSubject{Kind: BillingSubjectKind(kind), ID: id}
	return s, ok && s.Valid()
}

// Sells says whether a subject may subscribe to a tier: a repository to
// Basic, a namespace (a personal space or an organization) to Pro, an
// enterprise account to Enterprise.
func (s BillingSubject) Sells(tier BillingTier) bool {
	switch s.Kind {
	case BillingSubjectRepository:
		return tier == BillingTierBasic
	case BillingSubjectNamespace:
		return tier == BillingTierPro
	case BillingSubjectEnterprise:
		return tier == BillingTierEnterprise
	}
	return false
}

// What a plan's storage is counted over (BillingPlanTerms.Scope).
const (
	BillingScopeRepository = "repository"
	BillingScopeSpace      = "space"
	BillingScopeEnterprise = "enterprise"
)

// BillingKindTier answers the one tier a kind of subject buys: Basic for a
// repository, Pro for a personal space ("user") or an organization,
// Enterprise for an enterprise; false for any other kind. Operator grants
// follow the same rule.
func BillingKindTier(kind string) (BillingTier, bool) {
	switch kind {
	case "repository":
		return BillingTierBasic, true
	case "user", "organization":
		return BillingTierPro, true
	case "enterprise":
		return BillingTierEnterprise, true
	}
	return "", false
}

// BillingPlanTerms is what one tier sells: what the provider quantity counts
// and the storage it entitles the subject to.
type BillingPlanTerms struct {
	Tier BillingTier `json:"tier"`
	// Unit is what the provider quantity counts: "plan" (one, Free), "seat"
	// (one writer, Basic and Pro) or "bundle" (ten people, Enterprise).
	Unit         string `json:"unit"`
	SeatsPerUnit int    `json:"seats_per_unit,omitempty"`
	MinQuantity  int    `json:"min_quantity"`
	MaxQuantity  int    `json:"max_quantity"`
	// Scope is what the plan is for and what its storage is counted over:
	// "repository" (Free, Basic), "space" (Pro) or "enterprise".
	Scope string `json:"scope"`
	// StorageBytes is the storage of the scope, for each unit when
	// StoragePerUnit; 0 with StorageLimited false: no limit (Enterprise).
	StorageBytes   int64 `json:"storage_bytes"`
	StorageLimited bool  `json:"storage_limited"`
	StoragePerUnit bool  `json:"storage_per_unit"`
}

// FreeTerms is what has no entitling subscription: 1 GiB for each
// repository.
var FreeTerms = BillingPlanTerms{Tier: BillingTierFree, Unit: "plan", MinQuantity: 1, MaxQuantity: 1, Scope: BillingScopeRepository, StorageBytes: GiB, StorageLimited: true}

// The quantities are bounded only to keep one a provider accepts; for more,
// or for an invoice or a contract, the custom contract applies.
var billingTerms = map[BillingTier]BillingPlanTerms{
	// 10 GiB for the repository, whatever its seats.
	BillingTierBasic: {Tier: BillingTierBasic, Unit: "seat", SeatsPerUnit: 1, MinQuantity: 1, MaxQuantity: 1000, Scope: BillingScopeRepository,
		StorageBytes: 10 * GiB, StorageLimited: true},
	BillingTierPro: {Tier: BillingTierPro, Unit: "seat", SeatsPerUnit: 1, MinQuantity: 1, MaxQuantity: 1000, Scope: BillingScopeSpace,
		StorageBytes: 10 * GiB, StorageLimited: true, StoragePerUnit: true},
	// No storage limit: past EnterpriseAlertBytesPerBundle the operator is
	// told.
	BillingTierEnterprise: {Tier: BillingTierEnterprise, Unit: "bundle", SeatsPerUnit: 10, MinQuantity: 1, MaxQuantity: 100, Scope: BillingScopeEnterprise},
}

// BillingTerms answers the terms of a paid tier.
func BillingTerms(tier BillingTier) (BillingPlanTerms, bool) {
	t, ok := billingTerms[tier]
	return t, ok
}

// Storage is what a quantity entitles the subject to.
func (t BillingPlanTerms) Storage(quantity int) int64 {
	if t.StoragePerUnit {
		return int64(quantity) * t.StorageBytes
	}
	return t.StorageBytes
}

// QuantityFor is the provider quantity that covers a number of people: the
// seats for Basic and Pro, the bundles for Enterprise, at least the minimum and at most
// the maximum; one for Free.
func (t BillingPlanTerms) QuantityFor(people int) int {
	return min(t.PeopleQuantity(people), t.MaxQuantity)
}

// PeopleQuantity is the quantity that covers a number of people, at least
// the minimum and without the provider's maximum, which binds only what
// PayPal sells: a contract counts every person. One for Free.
func (t BillingPlanTerms) PeopleQuantity(people int) int {
	if t.SeatsPerUnit == 0 {
		return 1
	}
	return max((people+t.SeatsPerUnit-1)/t.SeatsPerUnit, t.MinQuantity)
}

// BillingPriceTier is one step of a tiered price, as a provider plan may
// hold one: each unit from First to Last (0: no end) costs Cents. The server
// sells no tiered plan; a provider plan with tiers fails the plan check.
type BillingPriceTier struct {
	First int   `json:"first"`
	Last  int   `json:"last"`
	Cents int64 `json:"cents"`
}

// BillingCyclePrice is the price of one billing cycle: free, or a fixed price
// for every unit.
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
	return BillingCyclePrice{Free: p.Free, FixedCents: p.FixedCents * numerator / denominator}
}

// BillingSchedule is a plan's billing cycles, each price for one unit: an
// optional trial cycle, which runs once, then the regular cycle, which repeats
// until cancelled.
type BillingSchedule struct {
	Trial   *BillingCyclePrice `json:"trial,omitempty"`
	Regular BillingCyclePrice  `json:"regular"`
}

var monthlyPrices = map[BillingTier]BillingCyclePrice{
	// $6 for each writer of the repository.
	BillingTierBasic: {FixedCents: 600},
	// $8 for each writer.
	BillingTierPro: {FixedCents: 800},
	// $190 for each bundle of ten people: $19 a person.
	BillingTierEnterprise: {FixedCents: 19000},
}

// annualPromotionPercent is the share of the annual price the launch
// promotion takes off the first year.
var annualPromotionPercent = map[BillingTier]int64{BillingTierBasic: 30, BillingTierPro: 30, BillingTierEnterprise: 40}

// AnnualPromotionPercent answers the first-year discount of a tier's annual
// launch promotion.
func AnnualPromotionPercent(tier BillingTier) int64 { return annualPromotionPercent[tier] }

// BillingPlanKey names one of the twelve provider plans: three paid tiers,
// monthly or annual, with or without the launch promotion (the first month
// free on a monthly plan, the first year at a discount on an annual one).
type BillingPlanKey struct {
	Tier     BillingTier     `json:"tier"`
	Interval BillingInterval `json:"interval"`
	Promo    bool            `json:"promo"`
}

// BillingPlanKeys lists the twelve provider plans.
func BillingPlanKeys() []BillingPlanKey {
	var keys []BillingPlanKey
	for _, tier := range []BillingTier{BillingTierBasic, BillingTierPro, BillingTierEnterprise} {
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

// Optional says whether billing runs without the plan: Basic's plans may be
// missing, or refused by the plan check, and only Basic's checkout is then
// refused. Pro's and Enterprise's are required.
func (k BillingPlanKey) Optional() bool { return k.Tier == BillingTierBasic }

// Schedule answers the prices the provider plan must hold.
func (k BillingPlanKey) Schedule() BillingSchedule {
	regular := monthlyPrices[k.Tier]
	if k.Interval == BillingAnnual {
		regular = regular.scaled(10, 1)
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
// Until use the promotion plans, for a subject's first paid subscription, and
// once for each account that pays.
type BillingPromotion struct {
	Until time.Time
}

// DefaultBillingPromotionUntil is when the launch promotion ends unless
// BILLING_PROMO_UNTIL says otherwise.
var DefaultBillingPromotionUntil = time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)

// DefaultBillingTrialsFrom is when free trials open unless BILLING_TRIALS_FROM
// says otherwise: the start, in Seoul, of the day from which the terms and the
// privacy policy name trials (TRIAL_EFFECTIVE_DATE of the web).
var DefaultBillingTrialsFrom = time.Date(2027, 1, 6, 15, 0, 0, 0, time.UTC)

func (p BillingPromotion) Active(now time.Time) bool { return !now.After(p.Until) }

// BillingPromotionActivationGrace is how long after the promotion ends a
// promotion checkout started before its end may still activate.
const BillingPromotionActivationGrace = 6 * time.Hour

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

const (
	// BillingProviderPayPal is a subscription bought at PayPal.
	BillingProviderPayPal = "paypal"
	// BillingProviderOperator is a plan the operator granted with cxt-admin
	// billing grant, without payment.
	BillingProviderOperator = "operator"
	// BillingPlanTrial is the plan ID of a free trial, a row of provider
	// "operator" that ends by itself. IsPlanTrial tells one.
	BillingPlanTrial = "trial"
)

// BillingSubscription is one subscription of a subject: what the provider
// last said about it, or an operator's grant. CurrentPeriodEnd is the end of
// the period paid for (or of the trial), kept when a cancelled subscription
// no longer has a next billing time, so that it keeps its tier until then;
// on an operator's grant it is when the grant ends, nil for none.
type BillingSubscription struct {
	Provider       string         `json:"provider"`
	SubscriptionID string         `json:"subscription_id"`
	Subject        BillingSubject `json:"subject"`
	// CreatedBy is the account that bought it (or the operator's name for a
	// grant). It stays when that account stops managing the subject.
	CreatedBy        string          `json:"created_by"`
	PlanID           string          `json:"-"`
	Tier             BillingTier     `json:"tier"`
	Interval         BillingInterval `json:"interval"`
	Quantity         int             `json:"quantity"`
	Status           BillingStatus   `json:"status"`
	CurrentPeriodEnd *time.Time      `json:"current_period_end"`
	Promo            bool            `json:"promo"`
	ActivatedAt      *time.Time      `json:"activated_at"`
	// ShortfallDueAt is set on a Basic, Pro or Enterprise subscription whose
	// quantity no longer covers its people: the payment by which it should.
	// Past it, on Enterprise, changes to the enterprise settings are refused
	// until the bundles cover them again; Basic and Pro refuse nothing.
	ShortfallDueAt *time.Time `json:"shortfall_due_at"`
	// EndedAt is when the subscription stopped entitling before its period
	// ended: an organization's own plan ends when its enterprise's plan
	// covers it. Once set it stays, whatever the provider says afterwards.
	EndedAt *time.Time `json:"ended_at,omitempty"`
	// NextPaymentCents is what PayPal charges at CurrentPeriodEnd for the
	// subscription as it is now, in US cents: the price of its plan's next
	// cycle for its whole quantity. It is worked out when billing is read,
	// never stored, and 0 (left out) whenever the server is not certain of it.
	NextPaymentCents int64 `json:"next_payment_cents,omitempty"`
	// PayerID is the PayPal account that pays, as PayPal names it: the
	// launch promotion is once for each. It is never shown or logged.
	PayerID string `json:"-"`
	// Environment is the PayPal environment it was made in (sandbox or
	// live); empty for a grant or one stored before it was recorded.
	Environment string    `json:"-"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// IsPlanTrial says whether the row is a free trial of a plan. A trial gives
// its plan while it runs, but it never ends, stops or refuses what somebody
// pays for: a plan below it goes on, and one can be bought during it. (The
// trial of a BillingSchedule is another thing: PayPal's first cycle.)
func (s BillingSubscription) IsPlanTrial() bool {
	return s.Provider == BillingProviderOperator && s.PlanID == BillingPlanTrial
}

// Key answers the plan key the subscription is on.
func (s BillingSubscription) Key() BillingPlanKey {
	return BillingPlanKey{Tier: s.Tier, Interval: s.Interval, Promo: s.Promo}
}

// NextRegularPayment answers what the subscription's next payment charges, in
// cents, on a plan whose prices are its key's schedule. It is false when no
// payment is ahead (an operator's grant, any status but active, one that
// ended, or no billing time still to come), and on a launch promotion plan
// until the next billing time shows that the promotional cycle has begun: that
// cycle comes first and only once, so the payment after it is the regular one.
func (s BillingSubscription) NextRegularPayment(now time.Time) (int64, bool) {
	if s.Provider != BillingProviderPayPal || s.Status != BillingActive || !s.Entitles(now) || s.CurrentPeriodEnd == nil || !now.Before(*s.CurrentPeriodEnd) {
		return 0, false
	}
	if s.Promo {
		if s.ActivatedAt == nil {
			return 0, false
		}
		// Half a cycle after activation: a billing time nearer than that may
		// be the promotional cycle's own charge.
		begun := s.ActivatedAt.AddDate(0, 0, 14)
		if s.Interval == BillingAnnual {
			begun = s.ActivatedAt.AddDate(0, 6, 0)
		}
		if !s.CurrentPeriodEnd.After(begun) {
			return 0, false
		}
	}
	cents := s.Key().Schedule().Regular.Total(s.Quantity)
	return cents, cents > 0
}

// Entitles says whether the subscription grants its tier now: while active,
// and after a cancellation until the end of the period paid for; an
// operator's grant until it ends. A suspended (payment failed) or expired
// subscription grants nothing.
func (s BillingSubscription) Entitles(now time.Time) bool {
	if s.EndedAt != nil && !now.Before(*s.EndedAt) {
		return false
	}
	switch s.Status {
	case BillingActive:
		return s.Provider != BillingProviderOperator || s.CurrentPeriodEnd == nil || now.Before(*s.CurrentPeriodEnd)
	case BillingCancelled:
		return s.CurrentPeriodEnd != nil && now.Before(*s.CurrentPeriodEnd)
	}
	return false
}

// BillingEntitlement is what a subject's best entitling subscription gives.
type BillingEntitlement struct {
	Tier           BillingTier `json:"tier"`
	Quantity       int         `json:"quantity"`
	StorageBytes   int64       `json:"storage_bytes"`
	SubscriptionID string      `json:"subscription_id,omitempty"`
	// Trial says that it comes from a trial (IsPlanTrial).
	Trial bool `json:"-"`
}

// FreeEntitlement is the entitlement of a subject without an entitling
// subscription.
func FreeEntitlement() BillingEntitlement {
	return BillingEntitlement{Tier: BillingTierFree, Quantity: 1, StorageBytes: FreeTerms.StorageBytes}
}

// Better says whether e gives more than o: a higher tier, then more storage,
// then what is not a trial.
func (e BillingEntitlement) Better(o BillingEntitlement) bool {
	if e.Tier.rank() != o.Tier.rank() {
		return e.Tier.rank() > o.Tier.rank()
	}
	if e.StorageBytes != o.StorageBytes {
		return e.StorageBytes > o.StorageBytes
	}
	return o.Trial && !e.Trial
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
		e := BillingEntitlement{Tier: s.Tier, Quantity: s.Quantity, StorageBytes: terms.Storage(s.Quantity), SubscriptionID: s.SubscriptionID, Trial: s.IsPlanTrial()}
		if e.Better(best) {
			best = e
		}
	}
	return best
}

// LastingEntitlement is BestEntitlement without the trials: what somebody
// pays for, was granted or has a contract for. Only that ends, stops or
// refuses a plan below it; a trial covers what is below only while it runs.
func LastingEntitlement(subscriptions []BillingSubscription, now time.Time) BillingEntitlement {
	return BestEntitlement(slices.DeleteFunc(slices.Clone(subscriptions), BillingSubscription.IsPlanTrial), now)
}

// StoragePolicy is the storage policy the entitlement puts on a space (a
// namespace): Pro's cap at what its seats include; for anything else none,
// the space only measured (an empty plan). Free and Basic limit one
// repository, which the space's policy does not count; Enterprise has no
// limit.
func (e BillingEntitlement) StoragePolicy() StoragePolicy {
	if e.Tier == BillingTierPro {
		return StoragePolicy{Plan: string(BillingTierPro), IncludedBytes: e.StorageBytes}
	}
	return StoragePolicy{}
}

// TrialStorage is what a space may hold during a trial of Pro: what the trial
// includes, but never less than own, what its private repositories need
// together without the trial (their limits, or what they hold), rounded up to
// Pro's next seat.
func TrialStorage(included, own int64) int64 {
	pro := billingTerms[BillingTierPro]
	seats := (own + pro.StorageBytes - 1) / pro.StorageBytes
	return min(max(included, seats*pro.StorageBytes), pro.Storage(pro.MaxQuantity))
}

// Storage plans billing puts on a repository: Free's 1 GiB, or Basic's
// 10 GiB.
const (
	RepositoryStorageFree  = "free"
	RepositoryStorageBasic = "basic"
)

// The grace an account gets when its first measurement, or billing's first
// limit on it, finds it past its limit (migration 0191): it may hold up to
// StorageGraceMultiple times its limit for StorageGraceDays days, and then
// takes no upload that grows it until it holds less. A Free repository may
// hold RepositoryGraceBytes in all for that time.
const (
	StorageGraceMultiple = 10
	StorageGraceDays     = 7
	RepositoryGraceBytes = StorageGraceMultiple * GiB
	RepositoryGraceDays  = StorageGraceDays
)

// RepositoryStorageCover says what limits a repository's storage instead of
// a plan of its own.
type RepositoryStorageCover int

const (
	// RepositoryNotCovered: the repository's own plan, Basic or Free.
	RepositoryNotCovered RepositoryStorageCover = iota
	// RepositoryCoveredBySpace: its space's Pro, or its enterprise's
	// Enterprise; the space's own policy limits what it holds.
	RepositoryCoveredBySpace
	// RepositoryCoveredByOperator: a plan the operator provisioned on its
	// space, which billing never changes.
	RepositoryCoveredByOperator
	// RepositoryLikeBasic: its space tries Pro beside a repository's Basic
	// that is no trial. A limit they shared would let the others use up what
	// that Basic gives, so each repository has Basic's limit of its own.
	RepositoryLikeBasic
)

// RepositoryStoragePolicy is the storage policy billing puts on a
// repository: none when it is public (free, no storage limit) or something
// covers it, else Basic's 10 GiB with a Basic subscription (or
// RepositoryLikeBasic) and Free's 1 GiB without one.
func RepositoryStoragePolicy(cover RepositoryStorageCover, own BillingEntitlement, public bool) StoragePolicy {
	if public || cover == RepositoryCoveredBySpace || cover == RepositoryCoveredByOperator {
		return StoragePolicy{}
	}
	if cover == RepositoryLikeBasic || own.Tier == BillingTierBasic {
		terms, _ := BillingTerms(BillingTierBasic)
		return StoragePolicy{Plan: RepositoryStorageBasic, IncludedBytes: terms.StorageBytes}
	}
	return StoragePolicy{Plan: RepositoryStorageFree, IncludedBytes: FreeTerms.StorageBytes}
}

// BillingCheckout is what a manager of a subject asks to buy. Quantity is
// Basic's or Pro's seats, or Enterprise's bundles; the server buys at least what the
// subject's people need, so 0 means that.
type BillingCheckout struct {
	Subject  BillingSubject  `json:"subject"`
	Tier     BillingTier     `json:"tier"`
	Interval BillingInterval `json:"interval"`
	Quantity int             `json:"quantity,omitempty"`
}

// Validate checks that the subject may buy the tier on the interval.
func (c BillingCheckout) Validate() error {
	if !c.Subject.Valid() {
		return fmt.Errorf("%w: choose a space to subscribe", ErrValidation)
	}
	if _, ok := BillingTerms(c.Tier); !ok || !c.Subject.Sells(c.Tier) {
		return fmt.Errorf("%w: a repository subscribes to Basic, a personal space or an organization to Pro, an enterprise to Enterprise", ErrValidation)
	}
	if !c.Interval.Valid() {
		return fmt.Errorf("%w: interval must be monthly or annual", ErrValidation)
	}
	if c.Quantity < 0 {
		return fmt.Errorf("%w: the quantity cannot be negative", ErrValidation)
	}
	return nil
}

// BillingStorage is what a subject holds against its plan: one repository,
// one space, or an enterprise's organizations together.
type BillingStorage struct {
	Plan         string `json:"plan"`
	CurrentBytes int64  `json:"current_bytes"`
	LimitBytes   int64  `json:"limit_bytes"`
	State        string `json:"state"`
	// GraceUntil and GraceLimitBytes are set while a grace lets the subject
	// hold more than its plan: until when, and how much in all.
	GraceUntil      *time.Time `json:"grace_until,omitempty"`
	GraceLimitBytes int64      `json:"grace_limit_bytes,omitempty"`
}

// BillingSpace is one subject a person manages, with what billing shows of
// it.
type BillingSpace struct {
	Subject BillingSubject `json:"subject"`
	// Kind is user, organization, repository or enterprise.
	Kind string `json:"kind"`
	// Slug is the address; "owner/slug" for a repository.
	Slug string `json:"slug"`
	Name string `json:"name"`
	// Parent is the space a repository belongs to.
	Parent *BillingSubject `json:"parent,omitempty"`
	// Elsewhere marks a repository the account owns in a space it does not
	// manage. It is listed on its own.
	Elsewhere bool `json:"elsewhere,omitempty"`
	// Public marks a public repository: free, with no storage limit (fair
	// use), so it buys no Basic.
	Public bool `json:"public,omitempty"`
	// CoveredBy names the plan that already covers the subject from above:
	// "pro" for a repository of a space on Pro, "enterprise" for an
	// organization (or its repository) of an enterprise on Enterprise,
	// "operator" for a repository of a space with a plan the operator
	// provisioned. Such a subject buys nothing of its own, except a
	// repository under a trial of Pro: its own plan and people are sent as if
	// nothing covered it.
	CoveredBy BillingTier `json:"covered_by,omitempty"`
	// CoveredUntil is when what covers the subject ends, sent only when that
	// is a trial and nothing that lasts covers the subject as well.
	CoveredUntil *time.Time `json:"covered_until,omitempty"`
	// Trial says what the trial of the subject's plan is to this account;
	// nil when there is none: trials are closed, or the subject is public,
	// covered, or has or had a plan.
	Trial       *BillingSpaceTrial `json:"trial,omitempty"`
	Entitlement BillingEntitlement `json:"entitlement"`
	// Subscription is the subscription that entitles, else the latest one
	// that was ever active; nil when the subject never had one.
	Subscription    *BillingSubscription `json:"subscription"`
	NextBillingAt   *time.Time           `json:"next_billing_at"`
	EndsAt          *time.Time           `json:"ends_at"`
	PendingApproval bool                 `json:"pending_approval"`
	// PayerLeft says that the account that bought the subscription no longer
	// manages the subject: another manager should replace it with their own
	// payment.
	PayerLeft         bool           `json:"payer_left"`
	PromotionEligible bool           `json:"promotion_eligible"`
	Storage           BillingStorage `json:"storage"`
	// People are the subject's people with write access (a repository's, a
	// space's, or across an enterprise's organizations), and RequiredQuantity
	// the seats (Basic, Pro) or bundles (Enterprise) that cover them.
	People           int `json:"people,omitempty"`
	RequiredQuantity int `json:"required_quantity,omitempty"`
	// EnterpriseSettings says whether the enterprise's settings may be
	// changed now, and until when a grace keeps them open without a
	// subscription.
	EnterpriseSettings *BillingEnterpriseSettings `json:"enterprise_settings,omitempty"`
	// Contract is the custom contract of an enterprise's plan when it pays
	// by invoice: its reference, when its term began, its agreed storage.
	Contract *BillingContractView `json:"contract,omitempty"`
	// Invoices are the owed invoices of all the enterprise's contracts,
	// the current one's and earlier ones'.
	Invoices []BillingInvoiceSummary `json:"invoices,omitempty"`
	// CoverageRefund is the latest refund of an organization's own plan,
	// ended when its enterprise's Enterprise plan began to cover it.
	CoverageRefund *BillingCoverageRefund `json:"coverage_refund,omitempty"`
}

// OperatorStoragePlan says whether a space's storage plan is one the operator
// provisioned (team, enterprise), which billing never changes.
func OperatorStoragePlan(plan string) bool { return plan == "team" || plan == "enterprise" }

// BillingCoveredByOperator is BillingSpace.CoveredBy for a repository of a
// space with a plan the operator provisioned (team, enterprise).
const BillingCoveredByOperator BillingTier = "operator"

// BillingCoverage is what covers a subject from above.
type BillingCoverage struct {
	// By is the plan above that is in force, a trial included. Storage
	// follows it. Empty for none.
	By BillingTier
	// Until is when By ends, when it is a trial; nil otherwise.
	Until *time.Time
	// Lasting is the plan above that is no trial (LastingEntitlement). Only
	// such a plan ends, stops or refuses the subject's own.
	Lasting BillingTier
}

// BillingEnterpriseSettings is whether an enterprise's settings may be
// created and changed.
type BillingEnterpriseSettings struct {
	Open       bool       `json:"open"`
	GraceUntil *time.Time `json:"grace_until"`
	// Reason is why they are closed: no_subscription, bundles, or
	// invoice_overdue (an invoice of the enterprise's contract is unpaid
	// BillingInvoiceOverdueGrace past its due date).
	Reason string `json:"reason,omitempty"`
}

// BillingOverview is what the billing page shows a person: every subject
// they manage, and the plans they pay for of what is deleted.
type BillingOverview struct {
	Spaces         []BillingSpace      `json:"spaces"`
	Paused         []BillingPausedPlan `json:"paused"`
	PromotionUntil time.Time           `json:"promotion_until"`
	// TrialAnswers are the account's last answers, while a trial may be
	// started: another one starts with them.
	TrialAnswers *BillingTrialAnswers `json:"trial_answers,omitempty"`
}

// BillingCatalog is the public price list.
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
	// TrialDays is how long the plan may be tried; 0, left out, while it may
	// not be.
	TrialDays int `json:"trial_days,omitempty"`
}

// BillingRedirect answers a request that the subscriber finishes at the
// provider: ApproveURL is where the browser goes.
type BillingRedirect struct {
	SubscriptionID string `json:"subscription_id"`
	ApproveURL     string `json:"approve_url"`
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
	// of the space is active (409 subscription_exists).
	ErrSubscriptionExists = errors.New("this space already has an active subscription; cancel it first")
	// ErrPromotionPayerUsed refuses storing a second activated launch
	// promotion for one PayPal payer (the store's unique index decides two
	// at the same moment); billing then refuses the activation.
	ErrPromotionPayerUsed = errors.New("the PayPal account that paid already had the launch promotion")
	// ErrBillingWebhookUnverified refuses a webhook delivery the provider did
	// not sign for this server (400 webhook_unverified).
	ErrBillingWebhookUnverified = errors.New("the webhook delivery could not be verified")
	// ErrEnterpriseSubscriptionRequired refuses creating or changing an
	// enterprise setting without an Enterprise subscription, or while its
	// bundles have not covered its people since the payment they were due
	// (402 enterprise_subscription_required). Sign-ins and accounts that use
	// the settings already in place are never refused.
	ErrEnterpriseSubscriptionRequired = errors.New("changing enterprise settings needs an Enterprise subscription that covers the enterprise's people; sign-ins and accounts keep working")
)
