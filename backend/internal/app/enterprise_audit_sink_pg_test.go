//go:build postgres

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/federation"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/webhookdelivery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// fakeAuditSink records the batches it is sent and answers status, or fail;
// a batch holding the event refuse names is answered 422. A delivery to hold
// waits until release is closed.
type fakeAuditSink struct {
	mu         sync.Mutex
	status     int
	retryAfter time.Duration
	fail       error
	refuse     string
	hold       string
	release    chan struct{}
	sent       []outbound.AuditSinkRequest
}

func (f *fakeAuditSink) SendAuditBatch(ctx context.Context, r outbound.AuditSinkRequest) (outbound.AuditSinkResponse, error) {
	f.mu.Lock()
	hold, release := f.hold, f.release
	f.mu.Unlock()
	if hold != "" && r.URL == hold {
		select {
		case <-release:
		case <-ctx.Done():
			return outbound.AuditSinkResponse{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, r)
	if f.fail != nil {
		return outbound.AuditSinkResponse{}, f.fail
	}
	if f.refuse != "" && bytes.Contains(r.Body, []byte(f.refuse)) {
		return outbound.AuditSinkResponse{Status: http.StatusUnprocessableEntity}, nil
	}
	return outbound.AuditSinkResponse{Status: f.status, RetryAfter: f.retryAfter}, nil
}

func (f *fakeAuditSink) set(status int, fail error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.fail, f.retryAfter = status, fail, 0
}

func (f *fakeAuditSink) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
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

// auditSinkDB opens the test database directly, to move a sink's clock and
// read what is stored, and removes the sinks of enterprises when the test
// ends: claims take any due sink, so none may outlive its test.
func auditSinkDB(t *testing.T, enterprises ...string) *pgxpool.Pool {
	t.Helper()
	db, err := pgxpool.New(context.Background(), collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(context.Background(), `DELETE FROM enterprise_audit_sinks WHERE enterprise_id = ANY($1)`, enterprises)
		db.Close()
	})
	return db
}

func auditSinkExec(t *testing.T, db *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := db.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func auditSinkProcess(t *testing.T, worker *AuditSinkWorker, want bool) {
	t.Helper()
	if worked, err := worker.Process(systemTestContext()); err != nil || worked != want {
		t.Fatalf("process: worked %v (want %v), %v", worked, want, err)
	}
}

func auditSinkActions(events []domain.EnterpriseAuditEvent) []string {
	actions := make([]string, 0, len(events))
	for _, e := range events {
		actions = append(actions, e.Action)
	}
	slices.Sort(actions)
	return actions
}

func auditSinkRename(t *testing.T, s *IdentityService, owner, ep string, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := s.UpdateEnterprise(systemTestContext(), owner, ep, EnterprisePatch{Name: &name}); err != nil {
			t.Fatal(err)
		}
	}
}

// An enterprise's owners name an HTTPS sink with an authentication header;
// the URL is sealed and shown masked to owners, by origin to admins; audit
// events reach the endpoint in signed batches, once each, oldest first; a
// failed delivery, by status or by transport, waits and is tried again, and a
// successful test makes it due at once; the header goes only to the origin it
// was saved for; a replaced signing key signs along for a day; a lapsed plan
// allows only new credentials; removal empties the outbox. Only owners change
// it, and owners and admins read it.
func TestPGEnterpriseAuditSink(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	owner, ep := f.team.owner.ID, f.enterprise.ID
	db := auditSinkDB(t, ep)
	if err := s.UpdateEnterpriseMember(ctx, owner, ep, f.team.member.ID, domain.EnterpriseAdmin); err != nil {
		t.Fatal(err)
	}
	const endpoint = "https://siem.example.test/services/collector?token=SECRET-PATH-TOKEN"
	// A stranger is refused before learning that the server keeps no sink.
	if _, err := s.ConfigureAuditSink(ctx, f.team.outsider.ID, ep, AuditSinkInput{URL: endpoint}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a stranger without the encryption key: %v", err)
	}
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: endpoint}); !errors.Is(err, domain.ErrAuditSinkUnavailable) {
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
	if _, err := s.ConfigureAuditSink(ctx, f.team.member.ID, ep, AuditSinkInput{URL: endpoint}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin configured the sink: %v", err)
	}
	for name, in := range map[string]AuditSinkInput{
		"no endpoint":          {},
		"plain http":           {URL: "http://siem.example.test/intake"},
		"credentials":          {URL: "https://user:pass@siem.example.test/intake"},
		"a reserved header":    {URL: endpoint, HeaderName: "Content-Type", HeaderValue: "text/plain"},
		"the server's headers": {URL: endpoint, HeaderName: "X-CXTHub-Signature", HeaderValue: "forged"},
		"a value of two lines": {URL: endpoint, HeaderName: "Authorization", HeaderValue: "Splunk a\r\nX-Other: b"},
		"a value without name": {URL: endpoint, HeaderValue: "Splunk token"},
		"a name without value": {URL: endpoint, HeaderName: "Authorization"},
	} {
		if _, err := s.ConfigureAuditSink(ctx, owner, ep, in); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("a sink with %s: %v", name, err)
		}
	}
	view, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: endpoint, HeaderName: "Authorization", HeaderValue: "Splunk token-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !view.Configured || !strings.HasPrefix(view.SigningSecret, "cxtsink_") || view.HeaderName != "Authorization" || view.Pending != 3 || view.State != "ok" ||
		view.Origin != "https://siem.example.test" || view.URLHint != "/serv…/…?…" {
		t.Fatalf("configured %+v", view)
	}
	secret := view.SigningSecret
	// Nothing secret is stored in clear: not the URL's token, not the
	// header, not the key.
	var row string
	if err := db.QueryRow(ctx, `SELECT row_to_json(s)::text FROM enterprise_audit_sinks s WHERE enterprise_id=$1`, ep).Scan(&row); err != nil {
		t.Fatal(err)
	}
	for _, clear := range []string{"SECRET-PATH-TOKEN", "collector", "token-1", secret} {
		if strings.Contains(row, clear) {
			t.Fatalf("the stored sink holds %q in clear", clear)
		}
	}
	if admin, err := s.GetAuditSinkView(ctx, f.team.member.ID, ep); err != nil || admin.Origin != view.Origin || admin.URLHint != "" || admin.SigningSecret != "" {
		t.Fatalf("an admin's view %+v %v", admin, err)
	}
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: endpoint, Revision: "as_" + strings.Repeat("0", 32)}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a stale editor: %v", err)
	}
	if again, err := s.GetAuditSinkView(ctx, owner, ep); err != nil || again.SigningSecret != "" {
		t.Fatalf("the signing key shown again %+v %v", again, err)
	}

	// The configuration's own events are the first delivered; the
	// "configured" one names the new revision, the others what changed.
	auditSinkProcess(t, worker, true)
	request, events := sink.last(t)
	if request.URL != endpoint || request.HeaderName != "Authorization" || request.HeaderValue != "Splunk token-1" || !slices.Equal(request.Secrets, []string{secret}) || request.Events != 3 ||
		!slices.Equal(auditSinkActions(events), []string{"enterprise.audit_sink.configured", "enterprise.audit_sink.endpoint_changed", "enterprise.audit_sink.header_changed"}) {
		t.Fatalf("delivered %+v %+v", request, events)
	}
	for _, e := range events {
		if want := map[string]string{"enterprise.audit_sink.configured": view.Revision, "enterprise.audit_sink.endpoint_changed": view.Origin, "enterprise.audit_sink.header_changed": "Authorization"}[e.Action]; e.TargetID != want || e.EnterpriseID != ep {
			t.Fatalf("event %+v, want target %q", e, want)
		}
	}
	auditSinkProcess(t, worker, false)
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Pending != 0 || view.LastDeliveredAt == nil || view.LastStatus != 200 || view.State != "ok" {
		t.Fatalf("after delivery %+v", view)
	}
	due := func() {
		t.Helper()
		auditSinkExec(t, db, `UPDATE enterprise_audit_sinks SET next_attempt=now()-interval '1 second' WHERE enterprise_id=$1`, ep)
	}

	// A failure waits (as long as the endpoint asks, within an hour) and
	// keeps the events; a transport failure is counted the same way.
	auditSinkRename(t, s, owner, ep, "Renamed Once", "Renamed Twice")
	sink.set(503, nil)
	sink.retryAfter = 2 * time.Minute
	auditSinkProcess(t, worker, true)
	view, _ = s.GetAuditSinkView(ctx, owner, ep)
	if view.Pending != 2 || view.Failures != 1 || view.State != "retrying" || view.LastStatus != 503 || view.LastError != "http_error" || view.FailingSince == nil ||
		view.NextAttempt == nil || time.Until(*view.NextAttempt) < 90*time.Second {
		t.Fatalf("after a failure %+v", view)
	}
	auditSinkProcess(t, worker, false)
	due()
	sink.set(0, &outbound.NotificationSendError{Reason: "blocked_destination"})
	auditSinkProcess(t, worker, true)
	failingSince := view.FailingSince
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Pending != 2 || view.Failures != 2 || view.LastStatus != 0 || view.LastError != "blocked_destination" ||
		view.FailingSince == nil || !view.FailingSince.Equal(*failingSince) || view.NextAttempt == nil || time.Until(*view.NextAttempt) < 30*time.Second {
		t.Fatalf("after a transport failure %+v", view)
	}
	// A successful test makes the waiting sink due at once.
	sink.set(200, nil)
	if test, err := s.TestAuditSink(ctx, owner, ep); err != nil || !test.Delivered || test.Status != 200 {
		t.Fatalf("test %+v %v", test, err)
	}
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Failures != 0 || view.State != "ok" || view.FailingSince != nil || view.NextAttempt == nil || time.Until(*view.NextAttempt) > 0 {
		t.Fatalf("after a successful test %+v", view)
	}
	auditSinkProcess(t, worker, true)
	_, events = sink.last(t)
	if len(events) != 3 || events[0].Action != "enterprise.updated" || events[1].Action != "enterprise.updated" || events[1].CreatedAt.Before(events[0].CreatedAt) ||
		events[2].Action != "enterprise.audit_sink.tested" {
		t.Fatalf("retried batch %+v", events)
	}
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Pending != 0 || view.Failures != 0 || view.State != "ok" {
		t.Fatalf("after the retry %+v", view)
	}

	// A change of path that names the header without its value keeps the
	// value and the signing key; an empty URL keeps the endpoint.
	view, err = s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/v2", HeaderName: "Authorization", Revision: view.Revision})
	if err != nil || view.SigningSecret != "" || view.URLHint != "/v2" || view.Origin != "https://siem.example.test" {
		t.Fatalf("kept credentials %+v %v", view, err)
	}
	auditSinkProcess(t, worker, true)
	if request, events = sink.last(t); request.HeaderValue != "Splunk token-1" || !slices.Equal(request.Secrets, []string{secret}) || request.URL != "https://siem.example.test/v2" ||
		!slices.Equal(auditSinkActions(events), []string{"enterprise.audit_sink.configured"}) {
		t.Fatalf("credentials after a change %+v %+v", request, events)
	}
	if view, err = s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{HeaderName: "Authorization", Revision: view.Revision}); err != nil || view.URLHint != "/v2" {
		t.Fatalf("an empty URL %+v %v", view, err)
	}
	auditSinkProcess(t, worker, true)
	if request, _ = sink.last(t); request.URL != "https://siem.example.test/v2" || request.HeaderValue != "Splunk token-1" {
		t.Fatalf("the kept endpoint %+v", request)
	}

	// The stored header never goes to another host: moving the endpoint to
	// another host or port needs the header's value again, and so does
	// another header name.
	sent := sink.count()
	for _, moved := range []string{"https://attacker.example.net/intake", "https://siem.example.test:8443/v2", "https://SIEM.example.test.attacker.example.net/v2",
		// A host that differs only by a Unicode case fold, and its IDNA
		// form: neither keeps the header.
		"https://s\u0130em.example.test/v2", "https://s%C4%B0em.example.test/v2", "https://xn--sem-zfa.example.test/v2"} {
		if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: moved, HeaderName: "Authorization", Revision: view.Revision}); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("the header kept for %s: %v", moved, err)
		}
	}
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{HeaderName: "DD-API-KEY", Revision: view.Revision}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("another header kept a value: %v", err)
	}
	if test, err := s.TestAuditSink(ctx, owner, ep); err != nil || !test.Delivered {
		t.Fatalf("test after refused moves %+v %v", test, err)
	}
	if request, _ = sink.last(t); sink.count() != sent+1 || request.URL != "https://siem.example.test/v2" {
		t.Fatalf("a refused move changed the endpoint %+v", request)
	}
	auditSinkProcess(t, worker, true)
	// Nor does an edit of the stored origin redirect it: the endpoint and
	// the header are sealed, the header to its origin.
	auditSinkExec(t, db, `UPDATE enterprise_audit_sinks SET origin='https://attacker.example.net' WHERE enterprise_id=$1`, ep)
	auditSinkRename(t, s, owner, ep, "Renamed Thrice")
	sent = sink.count()
	auditSinkProcess(t, worker, true)
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); sink.count() != sent || view.LastError != "invalid_destination" || view.Pending != 1 {
		t.Fatalf("after an edited origin: sent %d, %+v", sink.count()-sent, view)
	}
	auditSinkExec(t, db, `UPDATE enterprise_audit_sinks SET origin='https://siem.example.test' WHERE enterprise_id=$1`, ep)
	due()
	auditSinkProcess(t, worker, true)

	// A new key signs along with the replaced one for a day, then alone.
	rotated, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{HeaderName: "Authorization", RotateSecret: true, Revision: view.Revision})
	if err != nil || !strings.HasPrefix(rotated.SigningSecret, "cxtsink_") || rotated.SigningSecret == secret || rotated.PreviousKeyUntil == nil ||
		rotated.PreviousKeyUntil.Sub(time.Now()) < 23*time.Hour || rotated.PreviousKeyUntil.Sub(time.Now()) > 25*time.Hour {
		t.Fatalf("rotated %+v %v", rotated, err)
	}
	auditSinkProcess(t, worker, true)
	if request, events = sink.last(t); !slices.Equal(request.Secrets, []string{rotated.SigningSecret, secret}) ||
		!slices.Equal(auditSinkActions(events), []string{"enterprise.audit_sink.configured", "enterprise.audit_sink.signing_key_rotated"}) {
		t.Fatalf("after rotation %+v %+v", request, events)
	}
	auditSinkExec(t, db, `UPDATE enterprise_audit_sinks SET previous_secret_until=now()-interval '1 second' WHERE enterprise_id=$1`, ep)
	auditSinkRename(t, s, owner, ep, "Renamed Again")
	auditSinkProcess(t, worker, true)
	if request, _ = sink.last(t); !slices.Equal(request.Secrets, []string{rotated.SigningSecret}) {
		t.Fatalf("after the day %+v", request)
	}
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.PreviousKeyUntil != nil {
		t.Fatalf("the replaced key still shown %+v", view)
	}

	// While the plan has lapsed only the credentials change.
	s.SetEnterpriseSettingsPolicy(&lapsedEnterprise{id: ep})
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://elsewhere.example.test/intake", HeaderName: "Authorization", HeaderValue: "Splunk token-2", Revision: rotated.Revision}); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("another endpoint while lapsed: %v", err)
	}
	refreshed, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{HeaderName: "Authorization", HeaderValue: "Splunk token-2", Revision: rotated.Revision})
	if err != nil {
		t.Fatalf("new credentials while lapsed: %v", err)
	}
	// Delivery keeps working while lapsed.
	auditSinkProcess(t, worker, true)
	if request, _ = sink.last(t); request.HeaderValue != "Splunk token-2" || request.Secrets[0] != rotated.SigningSecret {
		t.Fatalf("credentials while lapsed %+v", request)
	}
	s.SetEnterpriseSettingsPolicy(nil)

	// A test batch: one line that is not an event, and its answer.
	sink.set(401, nil)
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
	sink.set(200, nil)

	// A lease lost to a configuration change records nothing.
	st := f.st
	claimed, err := st.ClaimEnterpriseAuditDelivery(ctx, time.Now().UTC(), domain.AuditSinkLease)
	if err != nil || claimed.Sink.EnterpriseID != ep || len(claimed.Events) == 0 {
		t.Fatalf("claim %+v %v", claimed, err)
	}
	if _, err := st.ClaimEnterpriseAuditDelivery(ctx, time.Now().UTC(), domain.AuditSinkLease); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("claimed twice: %v", err)
	}
	if view, err = s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{HeaderName: "Authorization", Revision: refreshed.Revision}); err != nil {
		t.Fatal(err)
	}
	result := domain.AuditSinkResult{Status: 200, Delivered: []string{claimed.Events[0].ID}, BatchLimit: domain.AuditSinkBatch, NextAttempt: time.Now().UTC()}
	if finished, err := st.FinishEnterpriseAuditDelivery(ctx, claimed.Sink, result, time.Now().UTC()); err != nil || finished {
		t.Fatalf("a lost lease finished %v %v", finished, err)
	}
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Pending == 0 {
		t.Fatal("a lost lease delivered events")
	}

	// Removal: stale editors are refused; the undelivered events are not
	// delivered, and the log keeps them.
	if err := s.RemoveAuditSink(ctx, f.team.member.ID, ep, view.Revision); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin removed the sink: %v", err)
	}
	if err := s.RemoveAuditSink(ctx, owner, ep, refreshed.Revision); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a stale removal: %v", err)
	}
	if err := s.RemoveAuditSink(ctx, owner, ep, view.Revision); err != nil {
		t.Fatal(err)
	}
	if after, err := s.GetAuditSinkView(ctx, owner, ep); err != nil || after.Configured {
		t.Fatalf("after removal %+v %v", after, err)
	}
	var outbox int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM enterprise_audit_outbox WHERE enterprise_id=$1`, ep).Scan(&outbox); err != nil || outbox != 0 {
		t.Fatalf("outbox after removal %d %v", outbox, err)
	}
	log, err := st.ListEnterpriseAudit(ctx, ep, 100)
	if err != nil || len(log) == 0 || log[0].Action != "enterprise.audit_sink.removed" || log[0].TargetID != view.Revision {
		t.Fatalf("the log after removal %+v %v", log, err)
	}
	auditSinkProcess(t, worker, false)
}

// The outbox is bounded: a batch the endpoint refuses as too large is halved
// and grows back after deliveries; an event refused three times on its own is
// skipped and recorded; the settings page counts at most a thousand events;
// a sink that has delivered nothing for seven days is suspended, its outbox
// emptied and nothing more queued until an owner saves it again.
func TestPGEnterpriseAuditSinkBounds(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	owner, ep := f.team.owner.ID, f.enterprise.ID
	db := auditSinkDB(t, ep)
	sink := &fakeAuditSink{status: 200}
	s.WithAuditSink(f.vault, sink)
	worker, _ := s.AuditSinkWorker()
	view, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/intake"})
	if err != nil {
		t.Fatal(err)
	}
	auditSinkProcess(t, worker, true)
	due := func() {
		t.Helper()
		auditSinkExec(t, db, `UPDATE enterprise_audit_sinks SET next_attempt=now()-interval '1 second' WHERE enterprise_id=$1`, ep)
	}

	// 413: six events go as six, three, one; then one, two, three.
	auditSinkRename(t, s, owner, ep, "One", "Two", "Three", "Four", "Five", "Six")
	var sizes []int
	sink.set(413, nil)
	for range 3 {
		auditSinkProcess(t, worker, true)
		_, events := sink.last(t)
		sizes = append(sizes, len(events))
	}
	// The third attempt refused a single event, which waits.
	due()
	sink.set(200, nil)
	for range 3 {
		auditSinkProcess(t, worker, true)
		_, events := sink.last(t)
		sizes = append(sizes, len(events))
	}
	auditSinkProcess(t, worker, false)
	if !slices.Equal(sizes, []int{6, 3, 1, 1, 2, 3}) {
		t.Fatalf("batch sizes %v", sizes)
	}

	// One event refused on its own three times is not skipped while the
	// endpoint refuses everything: without another event it is sent again,
	// and the event after it, sent alone, is refused too, which starts the
	// count again.
	auditSinkRename(t, s, owner, ep, "Refused")
	auditSinkExec(t, db, `UPDATE enterprise_audit_sinks SET batch_limit=1 WHERE enterprise_id=$1`, ep)
	sink.set(422, nil)
	var refused string
	send := func(what string) []domain.EnterpriseAuditEvent {
		t.Helper()
		due()
		auditSinkProcess(t, worker, true)
		_, events := sink.last(t)
		if len(events) != 1 {
			t.Fatalf("%s sent %+v", what, events)
		}
		return events
	}
	for attempt := 1; attempt <= domain.AuditSinkRejectionsToSkip+1; attempt++ {
		events := send("a refused event")
		if refused != "" && events[0].ID != refused {
			t.Fatalf("attempt %d sent %+v", attempt, events)
		}
		refused = events[0].ID
	}
	skips := func() int {
		t.Helper()
		log, err := f.st.ListEnterpriseAudit(ctx, ep, 100)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range log {
			if e.Action == "enterprise.audit_sink.event_skipped" {
				n++
			}
		}
		return n
	}
	auditSinkRename(t, s, owner, ep, "Probe")
	if probe := send("the probe"); probe[0].ID == refused || probe[0].Action != "enterprise.updated" {
		t.Fatalf("the probe %+v", probe)
	}
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); skips() != 0 || view.Pending != 2 {
		t.Fatalf("skipped while the endpoint refuses everything: %d, %+v", skips(), view)
	}
	// The endpoint refuses that event only: three more refusals, then the
	// event after it is accepted alone, and the refused one is skipped and
	// recorded.
	sink.set(200, nil)
	sink.refuse = refused
	for attempt := 1; attempt <= domain.AuditSinkRejectionsToSkip; attempt++ {
		if events := send("the refused event again"); events[0].ID != refused {
			t.Fatalf("attempt %d sent %+v", attempt, events)
		}
	}
	if probe := send("the probe again"); probe[0].ID == refused {
		t.Fatalf("the probe %+v", probe)
	}
	log, err := f.st.ListEnterpriseAudit(ctx, ep, 10)
	if err != nil || log[0].Action != "enterprise.audit_sink.event_skipped" || log[0].TargetID != refused || log[0].ActorID != "system" || skips() != 1 {
		t.Fatalf("the skip in the log %+v %v", log, err)
	}
	sink.refuse = ""
	auditSinkProcess(t, worker, true)
	if _, events := sink.last(t); len(events) != 1 || events[0].Action != "enterprise.audit_sink.event_skipped" {
		t.Fatalf("after the skip %+v", events)
	}
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Pending != 0 || view.Failures != 0 {
		t.Fatalf("after the skip %+v", view)
	}

	// The settings page counts at most a thousand events.
	auditSinkExec(t, db, `WITH added AS (
			INSERT INTO enterprise_audit_events(id, enterprise_id, actor_id, action, target_id, created_at)
			SELECT 'aud_bulk_'||g||'_'||$2, $1, 'system', 'test.bulk', $1, now() FROM generate_series(1, 1001) g RETURNING id, enterprise_id, created_at)
		INSERT INTO enterprise_audit_outbox(event_id, enterprise_id, created_at) SELECT id, enterprise_id, created_at FROM added`, ep, domain.NewID(""))
	if view, err = s.GetAuditSinkView(ctx, owner, ep); err != nil || view.Pending != domain.AuditSinkPendingShown || !view.PendingMore {
		t.Fatalf("a long outbox %+v %v", view, err)
	}
	auditSinkExec(t, db, `DELETE FROM enterprise_audit_outbox WHERE enterprise_id=$1`, ep)

	// Seven days without a delivery: suspended at the next failure.
	auditSinkRename(t, s, owner, ep, "Unreachable")
	auditSinkExec(t, db, `UPDATE enterprise_audit_sinks SET failures=40, failing_since=now()-interval '7 days 1 minute', next_attempt=now()-interval '1 second' WHERE enterprise_id=$1`, ep)
	sink.set(503, nil)
	auditSinkProcess(t, worker, true)
	view, _ = s.GetAuditSinkView(ctx, owner, ep)
	if view.State != "suspended" || view.SuspendedAt == nil || view.Pending != 0 || view.NextAttempt != nil {
		t.Fatalf("suspended %+v", view)
	}
	if log, err = f.st.ListEnterpriseAudit(ctx, ep, 10); err != nil || log[0].Action != "enterprise.audit_sink.suspended" || log[0].TargetID != view.Revision {
		t.Fatalf("the suspension in the log %+v %v", log, err)
	}
	// Nothing is queued while suspended; the log keeps every event.
	auditSinkRename(t, s, owner, ep, "While Suspended")
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.Pending != 0 {
		t.Fatalf("queued while suspended %+v", view)
	}
	if log, err = f.st.ListEnterpriseAudit(ctx, ep, 10); err != nil || log[0].Action != "enterprise.updated" {
		t.Fatalf("the log while suspended %+v %v", log, err)
	}
	sink.set(200, nil)
	auditSinkProcess(t, worker, false)
	// Saving it again resumes it.
	if view, err = s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{Revision: view.Revision}); err != nil || view.State != "ok" || view.SuspendedAt != nil || view.Pending != 1 {
		t.Fatalf("resumed %+v %v", view, err)
	}
	auditSinkProcess(t, worker, true)
	if _, events := sink.last(t); len(events) != 1 || events[0].Action != "enterprise.audit_sink.configured" {
		t.Fatalf("after resuming %+v", events)
	}
}

// Two enterprises' sinks: claims made at once take each sink once and only
// its own events, and a slow endpoint holds up only its own enterprise.
func TestPGEnterpriseAuditSinkTwoEnterprises(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	owner := f.team.owner.ID
	second, err := s.CreateEnterprise(ctx, f.team.owner, "Second Sink", "second-sink-"+domain.NewID("")[:12])
	if err != nil {
		t.Fatal(err)
	}
	first := f.enterprise.ID
	db := auditSinkDB(t, first, second.ID)
	sink := &fakeAuditSink{status: 200}
	s.WithAuditSink(f.vault, sink)
	endpoints := map[string]string{first: "https://first.example.test/intake", second.ID: "https://second.example.test/intake"}
	for ep, url := range endpoints {
		if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: url}); err != nil {
			t.Fatal(err)
		}
	}

	// Eight claims at once: each sink is taken once, with its own events.
	type claim struct {
		delivery domain.EnterpriseAuditDelivery
		err      error
	}
	claims := make(chan claim, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := f.st.ClaimEnterpriseAuditDelivery(ctx, time.Now().UTC(), domain.AuditSinkLease)
			claims <- claim{d, err}
		}()
	}
	wg.Wait()
	close(claims)
	taken := map[string]domain.EnterpriseAuditDelivery{}
	for c := range claims {
		if errors.Is(c.err, domain.ErrNotFound) {
			continue
		}
		if c.err != nil {
			t.Fatal(c.err)
		}
		ep := c.delivery.Sink.EnterpriseID
		if _, twice := taken[ep]; twice {
			t.Fatalf("%s claimed twice", ep)
		}
		taken[ep] = c.delivery
		for _, e := range c.delivery.Events {
			if e.EnterpriseID != ep {
				t.Fatalf("the claim of %s carries an event of %s", ep, e.EnterpriseID)
			}
		}
	}
	if len(taken) != 2 || len(taken[first].Events) == 0 || len(taken[second.ID].Events) == 0 {
		t.Fatalf("claimed %d sinks", len(taken))
	}
	for _, d := range taken {
		var ids []string
		for _, e := range d.Events {
			ids = append(ids, e.ID)
		}
		result := domain.AuditSinkResult{Status: 200, Delivered: ids, BatchLimit: domain.AuditSinkBatch, NextAttempt: time.Now().UTC()}
		if finished, err := f.st.FinishEnterpriseAuditDelivery(ctx, d.Sink, result, time.Now().UTC()); err != nil || !finished {
			t.Fatalf("finish %v %v", finished, err)
		}
	}

	// The first endpoint hangs; the second enterprise's events still go.
	auditSinkRename(t, s, owner, first, "First Renamed")
	auditSinkRename(t, s, owner, second.ID, "Second Renamed")
	release := make(chan struct{})
	sink.mu.Lock()
	sink.hold, sink.release = endpoints[first], release
	sink.mu.Unlock()
	worker, _ := s.AuditSinkWorker()
	worker.idle = 20 * time.Millisecond
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(runCtx)
	}()
	defer func() {
		stop()
		<-done
	}()
	pending := func(ep string) int {
		t.Helper()
		var n int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM enterprise_audit_outbox WHERE enterprise_id=$1`, ep).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(8 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for " + what)
			}
		}
	}
	wait("the second enterprise's delivery", func() bool { return pending(second.ID) == 0 })
	if pending(first) == 0 {
		t.Fatal("the hanging endpoint's events left the outbox")
	}
	close(release)
	wait("the first enterprise's delivery", func() bool { return pending(first) == 0 })
}

// The sink's URL, header and signing keys, the replaced one included, take
// part in the identity key rotation, and are delivered with the new key
// alone afterwards.
func TestPGEnterpriseAuditSinkKeyRotation(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	auditSinkDB(t, f.enterprise.ID)
	sink := &fakeAuditSink{status: 200}
	s.WithAuditSink(f.vault, sink)
	const endpoint = "https://siem.example.test/intake?dd-api-key=in-the-url"
	first, err := s.ConfigureAuditSink(ctx, f.team.owner.ID, f.enterprise.ID, AuditSinkInput{URL: endpoint, HeaderName: "DD-API-KEY", HeaderValue: "datadog-key"})
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.ConfigureAuditSink(ctx, f.team.owner.ID, f.enterprise.ID, AuditSinkInput{HeaderName: "DD-API-KEY", RotateSecret: true, Revision: first.Revision})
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
	for _, kind := range []string{"audit_sink_url", "audit_sink_secret", "audit_sink_previous", "audit_sink_header"} {
		if !kinds[kind] {
			t.Fatalf("%s is not in the rotation %v", kind, kinds)
		}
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
	auditSinkProcess(t, worker, true)
	if request, _ := sink.last(t); request.URL != endpoint || !slices.Equal(request.Secrets, []string{view.SigningSecret, first.SigningSecret}) || request.HeaderValue != "datadog-key" {
		t.Fatalf("after rotation %+v", request)
	}
}

// Through the production sender, a sink whose endpoint is an internal
// address is refused at the connection, and the page says so:
// blocked_destination, not a transport failure.
func TestPGEnterpriseAuditSinkRealSenderRefusesInternalAddresses(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	owner, ep := f.team.owner.ID, f.enterprise.ID
	auditSinkDB(t, ep)
	s.WithAuditSink(f.vault, webhookdelivery.NewAuditSinkSender())
	worker, _ := s.AuditSinkWorker()
	if _, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://127.0.0.1:9/intake"}); err != nil {
		t.Fatal(err)
	}
	auditSinkProcess(t, worker, true)
	if view, _ := s.GetAuditSinkView(ctx, owner, ep); view.LastError != "blocked_destination" || view.Failures != 1 || view.Pending == 0 {
		t.Fatalf("an internal endpoint %+v", view)
	}
	if test, err := s.TestAuditSink(ctx, owner, ep); err != nil || test.Delivered || test.Error != "blocked_destination" {
		t.Fatalf("a test of an internal endpoint %+v %v", test, err)
	}
}

// A sink whose sealed values this server's key cannot open (the key that
// sealed them is gone) is replaced whole: a save that keeps anything is
// refused with what to give, and one that gives the URL and the header's
// value gets a new signing key, with no replaced key to sign along.
func TestPGEnterpriseAuditSinkUnreadableSeals(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	owner, ep := f.team.owner.ID, f.enterprise.ID
	db := auditSinkDB(t, ep)
	sink := &fakeAuditSink{status: 200}
	s.WithAuditSink(f.vault, sink)
	first, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/intake", HeaderName: "Authorization", HeaderValue: "Splunk old"})
	if err != nil {
		t.Fatal(err)
	}
	// The same values sealed under another key.
	other, err := federation.NewVault(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("y", 32))))
	if err != nil {
		t.Fatal(err)
	}
	s.WithAuditSink(other, sink)
	for name, in := range map[string]AuditSinkInput{
		"keeping everything":  {HeaderName: "Authorization", Revision: first.Revision},
		"keeping the header":  {URL: "https://siem.example.test/intake", HeaderName: "Authorization", Revision: first.Revision},
		"keeping the address": {HeaderName: "Authorization", HeaderValue: "Splunk new", Revision: first.Revision},
	} {
		if _, err := s.ConfigureAuditSink(ctx, owner, ep, in); !errors.Is(err, domain.ErrValidation) || !strings.Contains(err.Error(), "replace the sink whole") {
			t.Fatalf("an unreadable sink saved %s: %v", name, err)
		}
	}
	replaced, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: "https://siem.example.test/intake", HeaderName: "Authorization", HeaderValue: "Splunk new", Revision: first.Revision})
	if err != nil || !strings.HasPrefix(replaced.SigningSecret, "cxtsink_") || replaced.SigningSecret == first.SigningSecret || replaced.PreviousKeyUntil != nil {
		t.Fatalf("replaced %+v %v", replaced, err)
	}
	var previous string
	if err := db.QueryRow(ctx, `SELECT sealed_previous_secret FROM enterprise_audit_sinks WHERE enterprise_id=$1`, ep).Scan(&previous); err != nil || previous != "" {
		t.Fatalf("a replaced key kept %q %v", previous, err)
	}
	worker, _ := s.AuditSinkWorker()
	auditSinkProcess(t, worker, true)
	if request, _ := sink.last(t); request.HeaderValue != "Splunk new" || !slices.Equal(request.Secrets, []string{replaced.SigningSecret}) {
		t.Fatalf("after the replacement %+v", request)
	}
}
