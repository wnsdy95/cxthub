package app

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// coverageRefundAttempts is how many passes (five minutes apart) try a
// refund the provider failed before the operator is asked to make it.
const coverageRefundAttempts = 24

// SettleCoverageRefunds settles at the provider the refunds of plans that
// ended when an enterprise's Enterprise plan began to cover them: it stops
// the subscription's renewal, finds its last payment, and refunds the days of
// the period left (domain.CoverageRefundCents). A payment the provider no
// longer refunds, or one it keeps failing, is left to the operator, who is
// told.
func (b *BillingService) SettleCoverageRefunds(ctx context.Context) error {
	refunds, err := b.store.PendingCoverageRefunds(ctx, 20)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range refunds {
		errs = append(errs, b.settleCoverageRefund(ctx, r))
	}
	return errors.Join(errs...)
}

func (b *BillingService) settleCoverageRefund(ctx context.Context, r domain.BillingCoverageRefund) error {
	now := b.now()
	r.Attempts++
	r.UpdatedAt = now
	if r.Provider != domain.BillingProviderPayPal {
		r.State = domain.BillingRefundNone
		return b.store.SaveCoverageRefund(ctx, r)
	}
	sub, err := b.store.GetBillingSubscription(ctx, r.Provider, r.SubscriptionID)
	if err != nil {
		return err
	}
	// No payment follows: the renewal stops at PayPal first.
	switch sub.Status {
	case domain.BillingActive, domain.BillingSuspended, domain.BillingApproved:
		err := b.provider.CancelSubscription(ctx, sub.SubscriptionID, "Covered by the Enterprise plan of its enterprise on CXTHub; the rest of the period is refunded")
		if errors.Is(err, domain.ErrNotFound) {
			return b.unknownCoverageRefund(ctx, r, sub)
		}
		if err != nil && !errors.Is(err, domain.ErrConflict) {
			return b.retryCoverageRefund(ctx, r, err)
		}
		if read, err := b.provider.GetSubscription(ctx, sub.SubscriptionID); err == nil && read.CustomID == sub.Subject.String() {
			if synced, _, err := b.sync(ctx, read, nil); err == nil && synced.SubscriptionID != "" {
				sub = synced
			}
		}
	}
	payment, err := b.provider.LastPayment(ctx, sub.SubscriptionID, r.EndedAt.AddDate(-1, -1, 0))
	if errors.Is(err, domain.ErrNotFound) {
		// Nothing was paid (a free first month).
		r.State = domain.BillingRefundNone
		return b.store.SaveCoverageRefund(ctx, r)
	}
	if err != nil {
		return b.retryCoverageRefund(ctx, r, err)
	}
	start := payment.Time
	end := start.AddDate(0, 1, 0)
	if sub.Interval == domain.BillingAnnual {
		end = start.AddDate(1, 0, 0)
	}
	if sub.CurrentPeriodEnd != nil && sub.CurrentPeriodEnd.After(start) && !sub.CurrentPeriodEnd.After(end.AddDate(0, 0, 3)) {
		end = *sub.CurrentPeriodEnd
	}
	r.CaptureID, r.Currency, r.PaidCents, r.PeriodStart, r.PeriodEnd = payment.ID, payment.Currency, payment.Cents, &start, &end
	r.RefundCents = domain.CoverageRefundCents(payment.Cents, start, end, r.EndedAt)
	if r.RefundCents == 0 {
		r.State = domain.BillingRefundNone
		return b.store.SaveCoverageRefund(ctx, r)
	}
	if now.Sub(payment.Time) >= domain.BillingRefundWindow {
		return b.manualCoverageRefund(ctx, r, "the payment is older than the 180 days PayPal refunds")
	}
	refundID, err := b.provider.RefundPayment(ctx, outbound.BillingRefundRequest{PaymentID: payment.ID, Cents: r.RefundCents, Currency: payment.Currency,
		Note: "CXTHub: the rest of the period, after the organization joined an enterprise on Enterprise", RequestID: "cxt-coverage-" + sub.SubscriptionID})
	if errors.Is(err, domain.ErrBillingRefundUnavailable) {
		return b.manualCoverageRefund(ctx, r, err.Error())
	}
	if err != nil {
		return b.retryCoverageRefund(ctx, r, err)
	}
	r.State, r.RefundID, r.LastError = domain.BillingRefundRefunded, refundID, ""
	if err := b.store.SaveCoverageRefund(ctx, r); err != nil {
		return err
	}
	log.Printf("billing: refunded %d cents %s of %s's %s plan, ended by its enterprise's Enterprise plan", r.RefundCents, r.Currency, r.Subject.String(), sub.Tier)
	return nil
}

// retryCoverageRefund records a failed attempt, which the next pass makes
// again, until the operator is asked to refund by hand.
func (b *BillingService) retryCoverageRefund(ctx context.Context, r domain.BillingCoverageRefund, cause error) error {
	if r.Attempts >= coverageRefundAttempts {
		return b.manualCoverageRefund(ctx, r, cause.Error())
	}
	r.LastError = cause.Error()
	if err := b.store.SaveCoverageRefund(ctx, r); err != nil {
		return err
	}
	return cause
}

func (b *BillingService) manualCoverageRefund(ctx context.Context, r domain.BillingCoverageRefund, reason string) error {
	r.State, r.LastError = domain.BillingRefundManual, reason
	if err := b.store.SaveCoverageRefund(ctx, r); err != nil {
		return err
	}
	log.Printf("billing: operator alert: refund by hand %d cents %s of PayPal subscription %s (%s), ended by its enterprise's Enterprise plan: %s",
		r.RefundCents, r.Currency, r.SubscriptionID, r.Subject.String(), reason)
	return nil
}

// unknownCoverageRefund settles the refund of a subscription whose
// cancellation PayPal answered 404. A read that finds it after all is a
// passing failure, tried again. One recorded as made in the sandbox, while
// billing runs in live, has ended there, with nothing to refund here. Anything else (the credentials
// or the environment not what they should be) may still be charging the
// subscriber: the operator is told, once, to look and refund by hand.
func (b *BillingService) unknownCoverageRefund(ctx context.Context, r domain.BillingCoverageRefund, sub domain.BillingSubscription) error {
	if _, err := b.provider.GetSubscription(ctx, sub.SubscriptionID); !errors.Is(err, domain.ErrNotFound) {
		if err == nil {
			err = fmt.Errorf("%w: paypal refused to cancel subscription %s it knows", domain.ErrBillingProvider, sub.SubscriptionID)
		}
		return b.retryCoverageRefund(ctx, r, err)
	}
	// Only billing that runs in live settles a sandbox subscription so:
	// billing set to sandbox by mistake never gives up a live refund.
	if b.config.Environment == "live" && sub.Environment == "sandbox" {
		r.State, r.LastError = domain.BillingRefundNone, "made in the PayPal sandbox, which live PayPal does not know: nothing to refund"
		if err := b.store.SaveCoverageRefund(ctx, r); err != nil {
			return err
		}
		log.Printf("billing: subscription %s was made in the PayPal sandbox; its coverage ends it with nothing to refund", sub.SubscriptionID)
		return nil
	}
	return b.manualCoverageRefund(ctx, r, "PayPal does not know the subscription in the environment billing runs in: check that it is not charged, and refund by hand what is owed")
}
