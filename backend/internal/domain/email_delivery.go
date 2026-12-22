package domain

import "time"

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
