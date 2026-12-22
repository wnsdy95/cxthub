package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// EmailClaim starts an attempt at a queued e-mail, or stops the e-mail.
type EmailClaim func(delivery *domain.EmailDelivery, now time.Time)

// EmailOutcomeStore keeps what the mail provider says became of e-mails.
type EmailOutcomeStore interface {
	// PutEmailOutcome keeps the newest event of an e-mail. The same event
	// again, or an older one, changes nothing.
	PutEmailOutcome(ctx context.Context, outcome domain.EmailOutcome) error
	// EmailOutcome answers "" while the provider has told none.
	EmailOutcome(ctx context.Context, providerID string) (domain.EmailOutcomeKind, error)
	// PruneEmails forgets outcomes received before then, except of the
	// e-mails about what is deleted and can be restored, and the notices last
	// tried before then.
	PruneEmails(ctx context.Context, outcomes, notices time.Time) error
}

// NoticeEmailStore queues e-mails about something that happened.
type NoticeEmailStore interface {
	// QueueNoticeEmail keeps the first e-mail of an ID.
	QueueNoticeEmail(ctx context.Context, email domain.NoticeEmail) error
	// ClaimNoticeEmail and FinishNoticeEmail are as for deletion e-mails.
	ClaimNoticeEmail(ctx context.Context, claim EmailClaim) (domain.NoticeEmail, error)
	FinishNoticeEmail(ctx context.Context, email domain.NoticeEmail, attempt int) error
}

// EmailEventDelivery is one request of the mail provider's webhook.
type EmailEventDelivery struct {
	ID, Timestamp, Signature string
	Body                     []byte
}

// EmailEventReader checks a delivery's signature and reads it. An event that
// says nothing about an outcome answers false; a delivery that does not
// verify, domain.ErrEmailEventUnverified.
type EmailEventReader interface {
	ReadEmailEvent(delivery EmailEventDelivery, now time.Time) (domain.EmailOutcome, bool, error)
}
