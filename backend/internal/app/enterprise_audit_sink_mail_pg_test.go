//go:build postgres

package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A sink that is suspended tells the enterprise's owners and admins once, with
// nothing secret in the mail, and a mailer that fails undoes nothing.
func TestPGEnterpriseAuditSinkSuspendedMail(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	owner, ep := f.team.owner.ID, f.enterprise.ID
	db := auditSinkDB(t, ep)
	if err := s.UpdateEnterpriseMember(ctx, owner, ep, f.team.member.ID, domain.EnterpriseAdmin); err != nil {
		t.Fatal(err)
	}
	mailer := &fakeInvitationMailer{}
	if err := s.ConfigureInvitationEmail(mailer, "CXTHub <from@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	sink := &fakeAuditSink{status: 200}
	s.WithAuditSink(f.vault, sink)
	worker, _ := s.AuditSinkWorker()
	const endpoint = "https://siem.example.test:8443/services/collector?token=SECRET-PATH-TOKEN"
	view, err := s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{URL: endpoint, HeaderName: "Authorization", HeaderValue: "Splunk header-secret"})
	if err != nil {
		t.Fatal(err)
	}
	secret := view.SigningSecret
	suspend := func() {
		t.Helper()
		auditSinkRename(t, s, owner, ep, "Unreachable "+domain.NewID(""))
		auditSinkExec(t, db, `UPDATE enterprise_audit_sinks SET failures=40, failing_since=now()-interval '7 days 1 minute', next_attempt=now()-interval '1 second' WHERE enterprise_id=$1`, ep)
		sink.set(503, nil)
		auditSinkProcess(t, worker, true)
	}
	// Before the sink fails nothing is sent; one failure is not a suspension.
	if len(mailer.messages) != 0 {
		t.Fatalf("mail before a suspension: %d", len(mailer.messages))
	}
	suspend()
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.State != "suspended" {
		t.Fatalf("suspended %+v", view)
	}
	if len(mailer.messages) != 2 {
		t.Fatalf("mail to the owner and the admin: %d", len(mailer.messages))
	}
	recipients := map[string]bool{}
	for _, m := range mailer.messages {
		recipients[m.To[0]] = true
		all := m.Subject + m.Text + m.HTML
		for _, leak := range []string{"SECRET-PATH-TOKEN", "/services/collector", "header-secret", secret, "Authorization", ":8443"} {
			if strings.Contains(all, leak) {
				t.Fatalf("the mail holds %q: %s", leak, all)
			}
		}
		for _, want := range []string{"siem.example.test", "http_error", "/enterprises/", "?tab=settings"} {
			if !strings.Contains(m.Text, want) {
				t.Fatalf("the mail lacks %q: %s", want, m.Text)
			}
		}
	}
	if len(recipients) != 2 {
		t.Fatalf("recipients %v", recipients)
	}
	// A retry finds nothing due, and a failure of a suspended sink is not a
	// new suspension.
	auditSinkProcess(t, worker, false)
	if len(mailer.messages) != 2 {
		t.Fatalf("mail after a retry: %d", len(mailer.messages))
	}
	// Saving the sink resumes it; its next suspension is told again, and a
	// mailer that fails leaves the sink suspended.
	if _, err = s.ConfigureAuditSink(ctx, owner, ep, AuditSinkInput{Revision: view.Revision}); err != nil {
		t.Fatal(err)
	}
	mailer.err = errors.New("provider down")
	mailer.messages = nil
	suspend()
	if view, _ = s.GetAuditSinkView(ctx, owner, ep); view.State != "suspended" || view.SuspendedAt == nil {
		t.Fatalf("a failing mailer undid the suspension %+v", view)
	}
	if len(mailer.messages) != 2 {
		t.Fatalf("the second suspension was attempted %d times", len(mailer.messages))
	}
}

func TestAuditSinkMailLimiter(t *testing.T) {
	var l auditSinkMailLimiter
	at := time.Now()
	for range auditSinkMailHourly {
		if !l.allow("u", at) {
			t.Fatal("refused under the cap")
		}
	}
	if l.allow("u", at) || !l.allow("other", at) || !l.allow("u", at.Add(time.Hour+time.Second)) {
		t.Fatal("the hourly cap")
	}
}
