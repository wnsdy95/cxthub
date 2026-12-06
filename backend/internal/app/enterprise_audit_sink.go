package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// An enterprise's audit sink: its owners name one HTTPS endpoint, and the
// API delivers the enterprise's audit events there, at least once, in signed
// batches of JSON lines (the lines of the audit export). Events are put in
// the sink's outbox in the same statement that records them; the worker
// below sends the oldest ones, at most domain.AuditSinkBatch at a time, and
// waits longer after each failure. The sink keeps working while the
// enterprise's plan has lapsed; only changing it, beyond renewing its
// credentials, needs the plan.

type auditSinkConfig struct {
	cipher outbound.IdentityCipher
	sender outbound.AuditSinkSender
}

// WithAuditSink lets the enterprises keep an audit sink: cipher seals the
// signing key and the authentication header (the identity encryption key),
// sender posts the batches.
func (s *IdentityService) WithAuditSink(cipher outbound.IdentityCipher, sender outbound.AuditSinkSender) *IdentityService {
	if cipher != nil && sender != nil {
		s.auditSink = &auditSinkConfig{cipher: cipher, sender: sender}
	}
	return s
}

func (s *IdentityService) auditSinkStore() (outbound.EnterpriseAuditSinkStore, error) {
	st, ok := s.repositories.(outbound.EnterpriseAuditSinkStore)
	if _, transactional := s.repositories.(outbound.IdentityTransactions); !ok || !transactional || s.auditSink == nil {
		return nil, domain.ErrAuditSinkUnavailable
	}
	return st, nil
}

// AuditSinkInput configures a sink. Revision is the sink's current revision
// ("" for a new one): a stale editor is refused. A header name with an empty
// value keeps the value stored for that name. RotateSecret replaces the
// signing key; a new sink always gets one. Either way the new key is in the
// answer, once.
type AuditSinkInput struct {
	URL          string `json:"url"`
	HeaderName   string `json:"header_name"`
	HeaderValue  string `json:"header_value"`
	RotateSecret bool   `json:"rotate_secret"`
	Revision     string `json:"revision"`
}

// AuditSinkTest is what the endpoint answered a test batch.
type AuditSinkTest struct {
	Delivered bool   `json:"delivered"`
	Status    int    `json:"status,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (s *IdentityService) requireEnterpriseOwner(ctx context.Context, actor, id string) error {
	if role, ok := s.EnterpriseRoleOf(ctx, id, actor); !ok || role != domain.EnterpriseOwner {
		return domain.ErrForbidden
	}
	return nil
}

// GetAuditSinkView answers the sink and how its delivery goes, to the
// enterprise's owners and admins. A server that cannot keep a sink answers
// Available false.
func (s *IdentityService) GetAuditSinkView(ctx context.Context, actor, id string) (domain.AuditSinkView, error) {
	if role, ok := s.EnterpriseRoleOf(ctx, id, actor); !ok || !role.AtLeast(domain.EnterpriseAdmin) {
		return domain.AuditSinkView{}, domain.ErrForbidden
	}
	st, err := s.auditSinkStore()
	if err != nil {
		return domain.AuditSinkView{}, nil
	}
	sink, err := st.GetEnterpriseAuditSink(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.AuditSinkView{Available: true}, nil
	}
	if err != nil {
		return domain.AuditSinkView{}, err
	}
	pending, err := st.EnterpriseAuditPending(ctx, id)
	if err != nil {
		return domain.AuditSinkView{}, err
	}
	view := domain.AuditSinkView{Available: true, Configured: true, Revision: sink.Revision, URL: sink.URL, HeaderName: sink.HeaderName, State: sink.State(),
		Failures: sink.Failures, Pending: pending, LastAttemptAt: sink.LastAttemptAt, LastStatus: sink.LastStatus, LastError: sink.LastError,
		LastDeliveredAt: sink.LastDeliveredAt, UpdatedAt: &sink.UpdatedAt}
	if pending > 0 {
		view.NextAttempt = &sink.NextAttempt
	}
	return view, nil
}

// ConfigureAuditSink creates or changes the enterprise's sink, for its
// owners. While the plan has lapsed only the credentials of the sink in
// place change: the same endpoint and header name, a new header value or
// signing key.
func (s *IdentityService) ConfigureAuditSink(ctx context.Context, actor, id string, in AuditSinkInput) (domain.AuditSinkView, error) {
	st, err := s.auditSinkStore()
	if err != nil {
		return domain.AuditSinkView{}, err
	}
	if domain.ValidateAuditSinkURL(in.URL) != nil {
		return domain.AuditSinkView{}, fmt.Errorf("%w: the endpoint is an https URL without credentials or a fragment", domain.ErrValidation)
	}
	switch {
	case in.HeaderName == "" && in.HeaderValue != "":
		return domain.AuditSinkView{}, fmt.Errorf("%w: a header value needs its name", domain.ErrValidation)
	case in.HeaderValue != "" && domain.ValidateAuditSinkHeader(in.HeaderName, in.HeaderValue) != nil,
		in.HeaderName != "" && domain.ValidateAuditSinkHeader(in.HeaderName, "kept") != nil:
		return domain.AuditSinkView{}, fmt.Errorf("%w: the header is a name the server does not set itself, and a value of one line", domain.ErrValidation)
	}
	config := s.auditSink
	var secret string
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
			return err
		}
		old, err := st.GetEnterpriseAuditSink(ctx, id)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if old.Revision != in.Revision {
			return domain.ErrConflict
		}
		lapsed, err := s.enterpriseCredentialRefresh(ctx, id)
		if err != nil {
			return err
		}
		if lapsed != nil && (old.Revision == "" || old.URL != in.URL || old.HeaderName != in.HeaderName) {
			return lapsed
		}
		now := time.Now().UTC()
		sink := domain.EnterpriseAuditSink{EnterpriseID: id, Revision: domain.NewID("as_"), URL: in.URL, HeaderName: in.HeaderName, CreatedBy: actor, CreatedAt: now, UpdatedAt: now}
		if old.Revision != "" {
			sink.CreatedBy, sink.CreatedAt = old.CreatedBy, old.CreatedAt
		}
		header := in.HeaderValue
		if in.HeaderName != "" && header == "" {
			if old.HeaderName != in.HeaderName || old.SealedHeader == "" {
				return fmt.Errorf("%w: give the header's value", domain.ErrValidation)
			}
			if header, err = config.cipher.Open(old.HeaderPurpose(), old.SealedHeader); err != nil {
				return domain.ErrAuditSinkUnavailable
			}
		}
		if header != "" {
			if sink.SealedHeader, err = config.cipher.Seal(sink.HeaderPurpose(), header); err != nil {
				return domain.ErrAuditSinkUnavailable
			}
		}
		generated := old.Revision == "" || in.RotateSecret
		if generated {
			secret = "cxtsink_" + domain.NewID("") + domain.NewID("")
		} else if secret, err = config.cipher.Open(old.SecretPurpose(), old.SealedSecret); err != nil {
			return domain.ErrAuditSinkUnavailable
		}
		if sink.SealedSecret, err = config.cipher.Seal(sink.SecretPurpose(), secret); err != nil {
			return domain.ErrAuditSinkUnavailable
		}
		if !generated {
			secret = ""
		}
		if err = st.PutEnterpriseAuditSink(ctx, sink); err != nil {
			return err
		}
		return s.enterpriseAudit(ctx, id, actor, "enterprise.audit_sink.configured", id)
	})
	if err != nil {
		return domain.AuditSinkView{}, err
	}
	view, err := s.GetAuditSinkView(ctx, actor, id)
	view.SigningSecret = secret
	return view, err
}

// RemoveAuditSink removes the enterprise's sink, for its owners, whatever
// the plan. The events not yet delivered stay in the audit log.
func (s *IdentityService) RemoveAuditSink(ctx context.Context, actor, id, revision string) error {
	st, err := s.auditSinkStore()
	if err != nil {
		return err
	}
	return s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
			return err
		}
		old, err := st.GetEnterpriseAuditSink(ctx, id)
		if err != nil {
			return err
		}
		if old.Revision != revision {
			return domain.ErrConflict
		}
		if err = st.DeleteEnterpriseAuditSink(ctx, id); err != nil {
			return err
		}
		return s.enterpriseAudit(ctx, id, actor, "enterprise.audit_sink.removed", id)
	})
}

// TestAuditSink sends one signed batch of a single test line (action
// enterprise.audit_sink.test, not an event of the log) and answers what the
// endpoint said, for the enterprise's owners. The test is recorded in the
// audit log, and so reaches the sink as an event too.
func (s *IdentityService) TestAuditSink(ctx context.Context, actor, id string) (AuditSinkTest, error) {
	st, err := s.auditSinkStore()
	if err != nil {
		return AuditSinkTest{}, err
	}
	if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
		return AuditSinkTest{}, err
	}
	sink, err := st.GetEnterpriseAuditSink(ctx, id)
	if err != nil {
		return AuditSinkTest{}, err
	}
	now := time.Now().UTC()
	line := domain.EnterpriseAuditEvent{ID: domain.NewID("test_"), EnterpriseID: id, ActorID: actor, Action: "enterprise.audit_sink.test", TargetID: id, CreatedAt: now}
	outcome := deliverAuditBatch(ctx, s.auditSink, sink, []domain.EnterpriseAuditEvent{line}, now)
	if err := s.withIdentity(ctx, func(ctx context.Context) error {
		return s.enterpriseAudit(ctx, id, actor, "enterprise.audit_sink.tested", id)
	}); err != nil {
		return AuditSinkTest{}, err
	}
	return AuditSinkTest{Delivered: outcome.Error == "", Status: outcome.Status, Error: outcome.Error}, nil
}

// deliverAuditBatch sends events to the sink and answers the outcome. It
// never returns the endpoint's answer or a secret, only a status and a
// short code.
func deliverAuditBatch(ctx context.Context, config *auditSinkConfig, sink domain.EnterpriseAuditSink, events []domain.EnterpriseAuditEvent, now time.Time) domain.AuditSinkOutcome {
	secret, err := config.cipher.Open(sink.SecretPurpose(), sink.SealedSecret)
	if err != nil {
		return domain.AuditSinkOutcome{Error: "secret_unreadable"}
	}
	header := ""
	if sink.SealedHeader != "" {
		if header, err = config.cipher.Open(sink.HeaderPurpose(), sink.SealedHeader); err != nil {
			return domain.AuditSinkOutcome{Error: "secret_unreadable"}
		}
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	for _, e := range events {
		if err := encoder.Encode(e); err != nil {
			return domain.AuditSinkOutcome{Error: "encoding_failed"}
		}
	}
	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	response, err := config.sender.SendAuditBatch(sendCtx, outbound.AuditSinkRequest{URL: sink.URL, HeaderName: sink.HeaderName, HeaderValue: header, Secret: secret,
		Body: body.Bytes(), Events: len(events), DeliveryID: domain.NewID("dlv_"), Timestamp: now})
	if err != nil {
		code := "transport_failed"
		var failure *outbound.NotificationSendError
		if errors.As(err, &failure) && domain.ValidAuditSinkError(failure.Reason) && failure.Reason != "" {
			code = failure.Reason
		}
		return domain.AuditSinkOutcome{Error: code}
	}
	if response.Status < 200 || response.Status > 299 {
		return domain.AuditSinkOutcome{Status: response.Status, Error: "http_error", RetryAfter: response.RetryAfter}
	}
	delivered := make([]string, 0, len(events))
	for _, e := range events {
		delivered = append(delivered, e.ID)
	}
	return domain.AuditSinkOutcome{Status: response.Status, Delivered: delivered}
}

// AuditSinkWorker delivers the enterprises' audit outboxes. It runs in the
// API process, which holds the identity encryption key; several replicas
// share the work through each sink's lease.
type AuditSinkWorker struct {
	store  outbound.EnterpriseAuditSinkStore
	config *auditSinkConfig
	idle   time.Duration
}

// AuditSinkWorker answers the worker, or false when this server cannot keep
// audit sinks.
func (s *IdentityService) AuditSinkWorker() (*AuditSinkWorker, bool) {
	st, err := s.auditSinkStore()
	if err != nil {
		return nil, false
	}
	return &AuditSinkWorker{store: st, config: s.auditSink, idle: 5 * time.Second}, true
}

// Process delivers one due batch, and says whether there was one.
func (w *AuditSinkWorker) Process(ctx context.Context) (bool, error) {
	delivery, err := w.store.ClaimEnterpriseAuditDelivery(ctx, time.Now().UTC(), domain.AuditSinkLease, domain.AuditSinkBatch)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	outcome := deliverAuditBatch(ctx, w.config, delivery.Sink, delivery.Events, time.Now().UTC())
	if outcome.Error != "" {
		log.Printf("audit sink: enterprise %s: delivery of %d event(s) failed (%s, status %d); failure %d in a row", delivery.Sink.EnterpriseID, len(delivery.Events), outcome.Error, outcome.Status, delivery.Sink.Failures+1)
	}
	if _, err := w.store.FinishEnterpriseAuditDelivery(ctx, delivery.Sink, outcome, time.Now().UTC()); err != nil {
		return true, err
	}
	return true, nil
}

// Run delivers until ctx ends, waiting a few seconds whenever nothing is due.
func (w *AuditSinkWorker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		worked, err := w.Process(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("audit sink: %v", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(w.idle):
		}
	}
}
