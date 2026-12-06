//go:build postgres

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// fakeAuditSink records the batches it is sent and answers status.
type fakeAuditSink struct {
	mu         sync.Mutex
	status     int
	retryAfter time.Duration
	fail       error
	sent       []outbound.AuditSinkRequest
}

func (f *fakeAuditSink) SendAuditBatch(_ context.Context, r outbound.AuditSinkRequest) (outbound.AuditSinkResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, r)
	if f.fail != nil {
		return outbound.AuditSinkResponse{}, f.fail
	}
	return outbound.AuditSinkResponse{Status: f.status, RetryAfter: f.retryAfter}, nil
}

func (f *fakeAuditSink) last(t *testing.T) (outbound.AuditSinkRequest, []domain.EnterpriseAuditEvent) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sent) == 0 {
		t.Fatal("nothing was sent")
	}
	r := f.sent[len(f.sent)-1]
	var events []domain.EnterpriseAuditEvent
	lines := bufio.NewScanner(bytes.NewReader(r.Body))
	for lines.Scan() {
		var e domain.EnterpriseAuditEvent
		if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
			t.Fatalf("line %q: %v", lines.Text(), err)
		}
		events = append(events, e)
	}
	return r, events
}

// An enterprise's owners name an HTTPS sink with an authentication header;
// its audit events reach it in signed batches, once each, oldest first;
// a failed delivery waits and is tried again; the header and the signing key
// are kept across changes unless replaced; a lapsed plan allows only new
// credentials; a test batch answers what the endpoint said; removal empties
// the outbox. Only owners change it, and owners and admins read it.
func TestPGEnterpriseAuditSink(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	owner, ep := f.team.owner.ID, f.enterprise.ID
	if err := s.UpdateEnterpriseMember(ctx, owner, ep, f.team.member.ID, domain.EnterpriseAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/intake"}); !errors.Is(err, domain.ErrAuditSinkUnavailable) {
		t.Fatalf("a sink without the encryption key: %v", err)
	}
	if view, err := s.GetAuditSinkView(ctx, owner, ep); err != nil || view.Available {
		t.Fatalf("view without the encryption key %+v %v", view, err)
	}
	sink := &fakeAuditSink{status: 200}
	s.WithAuditSink(f.vault, sink)
	worker, ok := s.AuditSinkWorker()
	if !ok {
		t.Fatal("no worker")
	}
	if _, err := s.GetAuditSinkView(ctx, f.team.outsider.ID, ep); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an outsider read the sink: %v", err)
	}
	if view, err := s.GetAuditSinkView(ctx, f.team.member.ID, ep); err != nil || !view.Available || view.Configured {
		t.Fatalf("an admin's view %+v %v", view, err)
	}
	if _, err := s.ConfigureAuditSink(ctx, f.team.member.ID, ep, AuditSinkInput{URL: "https://siem.example.test/intake"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin configured the sink: %v", err)
	}
	for name, in := range map[string]AuditSinkInput{
		"plain http":           {URL: "http://siem.example.test/intake"},
		"credentials":          {URL: "https://user:pass@siem.example.test/intake"},
		"a reserved header":    {URL: "https://siem.example.test/intake", HeaderName: "Content-Type", HeaderValue: "text/plain"},
		"the server's headers": {URL: "https://siem.example.test/intake", HeaderName: "X-CXTHub-Signature", HeaderValue: "forged"},
		"a value of two lines": {URL: "https://siem.example.test/intake", HeaderName: "Authorization", HeaderValue: "Splunk a\r\nX-Other: b"},
		"a value without name": {URL: "https://siem.example.test/intake", HeaderValue: "Splunk token"},
		"a name without value": {URL: "https://siem.example.test/intake", HeaderName: "Authorization"},
	} {
		if _, err := s.ConfigureAuditSink(ctx, owner, ep, in); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("a sink with %s: %v", name, err)
		}
	}
	view, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/intake", HeaderName: "Authorization", HeaderValue: "Splunk token-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !view.Configured || !strings.HasPrefix(view.SigningSecret, "cxtsink_") || view.HeaderName != "Authorization" || view.Pending != 1 || view.State != "ok" {
		t.Fatalf("configured %+v", view)
	}
	secret := view.SigningSecret
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/other", Revision: "as_" + strings.Repeat("0", 32)}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a stale editor: %v", err)
	}
	if again, err := s.GetAuditSinkView(ctx, owner, ep); err != nil || again.SigningSecret != "" {
		t.Fatalf("the signing key shown again %+v %v", again, err)
	}

	// The configuration's own event is the first delivered.
	if worked, err := worker.Process(ctx); err != nil || !worked {
		t.Fatalf("deliver %v %v", worked, err)
	}
	request, events := sink.last(t)
	if request.URL != "https://siem.example.test/intake" || request.HeaderName != "Authorization" || request.HeaderValue != "Splunk token-1" || request.Secret != secret ||
		len(events) != 1 || request.Events != 1 || events[0].Action != "enterprise.audit_sink.configured" || events[0].EnterpriseID != ep {
		t.Fatalf("delivered %+v %+v", request, events)
	}
	if worked, err := worker.Process(ctx); err != nil || worked {
		t.Fatalf("delivered twice %v %v", worked, err)
	}
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Pending != 0 || view.LastDeliveredAt == nil || view.LastStatus != 200 || view.State != "ok" {
		t.Fatalf("after delivery %+v", view)
	}

	// A failure waits (as long as the endpoint asks, within an hour) and
	// keeps the events; the next attempt sends them oldest first.
	for _, name := range []string{"Renamed Once", "Renamed Twice"} {
		if _, err := s.UpdateEnterprise(ctx, owner, ep, EnterprisePatch{Name: &name}); err != nil {
			t.Fatal(err)
		}
	}
	sink.status, sink.retryAfter = 503, 2*time.Minute
	if worked, err := worker.Process(ctx); err != nil || !worked {
		t.Fatalf("failed delivery %v %v", worked, err)
	}
	view, _ = s.GetAuditSinkView(ctx, owner, ep)
	if view.Pending != 2 || view.Failures != 1 || view.State != "retrying" || view.LastStatus != 503 || view.LastError != "http_error" || view.NextAttempt == nil || time.Until(*view.NextAttempt) < 90*time.Second {
		t.Fatalf("after a failure %+v", view)
	}
	if worked, err := worker.Process(ctx); err != nil || worked {
		t.Fatalf("attempted before its time %v %v", worked, err)
	}
	db, err := pgxpool.New(ctx, collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	due := func() {
		t.Helper()
		if _, err := db.Exec(ctx, `UPDATE enterprise_audit_sinks SET next_attempt=now()-interval '1 second' WHERE enterprise_id=$1`, ep); err != nil {
			t.Fatal(err)
		}
	}
	due()
	sink.status, sink.retryAfter = 200, 0
	if worked, err := worker.Process(ctx); err != nil || !worked {
		t.Fatalf("retry %v %v", worked, err)
	}
	_, events = sink.last(t)
	if len(events) != 2 || events[1].CreatedAt.Before(events[0].CreatedAt) {
		t.Fatalf("retried batch %+v", events)
	}
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Pending != 0 || view.Failures != 0 || view.State != "ok" {
		t.Fatalf("after the retry %+v", view)
	}

	// A change that names the header without its value keeps the value and
	// the signing key; RotateSecret replaces the key and shows it once.
	view, err = s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/v2", HeaderName: "Authorization", Revision: view.Revision})
	if err != nil || view.SigningSecret != "" || view.URL != "https://siem.example.test/v2" {
		t.Fatalf("kept credentials %+v %v", view, err)
	}
	if worked, err := worker.Process(ctx); err != nil || !worked {
		t.Fatalf("deliver after a change %v %v", worked, err)
	}
	if request, _ = sink.last(t); request.HeaderValue != "Splunk token-1" || request.Secret != secret || request.URL != "https://siem.example.test/v2" {
		t.Fatalf("credentials after a change %+v", request)
	}
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/v2", HeaderName: "DD-API-KEY", Revision: view.Revision}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("another header kept a value: %v", err)
	}
	rotated, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/v2", HeaderName: "Authorization", RotateSecret: true, Revision: view.Revision})
	if err != nil || rotated.SigningSecret == "" || rotated.SigningSecret == secret {
		t.Fatalf("rotated %+v %v", rotated, err)
	}

	// While the plan has lapsed only the credentials change.
	s.SetEnterpriseSettingsPolicy(&lapsedEnterprise{id: ep})
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://elsewhere.example.test/intake", HeaderName: "Authorization", Revision: rotated.Revision}); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("another endpoint while lapsed: %v", err)
	}
	refreshed, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/v2", HeaderName: "Authorization", HeaderValue: "Splunk token-2", Revision: rotated.Revision})
	if err != nil {
		t.Fatalf("new credentials while lapsed: %v", err)
	}
	// Delivery keeps working while lapsed.
	if worked, err := worker.Process(ctx); err != nil || !worked {
		t.Fatalf("delivery while lapsed %v %v", worked, err)
	}
	if request, _ = sink.last(t); request.HeaderValue != "Splunk token-2" || request.Secret != rotated.SigningSecret {
		t.Fatalf("credentials while lapsed %+v", request)
	}
	s.SetEnterpriseSettingsPolicy(nil)

	// A test batch: one line that is not an event, and its answer.
	sink.status = 401
	test, err := s.TestAuditSink(ctx, owner, ep)
	if err != nil || test.Delivered || test.Status != 401 || test.Error != "http_error" {
		t.Fatalf("test %+v %v", test, err)
	}
	if _, events = sink.last(t); len(events) != 1 || events[0].Action != "enterprise.audit_sink.test" || !strings.HasPrefix(events[0].ID, "test_") {
		t.Fatalf("test line %+v", events)
	}
	if _, err := s.TestAuditSink(ctx, f.team.member.ID, ep); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin tested the sink: %v", err)
	}
	sink.status = 200

	// One delivery at a time: a leased sink is not claimed again, and a
	// lease lost to a configuration change records nothing.
	st := f.st
	claimed, err := st.ClaimEnterpriseAuditDelivery(ctx, time.Now().UTC(), domain.AuditSinkLease, domain.AuditSinkBatch)
	if err != nil || claimed.Sink.EnterpriseID != ep || len(claimed.Events) == 0 {
		t.Fatalf("claim %+v %v", claimed, err)
	}
	if _, err := st.ClaimEnterpriseAuditDelivery(ctx, time.Now().UTC(), domain.AuditSinkLease, domain.AuditSinkBatch); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("claimed twice: %v", err)
	}
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/v3", HeaderName: "Authorization", Revision: refreshed.Revision}); err != nil {
		t.Fatal(err)
	}
	ids := []string{claimed.Events[0].ID}
	if finished, err := st.FinishEnterpriseAuditDelivery(ctx, claimed.Sink, domain.AuditSinkOutcome{Status: 200, Delivered: ids}, time.Now().UTC()); err != nil || finished {
		t.Fatalf("a lost lease finished %v %v", finished, err)
	}
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Pending == 0 {
		t.Fatal("a lost lease delivered events")
	}

	// Removal: stale editors are refused; the outbox goes, the log stays.
	if err := s.RemoveAuditSink(ctx, f.team.member.ID, ep, view.Revision); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin removed the sink: %v", err)
	}
	if err := s.RemoveAuditSink(ctx, owner, ep, refreshed.Revision); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a stale removal: %v", err)
	}
	if err := s.RemoveAuditSink(ctx, owner, ep, view.Revision); err != nil {
		t.Fatal(err)
	}
	if view, err = s.GetAuditSinkView(ctx, owner, ep); err != nil || view.Configured {
		t.Fatalf("after removal %+v %v", view, err)
	}
	var outbox int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM enterprise_audit_outbox WHERE enterprise_id=$1`, ep).Scan(&outbox); err != nil || outbox != 0 {
		t.Fatalf("outbox after removal %d %v", outbox, err)
	}
	log, err := st.ListEnterpriseAudit(ctx, ep, 100)
	if err != nil || len(log) == 0 || log[0].Action != "enterprise.audit_sink.removed" {
		t.Fatalf("the log after removal %+v %v", log, err)
	}
	if worked, err := worker.Process(ctx); err != nil || worked {
		t.Fatalf("delivered after removal %v %v", worked, err)
	}
}

// The sink's header and signing key take part in the identity key rotation
// and are delivered with the new key alone afterwards.
func TestPGEnterpriseAuditSinkKeyRotation(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	sink := &fakeAuditSink{status: 200}
	s.WithAuditSink(f.vault, sink)
	view, err := s.ConfigureAuditSink(ctx, f.team.owner.ID, f.enterprise.ID, AuditSinkInput{URL: "https://siem.example.test/intake", HeaderName: "DD-API-KEY", HeaderValue: "datadog-key"})
	if err != nil {
		t.Fatal(err)
	}
	secrets, err := f.st.ListIdentitySecrets(context.Background(), f.enterprise.ID, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, secret := range secrets {
		kinds[secret.Kind] = true
	}
	if !kinds["audit_sink_secret"] || !kinds["audit_sink_header"] {
		t.Fatalf("the sink's secrets are not in the rotation %v", kinds)
	}
	req := IdentityKeyRequest{EnterpriseID: f.enterprise.ID, Operation: domain.NewID("rotation_"), Actor: "fixture-operator", Reason: "planned key rotation", Limit: 100, Apply: true}
	for {
		b, err := RewrapIdentityKeys(context.Background(), f.st, rotationVault(t, true), req)
		if err != nil {
			t.Fatal(err)
		}
		if b.Complete {
			break
		}
		req.After = b.Next
	}
	s.WithAuditSink(rotationVault(t, false), sink)
	worker, _ := s.AuditSinkWorker()
	if worked, err := worker.Process(ctx); err != nil || !worked {
		t.Fatalf("deliver %v %v", worked, err)
	}
	if request, _ := sink.last(t); request.Secret != view.SigningSecret || request.HeaderValue != "datadog-key" {
		t.Fatalf("after rotation %+v", request)
	}
}
