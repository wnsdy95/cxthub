//go:build postgres

package app

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// An invitation whose e-mail did not arrive says so to who manages it, also
// when the events come twice or in the wrong order.
func TestPGInvitationEmailThatDidNotArrive(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx, f := systemTestContext(), makeTeamFixture(t, st)
	id := domain.NewID("mail_")
	mailer := invitationMailFunc(func(context.Context, string, domain.EmailMessage) (string, error) { return id, nil })
	if err := f.identity.ConfigureInvitationEmail(mailer, "CXTHub <from@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.identity.CreateCollaborationInvitation(ctx, f.owner.ID, "organization", f.organization.ID, f.outsider.Email, domain.OrganizationMember, 7); err != nil {
		t.Fatal(err)
	}
	for worked := true; worked; {
		var err error
		if worked, err = processInvitationEmail(ctx, f.identity); err != nil {
			t.Fatal(err)
		}
	}
	status := func() string {
		t.Helper()
		list, err := f.identity.ListCollaborationInvitations(ctx, f.owner.ID, "organization", f.organization.ID)
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		return list[0].EmailStatus + ":" + list[0].EmailReason
	}
	if got := status(); got != "accepted:" {
		t.Fatalf("before an event: %s", got)
	}
	at := time.Now().Truncate(time.Second)
	for _, step := range []struct {
		outcome domain.EmailOutcomeKind
		after   time.Duration
		want    string
	}{
		{domain.EmailBounced, 2 * time.Second, "attention:bounced"},
		{domain.EmailBounced, 2 * time.Second, "attention:bounced"},
		{domain.EmailDelivered, time.Second, "attention:bounced"},
		{domain.EmailDelivered, 2 * time.Second, "attention:bounced"},
		{domain.EmailDelivered, 3 * time.Second, "accepted:"},
		{domain.EmailSuppressed, 3 * time.Second, "attention:suppressed"},
		{domain.EmailComplained, 4 * time.Second, "accepted:"},
		{domain.EmailFailed, 5 * time.Second, "attention:failed"},
	} {
		if err := st.PutEmailOutcome(ctx, domain.EmailOutcome{ProviderID: id, Outcome: step.outcome, At: at.Add(step.after)}); err != nil {
			t.Fatal(err)
		}
		if got := status(); got != step.want {
			t.Fatalf("%s after %s: %s", step.outcome, step.after, got)
		}
	}
	// It is forgotten after 90 days.
	worker, _ := f.identity.NoticeEmailWorker()
	for _, step := range []struct {
		days int
		want string
	}{{89, "attention:failed"}, {91, "accepted:"}} {
		if err := worker.Prune(ctx, time.Now().AddDate(0, 0, step.days)); err != nil || status() != step.want {
			t.Fatalf("after %d days: %s, %v", step.days, status(), err)
		}
	}
}
