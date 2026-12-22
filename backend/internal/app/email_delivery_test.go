package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// An e-mail that a used-up quota refused waits without losing an attempt. It
// takes another idempotency key only when nothing can have been sent.
func TestEmailDeliveryWaitsForTheQuota(t *testing.T) {
	start := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	quota := &outbound.EmailDeliveryError{Reason: "daily_quota_exceeded", Retryable: true, Refused: true, Quota: true, RetryAfter: 12 * time.Hour}
	limited := &outbound.EmailDeliveryError{Reason: "provider_temporary", Retryable: true, Refused: true}
	for _, scenario := range []struct {
		name     string
		before   []error
		state    string
		reason   string
		attempts int
		key      string
	}{
		{"at the first attempt", nil, "queued", "daily_quota_exceeded", 0, "own/1"},
		{"after refusals", []error{limited, limited}, "queued", "daily_quota_exceeded", 0, "own/1"},
		{"day after day", []error{quota, quota}, "queued", "daily_quota_exceeded", 0, "own/3"},
		{"after one without an answer", []error{errors.New("timeout"), limited}, "retrying", "daily_quota_exceeded", 2, "own"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			d, now := domain.EmailDelivery{State: "queued", NextAttempt: start}, start
			var claimed domain.EmailDelivery
			for _, failure := range append(scenario.before, quota) {
				claimEmailDelivery(&d, now)
				claimed = d
				if err := finishEmailDelivery(&d, claimed, "", failure); err != nil {
					t.Fatal(err)
				}
				if failure == error(quota) && !d.NextAttempt.Equal(now.Add(12*time.Hour+emailSendTimeout)) {
					t.Fatalf("waits until %s", d.NextAttempt)
				}
				now = d.NextAttempt
			}
			if d.State != scenario.state || d.Reason != scenario.reason || d.Attempts != scenario.attempts || (d.Attempts == 0) != d.FirstAttempt.IsZero() || emailDeliveryKey("own", d) != scenario.key {
				t.Fatalf("%+v, key %s", d, emailDeliveryKey("own", d))
			}
		})
	}

	// A sender that stopped before it wrote the answer may have sent it.
	d := domain.EmailDelivery{State: "queued", NextAttempt: start}
	claimEmailDelivery(&d, start)
	claimEmailDelivery(&d, start.Add(emailLease))
	if err := finishEmailDelivery(&d, d, "", quota); err != nil || d.KeyRound != 0 || d.State != "retrying" || d.Attempts != 1 {
		t.Fatalf("after a lost answer: %+v, %v", d, err)
	}
}

func TestInvitationEmailsOfOneAccountADay(t *testing.T) {
	dir := t.TempDir()
	runInvitationEmailsOfOneAccountADay(t, store.NewFSStore(dir))
	// An e-mail whose invitation is gone does not stop the next one.
	st := store.NewFSStore(dir)
	invitations, err := filepath.Glob(filepath.Join(dir, "collaboration-invites", "*.json"))
	if err != nil || len(invitations) == 0 {
		t.Fatal(invitations, err)
	}
	invite, err := st.GetCollaborationInvite(systemTestContext(), strings.TrimSuffix(filepath.Base(invitations[0]), ".json"))
	if err != nil {
		t.Fatal(err)
	}
	before, err := st.CountInvitationEmails(systemTestContext(), invite.CreatedBy, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range invitations {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if after, err := st.CountInvitationEmails(systemTestContext(), invite.CreatedBy, time.Time{}); err != nil || before == 0 || after != 0 {
		t.Fatalf("%d, then %d: %v", before, after, err)
	}
}

func runInvitationEmailsOfOneAccountADay(t *testing.T, st emailTestStore) {
	ctx, f := systemTestContext(), makeTeamFixture(t, st)
	if err := f.identity.ConfigureInvitationEmail(&fakeInvitationMailer{}, "CXTHub <from@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	invite := func() CollaborationInvitation {
		t.Helper()
		i, err := f.identity.CreateCollaborationInvitation(ctx, f.owner.ID, "organization", f.organization.ID, domain.NewID("i")+"@example.test", domain.OrganizationMember, 7)
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	var first CollaborationInvitation
	for n := range invitationEmailDaily {
		i := invite()
		if i.EmailStatus != "queued" {
			t.Fatalf("invitation %d: %s", n+1, i.EmailStatus)
		}
		if n == 0 {
			first = i
		}
	}
	beyond := invite()
	if beyond.EmailStatus != "not_sent" || beyond.Status != "pending" {
		t.Fatalf("beyond the limit: %+v", beyond)
	}
	if renewed, err := f.identity.ActOnCollaborationInvitation(ctx, f.owner.ID, first.ID, "resend"); err != nil || renewed.EmailStatus != "not_sent" {
		t.Fatalf("renewed beyond the limit: %+v, %v", renewed, err)
	}
	// One of them is a day old.
	old, err := st.GetCollaborationInvite(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	old.CreatedAt = old.CreatedAt.Add(-24 * time.Hour)
	if err := st.PutCollaborationInvite(ctx, old); err != nil {
		t.Fatal(err)
	}
	if again := invite(); again.EmailStatus != "queued" {
		t.Fatalf("a day later: %s", again.EmailStatus)
	}
	// The other tests of this database expect an empty queue.
	for worked := true; worked; {
		if worked, err = processInvitationEmail(ctx, f.identity); err != nil {
			t.Fatal(err)
		}
	}
}
