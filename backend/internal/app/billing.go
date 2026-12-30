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

// Billing on a hosted CXTHub. A repository buys Basic for its writers, a
// space (a personal space or an organization) buys Pro for its writers, and
// an enterprise account buys Enterprise for its people, at the payment
// provider (PayPal); the server keeps what the provider last said about each
// subscription and turns it into what the repository or space may hold (its
// storage policy) and, for an enterprise, whether its settings may be changed.
//
// The provider is the only source of a subscription's state. A checkout
// creates the subscription with the space as its custom_id and stores it
// pending; after the subscriber approves it, the browser comes back and asks
// the server to confirm, which reads it again from the provider; a webhook,
// once its signature is verified by the provider, only names a subscription
// for the server to read again; and a periodic pass reads again those a
// webhook may have missed. Prices are held by the provider plans: the server
// maps each of its twelve configured plan IDs to a tier, an interval and the
// promotion, and reads each plan back to check its prices against
// domain.BillingPlanKey.Schedule. A checkout on a plan that has not been
// checked is refused. Basic's four plans are optional
// (domain.BillingPlanKey.Optional): missing, malformed or refused, they leave
// Pro and Enterprise on sale and refuse only Basic's checkout.

// BillingConfig is a complete billing configuration.
type BillingConfig struct {
	// Plans maps each of the twelve plan keys to its provider plan ID; an
	// optional one may be missing.
	Plans     map[domain.BillingPlanKey]string
	Promotion domain.BillingPromotion
	// ReturnURL is the billing settings page the provider sends the
	// subscriber back to, e.g. https://cxthub.io/settings/billing.
	ReturnURL string
	// EnterpriseGrace is how long an enterprise created before billing
	// started keeps its settings open without an Enterprise subscription.
	EnterpriseGrace time.Duration
	// Environment is the PayPal environment billing runs in (sandbox or
	// live, PAYPAL_ENV), recorded on each subscription. Only billing that
	// runs in live ends subscriptions recorded as sandbox ones.
	Environment string
	// TrialsFrom is when free trials of the plans open
	// (BILLING_TRIALS_FROM); zero keeps them closed.
	TrialsFrom time.Time
}

// DefaultEnterpriseGrace is the grace of enterprises that existed before
// billing started, unless BILLING_ENTERPRISE_GRACE_DAYS says otherwise.
const DefaultEnterpriseGrace = 30 * 24 * time.Hour

// EnterpriseSettingsPolicy is consulted by changes to an enterprise's
// settings. Without one (billing not configured) nothing is refused.
type EnterpriseSettingsPolicy interface {
	// RequireEnterpriseSettings refuses
	// (domain.ErrEnterpriseSubscriptionRequired) creating or changing a
	// setting of an enterprise without an Enterprise subscription, or whose
	// bundles have not covered its people since the payment they were due.
	// Sign-ins and accounts that use the settings in place never consult it.
	RequireEnterpriseSettings(ctx context.Context, enterpriseID string) error
}

// RepositoryStoragePolicy puts a repository's storage limit at once, in the
// caller's transaction: a repository just created, or just moved to another
// space, is never without its limit until billing's next pass.
type RepositoryStoragePolicy interface {
	PutRepositoryStoragePolicy(ctx context.Context, repositoryID string) error
	// PutSpaceStoragePolicies puts a space's policy and its repositories'
	// (an organization that joins or leaves an enterprise). An
	// organization's own plan that its enterprise's Enterprise plan now
	// covers ends first.
	PutSpaceStoragePolicies(ctx context.Context, namespaceID string) error
	// EndSpaceCoveredPlans ends an organization's own plan that its
	// enterprise's Enterprise plan covers (before it leaves the enterprise:
	// it is then on Free).
	EndSpaceCoveredPlans(ctx context.Context, namespaceID string) error
}

var _ RepositoryStoragePolicy = (*BillingService)(nil)

func (b *BillingService) PutSpaceStoragePolicies(ctx context.Context, namespaceID string) error {
	space := &domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: namespaceID}
	if err := b.EndCoveredPlans(ctx, space); err != nil {
		return err
	}
	_, err := b.store.ApplyBillingPolicies(ctx, space, b.now())
	return err
}

func (b *BillingService) EndSpaceCoveredPlans(ctx context.Context, namespaceID string) error {
	return b.EndCoveredPlans(ctx, &domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: namespaceID})
}

// EndCoveredPlans ends at once the organizations' own plans that their
// enterprise's Enterprise plan covers: the organization is on Enterprise
// from then on, and on Free should it leave the enterprise. What was paid for
// the rest of the period is refunded by the periodic pass
// (SettleCoverageRefunds); a grant has nothing to refund, and a trial of Pro
// just closes. scope limits it to a space or an enterprise's spaces; nil
// means every space.
func (b *BillingService) EndCoveredPlans(ctx context.Context, scope *domain.BillingSubject) error {
	now := b.now()
	plans, err := b.store.BillingCoveredPlans(ctx, scope, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, plan := range plans {
		sub := plan.Subscription
		if sub.IsPlanTrial() {
			ended, err := endTrial(ctx, b.store, sub.Subject, now)
			if err != nil {
				errs = append(errs, err)
			} else if ended {
				log.Printf("billing: %s is on the Enterprise plan of enterprise %s; its trial of %s ended", sub.Subject.String(), plan.EnterpriseID, sub.Tier)
			}
			continue
		}
		state := domain.BillingRefundPending
		if sub.Provider != domain.BillingProviderPayPal {
			state = domain.BillingRefundNone
		}
		ended, err := b.store.EndBillingSubscription(ctx, domain.BillingCoverageRefund{Provider: sub.Provider, SubscriptionID: sub.SubscriptionID,
			Subject: sub.Subject, EnterpriseID: plan.EnterpriseID, EndedAt: now, State: state})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if ended {
			log.Printf("billing: %s is on the Enterprise plan of enterprise %s; its own %s plan ended, and what is left of it is refunded", sub.Subject.String(), plan.EnterpriseID, sub.Tier)
		}
	}
	return errors.Join(errs...)
}

// PutRepositoryStoragePolicy puts one repository's storage policy (Basic's
// 10 GiB, Free's 1 GiB, or none where its space's plan covers it).
func (b *BillingService) PutRepositoryStoragePolicy(ctx context.Context, repositoryID string) error {
	_, err := b.store.ApplyRepositoryStoragePolicy(ctx, repositoryID, b.now())
	return err
}

type BillingService struct {
	provider outbound.BillingProvider
	store    outbound.BillingStore
	config   BillingConfig
	byPlanID map[string]domain.BillingPlanKey
	now      func() time.Time

	mu       sync.Mutex
	verified map[domain.BillingPlanKey]bool
	// alertedPlans are the subscriptions UnknownPlanAlerts told about.
	alertedPlans map[string]bool
	pauseNotices BillingPauseNotices
	trialNotices BillingTrialNotices
}

var _ EnterpriseSettingsPolicy = (*BillingService)(nil)

// NewBillingService checks a configuration: every required plan key has a
// distinct provider plan ID. An optional key whose ID is missing, malformed
// or another key's is left out, and its plans are never sold.
func NewBillingService(provider outbound.BillingProvider, store outbound.BillingStore, config BillingConfig) (*BillingService, error) {
	if provider == nil || store == nil {
		return nil, domain.ErrBillingUnavailable
	}
	if !strings.HasPrefix(config.ReturnURL, "https://") && !strings.HasPrefix(config.ReturnURL, "http://127.0.0.1") && !strings.HasPrefix(config.ReturnURL, "http://localhost") {
		return nil, fmt.Errorf("%w: billing return URL must be https", domain.ErrValidation)
	}
	if config.EnterpriseGrace < 0 {
		return nil, fmt.Errorf("%w: the enterprise grace cannot be negative", domain.ErrValidation)
	}
	byPlanID := map[string]domain.BillingPlanKey{}
	plans := map[domain.BillingPlanKey]string{}
	keys := domain.BillingPlanKeys()
	// The required plans first, so that an optional one never takes the ID
	// of a required one.
	sort.SliceStable(keys, func(i, j int) bool { return !keys[i].Optional() && keys[j].Optional() })
	for _, key := range keys {
		id := config.Plans[key]
		if key.Optional() && id == "" {
			continue
		}
		problem := ""
		if !billingProviderID.MatchString(id) {
			problem = key.EnvName() + " is not a PayPal plan ID"
		} else if prior, ok := byPlanID[id]; ok {
			problem = prior.EnvName() + " and " + key.EnvName() + " name the same plan"
		}
		if problem != "" {
			if !key.Optional() {
				return nil, fmt.Errorf("%w: %s", domain.ErrValidation, problem)
			}
			log.Printf("billing: %s; %s tier is not sold", problem, key.Tier)
			continue
		}
		byPlanID[id] = key
		plans[key] = id
	}
	config.Plans = plans
	return &BillingService{provider: provider, store: store, config: config, byPlanID: byPlanID, now: func() time.Time { return time.Now().UTC() },
		verified: map[domain.BillingPlanKey]bool{}, alertedPlans: map[string]bool{}}, nil
}

var billingProviderID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// VerifyPlans reads every configured plan from the provider and marks the
// ones whose cycles and prices are the server's. It answers the plans that
// do not match, by configuration name. An optional plan that is not
// configured is not read.
func (b *BillingService) VerifyPlans(ctx context.Context) ([]string, error) {
	var mismatched []string
	var failed error
	for _, key := range domain.BillingPlanKeys() {
		if b.planVerified(key) {
			continue
		}
		if _, ok := b.config.Plans[key]; !ok {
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
	if !plan.QuantitySupported {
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
		if c.Price.Free != price.Free || c.Price.FixedCents != price.FixedCents || len(c.Price.Tiers) != 0 {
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

// tierAvailable says whether a tier is sold: every one of its four plans was
// verified. The catalog shows it and checkout follows it, so a tier is sold
// on all its plans or on none.
func (b *BillingService) tierAvailable(tier domain.BillingTier) bool {
	for _, key := range domain.BillingPlanKeys() {
		if key.Tier == tier && !b.planVerified(key) {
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

// nextPaymentCents answers what a subscription's next payment charges, 0 when
// the server is not certain: its plan ID is not a configured one (or names
// another plan than the one it was bought as), the provider did not confirm
// that plan's prices, or no payment is ahead of it. It asks the provider
// nothing.
func (b *BillingService) nextPaymentCents(s domain.BillingSubscription, now time.Time) int64 {
	key, ok := b.byPlanID[s.PlanID]
	if !ok || key != s.Key() || !b.planVerified(key) {
		return 0
	}
	cents, ok := s.NextRegularPayment(now)
	if !ok {
		return 0
	}
	return cents
}

// Catalog answers the public price list.
func (b *BillingService) Catalog() domain.BillingCatalog {
	now := b.now()
	out := domain.BillingCatalog{PromotionUntil: b.config.Promotion.Until, PromotionActive: b.config.Promotion.Active(now)}
	out.Plans = append(out.Plans, domain.BillingCatalogPlan{Terms: domain.FreeTerms, Available: true})
	for _, tier := range []domain.BillingTier{domain.BillingTierBasic, domain.BillingTierPro, domain.BillingTierEnterprise} {
		terms, _ := domain.BillingTerms(tier)
		schedule := func(interval domain.BillingInterval, promo bool) *domain.BillingSchedule {
			s := domain.BillingPlanKey{Tier: tier, Interval: interval, Promo: promo}.Schedule()
			return &s
		}
		plan := domain.BillingCatalogPlan{Terms: terms,
			Monthly: schedule(domain.BillingMonthly, false), Annual: schedule(domain.BillingAnnual, false),
			MonthlyPromotion: schedule(domain.BillingMonthly, true), AnnualPromotion: schedule(domain.BillingAnnual, true),
			AnnualPromotionPercent: domain.AnnualPromotionPercent(tier), Available: b.tierAvailable(tier)}
		if b.trialOffered(tier) {
			plan.TrialDays = domain.BillingTrialDays(tier)
		}
		out.Plans = append(out.Plans, plan)
	}
	return out
}

// awaitingApproval reports whether a checkout still waits for the payer at
// PayPal: it is pending or approved, younger than billingPendingApproval (an
// older one is no longer refreshed and may never leave the store), and no other
// subscription of the subject activated after it was created. A trial does not
// count: the checkout may still be approved during it.
func awaitingApproval(s domain.BillingSubscription, subs []domain.BillingSubscription, now time.Time) bool {
	if s.Status != domain.BillingApprovalPending && s.Status != domain.BillingApproved {
		return false
	}
	if !s.CreatedAt.After(now.Add(-billingPendingApproval)) {
		return false
	}
	for _, o := range subs {
		if o.SubscriptionID != s.SubscriptionID && !o.IsPlanTrial() && o.ActivatedAt != nil && o.ActivatedAt.After(s.CreatedAt) {
			return false
		}
	}
	return true
}

// everActivated says whether a subject had a subscription that became
// active, which ends its launch promotion. Billing that runs in live leaves
// out the subscriptions recorded as made in the sandbox, which charged
// nobody.
func (b *BillingService) everActivated(subs []domain.BillingSubscription) bool {
	for _, s := range subs {
		if s.ActivatedAt != nil && b.countsForPromotion(s) {
			return true
		}
	}
	return false
}

// countsForPromotion says whether a subscription counts as having had the
// launch promotion: a trial does not, nor, in live, one recorded as made in
// the sandbox.
func (b *BillingService) countsForPromotion(s domain.BillingSubscription) bool {
	return !s.IsPlanTrial() && (b.config.Environment != "live" || s.Environment != "sandbox")
}

// promotionFor says whether a checkout by an account for a subject gets the
// launch promotion: while it runs, for the subject's first subscription that
// becomes active, once for each account that pays.
func (b *BillingService) promotionFor(ctx context.Context, account string, subs []domain.BillingSubscription) (bool, error) {
	if !b.config.Promotion.Active(b.now()) || b.everActivated(subs) {
		return false, nil
	}
	used, err := b.store.BillingPromotionUsed(ctx, account, "", b.config.Environment)
	return !used, err
}

// manage refuses an account that does not manage a subject: a personal
// space's user, an organization's owners, an enterprise's owners, and for a
// repository also every account with its owner role.
func (b *BillingService) manage(ctx context.Context, account string, subject domain.BillingSubject) error {
	if !subject.Valid() {
		return fmt.Errorf("%w: choose a space", domain.ErrValidation)
	}
	ok, err := b.store.BillingCanManage(ctx, account, subject)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: only the owners of a space or repository manage its plan", domain.ErrForbidden)
	}
	return nil
}

// Overview answers every subject an account manages, with its plan and
// storage, and the plans it pays for whose payments a deletion stopped.
func (b *BillingService) Overview(ctx context.Context, account string) (domain.BillingOverview, error) {
	subjects, err := b.store.BillingManagedSubjects(ctx, account)
	if err != nil {
		return domain.BillingOverview{}, err
	}
	out := domain.BillingOverview{Spaces: []domain.BillingSpace{}, PromotionUntil: b.config.Promotion.Until}
	promotionUsed, err := b.store.BillingPromotionUsed(ctx, account, "", b.config.Environment)
	if err != nil {
		return domain.BillingOverview{}, err
	}
	var tried []domain.BillingTier
	if b.trialsOpen() {
		if tried, err = b.store.BillingTrialTiers(ctx, account); err != nil {
			return domain.BillingOverview{}, err
		}
		if answers, err := b.store.BillingTrialAnswers(ctx, account); err == nil {
			out.TrialAnswers = &answers
		} else if !errors.Is(err, domain.ErrNotFound) {
			return domain.BillingOverview{}, err
		}
	}
	for _, info := range subjects {
		space, err := b.space(ctx, info, promotionUsed, tried)
		if err != nil {
			return domain.BillingOverview{}, err
		}
		out.Spaces = append(out.Spaces, space)
	}
	out.Paused, err = b.pausedPlansOf(ctx, account)
	return out, err
}

func (b *BillingService) space(ctx context.Context, info outbound.BillingSubjectInfo, promotionUsed bool, tried []domain.BillingTier) (domain.BillingSpace, error) {
	now := b.now()
	subs, err := b.store.ListBillingSubscriptions(ctx, info.Subject)
	if err != nil {
		return domain.BillingSpace{}, err
	}
	out := domain.BillingSpace{Subject: info.Subject, Kind: info.Kind, Slug: info.Slug, Name: info.Name, Parent: info.Parent, Elsewhere: info.Elsewhere, Public: info.Public,
		Entitlement: domain.BestEntitlement(subs, now)}
	coverage, err := b.store.BillingCoveredBy(ctx, info.Subject, now)
	if err != nil {
		return domain.BillingSpace{}, err
	}
	out.CoveredBy = coverage.By
	if coverage.Lasting == "" {
		out.CoveredUntil = coverage.Until
	}
	// An organization on its enterprise's Enterprise plan has that plan: its
	// own ended when the enterprise began to cover it.
	enterprisePlan := out.CoveredBy == domain.BillingTierEnterprise && info.Subject.Kind == domain.BillingSubjectNamespace
	if enterprisePlan {
		terms, _ := domain.BillingTerms(domain.BillingTierEnterprise)
		out.Entitlement = domain.BillingEntitlement{Tier: domain.BillingTierEnterprise, Quantity: 1, StorageBytes: terms.Storage(1)}
	}
	if info.Subject.Kind == domain.BillingSubjectNamespace {
		if refund, err := b.store.LatestCoverageRefund(ctx, info.Subject); err == nil {
			out.CoverageRefund = &refund
		} else if !errors.Is(err, domain.ErrNotFound) {
			return domain.BillingSpace{}, err
		}
	}
	out.PromotionEligible = b.config.Promotion.Active(now) && !b.everActivated(subs) && !promotionUsed
	for i := range subs {
		s := subs[i]
		if awaitingApproval(s, subs, now) {
			out.PendingApproval = true
		}
		// A trial that ended is never the latest plan: one whose payment
		// failed may be older.
		if !enterprisePlan && out.Subscription == nil && (s.SubscriptionID == out.Entitlement.SubscriptionID || (out.Entitlement.SubscriptionID == "" && s.ActivatedAt != nil && !s.IsPlanTrial())) {
			out.Subscription = &s
		}
	}
	// The end of a trial is no payment: Trial carries it.
	if s := out.Subscription; s != nil && s.Entitles(now) && !s.IsPlanTrial() {
		if s.Status == domain.BillingActive {
			out.NextBillingAt = s.CurrentPeriodEnd
			s.NextPaymentCents = b.nextPaymentCents(*s, now)
		} else {
			out.EndsAt = s.CurrentPeriodEnd
		}
		if s.Provider == domain.BillingProviderPayPal {
			manages, err := b.store.BillingCanManage(ctx, s.CreatedBy, info.Subject)
			if err != nil {
				return domain.BillingSpace{}, err
			}
			out.PayerLeft = !manages
		}
	}
	if out.Storage, err = b.store.BillingSubjectStorage(ctx, info.Subject); err != nil {
		return domain.BillingSpace{}, err
	}
	out.Trial = b.spaceTrial(out, subs, tried)
	if tier, ok := domain.BillingKindTier(info.Kind); ok && coverage.Lasting == "" && !info.Public {
		if out.People, err = b.store.BillingPeople(ctx, info.Subject); err != nil {
			return domain.BillingSpace{}, err
		}
		terms, _ := domain.BillingTerms(tier)
		out.RequiredQuantity = terms.QuantityFor(out.People)
	}
	if info.Subject.Kind == domain.BillingSubjectEnterprise {
		settings, err := b.enterpriseSettings(ctx, info.Subject.ID)
		if err != nil {
			return domain.BillingSpace{}, err
		}
		out.EnterpriseSettings = &settings
		if s := out.Subscription; s != nil {
			contract, ok, err := b.enterpriseContract(ctx, *s)
			if err != nil {
				return domain.BillingSpace{}, err
			}
			if ok {
				out.Contract = &domain.BillingContractView{Reference: contract.Reference, StorageBytes: contract.StorageBytes, TermStart: contract.TermStart}
			}
		}
		invoices, err := b.store.ListBillingSubjectInvoices(ctx, info.Subject)
		if err != nil {
			return domain.BillingSpace{}, err
		}
		if open := domain.BillingOpenInvoices(invoices, now); len(open) > 0 {
			out.Invoices = open
		}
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

// Checkout creates a subscription at the provider and answers where the
// subscriber approves it: Basic for a repository, Pro for a personal space
// or an organization, Enterprise for an enterprise account. A subject already
// covered from above (a repository of a space on Pro or with a plan the
// operator provisioned; an organization, or its repository, of an enterprise
// on Enterprise) buys nothing, nor does a public repository, which is
// already free with no storage limit. The promotion plan is used while the promotion
// runs, for a subject that never had an active subscription and an account
// that never had the promotion. A checkout buys at least the seats or bundles
// the subject's people need. A trial, of the subject or above it, refuses no
// checkout; the subject's own ends when the subscription activates (save).
func (b *BillingService) Checkout(ctx context.Context, account string, checkout domain.BillingCheckout) (domain.BillingRedirect, error) {
	if err := checkout.Validate(); err != nil {
		return domain.BillingRedirect{}, err
	}
	if err := b.manage(ctx, account, checkout.Subject); err != nil {
		return domain.BillingRedirect{}, err
	}
	now := b.now()
	info, err := b.store.BillingDescribeSubject(ctx, checkout.Subject)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	if tier, ok := domain.BillingKindTier(info.Kind); !ok || tier != checkout.Tier {
		return domain.BillingRedirect{}, fmt.Errorf("%w: %s buys %s", domain.ErrValidation, billingKindName(info.Kind), tier)
	}
	if info.Public {
		return domain.BillingRedirect{}, fmt.Errorf("%w: this repository is public, so it is already free with no storage limit; Basic is for a private repository", domain.ErrConflict)
	}
	covered, err := b.store.BillingCoveredBy(ctx, checkout.Subject, now)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	if covered.Lasting != "" {
		if covered.Lasting == domain.BillingCoveredByOperator {
			return domain.BillingRedirect{}, fmt.Errorf("%w: the plan of its space already covers this %s", domain.ErrConflict, info.Kind)
		}
		return domain.BillingRedirect{}, fmt.Errorf("%w: %s already covers this %s", domain.ErrConflict, covered.Lasting, info.Kind)
	}
	terms, _ := domain.BillingTerms(checkout.Tier)
	subs, err := b.currentSubscriptions(ctx, checkout.Subject)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	for _, s := range subs {
		if !s.IsPlanTrial() && standing(s) {
			return domain.BillingRedirect{}, domain.ErrSubscriptionExists
		}
	}
	promo, err := b.promotionFor(ctx, account, subs)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	key := domain.BillingPlanKey{Tier: checkout.Tier, Interval: checkout.Interval, Promo: promo}
	people, err := b.store.BillingPeople(ctx, checkout.Subject)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	quantity := max(terms.QuantityFor(people), checkout.Quantity)
	if quantity > terms.MaxQuantity {
		return domain.BillingRedirect{}, fmt.Errorf("%w: more than %d %ss is a custom contract", domain.ErrValidation, terms.MaxQuantity, terms.Unit)
	}
	if !b.tierAvailable(key.Tier) {
		return domain.BillingRedirect{}, domain.ErrBillingPlanUnverified
	}
	returnURL, cancelURL := b.returnURLs()
	created, err := b.provider.CreateSubscription(ctx, outbound.BillingSubscriptionRequest{PlanID: b.config.Plans[key], Quantity: quantity, CustomID: checkout.Subject.String(),
		ReturnURL: returnURL, CancelURL: cancelURL, RequestID: domain.NewID("checkout-")})
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	if created.PlanID != b.config.Plans[key] || (created.CustomID != "" && created.CustomID != checkout.Subject.String()) {
		return domain.BillingRedirect{}, fmt.Errorf("%w: paypal answered another subscription", domain.ErrBillingProvider)
	}
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: created.ID, Subject: checkout.Subject, CreatedBy: account, PlanID: created.PlanID,
		Tier: key.Tier, Interval: key.Interval, Quantity: quantity, Status: created.Status, Promo: key.Promo, Environment: b.config.Environment, CreatedAt: now, UpdatedAt: now}
	if _, err := b.store.SaveBillingSubscription(ctx, sub); err != nil {
		return domain.BillingRedirect{}, err
	}
	return domain.BillingRedirect{SubscriptionID: created.ID, ApproveURL: created.ApproveURL}, nil
}

// billingKindName names a kind of subject in an answer.
func billingKindName(kind string) string {
	switch kind {
	case "user":
		return "a personal space"
	case "organization":
		return "an organization"
	case "enterprise":
		return "an enterprise"
	case "repository":
		return "a repository"
	}
	return "this space"
}

// currentSubscriptions answers a subject's subscriptions after reading again
// from the provider those that look current: what the server holds may be
// behind PayPal (a lost webhook).
func (b *BillingService) currentSubscriptions(ctx context.Context, subject domain.BillingSubject) ([]domain.BillingSubscription, error) {
	subs, err := b.store.ListBillingSubscriptions(ctx, subject)
	if err != nil {
		return nil, err
	}
	expired, err := b.expireGrants(ctx, subs)
	if err != nil {
		return nil, err
	}
	refreshed := expired
	for _, s := range subs {
		if s.Provider != domain.BillingProviderPayPal || (s.Status != domain.BillingActive && s.Status != domain.BillingApproved && s.Status != domain.BillingSuspended) {
			continue
		}
		read, err := b.provider.GetSubscription(ctx, s.SubscriptionID)
		if err != nil {
			return nil, err
		}
		if read.CustomID == subject.String() {
			if _, _, err := b.sync(ctx, read, nil); err != nil {
				return nil, err
			}
			refreshed = true
		}
	}
	if refreshed {
		return b.store.ListBillingSubscriptions(ctx, subject)
	}
	return subs, nil
}

// expireGrants ends the operator grants among subs that are still marked
// active past their end, so that they no longer hold the subject's one
// active subscription. It says whether it ended any.
func (b *BillingService) expireGrants(ctx context.Context, subs []domain.BillingSubscription) (bool, error) {
	return expireStaleGrants(ctx, b.store, subs, b.now(), "")
}

// sync stores what the provider answered about a subscription and puts the
// resulting storage plans on its spaces, in one transaction. The subject is
// the provider's custom_id, which the server set at checkout. A subscription
// that activates against the rules of activationRefusal is refused instead.
func (b *BillingService) sync(ctx context.Context, read outbound.BillingProviderSubscription, event *billingEvent) (domain.BillingSubscription, bool, error) {
	key, ok := b.planKey(ctx, read)
	subject, valid := domain.ParseBillingSubject(read.CustomID)
	if !ok || !valid || !subject.Sells(key.Tier) {
		return domain.BillingSubscription{}, false, nil
	}
	if paused, err := b.paused(ctx, read.ID); err != nil {
		return domain.BillingSubscription{}, false, err
	} else if paused {
		return b.syncPaused(ctx, read, event)
	}
	if read.Status == domain.BillingActive {
		reason, err := b.activationRefusal(ctx, read, subject, key)
		if err != nil {
			return domain.BillingSubscription{}, false, err
		}
		if reason != "" {
			return b.refuseActivation(ctx, read, subject, key, reason, event)
		}
	}
	now := b.now()
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: read.ID, Subject: subject, CreatedBy: b.buyer(ctx, read.ID), PlanID: read.PlanID,
		Tier: key.Tier, Interval: key.Interval, Promo: key.Promo, Quantity: read.Quantity, Status: read.Status, CurrentPeriodEnd: read.NextBillingTime, PayerID: read.PayerID,
		Environment: b.config.Environment, CreatedAt: now, UpdatedAt: now}
	if read.Status == domain.BillingActive {
		sub.ActivatedAt = &now
	}
	saved, fresh, err := b.save(ctx, sub, event, false)
	if errors.Is(err, domain.ErrSubscriptionExists) {
		// A trial that began at the same moment gives way to what was paid
		// for: now that it is there, save closes it.
		trial, lookup := b.heldByTrial(ctx, subject, read.ID)
		if lookup != nil {
			return domain.BillingSubscription{}, false, lookup
		}
		if trial {
			saved, fresh, err = b.save(ctx, sub, event, false)
		}
	}
	if errors.Is(err, domain.ErrSubscriptionExists) {
		// Another subscription of the subject became active first, at the
		// same moment: the unique index decided.
		return b.refuseActivation(ctx, read, subject, key, "another subscription of the space is active", event)
	}
	if errors.Is(err, domain.ErrPromotionPayerUsed) {
		// The same PayPal payer had the promotion on another subscription
		// that activated at the same moment: the unique index decided.
		return b.refuseActivation(ctx, read, subject, key, "the PayPal account that paid already had the launch promotion", event)
	}
	return saved, fresh, err
}

// heldByTrial says whether only a trial kept a subscription from becoming its
// subject's active one.
func (b *BillingService) heldByTrial(ctx context.Context, subject domain.BillingSubject, id string) (bool, error) {
	subs, err := b.store.ListBillingSubscriptions(ctx, subject)
	trial := false
	for _, s := range subs {
		if s.IsPlanTrial() {
			trial = true
		} else if s.SubscriptionID != id && s.Status == domain.BillingActive {
			return false, err
		}
	}
	return trial, err
}

// paused says whether a deletion paused a subscription, and nothing decided
// yet what becomes of it.
func (b *BillingService) paused(ctx context.Context, id string) (bool, error) {
	_, err := b.store.OpenBillingPause(ctx, domain.BillingProviderPayPal, id)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// planKey answers the plan key of a subscription PayPal answered: the
// configured plan its plan ID names, or else, for a subscription the server
// stored on that plan ID, the key it was stored with. A plan variable removed
// or changed after subscriptions were bought on it thus never stops the
// server from following them (cancellation, suspension, expiry); the
// operator is told (UnknownPlanAlerts).
func (b *BillingService) planKey(ctx context.Context, read outbound.BillingProviderSubscription) (domain.BillingPlanKey, bool) {
	if key, ok := b.byPlanID[read.PlanID]; ok {
		return key, true
	}
	stored, err := b.store.GetBillingSubscription(ctx, domain.BillingProviderPayPal, read.ID)
	if err != nil || stored.PlanID != read.PlanID {
		return domain.BillingPlanKey{}, false
	}
	key := stored.Key()
	if _, ok := domain.BillingTerms(key.Tier); !ok || !key.Interval.Valid() {
		return domain.BillingPlanKey{}, false
	}
	return key, true
}

// UnknownPlanAlerts tells the operator, once a process, about each stored
// PayPal subscription that would still renew on a plan ID no PAYPAL_PLAN_*
// variable names: the server follows it by what it stored, but it can be
// sold no more and a variable was likely removed or changed by mistake.
func (b *BillingService) UnknownPlanAlerts(ctx context.Context) error {
	subs, err := b.store.RenewingSubscriptions(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range subs {
		if _, ok := b.byPlanID[s.PlanID]; ok || b.alertedPlans[s.SubscriptionID] {
			continue
		}
		b.alertedPlans[s.SubscriptionID] = true
		log.Printf("billing: operator alert: subscription %s (%s) is on a plan no PAYPAL_PLAN_* variable names; it is followed by what was stored, but set the %s variable back to its plan", s.SubscriptionID, s.Tier, s.Key().EnvName())
	}
	return nil
}

// buyer answers the account a stored subscription was bought by; a
// subscription the server never stored (a checkout that failed after the
// provider created it) has none known.
func (b *BillingService) buyer(ctx context.Context, id string) string {
	if stored, err := b.store.GetBillingSubscription(ctx, domain.BillingProviderPayPal, id); err == nil {
		return stored.CreatedBy
	}
	return "unknown"
}

// save stores a subscription (and the event that led to it) and puts the
// subject's plans on its spaces, in one transaction. A refused subscription
// keeps no paid period. A subscription that becomes active ends the subject's
// trial in the same transaction, never earlier: whoever turns back at PayPal
// keeps the trial.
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
		if sub.Status == domain.BillingActive {
			if _, err = b.store.EndBillingTrial(ctx, sub.Subject, b.now()); err != nil {
				return err
			}
		}
		if saved, err = b.store.SaveBillingSubscription(ctx, sub); err != nil {
			return err
		}
		if refused {
			if err = b.store.ClearBillingPeriod(ctx, sub.Provider, sub.SubscriptionID); err != nil {
				return err
			}
			saved.CurrentPeriodEnd, saved.ActivatedAt = nil, nil
		}
		subject := sub.Subject
		if _, err = b.store.ApplyBillingPolicies(ctx, &subject, b.now()); err != nil {
			return err
		}
		// An enterprise's Enterprise plan that begins ends its
		// organizations' own plans; an organization's plan that begins
		// while its enterprise's covers it ends at once.
		if subject.Kind == domain.BillingSubjectEnterprise || subject.Kind == domain.BillingSubjectNamespace {
			return b.EndCoveredPlans(ctx, &subject)
		}
		return nil
	})
	return saved, fresh, err
}

// activationRefusal keeps a space to one active subscription, and the launch
// promotion to a space's first and to once for each account that pays. A
// checkout refuses to start while a subscription is active, but two checkouts
// started before either was approved can both be approved, and an old
// approval link can be used after the promotion was had. It answers why a
// subscription activating for the first time breaks either rule, empty when
// it does not. Two activations at the same moment are told apart by the
// unique index on active subscriptions (sync).
func (b *BillingService) activationRefusal(ctx context.Context, read outbound.BillingProviderSubscription, subject domain.BillingSubject, key domain.BillingPlanKey) (string, error) {
	// A checkout opened before its repository, organization or enterprise
	// was deleted, and approved after, pays for nothing: its activation is
	// refused, and the subscription cancelled.
	if deletions, ok := b.store.(outbound.SpaceDeletionStore); ok {
		deleted, err := deletions.BillingSubjectDeleted(ctx, subject)
		if err != nil {
			return "", err
		}
		if deleted {
			return "what it was bought for was deleted", nil
		}
	}
	stored, err := b.store.GetBillingSubscription(ctx, domain.BillingProviderPayPal, read.ID)
	if err == nil && stored.ActivatedAt != nil {
		return "", nil
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return "", err
	}
	// A subscription the server never stored has no buyer it knows.
	buyer := ""
	if err == nil {
		buyer = stored.CreatedBy
	}
	others, err := b.store.ListBillingSubscriptions(ctx, subject)
	if err != nil {
		return "", err
	}
	if expired, err := b.expireGrants(ctx, others); err != nil {
		return "", err
	} else if expired {
		if others, err = b.store.ListBillingSubscriptions(ctx, subject); err != nil {
			return "", err
		}
	}
	// A promotion's price is had only by a subscription that activates
	// while the promotion runs, or shortly after: an approval link opened
	// at the end of the promotion still works.
	// When it activated is PayPal's word, not when the server first read it
	// (a webhook or a refresh may come hours later).
	activated := b.now()
	if read.StatusUpdateTime != nil && read.StatusUpdateTime.Before(activated) {
		activated = *read.StatusUpdateTime
	}
	if key.Promo && activated.After(b.config.Promotion.Until.Add(domain.BillingPromotionActivationGrace)) {
		return "the launch promotion had ended", nil
	}
	// A Basic approved after a plan above came to cover its repository (its
	// space bought Pro, its organization joined an enterprise on Enterprise,
	// or the operator provisioned its space) would be charged for nothing:
	// checkout refused it, and so does its activation. A trial above ends, so
	// it refuses neither.
	if subject.Kind == domain.BillingSubjectRepository {
		covered, err := b.store.BillingCoveredBy(ctx, subject, b.now())
		if err != nil {
			return "", err
		}
		if covered.Lasting != "" {
			return "a plan of the space it is in already covers the repository", nil
		}
	}
	reason := ""
	for _, other := range others {
		switch {
		case other.SubscriptionID == read.ID:
		case other.Status == domain.BillingActive && !other.IsPlanTrial():
			return "another subscription of the space is active", nil
		case key.Promo && other.ActivatedAt != nil && b.countsForPromotion(other):
			reason = "the space already had the launch promotion"
		}
	}
	if reason == "" && key.Promo && buyer != "" {
		used, err := b.store.BillingPromotionUsed(ctx, buyer, read.ID, b.config.Environment)
		if err != nil {
			return "", err
		}
		if used {
			reason = "the account that paid already had the launch promotion"
		}
	}
	// And once for each PayPal account that pays, whichever CXTHub account
	// started the checkout.
	if reason == "" && key.Promo && read.PayerID != "" {
		used, err := b.store.BillingPromotionUsedByPayer(ctx, read.PayerID, read.ID, b.config.Environment)
		if err != nil {
			return "", err
		}
		if used {
			reason = "the PayPal account that paid already had the launch promotion"
		}
	}
	return reason, nil
}

// refuseActivation cancels a subscription at PayPal and stores it with no
// paid period, so that it grants nothing; the operator is told, to refund
// what PayPal may have charged for its first cycle. While PayPal still holds
// it active, nothing is stored and the refusal is tried again on the next
// read (confirmation, webhook or refresh).
func (b *BillingService) refuseActivation(ctx context.Context, read outbound.BillingProviderSubscription, subject domain.BillingSubject, key domain.BillingPlanKey, reason string, event *billingEvent) (domain.BillingSubscription, bool, error) {
	// A deletion may have paused it since it was read.
	if paused, err := b.paused(ctx, read.ID); err != nil {
		return domain.BillingSubscription{}, false, err
	} else if paused {
		return b.syncPaused(ctx, read, event)
	}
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
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: read.ID, Subject: subject, CreatedBy: b.buyer(ctx, read.ID), PlanID: read.PlanID,
		Tier: key.Tier, Interval: key.Interval, Promo: key.Promo, Quantity: again.Quantity, Status: again.Status, PayerID: again.PayerID, Environment: b.config.Environment, CreatedAt: now, UpdatedAt: now}
	saved, fresh, err := b.save(ctx, sub, event, true)
	if err == nil && fresh {
		log.Printf("billing: operator alert: subscription %s was cancelled when it activated, because %s; refund its first payment if PayPal charged one", read.ID, reason)
	}
	return saved, fresh, err
}

// Confirm reads a subscription the subscriber approved and stores it, for a
// manager of the space it was made for.
func (b *BillingService) Confirm(ctx context.Context, account, subscriptionID string) (domain.BillingOverview, error) {
	if !billingProviderID.MatchString(subscriptionID) {
		return domain.BillingOverview{}, domain.ErrNotFound
	}
	read, err := b.provider.GetSubscription(ctx, subscriptionID)
	if err != nil {
		return domain.BillingOverview{}, err
	}
	subject, ok := domain.ParseBillingSubject(read.CustomID)
	if !ok {
		return domain.BillingOverview{}, fmt.Errorf("%w: the subscription was not made by this server", domain.ErrForbidden)
	}
	if err := b.manage(ctx, account, subject); err != nil {
		return domain.BillingOverview{}, err
	}
	if _, ok := b.planKey(ctx, read); !ok {
		return domain.BillingOverview{}, fmt.Errorf("%w: the subscription is not on a plan of this server", domain.ErrValidation)
	}
	if _, _, err := b.sync(ctx, read, nil); err != nil {
		return domain.BillingOverview{}, err
	}
	// Approved seats or bundles clear a shortfall at once (and open an
	// enterprise's settings).
	if err := b.checkSubjectQuantity(ctx, subject); err != nil {
		return domain.BillingOverview{}, err
	}
	return b.Overview(ctx, account)
}

func (b *BillingService) current(ctx context.Context, subject domain.BillingSubject, statuses ...domain.BillingStatus) (domain.BillingSubscription, error) {
	subs, err := b.store.ListBillingSubscriptions(ctx, subject)
	if err != nil {
		return domain.BillingSubscription{}, err
	}
	for _, s := range subs {
		if s.Provider != domain.BillingProviderPayPal {
			continue
		}
		for _, status := range statuses {
			if s.Status == status {
				return s, nil
			}
		}
	}
	return domain.BillingSubscription{}, fmt.Errorf("%w: no active subscription", domain.ErrNotFound)
}

// Cancel cancels a space's subscription at the provider. It keeps its tier
// until the end of the period paid for.
func (b *BillingService) Cancel(ctx context.Context, account string, subject domain.BillingSubject) (domain.BillingOverview, error) {
	sub, err := b.cancellable(ctx, account, subject)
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
	if read.CustomID != subject.String() {
		return domain.BillingOverview{}, fmt.Errorf("%w: paypal answered another space's subscription", domain.ErrBillingProvider)
	}
	if _, _, err := b.sync(ctx, read, nil); err != nil {
		return domain.BillingOverview{}, err
	}
	return b.Overview(ctx, account)
}

// cancellable answers the subscription an account may cancel: the subject's,
// when it manages it. Nobody manages what is deleted, and PayPal's own page
// offers no cancellation of a suspended subscription, so the account that pays
// may cancel the one the deletion stopped.
func (b *BillingService) cancellable(ctx context.Context, account string, subject domain.BillingSubject) (domain.BillingSubscription, error) {
	err := b.manage(ctx, account, subject)
	if errors.Is(err, domain.ErrForbidden) {
		paused, pausedErr := b.store.PausedPlansOf(ctx, account)
		if pausedErr != nil {
			return domain.BillingSubscription{}, pausedErr
		}
		for _, p := range paused {
			if sub, subErr := b.store.GetBillingSubscription(ctx, p.Provider, p.SubscriptionID); subErr != nil {
				return domain.BillingSubscription{}, subErr
			} else if sub.Subject == subject {
				return sub, nil
			}
		}
	}
	if err != nil {
		return domain.BillingSubscription{}, err
	}
	return b.current(ctx, subject, domain.BillingActive, domain.BillingSuspended, domain.BillingApproved)
}

// ChangeQuantity asks PayPal to change how many seats (Pro) or bundles
// (Enterprise) a subject's active subscription holds: at least what its
// people need. PayPal asks the subscriber to approve the change; the answer
// carries the approval URL, and the new quantity lands when the browser comes
// back and confirms. PayPal charges it from the next payment.
func (b *BillingService) ChangeQuantity(ctx context.Context, account string, subject domain.BillingSubject, quantity int) (domain.BillingRedirect, error) {
	if err := b.manage(ctx, account, subject); err != nil {
		return domain.BillingRedirect{}, err
	}
	sub, err := b.current(ctx, subject, domain.BillingActive)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	terms, ok := domain.BillingTerms(sub.Tier)
	if !ok {
		return domain.BillingRedirect{}, fmt.Errorf("%w: the subscription's plan is sold no more", domain.ErrConflict)
	}
	people, err := b.store.BillingPeople(ctx, subject)
	if err != nil {
		return domain.BillingRedirect{}, err
	}
	target := max(terms.QuantityFor(people), quantity)
	if target > terms.MaxQuantity {
		return domain.BillingRedirect{}, fmt.Errorf("%w: more than %d %ss is a custom contract", domain.ErrValidation, terms.MaxQuantity, terms.Unit)
	}
	unchanged := domain.BillingRedirect{SubscriptionID: sub.SubscriptionID}
	if target == sub.Quantity {
		return unchanged, nil
	}
	returnURL, cancelURL := b.returnURLs()
	revised, err := b.provider.ReviseQuantity(ctx, outbound.BillingRevision{SubscriptionID: sub.SubscriptionID, Quantity: target, ReturnURL: returnURL, CancelURL: cancelURL})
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
	if read.CustomID == subject.String() {
		if _, _, err := b.sync(ctx, read, nil); err != nil {
			return domain.BillingRedirect{}, err
		}
		if err := b.checkSubjectQuantity(ctx, subject); err != nil {
			return domain.BillingRedirect{}, err
		}
	}
	return unchanged, nil
}

// RequireEnterpriseSettings implements EnterpriseSettingsPolicy.
func (b *BillingService) RequireEnterpriseSettings(ctx context.Context, enterpriseID string) error {
	settings, err := b.enterpriseSettings(ctx, enterpriseID)
	if err != nil || settings.Open {
		return err
	}
	if settings.Reason == "bundles" {
		return fmt.Errorf("%w: the enterprise's bundles have not covered its people since the payment they were due; approve the bundles in billing settings", domain.ErrEnterpriseSubscriptionRequired)
	}
	if settings.Reason == "invoice_overdue" {
		return fmt.Errorf("%w: an invoice of the enterprise's contract is more than 30 days past due; the settings change again once it is paid", domain.ErrEnterpriseSubscriptionRequired)
	}
	return fmt.Errorf("%w: subscribe the enterprise to Enterprise in billing settings", domain.ErrEnterpriseSubscriptionRequired)
}

// enterpriseSettings decides whether an enterprise's settings are open: with
// an entitling Enterprise subscription whose bundles covered its people by
// the payment they were due; else, for an enterprise created before billing
// started, during the grace.
func (b *BillingService) enterpriseSettings(ctx context.Context, enterpriseID string) (domain.BillingEnterpriseSettings, error) {
	now := b.now()
	subject := domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterpriseID}
	subs, err := b.store.ListBillingSubscriptions(ctx, subject)
	if err != nil {
		return domain.BillingEnterpriseSettings{}, err
	}
	// An invoice of any of its contracts, the current one's or an earlier
	// one's, owed 30 days past its due date freezes the settings as a lapsed
	// plan does, whatever plan the enterprise has now and in the grace before
	// billing too: an enterprise that stopped paying a contract is not let
	// in again by a grace meant for those that never had to pay. Sign-ins
	// and data stay.
	invoices, err := b.store.ListBillingSubjectInvoices(ctx, subject)
	if err != nil {
		return domain.BillingEnterpriseSettings{}, err
	}
	overdue := domain.BillingInvoicesOverdue(invoices, now)
	if e := domain.BestEntitlement(subs, now); e.Tier == domain.BillingTierEnterprise {
		for _, s := range subs {
			if s.SubscriptionID == e.SubscriptionID && s.ShortfallDueAt != nil && !now.Before(*s.ShortfallDueAt) {
				return domain.BillingEnterpriseSettings{Reason: "bundles"}, nil
			}
		}
		if overdue {
			return domain.BillingEnterpriseSettings{Reason: "invoice_overdue"}, nil
		}
		return domain.BillingEnterpriseSettings{Open: true}, nil
	}
	if overdue {
		return domain.BillingEnterpriseSettings{Reason: "invoice_overdue"}, nil
	}
	started, err := b.store.BillingStartedAt(ctx, now)
	if err != nil {
		return domain.BillingEnterpriseSettings{}, err
	}
	created, err := b.store.BillingEnterpriseCreatedAt(ctx, enterpriseID)
	if err != nil {
		return domain.BillingEnterpriseSettings{}, err
	}
	if created.Before(started) {
		until := started.Add(b.config.EnterpriseGrace)
		if now.Before(until) {
			return domain.BillingEnterpriseSettings{Open: true, GraceUntil: &until}, nil
		}
	}
	return domain.BillingEnterpriseSettings{Reason: "no_subscription"}, nil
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
	_, known := b.planKey(ctx, read)
	if _, valid := domain.ParseBillingSubject(read.CustomID); !known || !valid {
		_, err = b.store.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event.ID, event.Type, subscriptionID)
		return err
	}
	sub, fresh, err := b.sync(ctx, read, &event)
	if err == nil && fresh && event.Type == "PAYMENT.SALE.COMPLETED" {
		return b.lookAtPayment(ctx, sub)
	}
	return err
}

// lookAtPayment tells the operator about a payment of a subscription that has
// ended here, or that a deletion is stopping: PayPal takes one that is due a
// moment later, and then nothing gives the period it is for.
func (b *BillingService) lookAtPayment(ctx context.Context, sub domain.BillingSubscription) error {
	if sub.EndedAt != nil {
		log.Printf("billing: operator alert: PayPal reported a payment of subscription %s, which ended here on %s: if what it pays for was deleted, check when it was charged, and refund it if that was later; if a plan above it covers it, the server refunds it by itself, so refund it by hand only when PayPal shows no refund some minutes later",
			sub.SubscriptionID, sub.EndedAt.UTC().Format(time.RFC3339))
		return nil
	}
	pause, err := b.store.OpenBillingPause(ctx, sub.Provider, sub.SubscriptionID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	// Paused when the deletion was committed since.
	if err == nil && (pause.State == domain.BillingPauseSuspending || pause.State == domain.BillingPausePaused) {
		log.Printf("billing: operator alert: PayPal reported a payment of subscription %s while what it pays for was being deleted: check when it was charged, and refund it if the deletion went through and nobody can use that period",
			sub.SubscriptionID)
	}
	return err
}

// Refresh reads again subscriptions a webhook may have missed: approved,
// active and suspended ones last read more than six hours ago, and pending
// ones from the last three days. It answers how many it read.
func (b *BillingService) Refresh(ctx context.Context, limit int) (int, error) {
	now := b.now()
	subs, err := b.store.BillingSubscriptionsToRefresh(ctx, now.Add(-6*time.Hour), now.Add(-billingPendingApproval), limit)
	if err != nil {
		return 0, err
	}
	read := 0
	for _, s := range subs {
		answer, err := b.provider.GetSubscription(ctx, s.SubscriptionID)
		if errors.Is(err, domain.ErrNotFound) {
			// Read and found unknown: the refresh goes on to the others
			// next time rather than read this one first again.
			log.Printf("billing: subscription %s is unknown to the provider; not refreshed", s.SubscriptionID)
			if err := b.store.TouchBillingSubscription(ctx, s.Provider, s.SubscriptionID, now); err != nil {
				return read, err
			}
			continue
		}
		if err != nil {
			return read, err
		}
		read++
		if answer.CustomID != s.Subject.String() {
			log.Printf("billing: subscription %s answers another space than the one it was made for; not refreshed", s.SubscriptionID)
			continue
		}
		if _, _, err := b.sync(ctx, answer, nil); err != nil {
			return read, err
		}
	}
	return read, nil
}

// CheckQuantities compares each active Basic, Pro and Enterprise subscription's
// seats or bundles with its subject's people. A subscription short of them is
// marked due at its next payment (the owners are asked, on the billing page,
// to approve the quantity that covers them); one that covers its people
// again is cleared.
func (b *BillingService) CheckQuantities(ctx context.Context) error {
	subs, err := b.store.ActiveCountedSubscriptions(ctx)
	if err != nil {
		return err
	}
	for _, s := range subs {
		if err := b.checkQuantity(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

// checkSubjectQuantity is CheckQuantities for one subject's active PayPal
// subscription.
func (b *BillingService) checkSubjectQuantity(ctx context.Context, subject domain.BillingSubject) error {
	subs, err := b.store.ListBillingSubscriptions(ctx, subject)
	if err != nil {
		return err
	}
	for _, s := range subs {
		if s.Provider == domain.BillingProviderPayPal && s.Status == domain.BillingActive {
			if err := b.checkQuantity(ctx, s); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *BillingService) checkQuantity(ctx context.Context, s domain.BillingSubscription) error {
	terms, ok := domain.BillingTerms(s.Tier)
	if !ok {
		return nil
	}
	people, err := b.store.BillingPeople(ctx, s.Subject)
	if err != nil {
		return err
	}
	short := terms.QuantityFor(people) > s.Quantity
	switch {
	case short && s.ShortfallDueAt == nil:
		due := b.now()
		if s.CurrentPeriodEnd != nil {
			due = *s.CurrentPeriodEnd
		}
		return b.store.SetBillingShortfall(ctx, s.Provider, s.SubscriptionID, &due)
	case !short && s.ShortfallDueAt != nil:
		return b.store.SetBillingShortfall(ctx, s.Provider, s.SubscriptionID, nil)
	}
	return nil
}

// StopCoveredRenewals stops at PayPal the renewal of a repository's Basic
// that a plan above it now covers: its space bought Pro, its organization's
// enterprise is on Enterprise, or the operator provisioned a plan on its
// space. The Basic stays until the end of the period paid for, and nothing is
// refunded; the covering plan holds the repository from then on (its storage
// follows the covering plan at once). An organization's own Pro that its
// enterprise's Enterprise plan covers ends at once instead
// (EndCoveredPlans), and the rest of its period is refunded. A trial above
// stops nothing: the Basic is still there when it ends.
func (b *BillingService) StopCoveredRenewals(ctx context.Context) error {
	subs, err := b.store.RenewingSubscriptions(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, sub := range subs {
		if sub.Subject.Kind != domain.BillingSubjectRepository || sub.EndedAt != nil {
			continue
		}
		coverage, err := b.store.BillingCoveredBy(ctx, sub.Subject, b.now())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		covered := coverage.Lasting
		if covered == "" {
			continue
		}
		reason := "Covered by the " + string(covered) + " plan of the space it is in on CXTHub"
		if covered == domain.BillingCoveredByOperator {
			reason = "Covered by the plan of the space it is in on CXTHub"
		}
		if err := b.provider.CancelSubscription(ctx, sub.SubscriptionID, reason); errors.Is(err, domain.ErrNotFound) {
			// As Refresh: a subscription the provider does not know (a
			// sandbox one after the switch to live) has nothing to stop.
			log.Printf("billing: subscription %s is unknown to the provider; no renewal to stop", sub.SubscriptionID)
			continue
		} else if err != nil && !errors.Is(err, domain.ErrConflict) {
			errs = append(errs, err)
			continue
		}
		read, err := b.provider.GetSubscription(ctx, sub.SubscriptionID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if read.CustomID != sub.Subject.String() {
			errs = append(errs, fmt.Errorf("%w: paypal answered another subject's subscription", domain.ErrBillingProvider))
			continue
		}
		if _, _, err := b.sync(ctx, read, nil); err != nil {
			errs = append(errs, err)
			continue
		}
		log.Printf("billing: renewal stopped: %s is covered by %s; its plan stays until the period paid for ends", sub.Subject.String(), covered)
	}
	return errors.Join(errs...)
}

// EndOtherEnvironments ends, while billing runs in live, the subscriptions
// recorded as made in the sandbox that live PayPal does not know (a read
// answers 404): they stop entitling, with nothing to cancel or refund. It
// never ends a subscription because of its record alone, and does nothing
// while billing runs in sandbox: a server set to the wrong environment
// cannot end the subscriptions of the other. A subscription without a
// recorded environment is never ended here; the operator records the
// sandbox ones once, before the switch to live (docs/DATABASE_MIGRATIONS.md,
// Upgrading to 0182).
func (b *BillingService) EndOtherEnvironments(ctx context.Context) error {
	if b.config.Environment != "live" {
		return nil
	}
	subs, err := b.store.SandboxSubscriptionsToEnd(ctx, b.now())
	if err != nil {
		return err
	}
	var errs []error
	for _, sub := range subs {
		_, err := b.provider.GetSubscription(ctx, sub.SubscriptionID)
		if err == nil {
			log.Printf("billing: operator alert: subscription %s is recorded as made in the sandbox, but live PayPal knows it; it is left as it is", sub.SubscriptionID)
			continue
		}
		if !errors.Is(err, domain.ErrNotFound) {
			errs = append(errs, err)
			continue
		}
		ended, err := b.store.EndSandboxSubscription(ctx, sub.Provider, sub.SubscriptionID, b.now())
		if err != nil || !ended {
			errs = append(errs, err)
			continue
		}
		subject := sub.Subject
		if _, err := b.store.ApplyBillingPolicies(ctx, &subject, b.now()); err != nil {
			errs = append(errs, err)
		}
		log.Printf("billing: subscription %s was made in the PayPal sandbox and live PayPal does not know it: it no longer entitles", sub.SubscriptionID)
	}
	return errors.Join(errs...)
}

// Pass is one run of billing's periodic work: check plans not yet checked,
// note when billing started, put each space's plan on it (a new space, an
// organization joining an enterprise, a cancelled subscription's period
// ending), after closing the trials past their end and raising the others with
// their people, tell whoever started a trial that it ends soon, stop the
// renewal of a repository's Basic that a plan above it covers, read again what
// a webhook may have missed, compare seats and bundles with people, forget
// events the provider no longer delivers again, and tell the operator about
// spaces past the fair-use alert.
func (b *BillingService) Pass(ctx context.Context) error {
	var errs []error
	mismatched, err := b.VerifyPlans(ctx)
	if len(mismatched) > 0 {
		log.Printf("billing: plans refused for checkout until they match the server's prices: %s", strings.Join(mismatched, ", "))
	}
	errs = append(errs, err)
	if _, err := b.store.BillingStartedAt(ctx, b.now()); err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, b.EndOtherEnvironments(ctx))
	errs = append(errs, b.EndCoveredPlans(ctx, nil))
	errs = append(errs, b.ExpireStaleGrants(ctx))
	errs = append(errs, b.RaiseTrials(ctx))
	if _, err := b.store.ApplyBillingPolicies(ctx, nil, b.now()); err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, b.RemindTrials(ctx))
	errs = append(errs, b.StopCoveredRenewals(ctx))
	errs = append(errs, b.UnknownPlanAlerts(ctx))
	errs = append(errs, b.SettleCoverageRefunds(ctx))
	if _, err := b.Refresh(ctx, 20); err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, b.CheckQuantities(ctx))
	if _, err := b.store.PruneBillingEvents(ctx, b.now().Add(-30*24*time.Hour)); err != nil {
		errs = append(errs, err)
	}
	alerts, err := b.store.BillingOperatorAlerts(ctx, b.now())
	errs = append(errs, err)
	for _, alert := range alerts {
		// At most once a subject a day, across restarts and processes.
		due, err := b.store.ClaimBillingAlert(ctx, alert.Subject, b.now())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !due {
			continue
		}
		if alert.Subject.Kind == domain.BillingSubjectEnterprise && alert.Contract {
			log.Printf("billing: operator alert: enterprise %s (%s) holds %d bytes, over the %d bytes of its contract's agreed storage or its bundles; review the contract's storage", alert.Subject.ID, alert.Slug, alert.CurrentBytes, alert.AlertBytes)
		} else if alert.Subject.Kind == domain.BillingSubjectEnterprise {
			log.Printf("billing: operator alert: enterprise %s (%s) holds %d bytes, over the %d bytes of its bundles; offer a custom contract", alert.Subject.ID, alert.Slug, alert.CurrentBytes, alert.AlertBytes)
		} else if alert.Slug != "" {
			log.Printf("billing: operator alert: space %s (organization %s) without a paid plan holds %d bytes in its %d Free repositories together, over %d bytes; it may be spreading storage over free repositories", alert.Subject.ID, alert.Slug, alert.CurrentBytes, alert.Repositories, alert.AlertBytes)
		} else {
			log.Printf("billing: operator alert: space %s (personal) without a paid plan holds %d bytes in its %d Free repositories together, over %d bytes; it may be spreading storage over free repositories", alert.Subject.ID, alert.CurrentBytes, alert.Repositories, alert.AlertBytes)
		}
	}
	errs = append(errs, b.InvoiceAlerts(ctx))
	return errors.Join(errs...)
}

// RaiseTrials gives each running trial the seats its people need now, never
// fewer than it has. Nobody is charged for them: they make the
// storage of a trial of Pro grow with the team.
func (b *BillingService) RaiseTrials(ctx context.Context) error {
	trials, err := b.store.ActiveBillingTrials(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range trials {
		terms, ok := domain.BillingTerms(s.Tier)
		if !ok {
			continue
		}
		people, err := b.store.BillingPeople(ctx, s.Subject)
		if quantity := terms.QuantityFor(people); err == nil && quantity > s.Quantity {
			err = b.store.RaiseBillingTrial(ctx, s.SubscriptionID, quantity, b.now())
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ExpireStaleGrants marks ended the operator grants, trials and contracts
// included, still marked active past their end, keeping their end: the
// subject may then have another subscription or contract, and its plans
// follow at the pass's policy step. A contract so ended gets an ended event
// in its history and the enterprise's audit log, by "system".
func (b *BillingService) ExpireStaleGrants(ctx context.Context) error {
	now := b.now()
	stale, err := b.store.StaleOperatorGrants(ctx, now)
	if err != nil || len(stale) == 0 {
		return err
	}
	for _, s := range stale {
		log.Printf("billing: %s %s of %s ended %s; marked ended", grantName(s), s.SubscriptionID, s.Subject, s.CurrentPeriodEnd.UTC().Format(time.RFC3339))
	}
	_, err = expireStaleGrants(ctx, b.store, stale, now, "")
	return err
}

// InvoiceAlerts tells the operator, at most once a day for each, about the
// contracts' invoices owed past their due date, and those that freeze an
// enterprise's settings.
func (b *BillingService) InvoiceAlerts(ctx context.Context) error {
	now := b.now()
	alerts, err := b.store.BillingInvoicesPastDue(ctx, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range alerts {
		due, err := b.store.ClaimBillingInvoiceAlert(ctx, a.Invoice.ID, now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !due {
			continue
		}
		i := a.Invoice
		if i.Overdue(now) {
			log.Printf("billing: operator alert: invoice %s (%s) of contract %s (%s) for %s (%s), %d cents, was due %s and is more than 30 days past due: the enterprise's settings are frozen until it is paid or voided",
				i.ID, i.Reference, i.SubscriptionID, i.ContractReference, a.Subject, a.Slug, i.AmountCents, i.DueAt.UTC().Format(time.RFC3339))
		} else {
			log.Printf("billing: operator alert: invoice %s (%s) of contract %s (%s) for %s (%s), %d cents, was due %s and is unpaid; the enterprise's settings freeze at %s",
				i.ID, i.Reference, i.SubscriptionID, i.ContractReference, a.Subject, a.Slug, i.AmountCents, i.DueAt.UTC().Format(time.RFC3339), i.DueAt.Add(domain.BillingInvoiceOverdueGrace).UTC().Format(time.RFC3339))
		}
	}
	return errors.Join(errs...)
}

// billingPassInterval is how often Pass runs.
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
