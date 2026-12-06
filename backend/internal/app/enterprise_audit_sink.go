package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// An enterprise's audit sink: its owners name one HTTPS endpoint, and the
// API delivers the enterprise's audit events there, at least once, in signed
// batches of JSON lines (the lines of the audit export). Events are put in
// the sink's outbox in the same statement that records them; the workers
// below send the oldest ones, wait longer after each failure, shrink a batch
// the endpoint refuses, skip an event it refuses three times, and suspend a
// sink that has failed for seven days. The sink keeps working while the
// enterprise's plan has lapsed; only changing it, beyond renewing its
// credentials, needs the plan.

type auditSinkConfig struct {
	cipher outbound.IdentityCipher
	sender outbound.AuditSinkSender
}

// WithAuditSink lets the enterprises keep an audit sink: cipher seals the
// endpoint, the signing keys and the authentication header (the identity
// encryption key), sender posts the batches.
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
// ("" for a new one): a stale editor is refused. An empty URL keeps the
// endpoint. A header name with an empty value keeps the stored value, only
// while the endpoint's origin (scheme, host, port) stays the same: the
// header is never sent to another host. RotateSecret replaces the signing
// key (the replaced one still signs for a day); a new sink always gets one.
// Either way the new key is in the answer, once.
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

// auditSinkView answers what the settings page shows of a sink: the URL
// never, its masked hint to owners only.
func auditSinkView(sink domain.EnterpriseAuditSink, pending int, owner bool, now time.Time) domain.AuditSinkView {
	view := domain.AuditSinkView{Available: true, Configured: true, Revision: sink.Revision, Origin: sink.Origin, HeaderName: sink.HeaderName, State: sink.State(),
		Failures: sink.Failures, Pending: min(pending, domain.AuditSinkPendingShown), PendingMore: pending > domain.AuditSinkPendingShown,
		FailingSince: sink.FailingSince, SuspendedAt: sink.SuspendedAt, LastAttemptAt: sink.LastAttemptAt, LastStatus: sink.LastStatus, LastError: sink.LastError,
		LastDeliveredAt: sink.LastDeliveredAt, UpdatedAt: &sink.UpdatedAt}
	if owner {
		view.URLHint = sink.URLHint
	}
	if pending > 0 && sink.SuspendedAt == nil {
		view.NextAttempt = &sink.NextAttempt
	}
	if sink.PreviousSecretUntil != nil && now.Before(*sink.PreviousSecretUntil) {
		view.PreviousKeyUntil = sink.PreviousSecretUntil
	}
	return view
}

// GetAuditSinkView answers the sink and how its delivery goes, to the
// enterprise's owners and admins. A server that cannot keep a sink answers
// Available false.
func (s *IdentityService) GetAuditSinkView(ctx context.Context, actor, id string) (domain.AuditSinkView, error) {
	role, ok := s.EnterpriseRoleOf(ctx, id, actor)
	if !ok || !role.AtLeast(domain.EnterpriseAdmin) {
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
	pending, err := st.EnterpriseAuditPending(ctx, id, domain.AuditSinkPendingShown+1)
	if err != nil {
		return domain.AuditSinkView{}, err
	}
	return auditSinkView(sink, pending, role == domain.EnterpriseOwner, time.Now().UTC()), nil
}

// ConfigureAuditSink creates or changes the enterprise's sink, for its
// owners; saving a suspended sink resumes it. While the plan has lapsed only
// the credentials of the sink in place change: the same endpoint and header
// name, a new header value or signing key.
func (s *IdentityService) ConfigureAuditSink(ctx context.Context, actor, id string, in AuditSinkInput) (domain.AuditSinkView, error) {
	if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
		return domain.AuditSinkView{}, err
	}
	st, err := s.auditSinkStore()
	if err != nil {
		return domain.AuditSinkView{}, err
	}
	if in.URL != "" && domain.ValidateAuditSinkURL(in.URL) != nil {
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
	var view domain.AuditSinkView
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
		// A stored value this server's key cannot open (the key that
		// sealed it is gone) blocks no owner: the sink may be replaced
		// whole, with its URL, its header's value and a new key.
		endpoint, oldEndpoint, unreadable := in.URL, "", false
		var oldSecret string
		if old.Revision != "" {
			var urlErr, secretErr error
			oldEndpoint, urlErr = config.cipher.Open(old.URLPurpose(), old.SealedURL)
			oldSecret, secretErr = config.cipher.Open(old.SecretPurpose(), old.SealedSecret)
			unreadable = urlErr != nil || secretErr != nil
		}
		if unreadable && (in.URL == "" || in.HeaderName != "" && in.HeaderValue == "") {
			return fmt.Errorf("%w: this server's key cannot read the stored endpoint or signing key; replace the sink whole: give the URL and the header's value, and a new signing key is generated", domain.ErrValidation)
		}
		if endpoint == "" {
			if old.Revision == "" {
				return fmt.Errorf("%w: name the endpoint", domain.ErrValidation)
			}
			endpoint = oldEndpoint
		}
		origin, err := domain.AuditSinkOrigin(endpoint)
		if err != nil {
			return fmt.Errorf("%w: the endpoint is an https URL without credentials or a fragment", domain.ErrValidation)
		}
		lapsed, err := s.enterpriseCredentialRefresh(ctx, id)
		if err != nil {
			return err
		}
		if lapsed != nil && (old.Revision == "" || endpoint != oldEndpoint || old.HeaderName != in.HeaderName) {
			return lapsed
		}
		now := time.Now().UTC()
		sink := domain.EnterpriseAuditSink{EnterpriseID: id, Revision: domain.NewID("as_"), Origin: origin, URLHint: domain.AuditSinkURLHint(endpoint),
			HeaderName: in.HeaderName, CreatedBy: actor, CreatedAt: now, UpdatedAt: now}
		if old.Revision != "" {
			sink.CreatedBy, sink.CreatedAt = old.CreatedBy, old.CreatedAt
		}
		if sink.SealedURL, err = config.cipher.Seal(sink.URLPurpose(), endpoint); err != nil {
			return domain.ErrAuditSinkUnavailable
		}
		header := in.HeaderValue
		if in.HeaderName != "" && header == "" {
			switch {
			case old.HeaderName != in.HeaderName || old.SealedHeader == "":
				return fmt.Errorf("%w: give the header's value", domain.ErrValidation)
			case old.Origin != origin:
				return fmt.Errorf("%w: the endpoint moved to another host; give the header's value again", domain.ErrValidation)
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
		generated := old.Revision == "" || in.RotateSecret || unreadable
		secret, previous := "", ""
		var previousUntil *time.Time
		if old.Revision != "" && !unreadable {
			secret = oldSecret
			// A replaced key this server cannot read any more is dropped:
			// it would only have signed along with the current one.
			if old.SealedPreviousSecret != "" && old.PreviousSecretUntil != nil && now.Before(*old.PreviousSecretUntil) {
				if previous, err = config.cipher.Open(old.PreviousPurpose(), old.SealedPreviousSecret); err == nil {
					previousUntil = old.PreviousSecretUntil
				} else {
					previous = ""
				}
			}
		}
		if generated {
			if old.Revision != "" && !unreadable {
				until := now.Add(domain.AuditSinkPreviousKeyGrace)
				previous, previousUntil = secret, &until
			}
			secret = "cxtsink_" + domain.NewID("") + domain.NewID("")
		}
		if sink.SealedSecret, err = config.cipher.Seal(sink.SecretPurpose(), secret); err != nil {
			return domain.ErrAuditSinkUnavailable
		}
		if previous != "" {
			if sink.SealedPreviousSecret, err = config.cipher.Seal(sink.PreviousPurpose(), previous); err != nil {
				return domain.ErrAuditSinkUnavailable
			}
			sink.PreviousSecretUntil = previousUntil
		}
		if err = st.PutEnterpriseAuditSink(ctx, sink); err != nil {
			return err
		}
		// The log says what changed, never a value: the revision, the
		// endpoint's origin, the header's name, a new key.
		audit := []struct{ action, target string }{{"enterprise.audit_sink.configured", sink.Revision}}
		if old.Revision == "" || old.Origin != origin {
			audit = append(audit, struct{ action, target string }{"enterprise.audit_sink.endpoint_changed", origin})
		}
		if old.HeaderName != in.HeaderName || in.HeaderValue != "" {
			audit = append(audit, struct{ action, target string }{"enterprise.audit_sink.header_changed", in.HeaderName})
		}
		if generated && old.Revision != "" {
			audit = append(audit, struct{ action, target string }{"enterprise.audit_sink.signing_key_rotated", sink.Revision})
		}
		for _, entry := range audit {
			if err = s.enterpriseAudit(ctx, id, actor, entry.action, entry.target); err != nil {
				return err
			}
		}
		pending, err := st.EnterpriseAuditPending(ctx, id, domain.AuditSinkPendingShown+1)
		if err != nil {
			return err
		}
		// The answer is built from the sink this transaction wrote, and
		// carries the key it generated.
		view = auditSinkView(sink, pending, true, now)
		if generated {
			view.SigningSecret = secret
		}
		return nil
	})
	if err != nil {
		return domain.AuditSinkView{}, err
	}
	return view, nil
}

// RemoveAuditSink removes the enterprise's sink, for its owners, whatever
// the plan. The events not yet delivered are not delivered; they stay in the
// audit log and its export.
func (s *IdentityService) RemoveAuditSink(ctx context.Context, actor, id, revision string) error {
	if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
		return err
	}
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
		return s.enterpriseAudit(ctx, id, actor, "enterprise.audit_sink.removed", old.Revision)
	})
}

// TestAuditSink sends one signed batch of a single test line (action
// enterprise.audit_sink.test, not an event of the log) and answers what the
// endpoint said, for the enterprise's owners. A success makes a sink that is
// waiting after failures due at once. The test is recorded in the audit log,
// and so reaches the sink as an event too.
func (s *IdentityService) TestAuditSink(ctx context.Context, actor, id string) (AuditSinkTest, error) {
	if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
		return AuditSinkTest{}, err
	}
	st, err := s.auditSinkStore()
	if err != nil {
		return AuditSinkTest{}, err
	}
	sink, err := st.GetEnterpriseAuditSink(ctx, id)
	if err != nil {
		return AuditSinkTest{}, err
	}
	now := time.Now().UTC()
	line := domain.EnterpriseAuditEvent{ID: domain.NewID("test_"), EnterpriseID: id, ActorID: actor, Action: "enterprise.audit_sink.test", TargetID: id, CreatedAt: now}
	response, code := deliverAuditBatch(ctx, s.auditSink, sink, []domain.EnterpriseAuditEvent{line}, now)
	test := AuditSinkTest{Delivered: code == "", Status: response.Status, Error: code}
	if test.Delivered {
		if err := st.ResetEnterpriseAuditBackoff(ctx, id, sink.Revision, now); err != nil {
			return AuditSinkTest{}, err
		}
	}
	if err := s.withIdentity(ctx, func(ctx context.Context) error {
		return s.enterpriseAudit(ctx, id, actor, "enterprise.audit_sink.tested", sink.Revision)
	}); err != nil {
		return AuditSinkTest{}, err
	}
	return test, nil
}

// deliverAuditBatch sends events to the sink and answers what the endpoint
// said, with "" for an accepted batch or a short code. It never returns the
// endpoint's answer or a secret. The header is sent only to the origin it
// was saved for.
func deliverAuditBatch(ctx context.Context, config *auditSinkConfig, sink domain.EnterpriseAuditSink, events []domain.EnterpriseAuditEvent, now time.Time) (outbound.AuditSinkResponse, string) {
	endpoint, err := config.cipher.Open(sink.URLPurpose(), sink.SealedURL)
	if err != nil {
		return outbound.AuditSinkResponse{}, "secret_unreadable"
	}
	if origin, err := domain.AuditSinkOrigin(endpoint); err != nil || origin != sink.Origin {
		return outbound.AuditSinkResponse{}, "invalid_destination"
	}
	secrets := make([]string, 0, 2)
	secret, err := config.cipher.Open(sink.SecretPurpose(), sink.SealedSecret)
	if err != nil {
		return outbound.AuditSinkResponse{}, "secret_unreadable"
	}
	secrets = append(secrets, secret)
	if sink.SealedPreviousSecret != "" && sink.PreviousSecretUntil != nil && now.Before(*sink.PreviousSecretUntil) {
		previous, err := config.cipher.Open(sink.PreviousPurpose(), sink.SealedPreviousSecret)
		if err != nil {
			return outbound.AuditSinkResponse{}, "secret_unreadable"
		}
		secrets = append(secrets, previous)
	}
	header := ""
	if sink.SealedHeader != "" {
		if header, err = config.cipher.Open(sink.HeaderPurpose(), sink.SealedHeader); err != nil {
			return outbound.AuditSinkResponse{}, "secret_unreadable"
		}
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	for _, e := range events {
		if err := encoder.Encode(e); err != nil {
			return outbound.AuditSinkResponse{}, "encoding_failed"
		}
	}
	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	response, err := config.sender.SendAuditBatch(sendCtx, outbound.AuditSinkRequest{URL: endpoint, HeaderName: sink.HeaderName, HeaderValue: header, Secrets: secrets,
		Body: body.Bytes(), Events: len(events), DeliveryID: domain.NewID("dlv_"), Timestamp: now})
	if err != nil {
		code := "transport_failed"
		var failure *outbound.NotificationSendError
		if errors.As(err, &failure) && domain.ValidAuditSinkError(failure.Reason) && failure.Reason != "" {
			code = failure.Reason
		}
		return outbound.AuditSinkResponse{}, code
	}
	if response.Status < 200 || response.Status > 299 {
		return response, "http_error"
	}
	return response, ""
}

// auditSinkResult answers the sink's state after a delivery attempt of
// events: what leaves the outbox, the next attempt, and whether the sink is
// suspended. probing names the refused event when events is the probe sent
// after it.
//   - Accepted: the events leave, and so does a refused event the probe was
//     sent after; the backoff resets and the batch grows back.
//   - Refused as too large or malformed (413, 400, 422): a batch of several is
//     halved and tried again at once; a single event is tried again after the
//     backoff, and after the third refusal the event after it is sent alone.
//     Audit lines have one shape, so an endpoint that refuses one usually
//     refuses all (a wrong index, say): the refused event is skipped only if
//     the endpoint accepts the probe.
//   - A refused or failed probe is an ordinary failure: the endpoint is at
//     fault, and the oldest event is tried again from the start.
//   - Any other failure waits for the backoff.
//
// A sink that has failed at least domain.AuditSinkFailingAfter times in a
// row, and delivered nothing for domain.AuditSinkSuspendAfter, is suspended.
func auditSinkResult(sink domain.EnterpriseAuditSink, events []domain.EnterpriseAuditEvent, probing string, response outbound.AuditSinkResponse, code string, now time.Time) domain.AuditSinkResult {
	result := domain.AuditSinkResult{Status: response.Status, Error: code, BatchLimit: max(sink.BatchLimit, 1), Rejections: sink.Rejections, RefusedEvent: sink.RefusedEvent}
	if code == "" {
		for _, e := range events {
			result.Delivered = append(result.Delivered, e.ID)
		}
		if probing != "" {
			result.Skipped = []string{probing}
		}
		result.NextAttempt, result.BatchLimit, result.Rejections, result.RefusedEvent = now, min(result.BatchLimit*2, domain.AuditSinkBatch), 0, ""
		return result
	}
	result.Failures = sink.Failures + 1
	result.FailingSince = sink.FailingSince
	if result.FailingSince == nil {
		result.FailingSince = &now
	}
	result.NextAttempt = now.Add(domain.AuditSinkBackoff(result.Failures, response.RetryAfter))
	switch refused := response.Status == http.StatusRequestEntityTooLarge || response.Status == http.StatusBadRequest || response.Status == http.StatusUnprocessableEntity; {
	case probing != "":
		result.Rejections, result.RefusedEvent = 0, ""
	case refused && len(events) > 1:
		result.BatchLimit, result.NextAttempt = max(len(events)/2, 1), now
	case refused:
		result.BatchLimit, result.Rejections = 1, sink.Rejections+1
		if result.Rejections >= domain.AuditSinkRejectionsToSkip {
			result.RefusedEvent = events[0].ID
		}
	}
	if result.Failures >= domain.AuditSinkFailingAfter && !result.FailingSince.After(now.Add(-domain.AuditSinkSuspendAfter)) {
		result.Suspend = true
	}
	return result
}

// AuditSinkWorker delivers the enterprises' audit outboxes. It runs in the
// API process, which holds the identity encryption key; several replicas,
// and the workers of one replica, share the work through each sink's lease,
// so a slow endpoint holds up only its own enterprise.
type AuditSinkWorker struct {
	identity *IdentityService
	store    outbound.EnterpriseAuditSinkStore
	config   *auditSinkConfig
	idle     time.Duration
	workers  int
}

// AuditSinkWorker answers the worker, or false when this server cannot keep
// audit sinks.
func (s *IdentityService) AuditSinkWorker() (*AuditSinkWorker, bool) {
	st, err := s.auditSinkStore()
	if err != nil {
		return nil, false
	}
	return &AuditSinkWorker{identity: s, store: st, config: s.auditSink, idle: 5 * time.Second, workers: 4}, true
}

// Process delivers one due batch, and says whether there was one.
func (w *AuditSinkWorker) Process(ctx context.Context) (bool, error) {
	delivery, err := w.store.ClaimEnterpriseAuditDelivery(ctx, time.Now().UTC(), domain.AuditSinkLease)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	sink, ep := delivery.Sink, delivery.Sink.EnterpriseID
	response, code := deliverAuditBatch(ctx, w.config, sink, delivery.Events, time.Now().UTC())
	now := time.Now().UTC()
	result := auditSinkResult(sink, delivery.Events, delivery.Probing, response, code, now)
	if code != "" {
		log.Printf("audit sink: enterprise %s: delivery of %d event(s) failed (%s, status %d); failure %d in a row", ep, len(delivery.Events), code, response.Status, result.Failures)
	}
	finished, err := w.store.FinishEnterpriseAuditDelivery(ctx, sink, result, now)
	if err != nil || !finished {
		return true, err
	}
	var audit []struct{ action, target string }
	for _, skipped := range result.Skipped {
		log.Printf("audit sink: operator alert: enterprise %s: the sink refused event %s %d times and accepted the next; it was skipped and stays in the audit log", ep, skipped, domain.AuditSinkRejectionsToSkip)
		audit = append(audit, struct{ action, target string }{"enterprise.audit_sink.event_skipped", skipped})
	}
	if result.Suspend {
		log.Printf("audit sink: operator alert: enterprise %s: the sink has delivered nothing since %s; it is suspended until an owner saves it again", ep, result.FailingSince.Format(time.RFC3339))
		audit = append(audit, struct{ action, target string }{"enterprise.audit_sink.suspended", sink.Revision})
		// Only the attempt that moved the sink from working to suspended
		// tells its owners; the lease makes it the only one.
		if sink.SuspendedAt == nil {
			w.identity.notifyAuditSinkSuspended(ctx, sink, result.Error, now)
		}
	}
	if len(audit) > 0 {
		err = w.identity.withIdentity(ctx, func(ctx context.Context) error {
			for _, entry := range audit {
				if err := w.identity.enterpriseAudit(ctx, ep, "system", entry.action, entry.target); err != nil {
					return err
				}
			}
			return nil
		})
	}
	return true, err
}

// Run delivers until ctx ends, with a few workers that each wait a few
// seconds whenever nothing is due.
func (w *AuditSinkWorker) Run(ctx context.Context) {
	var workers sync.WaitGroup
	for range max(w.workers, 1) {
		workers.Add(1)
		go func() {
			defer workers.Done()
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
		}()
	}
	workers.Wait()
}
