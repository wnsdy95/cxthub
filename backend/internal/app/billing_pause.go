package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	billingPauseInterval = time.Minute
	billingPauseBatch    = 50
	// billingPauseAlertAttempts is the failed attempt, about an hour after
	// the first, from which the operator is told once a day.
	billingPauseAlertAttempts = 7
	billingPauseAlertEvery    = 24 * time.Hour
)

// BillingPauseNotices tells the account that pays what became of its
// payments after a restore. next is the next payment, nil when there is none
// any more. It is called in the transaction that ends the pause.
type BillingPauseNotices interface {
	QueueBillingPauseNotice(ctx context.Context, pause domain.BillingPause, sub domain.BillingSubscription, next *time.Time) error
}

// SetPauseNotices sets what tells the buyers. Without it nobody is told.
func (b *BillingService) SetPauseNotices(notices BillingPauseNotices) { b.pauseNotices = notices }

// PauseForDeletion suspends the payments of a subscription at PayPal because
// what it pays for is being deleted, after it recorded that as pause. It
// answers false when there is nothing to go on with later: PayPal does not
// know it, it was never active and is cancelled, or it has ended. Whatever
// fails, ReleaseForDeletion lets the payments go on.
func (b *BillingService) PauseForDeletion(ctx context.Context, id string, pause domain.BillingPause) (bool, error) {
	read, err := b.provider.GetSubscription(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// The row says when the period paid for ends from here on.
	if _, _, err := b.sync(ctx, read, nil); err != nil {
		return false, err
	}
	sub, err := b.store.GetBillingSubscription(ctx, domain.BillingProviderPayPal, id)
	if err != nil {
		return false, err
	}
	if sub.EndedAt != nil {
		return false, nil
	}
	switch read.Status {
	case domain.BillingActive, domain.BillingSuspended:
	case domain.BillingCancelled, domain.BillingExpired:
		return false, nil
	default:
		return false, b.CancelForDeletion(ctx, id)
	}
	if pause, err = b.beginPause(ctx, sub, read.Status, pause); err != nil {
		return false, err
	}
	if read.Status == domain.BillingSuspended {
		return true, nil
	}
	return true, b.suspend(ctx, sub)
}

// beginPause records that a deletion suspends a subscription, on the pause a
// restore left open when there is one.
func (b *BillingService) beginPause(ctx context.Context, sub domain.BillingSubscription, status domain.BillingStatus, pause domain.BillingPause) (domain.BillingPause, error) {
	now := b.now()
	commit := now.Add(domain.BillingPauseCommit)
	pause.Provider, pause.SubscriptionID, pause.State = sub.Provider, sub.SubscriptionID, domain.BillingPauseSuspending
	pause.Renews, pause.PeriodEnd, pause.NextAttempt = status == domain.BillingActive, sub.CurrentPeriodEnd, &commit
	open, err := b.store.OpenBillingPause(ctx, sub.Provider, sub.SubscriptionID)
	if errors.Is(err, domain.ErrNotFound) {
		pause.ID, pause.CreatedAt = domain.NewID("bps_"), now
		err := b.store.AddBillingPause(ctx, pause)
		if errors.Is(err, domain.ErrConflict) {
			err = domain.ErrDeletionPlanBusy
		}
		return pause, err
	}
	if err != nil {
		return pause, err
	}
	switch open.State {
	case domain.BillingPauseActivating, domain.BillingPauseAttention:
		// The last deletion suspended it, not PayPal.
		pause.Renews = open.Renews
		if open.PeriodEnd != nil {
			pause.PeriodEnd = open.PeriodEnd
		}
	case domain.BillingPauseCancelling:
		pause.Renews = false
	default:
		return pause, domain.ErrDeletionPlanBusy
	}
	if open.Leased(now) {
		return pause, domain.ErrDeletionPlanBusy
	}
	pause.ID, pause.Version, pause.CreatedAt, pause.UpdatedAt, pause.Forced = open.ID, open.Version, open.CreatedAt, now, open.Forced
	err = b.store.ChangeBillingPause(ctx, pause)
	if errors.Is(err, domain.ErrBillingPauseMoved) {
		err = domain.ErrDeletionPlanBusy
	}
	return pause, err
}

// suspend suspends a subscription at PayPal and makes sure of it.
func (b *BillingService) suspend(ctx context.Context, sub domain.BillingSubscription) error {
	err := b.provider.SuspendSubscription(ctx, sub.SubscriptionID, "Deleted on CXTHub")
	if err != nil && !errors.Is(err, domain.ErrConflict) {
		return err
	}
	read, err := b.readPaused(ctx, sub)
	if err != nil {
		return err
	}
	if read.Status == domain.BillingActive || read.Status == domain.BillingApproved {
		return fmt.Errorf("%w: paypal still holds subscription %s active", domain.ErrBillingProvider, sub.SubscriptionID)
	}
	if read.Status == domain.BillingCancelled || read.Status == domain.BillingExpired {
		_, _, err = b.sync(ctx, read, nil)
	}
	return err
}

func (b *BillingService) readPaused(ctx context.Context, sub domain.BillingSubscription) (outbound.BillingProviderSubscription, error) {
	read, err := b.provider.GetSubscription(ctx, sub.SubscriptionID)
	if err == nil && read.CustomID != sub.Subject.String() {
		return read, fmt.Errorf("%w: paypal answered another subject's subscription", domain.ErrBillingProvider)
	}
	return read, err
}

// pausedPlansOf answers the plans an account pays for whose payments a deletion
// stopped, until the period paid for ends.
func (b *BillingService) pausedPlansOf(ctx context.Context, account string) ([]domain.BillingPausedPlan, error) {
	plans := []domain.BillingPausedPlan{}
	pauses, err := b.store.PausedPlansOf(ctx, account)
	if err != nil {
		return nil, err
	}
	now := b.now()
	for _, p := range pauses {
		if p.Over(now) {
			continue
		}
		sub, err := b.store.GetBillingSubscription(ctx, p.Provider, p.SubscriptionID)
		if err != nil {
			return nil, err
		}
		plans = append(plans, domain.BillingPausedPlan{Subject: sub.Subject, Kind: p.Kind, Name: p.Name, Tier: sub.Tier, Interval: sub.Interval, Quantity: sub.Quantity,
			Until: p.PeriodEnd, Renews: p.Renews && p.InTimeToRenew(now), SuspendedBefore: sub.Status == domain.BillingSuspended && !p.Renews})
	}
	return plans, nil
}

// ReleaseForDeletion lets the payments go on that were suspended for a
// deletion which was not committed. What PayPal does not take now, the worker
// tries again.
func (b *BillingService) ReleaseForDeletion(ctx context.Context, deletionID string) error {
	pauses, err := b.store.ListBillingPauses(ctx, deletionID)
	if err != nil {
		return err
	}
	var errs []error
	left := false
	for _, p := range pauses {
		if p.State == domain.BillingPauseSuspending {
			left = true
			errs = append(errs, b.store.WakeBillingPause(ctx, p.ID, b.now()))
		}
	}
	if !left {
		return nil
	}
	return errors.Join(append(errs, b.ProcessPauses(ctx))...)
}

// syncPaused stores what PayPal answered about a subscription a deletion
// paused. What the server itself asked for changes nothing here; a
// cancellation by the buyer does.
func (b *BillingService) syncPaused(ctx context.Context, read outbound.BillingProviderSubscription, event *billingEvent) (domain.BillingSubscription, bool, error) {
	var sub domain.BillingSubscription
	fresh := true
	err := b.store.WithinBilling(ctx, func(ctx context.Context) error {
		if event != nil {
			var err error
			if fresh, err = b.store.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event.ID, event.Type, read.ID); err != nil || !fresh {
				return err
			}
		}
		var err error
		if sub, err = b.store.GetBillingSubscription(ctx, domain.BillingProviderPayPal, read.ID); err != nil {
			return err
		}
		if sub.Subject.String() != read.CustomID {
			return fmt.Errorf("%w: paypal answered another subject's subscription", domain.ErrBillingProvider)
		}
		now := b.now()
		if err := b.store.TouchBillingSubscription(ctx, sub.Provider, sub.SubscriptionID, now); err != nil {
			return err
		}
		pause, err := b.store.OpenBillingPause(ctx, sub.Provider, sub.SubscriptionID)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrBillingPauseMoved
		}
		if err != nil {
			return err
		}
		if read.Status == domain.BillingActive && pause.State != domain.BillingPauseSuspending || pause.State == domain.BillingPauseCancelling {
			// The worker reads it again and does what is right.
			return b.store.WakeBillingPause(ctx, pause.ID, now)
		}
		if read.Status != domain.BillingCancelled && read.Status != domain.BillingExpired {
			return nil
		}
		pause.UpdatedAt = now
		if pause.State == domain.BillingPauseActivating || pause.State == domain.BillingPauseAttention {
			pause.State = domain.BillingPauseDone
		} else {
			pause.Renews = false
		}
		sub, err = b.settlePause(ctx, pause, read.Status, nil)
		return err
	})
	return sub, fresh, err
}

// settlePause stores a pause with the status its subscription has now, and
// puts the plans that follow on the spaces. An empty status leaves the
// subscription as it is.
func (b *BillingService) settlePause(ctx context.Context, pause domain.BillingPause, status domain.BillingStatus, period *time.Time) (domain.BillingSubscription, error) {
	var sub domain.BillingSubscription
	err := b.store.WithinBilling(ctx, func(ctx context.Context) error {
		if err := b.store.ChangeBillingPause(ctx, pause); err != nil {
			return err
		}
		var err error
		if sub, err = b.store.GetBillingSubscription(ctx, pause.Provider, pause.SubscriptionID); err != nil || status == "" {
			return err
		}
		sub.Status, sub.UpdatedAt = status, b.now()
		if period != nil {
			sub.CurrentPeriodEnd = period
		}
		if sub, err = b.store.SaveBillingSubscription(ctx, sub); err != nil {
			return err
		}
		subject := sub.Subject
		_, err = b.store.ApplyBillingPolicies(ctx, &subject, b.now())
		return err
	})
	return sub, err
}

// RunPauses does every minute what is due about the paused plans.
func (b *BillingService) RunPauses(ctx context.Context) {
	for {
		passCtx, cancel := context.WithTimeout(ctx, domain.BillingPauseLease-time.Minute)
		if err := b.ProcessPauses(passCtx); err != nil && ctx.Err() == nil {
			log.Printf("billing: paused plans: %v", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(billingPauseInterval):
		}
	}
}

// ProcessPauses does what is due now. One that fails does not stop the
// others: it is tried again later.
func (b *BillingService) ProcessPauses(ctx context.Context) error {
	var errs []error
	for range billingPauseBatch {
		now := b.now()
		pause, err := b.store.ClaimBillingPause(ctx, now, now.Add(domain.BillingPauseLease))
		if errors.Is(err, domain.ErrNotFound) {
			break
		}
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		if err := b.processPause(ctx, pause); err != nil && !errors.Is(err, domain.ErrBillingPauseMoved) {
			errs = append(errs, fmt.Errorf("%s of subscription %s: %w", pause.ID, pause.SubscriptionID, err))
		}
		if ctx.Err() != nil {
			break
		}
	}
	return errors.Join(errs...)
}

// moveTo is a pause in another state, looked at again at next.
func (b *BillingService) moveTo(p domain.BillingPause, state domain.BillingPauseState, next *time.Time) domain.BillingPause {
	if p.State != state {
		p.Attempts, p.AlertedAt = 0, nil
	}
	p.State, p.NextAttempt, p.LeasedUntil, p.LastError, p.UpdatedAt = state, next, nil, "", b.now()
	return p
}

func (b *BillingService) processPause(ctx context.Context, p domain.BillingPause) error {
	now := b.now()
	sub, err := b.store.GetBillingSubscription(ctx, p.Provider, p.SubscriptionID)
	if err != nil {
		return err
	}
	if p.State == domain.BillingPauseSuspending {
		// The deletion was not committed.
		if !p.Renews {
			return b.store.ChangeBillingPause(ctx, b.moveTo(p, domain.BillingPauseDone, nil))
		}
		if p, err = b.advancePause(ctx, p, domain.BillingPauseActivating, ""); err != nil {
			return err
		}
	}
	switch p.State {
	case domain.BillingPausePaused:
		if p.Over(now) {
			if p.Provider == domain.BillingProviderOperator {
				return b.store.ChangeBillingPause(ctx, b.moveTo(p, domain.BillingPauseDone, nil))
			}
			if p, err = b.advancePause(ctx, p, domain.BillingPauseCancelling, ""); err != nil {
				return err
			}
			return b.cancelPaused(ctx, p, sub)
		}
		return b.keepPaused(ctx, p, sub)
	case domain.BillingPauseActivating:
		return b.activatePaused(ctx, p, sub)
	case domain.BillingPauseAttention:
		if sub.EndedAt != nil || p.Over(now) {
			if p, err = b.advancePause(ctx, p, domain.BillingPauseCancelling, domain.BillingCancelled); err != nil {
				return err
			}
			return b.cancelPaused(ctx, p, sub)
		}
		return b.awaitOperator(ctx, p, sub)
	case domain.BillingPauseCancelling:
		return b.cancelPaused(ctx, p, sub)
	}
	return nil
}

// advancePause records the next state before PayPal is asked for it, and
// keeps the lease.
func (b *BillingService) advancePause(ctx context.Context, p domain.BillingPause, state domain.BillingPauseState, status domain.BillingStatus) (domain.BillingPause, error) {
	now := b.now()
	lease := now.Add(domain.BillingPauseLease)
	p = b.moveTo(p, state, &now)
	p.LeasedUntil = &lease
	_, err := b.settlePause(ctx, p, status, nil)
	p.Version++
	return p, err
}

// keepPaused makes sure that nothing is charged while it is deleted.
func (b *BillingService) keepPaused(ctx context.Context, p domain.BillingPause, sub domain.BillingSubscription) error {
	if p.Provider == domain.BillingProviderPayPal {
		read, err := b.readPaused(ctx, sub)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return b.retryPause(ctx, p, err)
		}
		if err == nil && read.Status == domain.BillingActive {
			if err := b.suspend(ctx, sub); err != nil {
				return b.retryPause(ctx, p, err)
			}
			log.Printf("billing: operator alert: subscription %s was active at PayPal although the %s it pays for is deleted; it is suspended again: check whether it was charged", sub.SubscriptionID, p.Kind)
		}
	}
	return b.store.ChangeBillingPause(ctx, b.moveTo(p, domain.BillingPausePaused, p.DueWhilePaused(b.now())))
}

// activatePaused lets the payments go on after a restore, or after a deletion
// that failed, unless PayPal would charge before the period paid for ends.
func (b *BillingService) activatePaused(ctx context.Context, p domain.BillingPause, sub domain.BillingSubscription) error {
	if sub.EndedAt != nil || sub.Status == domain.BillingCancelled || sub.Status == domain.BillingExpired {
		// A plan above it covers it since, or the buyer cancelled it.
		p, err := b.advancePause(ctx, p, domain.BillingPauseCancelling, "")
		if err != nil {
			return err
		}
		return b.cancelPaused(ctx, p, sub)
	}
	read, err := b.readPaused(ctx, sub)
	if err == nil && read.Status == domain.BillingSuspended {
		// What was not deleted after all keeps its plan, also when PayPal
		// skips the payment that fell due meanwhile.
		if p.RestoredAt != nil && !p.InTimeToRenew(b.now()) {
			log.Printf("billing: operator alert: the payments of restored subscription %s could not go on before the next one was due; it is cancelled at PayPal, and its plan ends with the period paid for", sub.SubscriptionID)
			p, err := b.advancePause(ctx, p, domain.BillingPauseCancelling, domain.BillingCancelled)
			if err != nil {
				return err
			}
			return b.cancelPaused(ctx, p, sub)
		}
		if err = b.provider.ActivateSubscription(ctx, sub.SubscriptionID, "Restored on CXTHub"); err == nil || errors.Is(err, domain.ErrConflict) {
			read, err = b.readPaused(ctx, sub)
		}
		if err == nil && read.Status == domain.BillingSuspended {
			err = fmt.Errorf("%w: paypal still holds subscription %s suspended", domain.ErrBillingProvider, sub.SubscriptionID)
		}
	}
	if errors.Is(err, domain.ErrNotFound) {
		log.Printf("billing: operator alert: subscription %s of a restored %s is unknown to PayPal; its plan ends with the period paid for", sub.SubscriptionID, p.Kind)
		_, err := b.settlePause(ctx, b.moveTo(p, domain.BillingPauseDone, nil), domain.BillingCancelled, nil)
		return err
	}
	if err != nil {
		return b.retryActivation(ctx, p, sub, err)
	}
	if read.Status != domain.BillingActive {
		// The buyer cancelled it at PayPal.
		_, err := b.settlePause(ctx, b.moveTo(p, domain.BillingPauseDone, nil), read.Status, nil)
		return err
	}
	if p.PaymentTooEarly(read.NextBillingTime) && !p.Forced {
		b.alertEarlyPayment(p, read.NextBillingTime)
		if err := b.suspend(ctx, sub); err != nil {
			return b.retryPause(ctx, p, err)
		}
		return b.store.ChangeBillingPause(ctx, b.attention(p))
	}
	if read.NextBillingTime != nil && p.PeriodEnd != nil && read.NextBillingTime.After(p.PeriodEnd.Add(domain.BillingLatePayment)) {
		log.Printf("billing: operator alert: the next payment of subscription %s is on %s, later than %s when the period paid for ends: PayPal does not charge what fell due while the payments were stopped; the plan goes on meanwhile",
			sub.SubscriptionID, read.NextBillingTime.UTC().Format(time.RFC3339), p.PeriodEnd.UTC().Format(time.RFC3339))
	}
	return b.store.WithinBilling(ctx, func(ctx context.Context) error {
		sub, err := b.settlePause(ctx, b.moveTo(p, domain.BillingPauseDone, nil), domain.BillingActive, read.NextBillingTime)
		if err != nil || p.RestoredAt == nil || b.pauseNotices == nil {
			return err
		}
		return b.pauseNotices.QueueBillingPauseNotice(ctx, p, sub, sub.CurrentPeriodEnd)
	})
}

// retryActivation keeps a plan restored in time while PayPal does not answer,
// for BillingActivationGrace after the period paid for: an activation whose
// answer was lost may have been in time.
func (b *BillingService) retryActivation(ctx context.Context, p domain.BillingPause, sub domain.BillingSubscription, cause error) error {
	now := b.now()
	if p.PeriodEnd == nil || !p.Over(now) {
		return b.retryPause(ctx, p, cause)
	}
	if ends := p.PeriodEnd.Add(domain.BillingActivationGrace); !now.Before(ends) {
		log.Printf("billing: operator alert: the payments of subscription %s could not go on until %s, 72 hours after the period paid for ended; its plan ends and it is cancelled at PayPal", sub.SubscriptionID, ends.UTC().Format(time.RFC3339))
		p, err := b.advancePause(ctx, p, domain.BillingPauseCancelling, domain.BillingCancelled)
		if err != nil {
			return err
		}
		return b.cancelPaused(ctx, p, sub)
	} else if p.AlertedAt == nil || p.AlertedAt.Before(*p.PeriodEnd) {
		log.Printf("billing: operator alert: the period paid for of subscription %s is over, and PayPal has not said whether its payments go on after a restore; its plan is kept and PayPal is asked until %s, then it is cancelled", sub.SubscriptionID, ends.UTC().Format(time.RFC3339))
		p.AlertedAt = &now
	}
	return b.retryPause(ctx, p, cause)
}

func (b *BillingService) alertEarlyPayment(p domain.BillingPause, next *time.Time) {
	when := "earlier than that"
	if next != nil {
		when = "on " + next.UTC().Format(time.RFC3339)
	}
	log.Printf("billing: operator alert: the payments of restored subscription %s are suspended again, because PayPal would charge %s, before the period paid for ends on %s. Decide with cxt-admin billing-pause --id %s and --activate (take that date) or --cancel; without an answer it is cancelled when the period ends",
		p.SubscriptionID, when, p.PeriodEnd.UTC().Format(time.RFC3339), p.ID)
}

// attention is a pause that waits for the operator, who is told again daily.
func (b *BillingService) attention(p domain.BillingPause) domain.BillingPause {
	now := b.now()
	next := now.Add(billingPauseAlertEvery)
	if p.PeriodEnd != nil && p.PeriodEnd.Before(next) {
		next = *p.PeriodEnd
	}
	p = b.moveTo(p, domain.BillingPauseAttention, &next)
	p.AlertedAt = &now
	return p
}

// awaitOperator tells the operator again, and keeps the payments suspended.
func (b *BillingService) awaitOperator(ctx context.Context, p domain.BillingPause, sub domain.BillingSubscription) error {
	read, err := b.readPaused(ctx, sub)
	if err == nil && read.Status == domain.BillingActive {
		err = b.suspend(ctx, sub)
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return b.retryPause(ctx, p, err)
	}
	if p.AlertedAt == nil || !b.now().Before(p.AlertedAt.Add(billingPauseAlertEvery)) {
		b.alertEarlyPayment(p, nil)
		return b.store.ChangeBillingPause(ctx, b.attention(p))
	}
	alerted := p.AlertedAt
	p = b.attention(p)
	p.AlertedAt = alerted
	return b.store.ChangeBillingPause(ctx, p)
}

// cancelPaused cancels a subscription at PayPal: the period paid for ended
// while it was deleted, it is deleted for good, or its payments do not go on
// after the restore.
func (b *BillingService) cancelPaused(ctx context.Context, p domain.BillingPause, sub domain.BillingSubscription) error {
	read, err := b.readPaused(ctx, sub)
	if err == nil && liveBillingStatus(read.Status) {
		if err = b.provider.CancelSubscription(ctx, sub.SubscriptionID, "Deleted on CXTHub, or restored without going on"); err == nil || errors.Is(err, domain.ErrConflict) {
			read, err = b.readPaused(ctx, sub)
		}
		if err == nil && liveBillingStatus(read.Status) {
			err = fmt.Errorf("%w: paypal still holds subscription %s %s", domain.ErrBillingProvider, sub.SubscriptionID, strings.ToLower(string(read.Status)))
		}
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return b.retryPause(ctx, p, err)
	}
	return b.store.WithinBilling(ctx, func(ctx context.Context) error {
		sub, err := b.settlePause(ctx, b.moveTo(p, domain.BillingPauseDone, nil), domain.BillingCancelled, nil)
		if err != nil || p.RestoredAt == nil || !p.Renews || sub.EndedAt != nil || b.pauseNotices == nil {
			return err
		}
		return b.pauseNotices.QueueBillingPauseNotice(ctx, p, sub, nil)
	})
}

// retryPause records a failed attempt. It is never given up; after about an
// hour the operator is told once a day.
func (b *BillingService) retryPause(ctx context.Context, p domain.BillingPause, cause error) error {
	now := b.now()
	next := now.Add(min(time.Minute<<min(max(p.Attempts-1, 0), 6), time.Hour))
	if p.Attempts >= billingPauseAlertAttempts && (p.AlertedAt == nil || !now.Before(p.AlertedAt.Add(billingPauseAlertEvery))) {
		log.Printf("billing: operator alert: PayPal has not taken what is due for subscription %s (%s) in %d attempts; it is tried every hour: %v", p.SubscriptionID, p.State, p.Attempts, cause)
		p.AlertedAt = &now
	}
	p.NextAttempt, p.LeasedUntil, p.LastError, p.UpdatedAt = &next, nil, cause.Error(), now
	// Also when the caller's time is up.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return errors.Join(cause, b.store.ChangeBillingPause(ctx, p))
}

// DecideBillingPause is the operator's decision about a restored plan whose
// next payment would come too early: to let the payments go on with the date
// PayPal gives, or to cancel them. The API's worker does it.
func DecideBillingPause(ctx context.Context, store outbound.BillingStore, id string, activate bool, now time.Time) (domain.BillingPause, error) {
	pauses, err := store.ListBillingPauses(ctx, "")
	if err != nil {
		return domain.BillingPause{}, err
	}
	for _, p := range pauses {
		if p.ID != id {
			continue
		}
		if p.State != domain.BillingPauseAttention && (activate || p.State != domain.BillingPauseActivating) {
			return p, fmt.Errorf("%w: it is %s, and waits for no decision", domain.ErrConflict, p.State)
		}
		if p.Leased(now) {
			return p, domain.ErrDeletionPlanBusy
		}
		if activate && !p.InTimeToRenew(now) {
			return p, fmt.Errorf("%w: its next payment is due, so its payments cannot go on; it is cancelled when the period ends", domain.ErrConflict)
		}
		p.NextAttempt, p.Attempts, p.AlertedAt, p.UpdatedAt, p.LastError = &now, 0, nil, now, ""
		if activate {
			p.State, p.Forced = domain.BillingPauseActivating, true
			return p, store.ChangeBillingPause(ctx, p)
		}
		p.State = domain.BillingPauseCancelling
		return p, store.WithinBilling(ctx, func(ctx context.Context) error {
			if err := store.ChangeBillingPause(ctx, p); err != nil {
				return err
			}
			sub, err := store.GetBillingSubscription(ctx, p.Provider, p.SubscriptionID)
			if err != nil {
				return err
			}
			// It gives its plan until the end of the period paid for.
			sub.Status, sub.UpdatedAt = domain.BillingCancelled, now
			_, err = store.SaveBillingSubscription(ctx, sub)
			return err
		})
	}
	return domain.BillingPause{}, domain.ErrNotFound
}
