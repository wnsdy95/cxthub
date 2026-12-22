package app

import (
	"errors"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// The retry rules of every e-mail queue. The provider drops a repeated
// idempotency key for a day, so no attempt starts 23 hours or more after
// the first one.
const (
	emailAttemptLimit = 12
	emailRetryWindow  = 23 * time.Hour
	emailLease        = 2 * time.Minute
	emailSendTimeout  = 10 * time.Second
)

// claimEmailDelivery starts the next attempt at now, or stops the e-mail when
// it is past a limit.
func claimEmailDelivery(d *domain.EmailDelivery, now time.Time) {
	switch {
	case !d.FirstAttempt.IsZero() && !now.Before(d.FirstAttempt.Add(emailRetryWindow)):
		d.State, d.Reason = "attention", "retry_window_expired"
	case d.Attempts >= emailAttemptLimit:
		d.State, d.Reason = "attention", "attempts_exhausted"
	default:
		d.State, d.Reason = "sending", ""
		d.Attempts++
		if d.FirstAttempt.IsZero() {
			d.FirstAttempt = now
		}
		d.NextAttempt = now.Add(emailLease)
	}
}

// finishEmailDelivery records in current what the attempt claimed gave. It
// refuses when another attempt has taken over since.
func finishEmailDelivery(current *domain.EmailDelivery, claimed domain.EmailDelivery, providerID string, sendErr error) error {
	if current.State != "sending" || current.Attempts != claimed.Attempts {
		return domain.ErrConflict
	}
	current.State, current.Reason, current.ProviderID = "accepted", "", providerID
	if sendErr == nil {
		return nil
	}
	failure := &outbound.EmailDeliveryError{Reason: "transport_failed", Retryable: true}
	var classified *outbound.EmailDeliveryError
	if errors.As(sendErr, &classified) {
		failure = classified
	}
	current.State, current.Reason, current.ProviderID = "attention", failure.Reason, ""
	if !failure.Retryable || claimed.Attempts >= emailAttemptLimit {
		return nil
	}
	delay := min(time.Duration(1<<min(claimed.Attempts, 10))*30*time.Second, time.Hour)
	delay = max(delay, failure.RetryAfter)
	// The lease's start is the storage clock. Add the bounded request time so
	// Retry-After is respected even when wall clocks differ between replicas.
	current.NextAttempt = claimed.NextAttempt.Add(-emailLease + emailSendTimeout + delay)
	if current.NextAttempt.Before(claimed.FirstAttempt.Add(emailRetryWindow)) {
		current.State = "retrying"
	} else {
		current.Reason = "retry_window_expired"
	}
	return nil
}
