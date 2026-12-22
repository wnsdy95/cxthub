package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// All queue mutations and NextInvitationEmail run in the identity transaction.
// Next returns the storage clock so replicas do not schedule leases by host time.
type InvitationEmailStore interface {
	PutInvitationEmail(context.Context, domain.InvitationEmail) error
	GetInvitationEmail(context.Context, string) (domain.InvitationEmail, error)
	NextInvitationEmail(context.Context) (domain.InvitationEmail, time.Time, error)
}

// InvitationEmailCounter counts the invitation e-mails queued for the
// invitations an account made since then, sent or not.
type InvitationEmailCounter interface {
	CountInvitationEmails(ctx context.Context, createdBy string, since time.Time) (int, error)
}
type InvitationMailer interface {
	Send(context.Context, string, domain.EmailMessage) (string, error)
}

// Reason is an allowlisted diagnostic, never provider response text or credentials.
type EmailDeliveryError struct {
	Reason     string
	Retryable  bool
	RetryAfter time.Duration
	// Refused says that the provider answered and did not take the e-mail.
	// Without it, the e-mail may have been sent.
	Refused bool
	// Quota says that it was not taken because the account's daily or monthly
	// quota is used up, or what is left is kept for e-mails that cannot wait.
	// RetryAfter is then the time until the next try.
	Quota bool
}

func (e *EmailDeliveryError) Error() string { return e.Reason }
