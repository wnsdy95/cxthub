package app

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// settingChangeEmailMemory keeps one e-mail and answers with its own clock.
type settingChangeEmailMemory struct {
	outbound.SettingChangeRequestStore
	now   time.Time
	email domain.SettingChangeEmail
}

func (memory *settingChangeEmailMemory) NextSettingChangeEmail(context.Context) (domain.SettingChangeEmail, time.Time, error) {
	return memory.email, memory.now, nil
}

func (memory *settingChangeEmailMemory) GetSettingChangeEmail(context.Context, string, string) (domain.SettingChangeEmail, error) {
	return memory.email, nil
}

func (memory *settingChangeEmailMemory) PutSettingChangeEmail(_ context.Context, email domain.SettingChangeEmail) error {
	memory.email = email
	return domain.ValidateSettingChangeEmail(email)
}

func TestSettingChangeEmailRetriesAsInvitationEmail(t *testing.T) {
	ctx, st := systemTestContext(), store.NewFSStore(t.TempDir())
	f := makeTeamFixture(t, st)
	mailer := &fakeInvitationMailer{}
	if err := f.identity.ConfigureInvitationEmail(mailer, "CXTHub <from@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	asker := domain.User{ID: domain.NewID("u_"), Username: "asker", Email: "asker@example.test", Name: "Asker"}
	if err := st.UpsertUser(ctx, asker); err != nil {
		t.Fatal(err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: f.repository.ID, UserID: asker.ID, Role: domain.RoleMaintainer, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	request, err := f.identity.RequestSettingChange(ctx, asker, SettingChangeRequestInput{Kind: "repository", TargetID: f.repository.ID, Setting: "visibility", Value: "public"})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := st.GetSettingChangeEmail(ctx, request.ID, f.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	process := func(t *testing.T, email domain.SettingChangeEmail) domain.SettingChangeEmail {
		t.Helper()
		worker := f.identity.SettingChangeEmailWorker()
		memory := &settingChangeEmailMemory{SettingChangeRequestStore: st, now: now, email: email}
		worker.queue = memory
		if worked, err := worker.Process(ctx); !worked || err != nil {
			t.Fatal(worked, err)
		}
		return memory.email
	}

	for _, scenario := range emailRetryScenarios {
		t.Run(scenario.name, func(t *testing.T) {
			email := queued
			if scenario.attempts > 0 {
				email.State, email.Attempts, email.FirstAttempt = "retrying", scenario.attempts, now.Add(-time.Hour)
			}
			if scenario.window > 0 {
				email.FirstAttempt = now.Add(-23*time.Hour + scenario.window)
			}
			mailer.err = scenario.failure
			got := process(t, email)
			if got.State != scenario.state || got.Reason != scenario.reason || got.ProviderID != "" ||
				got.Attempts != scenario.attempts+1 || !got.NextAttempt.Equal(now.Add(scenario.delay)) {
				t.Fatalf("after a failed attempt: %+v", got)
			}
		})
	}

	if last := mailer.messages[len(mailer.messages)-1]; last.Priority != domain.EmailLow {
		t.Fatal("it does not wait for the e-mails that cannot")
	}

	// Past a limit nothing is sent, and the window is looked at first.
	mailer.err = nil
	sent := len(mailer.keys)
	for reason, first := range map[string]time.Time{
		"attempts_exhausted":   now.Add(-time.Hour),
		"retry_window_expired": now.Add(-23 * time.Hour),
	} {
		email := queued
		email.State, email.Attempts, email.FirstAttempt = "retrying", 12, first
		if got := process(t, email); got.State != "attention" || got.Reason != reason || got.Attempts != 12 || len(mailer.keys) != sent {
			t.Fatalf("past the limit %s: %+v, sent %d", reason, got, len(mailer.keys)-sent)
		}
	}
}
