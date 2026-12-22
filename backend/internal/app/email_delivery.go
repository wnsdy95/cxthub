package app

import (
	"errors"
	"strconv"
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
	// One whose lease ran out was perhaps sent before its sender stopped.
	d.Unanswered = d.Unanswered || d.State == "sending"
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

// emailDeliveryKey is the idempotency key of an attempt: the e-mail's own,
// or one for each round that a quota began anew.
func emailDeliveryKey(own string, d domain.EmailDelivery) string {
	if d.KeyRound == 0 {
		return own
	}
	return own + "/" + strconv.Itoa(d.KeyRound)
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
	current.Unanswered = claimed.Unanswered || !failure.Refused
	if failure.Quota {
		waitForEmailQuota(current, claimed, failure.RetryAfter)
		return nil
	}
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

// waitForEmailQuota gives an attempt that a used-up quota refused back. When
// every attempt was refused nothing was sent, and the e-mail starts anew under
// another key: the provider may repeat the refusal it gave under this one.
// Otherwise it keeps the key, and with it the time the provider knows it for.
func waitForEmailQuota(current *domain.EmailDelivery, claimed domain.EmailDelivery, wait time.Duration) {
	current.NextAttempt = claimed.NextAttempt.Add(-emailLease + emailSendTimeout + wait)
	if !current.Unanswered {
		current.State, current.Attempts, current.FirstAttempt = "queued", 0, time.Time{}
		current.KeyRound++
		return
	}
	current.Attempts--
	if current.NextAttempt.Before(claimed.FirstAttempt.Add(emailRetryWindow)) {
		current.State = "retrying"
	} else {
		current.Reason = "retry_window_expired"
	}
}
