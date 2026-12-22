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
	// Deferrable lets the mailer keep it for the next day when little is left
	// of the daily quota. The sender sets it; it is not stored or sent.
	Deferrable bool `json:"-"`
}

func ValidateInvitationEmail(j InvitationEmail) error {
	if ValidateCollaborationInviteID(j.InvitationID) != nil {
		return ErrValidation
	}
	return validateEmailDelivery(j.EmailDelivery, j.Message)
}
