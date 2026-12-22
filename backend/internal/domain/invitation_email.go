package domain

// InvitationEmail freezes the payload before delivery. Retrying the same ID
// must never change the sender, recipient, text or link (provider idempotency).
type InvitationEmail struct {
	InvitationID string       `json:"invitation_id"`
	Message      EmailMessage `json:"message"`
	EmailDelivery
}
type EmailMessage struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Subject string   `json:"subject"`
	HTML    string   `json:"html"`
	Text    string   `json:"text"`
	// Priority is set by who sends it; it is not stored or sent.
	Priority EmailPriority `json:"-"`
}

// EmailPriority says which e-mails wait for the next day when little is left
// of the provider's daily quota.
type EmailPriority int

const (
	// EmailLow waits first.
	EmailLow EmailPriority = iota - 1
	// EmailNormal, an invitation, leaves the last of the day to what other
	// servers send with the same account: the e-mails people sign up with.
	EmailNormal
	// EmailUrgent has a date that would pass; it uses what there is.
	EmailUrgent
)

func ValidateInvitationEmail(j InvitationEmail) error {
	if ValidateCollaborationInviteID(j.InvitationID) != nil {
		return ErrValidation
	}
	return validateEmailDelivery(j.EmailDelivery, j.Message)
}
