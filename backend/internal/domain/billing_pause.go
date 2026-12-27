package domain

import (
	"fmt"
	"slices"
	"time"
)

// ErrBillingPauseMoved is a change of a pause that another change came before.
var ErrBillingPauseMoved = fmt.Errorf("%w: the pause of a plan changed meanwhile", ErrConflict)

// ErrDeletionPlanBusy is a deletion or a restore while the payments of what it
// is about are just being changed at the provider.
var ErrDeletionPlanBusy = fmt.Errorf("%w: its payments are being changed at PayPal; try again in a few minutes", ErrConflict)

// BillingPauseState is where the pause of a plan stands.
type BillingPauseState string

const (
	// BillingPauseSuspending is before the deletion is committed: the
	// provider is asked to suspend the payments. Left behind, they are
	// activated again.
	BillingPauseSuspending BillingPauseState = "suspending"
	// BillingPausePaused is while it is deleted.
	BillingPausePaused BillingPauseState = "paused"
	// BillingPauseActivating is after the restore, or a deletion that
	// failed: the payments go on again.
	BillingPauseActivating BillingPauseState = "activating"
	// BillingPauseAttention is a restored plan whose next payment would have
	// come too early: the operator decides.
	BillingPauseAttention BillingPauseState = "attention"
	// BillingPauseCancelling ends the subscription at the provider.
	BillingPauseCancelling BillingPauseState = "cancelling"
	BillingPauseDone       BillingPauseState = "done"
)

const (
	// BillingPauseCommit is how long a deletion has to commit after the
	// payments were suspended for it.
	BillingPauseCommit = 10 * time.Minute
	// BillingPauseLease is how long the worker has one pause for itself.
	BillingPauseLease = 5 * time.Minute
	// BillingActivationGrace is how long after the end of the period paid
	// for a plan restored in time is kept while the provider does not say
	// whether its payments go on.
	BillingActivationGrace = 72 * time.Hour
	// billingEarlyPayment is how much earlier than the end of the period the
	// next payment may be, and BillingLatePayment how much later before the
	// operator is told.
	billingEarlyPayment = time.Hour
	BillingLatePayment  = 24 * time.Hour
	// billingRenewalLead is how long before the next payment is due the
	// payments of a restored plan must go on.
	billingRenewalLead = time.Hour
)

// BillingPause is a plan a deletion stopped, from before the provider is
// asked until nothing is left to do about it.
type BillingPause struct {
	ID             string            `json:"id"`
	Provider       string            `json:"provider"`
	SubscriptionID string            `json:"subscription_id"`
	DeletionID     string            `json:"deletion_id"`
	Kind           SpaceKind         `json:"kind"`
	Name           string            `json:"name"`
	State          BillingPauseState `json:"state"`
	// Renews says that it ran when it was deleted.
	Renews bool `json:"renews"`
	// RestoredAt is when a restore brought the plan back.
	RestoredAt *time.Time `json:"restored_at,omitempty"`
	// Forced is the operator's word to take the next payment date as it is.
	Forced bool `json:"forced"`
	// PeriodEnd is the end of the period paid for, nil on a grant without
	// an end.
	PeriodEnd *time.Time `json:"period_end"`
	// EndedAt is the end the deletion put on the subscription.
	EndedAt *time.Time `json:"ended_at"`
	// NextAttempt is when the worker looks at it next, nil for not by itself.
	NextAttempt *time.Time `json:"next_attempt"`
	LeasedUntil *time.Time `json:"-"`
	AlertedAt   *time.Time `json:"alerted_at,omitempty"`
	Attempts    int        `json:"attempts"`
	LastError   string     `json:"last_error,omitempty"`
	Version     int64      `json:"-"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// Leased says whether the worker has the pause now.
func (p BillingPause) Leased(now time.Time) bool {
	return p.LeasedUntil != nil && now.Before(*p.LeasedUntil)
}

// Over says whether the plan cannot come back any more: the period paid for
// is over, or a grant's end.
func (p BillingPause) Over(now time.Time) bool {
	if p.PeriodEnd == nil {
		return p.Provider != BillingProviderOperator
	}
	return !now.Before(*p.PeriodEnd)
}

// InTimeToRenew says whether the next payment is still ahead. A payment that
// falls due while it is suspended is never charged at PayPal, also not when it
// is activated later (its sandbox, December 2026): the plan would go on for a
// period nobody paid for, so the subscription is cancelled instead.
func (p BillingPause) InTimeToRenew(now time.Time) bool {
	return p.PeriodEnd != nil && now.Before(p.PeriodEnd.Add(-billingRenewalLead))
}

// RenewsBeforeItsLastDay says whether a restore before the day the period ends
// can still let the payments go on, which is what the owners are told. Days are those of UTC, as in the e-mails.
func (p BillingPause) RenewsBeforeItsLastDay(now time.Time) bool {
	if p.Provider != BillingProviderPayPal || !p.Renews || !p.InTimeToRenew(now) {
		return false
	}
	return now.UTC().Format(time.DateOnly) < p.PeriodEnd.UTC().Format(time.DateOnly)
}

// DueWhilePaused is when a paused plan is ended by itself, nil for never.
func (p BillingPause) DueWhilePaused(now time.Time) *time.Time {
	if p.Provider == BillingProviderOperator {
		return p.PeriodEnd
	}
	if p.PeriodEnd == nil {
		return &now
	}
	return p.PeriodEnd
}

// PaymentTooEarly says whether a next payment would come before the end of
// the period already paid for.
func (p BillingPause) PaymentTooEarly(next *time.Time) bool {
	return next != nil && p.PeriodEnd != nil && next.Before(p.PeriodEnd.Add(-billingEarlyPayment))
}

// BuyerReturns says before a restore whether the account that paid for a plan
// will hold a role in what is restored, any role, directly or through the
// space above it. Only then do its payments go on: docs/REPOSITORY_ORGANIZATIONS.md
// has the rule, and the role it really holds after the restore must agree.
// account is what it holds over the deletion (nil: nothing, or no account any
// more), base says that every member of the organization above gets a role in
// a restored repository, and without who is left out.
func BuyerReturns(detail DeletionDetail, buyer string, account *DeletionAccount, base bool, without []string) bool {
	var held DeletionAccount
	if account != nil {
		held = *account
	}
	above := false
	switch detail.Kind {
	case SpaceRepository:
		above = held.Personal || held.OrganizationRole == OrganizationOwner || base && held.OrganizationRole != ""
	case SpaceOrganization:
		above = held.EnterpriseRole != ""
	}
	if above || slices.Contains(without, buyer) {
		return above
	}
	return held.RepositoryRole != "" || detail.Kind == SpaceOrganization && held.OrganizationRole != "" || detail.Kind == SpaceEnterprise && held.EnterpriseRole != "" ||
		slices.ContainsFunc(detail.People, func(p DeletionPerson) bool { return p.UserID == buyer })
}

// BillingPausedPlan is a plan whose payments a deletion stopped, as the account
// that pays for it sees it on the billing page.
type BillingPausedPlan struct {
	Subject  BillingSubject  `json:"subject"`
	Kind     SpaceKind       `json:"kind"`
	Name     string          `json:"name"`
	Tier     BillingTier     `json:"tier"`
	Interval BillingInterval `json:"interval"`
	Quantity int             `json:"quantity"`
	// Until is the end of the period paid for: restored before, the plan
	// goes on until then.
	Until *time.Time `json:"until"`
	// Renews says that its payments can go on from Until after a restore, when
	// the account has access to what is restored.
	Renews bool `json:"renews"`
	// SuspendedBefore says that the provider had suspended it before the
	// deletion: a restore brings it back like that, and it can be cancelled.
	SuspendedBefore bool `json:"suspended_before"`
}

// DeletionPlan is a plan a restore brings back, as those see it who may
// restore: without who pays and what it costs.
type DeletionPlan struct {
	Kind SpaceKind   `json:"kind"`
	Name string      `json:"name"`
	Tier BillingTier `json:"tier"`
	// Until is the last moment at which it comes back, nil for no end.
	Until *time.Time `json:"until"`
	// Renews says whether its payments go on when everybody comes back, the
	// next one at Until.
	Renews bool `json:"renews"`
	// RenewsWith is an account without which they do not go on.
	RenewsWith string `json:"renews_with,omitempty"`
	// PayerGone says that they would, but the account that pays has no access.
	PayerGone bool `json:"payer_gone,omitempty"`
}
