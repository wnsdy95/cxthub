package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// BillingTrialNotices tells the account that started a trial that it ends
// soon.
type BillingTrialNotices interface {
	QueueTrialEndingNotice(ctx context.Context, trial domain.BillingSubscription, name string) error
}

// SetTrialNotices sets what tells them. Without it nobody is told.
func (b *BillingService) SetTrialNotices(notices BillingTrialNotices) { b.trialNotices = notices }

// trialOffered says whether trials of a tier may be started: the operator
// opened trials, the tier has one, and it is sold, since a trial of what
// nobody can buy helps nobody.
func (b *BillingService) trialOffered(tier domain.BillingTier) bool {
	return b.trialsOpen() && domain.BillingTrialDays(tier) > 0 && b.tierAvailable(tier)
}

func (b *BillingService) trialsOpen() bool {
	return !b.config.TrialsFrom.IsZero() && !b.now().Before(b.config.TrialsFrom)
}

// standing says whether a subscription is running or may still run: active,
// approved and not yet active, or suspended because a payment failed.
func standing(s domain.BillingSubscription) bool {
	return s.Status == domain.BillingActive || s.Status == domain.BillingApproved || s.Status == domain.BillingSuspended
}

// hadPlan says whether a subject has, had or is about to have a plan that is
// no trial.
func (b *BillingService) hadPlan(subs []domain.BillingSubscription) bool {
	return b.everActivated(subs) || slices.ContainsFunc(subs, func(s domain.BillingSubscription) bool { return !s.IsPlanTrial() && standing(s) })
}

// spaceTrial answers what the trial of a subject's plan is to an account that
// had trials of the tiers tried. One that runs or ended shows also after the
// operator closed trials again.
func (b *BillingService) spaceTrial(space domain.BillingSpace, subs []domain.BillingSubscription, tried []domain.BillingTier) *domain.BillingSpaceTrial {
	own := slices.IndexFunc(subs, domain.BillingSubscription.IsPlanTrial)
	if space.Entitlement.Trial && own >= 0 {
		return &domain.BillingSpaceTrial{State: domain.BillingTrialRunning, EndsAt: subs[own].CurrentPeriodEnd}
	}
	tier, ok := domain.BillingKindTier(space.Kind)
	if !ok || space.Public || space.CoveredBy != "" || domain.OperatorStoragePlan(space.Storage.Plan) || b.hadPlan(subs) {
		return nil
	}
	switch {
	case own >= 0:
		return &domain.BillingSpaceTrial{State: domain.BillingTrialEnded, EndsAt: subs[own].CurrentPeriodEnd}
	case !b.trialOffered(tier):
		return nil
	case slices.Contains(tried, tier):
		return &domain.BillingSpaceTrial{State: domain.BillingTrialAccountUsed}
	}
	return &domain.BillingSpaceTrial{State: domain.BillingTrialOffered}
}

// planRuns is domain.ErrSubscriptionExists for who wants to try a plan: the
// words of a checkout, "cancel it first", do not fit.
type planRuns struct{}

func (planRuns) Error() string        { return "a plan or a trial already runs here" }
func (planRuns) Is(target error) bool { return target == domain.ErrSubscriptionExists }

// StartTrial starts the free trial of the plan a subject buys, for an account
// that manages it: it ends by itself, and nobody pays. A subject has one trial
// and none after a plan, and an account one of each plan; the store's unique
// indexes decide between two starts at the same moment. The answers, what the
// account said about advertising by e-mail, the trial and the storage it gives
// are stored together or not at all.
func (b *BillingService) StartTrial(ctx context.Context, account string, start domain.BillingTrialStart) (domain.BillingOverview, error) {
	var none domain.BillingOverview
	if !b.trialsOpen() {
		return none, fmt.Errorf("%w: trials cannot be started now", domain.ErrBillingUnavailable)
	}
	start, err := start.Checked()
	if err != nil {
		return none, err
	}
	subject := start.Subject
	if err := b.manage(ctx, account, subject); err != nil {
		return none, err
	}
	info, err := b.store.BillingDescribeSubject(ctx, subject)
	if err != nil {
		return none, err
	}
	if info.Public {
		return none, fmt.Errorf("%w: this repository is public, so it is already free with no storage limit", domain.ErrConflict)
	}
	now := b.now()
	covered, err := b.store.BillingCoveredBy(ctx, subject, now)
	if err != nil {
		return none, err
	}
	storage, err := b.store.BillingSubjectStorage(ctx, subject)
	if err != nil {
		return none, err
	}
	if covered.By != "" || domain.OperatorStoragePlan(storage.Plan) {
		return none, fmt.Errorf("%w: a plan already covers this %s", domain.ErrConflict, info.Kind)
	}
	subs, err := b.currentSubscriptions(ctx, subject)
	if err != nil {
		return none, err
	}
	switch {
	case slices.ContainsFunc(subs, standing):
		return none, planRuns{}
	case b.hadPlan(subs) || slices.ContainsFunc(subs, domain.BillingSubscription.IsPlanTrial):
		return none, fmt.Errorf("%w: this %s had one, or a plan, before", domain.ErrTrialUsed, info.Kind)
	}
	tried, err := b.store.BillingTrialTiers(ctx, account)
	if err != nil {
		return none, err
	}
	if slices.Contains(tried, start.Tier) {
		return none, fmt.Errorf("%w: your account had its trial of %s", domain.ErrTrialUsed, start.Tier)
	}
	if !b.tierAvailable(start.Tier) {
		return none, domain.ErrBillingPlanUnverified
	}
	people, err := b.store.BillingPeople(ctx, subject)
	if err != nil {
		return none, err
	}
	terms, _ := domain.BillingTerms(start.Tier)
	end := domain.BillingTrialEnd(start.Tier, now)
	trial := domain.BillingSubscription{Provider: domain.BillingProviderOperator, SubscriptionID: domain.NewID("trial-"), Subject: subject, CreatedBy: account,
		PlanID: domain.BillingPlanTrial, Tier: start.Tier, Interval: domain.BillingMonthly, Quantity: terms.QuantityFor(people), Status: domain.BillingActive,
		CurrentPeriodEnd: &end, ActivatedAt: &now, CreatedAt: now, UpdatedAt: now}
	if err := b.store.WithinBilling(ctx, func(ctx context.Context) error {
		if err := b.store.SaveBillingTrialAnswers(ctx, account, start.Answers, now); err != nil {
			return err
		}
		if start.Marketing != nil {
			if err := b.store.SaveMarketingConsent(ctx, account, *start.Marketing, now); err != nil {
				return err
			}
		}
		if _, err := b.store.SaveBillingSubscription(ctx, trial); err != nil {
			return err
		}
		_, err := b.store.ApplyBillingPolicies(ctx, &subject, now)
		return err
	}); errors.Is(err, domain.ErrSubscriptionExists) {
		return none, planRuns{} // somebody was faster
	} else if err != nil {
		return none, err
	}
	log.Printf("billing: trial %s of %s for %s started; it ends %s", trial.SubscriptionID, trial.Tier, subject, end.Format(time.RFC3339))
	return b.Overview(ctx, account)
}

// trialReminder is how long before its end a trial's starter is told.
const trialReminder = 3 * 24 * time.Hour

// RemindTrials tells, once, whoever started a trial that it ends soon, while
// they still manage what it is for. Nobody is told when a plan above covers
// the subject at that end, since it is not on Free then.
func (b *BillingService) RemindTrials(ctx context.Context) error {
	if b.trialNotices == nil {
		return nil
	}
	trials, err := b.store.ActiveBillingTrials(ctx)
	if err != nil {
		return err
	}
	now := b.now()
	var errs []error
	for _, trial := range trials {
		if trial.Entitles(now) && !now.Before(trial.CurrentPeriodEnd.Add(-trialReminder)) {
			errs = append(errs, b.remindTrial(ctx, trial))
		}
	}
	return errors.Join(errs...)
}

func (b *BillingService) remindTrial(ctx context.Context, trial domain.BillingSubscription) error {
	manages, err := b.store.BillingCanManage(ctx, trial.CreatedBy, trial.Subject)
	if err != nil || !manages {
		return err
	}
	if after, err := b.store.BillingCoveredBy(ctx, trial.Subject, *trial.CurrentPeriodEnd); err != nil || after.By != "" {
		return err
	}
	info, err := b.store.BillingDescribeSubject(ctx, trial.Subject)
	if err != nil {
		return err
	}
	return b.trialNotices.QueueTrialEndingNotice(ctx, trial, info.Slug)
}

// QueueTrialEndingNotice tells whoever started a trial that it ends soon and
// what follows: facts only, no offer.
func (s *IdentityService) QueueTrialEndingNotice(ctx context.Context, trial domain.BillingSubscription, name string) error {
	if s.invitationEmail == nil {
		return nil
	}
	user, err := s.repositories.GetUser(ctx, trial.CreatedBy)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	address, err := domain.NormalizeInvitationEmail(user.Email)
	if err != nil {
		return nil // no address to tell
	}
	message, err := s.emailMessage("trial-ending", address, map[string]string{"name": name, "plan": capitalized(string(trial.Tier)), "ends": emailDay(*trial.CurrentPeriodEnd)})
	if err != nil {
		return err
	}
	return s.queueNotice(ctx, "trial-ending/"+trial.SubscriptionID, message)
}
