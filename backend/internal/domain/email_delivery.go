package domain

import (
	"errors"
	"time"
)

// ErrEmailEventUnverified refuses a webhook delivery whose signature is not the
// mail provider's.
var ErrEmailEventUnverified = errors.New("the e-mail event could not be verified")

// EmailDelivery is where one queued e-mail stands with the mail provider. The
// queues store it inside their own records, so its JSON names stay.
type EmailDelivery struct {
	State        string    `json:"state"`
	Reason       string    `json:"reason,omitempty"`
	ProviderID   string    `json:"provider_id,omitempty"`
	Attempts     int       `json:"attempts"`
	FirstAttempt time.Time `json:"first_attempt,omitempty"`
	NextAttempt  time.Time `json:"next_attempt"`
	// Unanswered says that an attempt ended without the provider's refusal,
	// so that the e-mail may have been sent under its idempotency key.
	Unanswered bool `json:"unanswered,omitempty"`
	// KeyRound counts the idempotency keys left behind after refusals.
	KeyRound int `json:"key_round,omitempty"`
}

// Ready says whether an attempt is due. One that was being sent when its
// lease ran out is due again.
func (d EmailDelivery) Ready(now time.Time) bool {
	return (d.State == "queued" || d.State == "retrying" || d.State == "sending") && !d.NextAttempt.After(now)
}

func validateEmailDelivery(d EmailDelivery, message EmailMessage) error {
	if d.Attempts < 0 || d.KeyRound < 0 || d.NextAttempt.IsZero() || len(message.To) != 1 || message.From == "" || message.Text == "" {
		return ErrValidation
	}
	if email, err := NormalizeInvitationEmail(message.To[0]); err != nil || email != message.To[0] {
		return ErrValidation
	}
	// A missing first-attempt timestamp must never reopen the deduplication window.
	if (d.Attempts == 0) != d.FirstAttempt.IsZero() {
		return ErrValidation
	}
	switch d.State {
	case "queued":
		if d.Attempts != 0 {
			return ErrValidation
		}
	case "sending", "retrying", "attention":
		if d.Attempts == 0 {
			return ErrValidation
		}
	case "accepted":
		if d.Attempts == 0 || d.ProviderID == "" {
			return ErrValidation
		}
	case "cancelled":
	default:
		return ErrValidation
	}
	return nil
}

// EmailOutcomeKind is what the mail provider says became of an e-mail it
// accepted.
type EmailOutcomeKind string

const (
	EmailDelivered  EmailOutcomeKind = "delivered"
	EmailBounced    EmailOutcomeKind = "bounced"
	EmailSuppressed EmailOutcomeKind = "suppressed"
	// EmailComplained arrived, and its reader called it spam.
	EmailComplained EmailOutcomeKind = "complained"
	// EmailFailed was accepted and then not sent, for a reason that is not the
	// address.
	EmailFailed EmailOutcomeKind = "failed"
)

// AddressRefused says that the address takes no e-mail from us.
func (k EmailOutcomeKind) AddressRefused() bool { return k == EmailBounced || k == EmailSuppressed }

// NotArrived says that nobody can have read the e-mail.
func (k EmailOutcomeKind) NotArrived() bool { return k.AddressRefused() || k == EmailFailed }

// EmailOutcome is the newest event of one e-mail, by the ID the provider gave
// when it accepted it.
type EmailOutcome struct {
	ProviderID string
	Outcome    EmailOutcomeKind
	At         time.Time
}

func ValidateEmailOutcome(o EmailOutcome) error {
	switch o.Outcome {
	case EmailDelivered, EmailBounced, EmailSuppressed, EmailComplained, EmailFailed:
	default:
		return ErrValidation
	}
	if ValidateExternalID(o.ProviderID) != nil || o.At.IsZero() {
		return ErrValidation
	}
	return nil
}

// NoticeEmail is an e-mail about something that happened, to one person. Its
// ID is its idempotency key, and its message is frozen when it is queued.
type NoticeEmail struct {
	ID      string       `json:"id"`
	Message EmailMessage `json:"message"`
	EmailDelivery
}

func ValidateNoticeEmail(e NoticeEmail) error {
	if e.ID == "" || len(e.ID) > 256 {
		return ErrValidation
	}
	return validateEmailDelivery(e.EmailDelivery, e.Message)
}
