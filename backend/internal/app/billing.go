package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// Billing on a hosted CXTHub. An account buys a plan at the payment provider
// (PayPal); the server keeps what the provider last said about each
// subscription and turns it into what the spaces the account owns may hold
// (their storage policy) and how many people may write in them (seats).
//
// The provider is the only source of a subscription's state. A checkout
// creates the subscription and stores it pending; after the subscriber
// approves it, the browser comes back and asks the server to confirm, which
// reads it again from the provider; a webhook, once its signature is verified
// by the provider, only names a subscription for the server to read again;
// and a periodic pass reads again those a webhook may have missed. Prices are
// held by the provider plans: the server maps each of its twelve configured
// plan IDs to a tier, an interval and the promotion, and reads each plan back
// at start to check that its prices are the ones domain.BillingPlanKey
// describes. A checkout on a plan that has not been checked is refused.

// BillingConfig is a complete billing configuration.
type BillingConfig struct {
	// Plans maps each of the twelve plan keys to its provider plan ID.
	Plans     map[domain.BillingPlanKey]string
	Promotion domain.BillingPromotion
	// ReturnURL is the billing settings page the provider sends the
	// subscriber back to, e.g. https://cxthub.io/settings/billing.
	ReturnURL string
}

// SeatPolicy is consulted by identity changes that can give a person write
// access to a repository. Without one (billing not configured) nothing is
// counted. A space is billed to one account: a personal space to its user,
// an organization to its creator while the creator is an owner. An
// organization billed to nobody has Free, and its people count on their own.
type SeatPolicy interface {
	// SeatGuard measures, inside the caller's transaction, the people with
	// write access in the spaces of the account whose plan governs a space,
	// and answers the check to run after the change in the same transaction:
	// it refuses (domain.ErrSeatLimit) a change that added people beyond the
	// plan. A change that adds nobody passes, so people who already have
	// access keep it whatever the plan.
	SeatGuard(ctx context.Context, namespaceID string) (func(context.Context) error, error)
	// AdmitInvitation refuses an invitation for write access when the plan
	// has no seat left for one more person. It is advisory, since the person
	// is known only on acceptance, where SeatGuard binds; an invitation to
	// an address that already holds a seat passes.
	AdmitInvitation(ctx context.Context, namespaceID, email string) error
}

type BillingService struct {
	provider outbound.BillingProvider
	store    outbound.BillingStore
	config   BillingConfig
	byPlanID map[string]domain.BillingPlanKey
	now      func() time.Time

	mu       sync.Mutex
	verified map[domain.BillingPlanKey]bool
	alerted  map[string]time.Time
}

var _ SeatPolicy = (*BillingService)(nil)

// NewBillingService checks a configuration: every plan key has a distinct
// provider plan ID.
func NewBillingService(provider outbound.BillingProvider, store outbound.BillingStore, config BillingConfig) (*BillingService, error) {
	if provider == nil || store == nil {
		return nil, domain.ErrBillingUnavailable
	}
	if !strings.HasPrefix(config.ReturnURL, "https://") && !strings.HasPrefix(config.ReturnURL, "http://127.0.0.1") && !strings.HasPrefix(config.ReturnURL, "http://localhost") {
		return nil, fmt.Errorf("%w: billing return URL must be https", domain.ErrValidation)
	}
	byPlanID := map[string]domain.BillingPlanKey{}
	for _, key := range domain.BillingPlanKeys() {
		id := config.Plans[key]
		if !billingProviderID.MatchString(id) {
			return nil, fmt.Errorf("%w: %s is not a PayPal plan ID", domain.ErrValidation, key.EnvName())
		}
		if prior, ok := byPlanID[id]; ok {
			return nil, fmt.Errorf("%w: %s and %s name the same plan", domain.ErrValidation, prior.EnvName(), key.EnvName())
		}
		byPlanID[id] = key
	}
	return &BillingService{provider: provider, store: store, config: config, byPlanID: byPlanID, now: func() time.Time { return time.Now().UTC() },
		verified: map[domain.BillingPlanKey]bool{}, alerted: map[string]time.Time{}}, nil
}

var billingProviderID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// VerifyPlans reads every configured plan from the provider and marks the
// ones whose cycles and prices are the server's. It answers the plans that
// do not match, by configuration name.
func (b *BillingService) VerifyPlans(ctx context.Context) ([]string, error) {
	var mismatched []string
	var failed error
	for _, key := range domain.BillingPlanKeys() {
		b.mu.Lock()
		done := b.verified[key]
		b.mu.Unlock()
		if done {
			continue
		}
		plan, err := b.provider.GetPlan(ctx, b.config.Plans[key])
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				mismatched = append(mismatched, key.EnvName()+" (no such plan)")
				continue
			}
			failed = err
			continue
		}
		if reason := billingPlanMismatch(key, plan); reason != "" {
			mismatched = append(mismatched, key.EnvName()+" ("+reason+")")
			continue
		}
		b.mu.Lock()
		b.verified[key] = true
		b.mu.Unlock()
	}
	return mismatched, failed
}

// billingPlanMismatch says how a provider plan differs from the key's
// schedule, empty when it does not.
func billingPlanMismatch(key domain.BillingPlanKey, plan outbound.BillingProviderPlan) string {
	if plan.Status != "ACTIVE" {
		return "not active"
	}
	if plan.QuantitySupported == key.Flat() {
		if key.Flat() {
			return "quantity supported on a plan without one"
		}
		return "quantity not supported"
	}
	unit := "MONTH"
	if key.Interval == domain.BillingAnnual {
		unit = "YEAR"
	}
	want := key.Schedule()
	cycles := append([]outbound.BillingProviderCycle(nil), plan.Cycles...)
	sort.Slice(cycles, func(i, j int) bool { return cycles[i].Sequence < cycles[j].Sequence })
	expect := 1
	if want.Trial != nil {
		expect = 2
	}
	if len(cycles) != expect {
		return fmt.Sprintf("%d billing cycles, want %d", len(cycles), expect)
	}
	check := func(c outbound.BillingProviderCycle, trial bool, total int, price domain.BillingCyclePrice) string {
		if c.Trial != trial || c.TotalCycles != total || c.Unit != unit || c.Count != 1 {
			return "billing cycle frequency"
		}
		if !billingPricesEqual(c.Price, price) {
			return "prices"
		}
		return ""
	}
	if want.Trial != nil {
		if reason := check(cycles[0], true, 1, *want.Trial); reason != "" {
			return "trial " + reason
		}
		cycles = cycles[1:]
	}
	return check(cycles[0], false, 0, want.Regular)
}

// billingPricesEqual compares prices by what they charge: the same steps at
// the same amounts. The last step may be open-ended at the provider where the
// server bounds the quantity itself.
func billingPricesEqual(got, want domain.BillingCyclePrice) bool {
	if got.Free || want.Free {
		return got.Free == want.Free
	}
	if len(got.Tiers) != len(want.Tiers) || got.FixedCents != want.FixedCents {
		return false
	}
	for i := range want.Tiers {
		g, w := got.Tiers[i], want.Tiers[i]
		last := i == len(want.Tiers)-1
		if g.First != w.First || g.Cents != w.Cents || (!last && g.Last != w.Last) || (last && g.Last != 0 && g.Last != w.Last) {
			return false
		}
	}
	return true
}

func (b *BillingService) planVerified(key domain.BillingPlanKey) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.verified[key]
}

// Catalog answers the public price list.
func (b *BillingService) Catalog() domain.BillingCatalog {
	now := b.now()
	out := domain.BillingCatalog{PromotionUntil: b.config.Promotion.Until, PromotionActive: b.config.Promotion.Active(now)}
	out.Plans = append(out.Plans, domain.BillingCatalogPlan{Terms: domain.FreeTerms, Available: true})
	for _, tier := range []domain.BillingTier{domain.BillingTierBasic, domain.BillingTierPro, domain.BillingTierUnlimited} {
		terms, _ := domain.BillingTerms(tier)
		schedule := func(interval domain.BillingInterval, promo bool) *domain.BillingSchedule {
			s := domain.BillingPlanKey{Tier: tier, Interval: interval, Promo: promo}.Schedule()
			return &s
		}
		available := true
		for _, key := range domain.BillingPlanKeys() {
			if key.Tier == tier && !b.planVerified(key) {
				available = false
			}
		}
		out.Plans = append(out.Plans, domain.BillingCatalogPlan{Terms: terms,
			Monthly: schedule(domain.BillingMonthly, false), Annual: schedule(domain.BillingAnnual, false),
			MonthlyPromotion: schedule(domain.BillingMonthly, true), AnnualPromotion: schedule(domain.BillingAnnual, true),
			AnnualPromotionPercent: domain.AnnualPromotionPercent(tier), Available: available})
	}
	return out
}

func everActivated(subs []domain.BillingSubscription) bool {
	for _, s := range subs {
		if s.ActivatedAt != nil {
			return true
		}
	}
	return false
}

// Overview answers what the billing page shows an account.
func (b *BillingService) Overview(ctx context.Context, account string) (domain.BillingOverview, error) {
	now := b.now()
	subs, err := b.store.ListBillingSubscriptions(ctx, account)
	if err != nil {
		return domain.BillingOverview{}, err
	}
	out := domain.BillingOverview{Entitlement: domain.BestEntitlement(subs, now), PromotionUntil: b.config.Promotion.Until}
	out.PromotionEligible = b.config.Promotion.Active(now) && !everActivated(subs)
	for i := range subs {
		s := subs[i]
		if s.Status == domain.BillingApprovalPending || s.Status == domain.BillingApproved {
			out.PendingApproval = true
		}
		if out.Subscription == nil && (s.SubscriptionID == out.Entitlement.SubscriptionID || (out.Entitlement.SubscriptionID == "" && s.ActivatedAt != nil)) {
			out.Subscription = &s
		}
	}
	if s := out.Subscription; s != nil && s.Entitles(now) {
		if s.Status == domain.BillingActive {
			out.NextBillingAt = s.CurrentPeriodEnd
		} else {
			out.EndsAt = s.CurrentPeriodEnd
		}
	}
	holders, err := b.store.BillingSeatHolders(ctx, domain.BillingSeatPool{Account: account})
	if err != nil {
		return domain.BillingOverview{}, err
	}
	out.Seats = domain.BillingSeatUsage{Used: len(holders), Limit: out.Entitlement.Seats, Unlimited: out.Entitlement.UnlimitedSeats}
	if out.Spaces, err = b.store.BillingSpaces(ctx, account); err != nil {
		return domain.BillingOverview{}, err
	}
	return out, nil
}

func (b *BillingService) returnURLs() (string, string) {
	sep := "?"
	if strings.Contains(b.config.ReturnURL, "?") {
		sep = "&"
	}
	return b.config.ReturnURL + sep + "paypal=return", b.config.ReturnURL + sep + "paypal=cancel"
}

// Checkout creates a subscription for an account at the provider and answers
// where the subscriber approves it. The promotion plan is used while the
// promotion runs, for an account that never had an active subscription.
func (b *BillingService) Checkout(ctx context.Context, account string, checkout domain.BillingCheckout) (domain.BillingRedirect, error) {
	quantity, err := checkout.Quantity()
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	terms, _ := domain.BillingTerms(checkout.Tier)
	now := b.now()
	subs, err := b.store.ListBillingSubscriptions(ctx, account)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	// What the server holds may be behind PayPal (a lost webhook): a
	// subscription that looks current is read again before it refuses the
	// checkout.
	refreshed := false
	for _, s := range subs {
		if s.Status == domain.BillingActive || s.Status == domain.BillingApproved || s.Status == domain.BillingSuspended {
			read, err := b.provider.GetSubscription(ctx, s.SubscriptionID)
			if err != nil {
				return domain.BillingRedirect{}, err
			}
			if read.CustomID == account {
				if _, _, err := b.sync(ctx, read, nil); err != nil {
					return domain.BillingRedirect{}, err
				}
				refreshed = true
			}
		}
	}
	if refreshed {
		if subs, err = b.store.ListBillingSubscriptions(ctx, account); err != nil {
			return domain.BillingRedirect{}, err
		}
	}
	for _, s := range subs {
		if s.Status == domain.BillingActive || s.Status == domain.BillingApproved || s.Status == domain.BillingSuspended {
			return domain.BillingRedirect{}, domain.ErrSubscriptionExists
		}
	}
	key := domain.BillingPlanKey{Tier: checkout.Tier, Interval: checkout.Interval, Promo: b.config.Promotion.Active(now) && !everActivated(subs)}
	sent := quantity
	if key.Flat() {
		// The first-year offer is for the people the tier includes. More are
		// added after subscribing (ChangeSeats); people who already have
		// write access keep it meanwhile.
		if checkout.Seats > terms.IncludedSeats {
			return domain.BillingRedirect{}, fmt.Errorf("%w: the first-year offer of %s covers %d people; subscribe, then add people in billing settings", domain.ErrValidation, checkout.Tier, terms.IncludedSeats)
		}
		quantity, sent = terms.MinQuantity, 0
	} else {
		holders, err := b.store.BillingSeatHolders(ctx, domain.BillingSeatPool{Account: account})
		if err != nil {
			return domain.BillingRedirect{}, err
		}
		if terms.Seats(quantity) < len(holders) {
			return domain.BillingRedirect{}, fmt.Errorf("%w: %d people have write access in your spaces; choose a plan for at least %d", domain.ErrValidation, len(holders), len(holders))
		}
	}
	if !b.planVerified(key) {
		return domain.BillingRedirect{}, domain.ErrBillingPlanUnverified
	}
	returnURL, cancelURL := b.returnURLs()
	created, err := b.provider.CreateSubscription(ctx, outbound.BillingSubscriptionRequest{PlanID: b.config.Plans[key], Quantity: sent, CustomID: account,
		ReturnURL: returnURL, CancelURL: cancelURL, RequestID: domain.NewID("checkout-")})
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	if created.PlanID != b.config.Plans[key] || (created.CustomID != "" && created.CustomID != account) {
		return domain.BillingRedirect{}, fmt.Errorf("%w: paypal answered another subscription", domain.ErrBillingProvider)
	}
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: created.ID, AccountID: account, PlanID: created.PlanID,
		Tier: key.Tier, Interval: key.Interval, Quantity: quantity, Status: created.Status, Promo: key.Promo, CreatedAt: now, UpdatedAt: now}
	if _, err := b.store.SaveBillingSubscription(ctx, sub); err != nil {
		return domain.BillingRedirect{}, err
	}
	return domain.BillingRedirect{SubscriptionID: created.ID, ApproveURL: created.ApproveURL}, nil
}

// sync stores what the provider answered about a subscription and puts the
// resulting storage plans on the owner's spaces, in one transaction. The
// account is the provider's custom_id, which the server set at checkout. A
// subscription that activates against the rules of refuseActivation is
// refused instead.
func (b *BillingService) sync(ctx context.Context, read outbound.BillingProviderSubscription, event *billingEvent) (domain.BillingSubscription, bool, error) {
	key, ok := b.byPlanID[read.PlanID]
	if !ok || strings.TrimSpace(read.CustomID) == "" {
		return domain.BillingSubscription{}, false, nil
	}
	if read.Status == domain.BillingActive {
		reason, err := b.activationRefusal(ctx, read, key)
		if err != nil {
			return domain.BillingSubscription{}, false, err
		}
		if reason != "" {
			return b.refuseActivation(ctx, read, key, reason, event)
		}
	}
	now := b.now()
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: read.ID, AccountID: read.CustomID, PlanID: read.PlanID,
		Tier: key.Tier, Interval: key.Interval, Promo: key.Promo, Quantity: read.Quantity, Status: read.Status, CurrentPeriodEnd: read.NextBillingTime, CreatedAt: now, UpdatedAt: now}
	if read.Status == domain.BillingActive {
		sub.ActivatedAt = &now
		// The promotion period runs to the first renewal; the store keeps
		// the first value it saw.
		if key.Promo {
			sub.PromoEndsAt = read.NextBillingTime
		}
	}
	saved, fresh, err := b.save(ctx, sub, event, false)
	if errors.Is(err, domain.ErrSubscriptionExists) {
		// Another subscription of the account became active first, at the
		// same moment: the unique index decided.
		return b.refuseActivation(ctx, read, key, "another subscription of the account is active", event)
	}
	return saved, fresh, err
}

// save stores a subscription (and the event that led to it) and puts the
// account's plans on its spaces, in one transaction. A refused subscription
// keeps no paid period.
func (b *BillingService) save(ctx context.Context, sub domain.BillingSubscription, event *billingEvent, refused bool) (domain.BillingSubscription, bool, error) {
	var saved domain.BillingSubscription
	fresh := true
	err := b.store.WithinBilling(ctx, func(ctx context.Context) error {
		if event != nil {
			var err error
			if fresh, err = b.store.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event.ID, event.Type, sub.SubscriptionID); err != nil || !fresh {
				return err
			}
		}
		var err error
		if saved, err = b.store.SaveBillingSubscription(ctx, sub); err != nil {
			return err
		}
		if refused {
			if err = b.store.ClearBillingPeriod(ctx, sub.Provider, sub.SubscriptionID); err != nil {
				return err
			}
			saved.CurrentPeriodEnd, saved.ActivatedAt = nil, nil
		}
		_, err = b.store.ApplyBillingPolicies(ctx, sub.AccountID, b.now())
		return err
	})
	return saved, fresh, err
}

// activationRefusal keeps an account to one active subscription, and the
// launch promotion to its first. A checkout refuses to start while a
// subscription is active, but two checkouts started before either was
// approved can both be approved, and an old approval link can be used after
// the promotion was had. It answers why a subscription activating for the
// first time breaks either rule, empty when it does not. Two activations at
// the same moment are told apart by the unique index on active
// subscriptions (sync).
func (b *BillingService) activationRefusal(ctx context.Context, read outbound.BillingProviderSubscription, key domain.BillingPlanKey) (string, error) {
	stored, err := b.store.GetBillingSubscription(ctx, domain.BillingProviderPayPal, read.ID)
	if err == nil && stored.ActivatedAt != nil {
		return "", nil
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return "", err
	}
	others, err := b.store.ListBillingSubscriptions(ctx, read.CustomID)
	if err != nil {
		return "", err
	}
	reason := ""
	for _, other := range others {
		switch {
		case other.SubscriptionID == read.ID:
		case other.Status == domain.BillingActive:
			return "another subscription of the account is active", nil
		case key.Promo && other.ActivatedAt != nil:
			reason = "the account already had the launch promotion"
		}
	}
	return reason, nil
}

// refuseActivation cancels a subscription at PayPal and stores it with no
// paid period, so that it grants nothing; the operator is told, to refund
// what PayPal may have charged for its first cycle. While PayPal still holds
// it active, nothing is stored and the refusal is tried again on the next
// read (confirmation, webhook or refresh).
func (b *BillingService) refuseActivation(ctx context.Context, read outbound.BillingProviderSubscription, key domain.BillingPlanKey, reason string, event *billingEvent) (domain.BillingSubscription, bool, error) {
	if err := b.provider.CancelSubscription(ctx, read.ID, "Superseded: "+reason); err != nil && !errors.Is(err, domain.ErrConflict) {
		return domain.BillingSubscription{}, false, err
	}
	again, err := b.provider.GetSubscription(ctx, read.ID)
	if err != nil {
		return domain.BillingSubscription{}, false, err
	}
	if again.Status == domain.BillingActive || again.Status == domain.BillingApproved || again.CustomID != read.CustomID {
		return domain.BillingSubscription{}, false, fmt.Errorf("%w: paypal still holds superseded subscription %s active", domain.ErrBillingProvider, read.ID)
	}
	now := b.now()
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: read.ID, AccountID: read.CustomID, PlanID: read.PlanID,
		Tier: key.Tier, Interval: key.Interval, Promo: key.Promo, Quantity: again.Quantity, Status: again.Status, CreatedAt: now, UpdatedAt: now}
	saved, fresh, err := b.save(ctx, sub, event, true)
	if err == nil && fresh {
		log.Printf("billing: operator alert: subscription %s was cancelled when it activated, because %s; refund its first payment if PayPal charged one", read.ID, reason)
	}
	return saved, fresh, err
}

// Confirm reads a subscription the subscriber approved and stores it for the
// account that asks, which must be the account it was created for.
func (b *BillingService) Confirm(ctx context.Context, account, subscriptionID string) (domain.BillingOverview, error) {
	if !billingProviderID.MatchString(subscriptionID) {
		return domain.BillingOverview{}, domain.ErrNotFound
	}
	read, err := b.provider.GetSubscription(ctx, subscriptionID)
	if err != nil {
		return domain.BillingOverview{}, err
	}
	if read.CustomID != account {
		return domain.BillingOverview{}, fmt.Errorf("%w: the subscription was not made for this account", domain.ErrForbidden)
	}
	if _, ok := b.byPlanID[read.PlanID]; !ok {
		return domain.BillingOverview{}, fmt.Errorf("%w: the subscription is not on a plan of this server", domain.ErrValidation)
	}
	if _, _, err := b.sync(ctx, read, nil); err != nil {
		return domain.BillingOverview{}, err
	}
	return b.Overview(ctx, account)
}

func (b *BillingService) current(ctx context.Context, account string, statuses ...domain.BillingStatus) (domain.BillingSubscription, error) {
	subs, err := b.store.ListBillingSubscriptions(ctx, account)
	if err != nil {
		return domain.BillingSubscription{}, err
	}
	for _, s := range subs {
		for _, status := range statuses {
			if s.Status == status {
				return s, nil
			}
		}
	}
	return domain.BillingSubscription{}, fmt.Errorf("%w: no active subscription", domain.ErrNotFound)
}

// Cancel cancels the account's subscription at the provider. It keeps its
// tier until the end of the period paid for.
func (b *BillingService) Cancel(ctx context.Context, account string) (domain.BillingOverview, error) {
	sub, err := b.current(ctx, account, domain.BillingActive, domain.BillingSuspended, domain.BillingApproved)
	if err != nil {
		return domain.BillingOverview{}, err
	}
	if err := b.provider.CancelSubscription(ctx, sub.SubscriptionID, "Cancelled from CXTHub billing settings"); err != nil && !errors.Is(err, domain.ErrConflict) {
		return domain.BillingOverview{}, err
	}
	read, err := b.provider.GetSubscription(ctx, sub.SubscriptionID)
	if err != nil {
		return domain.BillingOverview{}, err
	}
	if read.CustomID != account {
		return domain.BillingOverview{}, fmt.Errorf("%w: paypal answered another account's subscription", domain.ErrBillingProvider)
	}
	if _, _, err := b.sync(ctx, read, nil); err != nil {
		return domain.BillingOverview{}, err
	}
	return b.Overview(ctx, account)
}

// ChangeSeats asks the provider to change how many people the account's
// active subscription covers. The answer carries an approval URL when the
// subscriber must approve the change at the provider; the change then lands
// when the browser comes back and confirms, never before.
//
// While a promotion period runs, people added cost nothing until the
// renewal, so the tier's promotion cap applies (Basic 5, Pro 10). On a flat
// first-year offer adding people moves the subscription to the tier's
// regular annual plan with the new quantity, which ends the offer: from the
// renewal everyone is charged at the regular price, whatever happens to the
// number of people later. That needs acceptRegularPrice.
func (b *BillingService) ChangeSeats(ctx context.Context, account string, seats int, acceptRegularPrice bool) (domain.BillingRedirect, error) {
	sub, err := b.current(ctx, account, domain.BillingActive)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	terms, _ := domain.BillingTerms(sub.Tier)
	if limit := domain.PromotionSeatCap(sub.Tier); limit > 0 && sub.InPromotion(b.now()) && seats > limit {
		return domain.BillingRedirect{}, fmt.Errorf("%w: during the launch offer %s covers at most %d people; Unlimited covers more", domain.ErrValidation, sub.Tier, limit)
	}
	quantity, err := terms.QuantityForSeats(seats)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	unchanged := domain.BillingRedirect{SubscriptionID: sub.SubscriptionID}
	returnURL, cancelURL := b.returnURLs()
	revision := outbound.BillingRevision{SubscriptionID: sub.SubscriptionID, Quantity: quantity, ReturnURL: returnURL, CancelURL: cancelURL}
	if sub.Key().Flat() {
		if seats <= terms.IncludedSeats {
			return unchanged, nil
		}
		if !acceptRegularPrice {
			return domain.BillingRedirect{}, domain.ErrBillingConsentRequired
		}
		regular := domain.BillingPlanKey{Tier: sub.Tier, Interval: domain.BillingAnnual}
		if !b.planVerified(regular) {
			return domain.BillingRedirect{}, domain.ErrBillingPlanUnverified
		}
		revision.PlanID = b.config.Plans[regular]
	} else if quantity == sub.Quantity {
		return unchanged, nil
	}
	holders, err := b.store.BillingSeatHolders(ctx, domain.BillingSeatPool{Account: account})
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	if terms.Seats(quantity) < len(holders) {
		return domain.BillingRedirect{}, fmt.Errorf("%w: %d people have write access in your spaces; remove access before choosing fewer people", domain.ErrValidation, len(holders))
	}
	revised, err := b.provider.ReviseQuantity(ctx, revision)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	if revised.ApproveURL != "" {
		return domain.BillingRedirect{SubscriptionID: sub.SubscriptionID, ApproveURL: revised.ApproveURL}, nil
	}
	read, err := b.provider.GetSubscription(ctx, sub.SubscriptionID)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	if read.CustomID == account {
		if _, _, err := b.sync(ctx, read, nil); err != nil {
			return domain.BillingRedirect{}, err
		}
	}
	return unchanged, nil
}

type billingEvent struct {
	ID       string `json:"id"`
	Type     string `json:"event_type"`
	Resource struct {
		ID                 string `json:"id"`
		BillingAgreementID string `json:"billing_agreement_id"`
	} `json:"resource"`
}

var billingEventType = regexp.MustCompile(`^[A-Z0-9_.-]{1,128}$`)

// billingEventSubscription answers the subscription an event is about, empty
// for an event billing does not follow.
func billingEventSubscription(e billingEvent) string {
	switch {
	case strings.HasPrefix(e.Type, "BILLING.SUBSCRIPTION."):
		return e.Resource.ID
	case strings.HasPrefix(e.Type, "PAYMENT.SALE."):
		return e.Resource.BillingAgreementID
	}
	return ""
}

// HandleWebhook processes one provider delivery. It answers
// domain.ErrBillingWebhookUnverified when the provider does not confirm the
// signature; any other error makes the provider deliver it again. An event
// already processed, or about a subscription that is not one of this server's
// plans, is answered without effect.
func (b *BillingService) HandleWebhook(ctx context.Context, delivery outbound.BillingWebhookDelivery) error {
	ok, err := b.provider.VerifyWebhook(ctx, delivery)
	if err != nil {
		return err
	}
	if !ok {
		return domain.ErrBillingWebhookUnverified
	}
	var event billingEvent
	if err := json.Unmarshal(delivery.Body, &event); err != nil || !billingProviderID.MatchString(event.ID) || !billingEventType.MatchString(event.Type) {
		return domain.ErrBillingWebhookUnverified
	}
	seen, err := b.store.BillingEventRecorded(ctx, domain.BillingProviderPayPal, event.ID)
	if err != nil || seen {
		return err
	}
	subscriptionID := billingEventSubscription(event)
	if !billingProviderID.MatchString(subscriptionID) {
		_, err := b.store.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event.ID, event.Type, "")
		return err
	}
	read, err := b.provider.GetSubscription(ctx, subscriptionID)
	if errors.Is(err, domain.ErrNotFound) {
		_, err = b.store.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event.ID, event.Type, subscriptionID)
		return err
	}
	if err != nil {
		return err
	}
	if _, known := b.byPlanID[read.PlanID]; !known || strings.TrimSpace(read.CustomID) == "" {
		_, err = b.store.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event.ID, event.Type, subscriptionID)
		return err
	}
	_, _, err = b.sync(ctx, read, &event)
	return err
}

// Refresh reads again subscriptions a webhook may have missed: approved,
// active and suspended ones last read more than six hours ago, and pending
// ones from the last three days. It answers how many it read.
func (b *BillingService) Refresh(ctx context.Context, limit int) (int, error) {
	now := b.now()
	subs, err := b.store.BillingSubscriptionsToRefresh(ctx, now.Add(-6*time.Hour), now.Add(-72*time.Hour), limit)
	if err != nil {
		return 0, err
	}
	read := 0
	for _, s := range subs {
		answer, err := b.provider.GetSubscription(ctx, s.SubscriptionID)
		if errors.Is(err, domain.ErrNotFound) {
			log.Printf("billing: subscription %s is unknown to the provider; not refreshed", s.SubscriptionID)
			continue
		}
		if err != nil {
			return read, err
		}
		read++
		if answer.CustomID != s.AccountID {
			log.Printf("billing: subscription %s answers another account than the one it was made for; not refreshed", s.SubscriptionID)
			continue
		}
		if _, _, err := b.sync(ctx, answer, nil); err != nil {
			return read, err
		}
	}
	return read, nil
}

// Pass is one run of billing's periodic work: check plans not yet checked,
// put each space's plan on it (a new space, an organization's owners changed,
// a cancelled subscription's period ended), read again what a webhook may
// have missed, forget events the provider no longer delivers again, and tell
// the operator about spaces past the fair-use alert.
func (b *BillingService) Pass(ctx context.Context) error {
	var errs []error
	mismatched, err := b.VerifyPlans(ctx)
	if len(mismatched) > 0 {
		log.Printf("billing: plans refused for checkout until they match the server's prices: %s", strings.Join(mismatched, ", "))
	}
	errs = append(errs, err)
	if _, err := b.store.ApplyBillingPolicies(ctx, "", b.now()); err != nil {
		errs = append(errs, err)
	}
	if _, err := b.Refresh(ctx, 20); err != nil {
		errs = append(errs, err)
	}
	if _, err := b.store.PruneBillingEvents(ctx, b.now().Add(-30*24*time.Hour)); err != nil {
		errs = append(errs, err)
	}
	spaces, err := b.store.BillingSpacesOver(ctx, domain.BillingOperatorAlertBytes)
	errs = append(errs, err)
	for _, space := range spaces {
		b.mu.Lock()
		last, told := b.alerted[space.NamespaceID]
		due := !told || b.now().Sub(last) >= 24*time.Hour
		if due {
			b.alerted[space.NamespaceID] = b.now()
		}
		b.mu.Unlock()
		if due {
			log.Printf("billing: operator alert: space %s (%s, plan %s) holds %d bytes, over the %d-byte fair-use alert", space.NamespaceID, space.Kind, space.Plan, space.CurrentBytes, domain.BillingOperatorAlertBytes)
		}
	}
	return errors.Join(errs...)
}

// billingPassInterval is how often Pass runs: a cancelled subscription's
// tier ends, and a new space gets its plan, within it.
const billingPassInterval = 5 * time.Minute

// Run repeats Pass until ctx ends.
func (b *BillingService) Run(ctx context.Context) {
	for {
		passCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := b.Pass(passCtx); err != nil && ctx.Err() == nil {
			log.Printf("billing: periodic pass: %v", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(billingPassInterval):
		}
	}
}

// SeatGuard implements SeatPolicy.
func (b *BillingService) SeatGuard(ctx context.Context, namespaceID string) (func(context.Context) error, error) {
	pass := func(context.Context) error { return nil }
	if namespaceID == "" {
		return pass, nil
	}
	pool, ok, err := b.store.BillingSeatPool(ctx, namespaceID, b.now())
	if err != nil || !ok {
		return pass, err
	}
	// A pool without a limit on people (Free) has nothing to measure; the
	// check after the change still sees whether the space moved into a
	// paid pool.
	var before map[string]string
	if !pool.Entitlement.UnlimitedSeats {
		if before, err = b.store.BillingSeatHolders(ctx, pool); err != nil {
			return pass, err
		}
	}
	return func(ctx context.Context) error {
		// The change may have moved the space into another account's pool
		// (an organization's creator made an owner again): its people join
		// that pool, which must hold them all. Moving out to no account (the
		// creator stepping down) ends the plan as a lapse does: people keep
		// their access, and the account's own pool only shrank.
		moved, ok, err := b.store.BillingSeatPool(ctx, namespaceID, b.now())
		if err != nil {
			return err
		}
		if ok && moved.Account != "" && moved.Account != pool.Account {
			if moved.Entitlement.UnlimitedSeats {
				return nil
			}
			joined, err := b.store.BillingSeatHolders(ctx, moved)
			if err != nil {
				return err
			}
			if !moved.Entitlement.Covers(len(joined)) {
				return seatLimitError(moved.Entitlement)
			}
			return nil
		}
		if pool.Entitlement.UnlimitedSeats {
			return nil
		}
		after, err := b.store.BillingSeatHolders(ctx, pool)
		if err != nil {
			return err
		}
		added := 0
		for id := range after {
			if _, held := before[id]; !held {
				added++
			}
		}
		if added > 0 && !pool.Entitlement.Covers(len(after)) {
			return seatLimitError(pool.Entitlement)
		}
		return nil
	}, nil
}

func seatLimitError(e domain.BillingEntitlement) error {
	people := "person"
	if e.Seats != 1 {
		people = "people"
	}
	return fmt.Errorf("%w: the %s plan covers %d %s with write access, and that many have it already; upgrade the plan or add people in billing settings, or give read access instead", domain.ErrSeatLimit, e.Tier, e.Seats, people)
}

// AdmitInvitation implements SeatPolicy.
func (b *BillingService) AdmitInvitation(ctx context.Context, namespaceID, email string) error {
	if namespaceID == "" {
		return nil
	}
	pool, ok, err := b.store.BillingSeatPool(ctx, namespaceID, b.now())
	if err != nil || !ok || pool.Entitlement.UnlimitedSeats {
		return err
	}
	holders, err := b.store.BillingSeatHolders(ctx, pool)
	if err != nil {
		return err
	}
	if email = strings.ToLower(strings.TrimSpace(email)); email != "" {
		for _, held := range holders {
			if held == email {
				return nil
			}
		}
	}
	if !pool.Entitlement.Covers(len(holders) + 1) {
		return seatLimitError(pool.Entitlement)
	}
	return nil
}
