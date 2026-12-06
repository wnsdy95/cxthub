package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// EnterpriseAuditSinkStore keeps an enterprise's audit sink and the events
// still to deliver to it. Configuration changes run in the identity
// transaction; claims and finishes are their own.
type EnterpriseAuditSinkStore interface {
	// GetEnterpriseAuditSink answers the sink, or domain.ErrNotFound.
	GetEnterpriseAuditSink(ctx context.Context, enterpriseID string) (domain.EnterpriseAuditSink, error)
	// PutEnterpriseAuditSink inserts or replaces the sink's configuration.
	// A replaced sink keeps its outbox, is no longer suspended, and is
	// attempted again at once with a fresh backoff; a delivery in flight
	// loses its lease.
	PutEnterpriseAuditSink(context.Context, domain.EnterpriseAuditSink) error
	// DeleteEnterpriseAuditSink removes the sink and its outbox.
	DeleteEnterpriseAuditSink(ctx context.Context, enterpriseID string) error
	// EnterpriseAuditPending counts the events still to deliver, at most
	// limit.
	EnterpriseAuditPending(ctx context.Context, enterpriseID string, limit int) (int, error)
	// ClaimEnterpriseAuditDelivery leases a sink that is due, not suspended
	// and has events to deliver, and answers it with its oldest events, at
	// most its batch limit; or domain.ErrNotFound when none is due.
	ClaimEnterpriseAuditDelivery(ctx context.Context, now time.Time, lease time.Duration) (domain.EnterpriseAuditDelivery, error)
	// FinishEnterpriseAuditDelivery records an attempt of the lease named by
	// sink.LeaseID: the delivered and skipped events leave the outbox, and
	// the sink takes the result's state; a suspended sink's outbox is
	// emptied. A lease lost in the meantime changes nothing and answers
	// false.
	FinishEnterpriseAuditDelivery(ctx context.Context, sink domain.EnterpriseAuditSink, result domain.AuditSinkResult, now time.Time) (bool, error)
	// ResetEnterpriseAuditBackoff makes a sink of that revision that is not
	// suspended due at once, with no failures: an owner's test succeeded.
	ResetEnterpriseAuditBackoff(ctx context.Context, enterpriseID, revision string, now time.Time) error
	// AuditSinkRightsMissing names the table rights the server's account
	// needs to record an enterprise audit event and deliver it, and lacks.
	AuditSinkRightsMissing(ctx context.Context) ([]string, error)
}

// AuditSinkRequest is one signed batch for an audit sink.
type AuditSinkRequest struct {
	URL         string
	HeaderName  string
	HeaderValue string
	// Secrets are the HMAC-SHA256 signing keys: the current one, and the
	// replaced one while it still signs. Each gives a v1= signature.
	Secrets    []string
	Body       []byte
	Events     int
	DeliveryID string
	Timestamp  time.Time
}

// AuditSinkResponse is what the endpoint answered.
type AuditSinkResponse struct {
	Status     int
	RetryAfter time.Duration
}

// AuditSinkSender posts a batch to an audit sink over a connection that
// refuses internal network addresses and redirects. An error carries a
// short code (NotificationSendError.Reason), never the endpoint's answer.
type AuditSinkSender interface {
	SendAuditBatch(context.Context, AuditSinkRequest) (AuditSinkResponse, error)
}
