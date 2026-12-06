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
	// A replaced sink keeps its outbox and is attempted again at once; a
	// delivery in flight loses its lease.
	PutEnterpriseAuditSink(context.Context, domain.EnterpriseAuditSink) error
	// DeleteEnterpriseAuditSink removes the sink and its outbox.
	DeleteEnterpriseAuditSink(ctx context.Context, enterpriseID string) error
	// EnterpriseAuditPending counts the events still to deliver.
	EnterpriseAuditPending(ctx context.Context, enterpriseID string) (int, error)
	// ClaimEnterpriseAuditDelivery leases a sink that is due and has events
	// to deliver, and answers it with its oldest events, at most limit; or
	// domain.ErrNotFound when none is due.
	ClaimEnterpriseAuditDelivery(ctx context.Context, now time.Time, lease time.Duration, limit int) (domain.EnterpriseAuditDelivery, error)
	// FinishEnterpriseAuditDelivery records an attempt of the lease named by
	// sink.LeaseID: on success the delivered events leave the outbox; the
	// sink's backoff and last_* state follow the outcome. A lease lost in the
	// meantime changes nothing and answers false.
	FinishEnterpriseAuditDelivery(ctx context.Context, sink domain.EnterpriseAuditSink, outcome domain.AuditSinkOutcome, now time.Time) (bool, error)
}

// AuditSinkRequest is one signed batch for an audit sink.
type AuditSinkRequest struct {
	URL         string
	HeaderName  string
	HeaderValue string
	// Secret is the HMAC-SHA256 signing key.
	Secret     string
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
