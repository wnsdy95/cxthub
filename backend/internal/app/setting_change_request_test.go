package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type settingChangeTestStore interface {
	teamTestStore
	outbound.SettingChangeRequestStore
}

func TestSettingChangeRequests(t *testing.T) {
	runSettingChangeRequests(t, store.NewFSStore(t.TempDir()))
}

// sendAllSettingChangeEmails runs the worker until nothing is due.
func sendAllSettingChangeEmails(t *testing.T, worker *SettingChangeEmailWorker) {
	t.Helper()
	for range 20 {
		worked, err := worker.Process(systemTestContext())
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			return
		}
	}
	t.Fatal("the worker never ran out of e-mail")
}

func runSettingChangeRequests(t *testing.T, st settingChangeTestStore) {
	ctx := systemTestContext()
	f := makeTeamFixture(t, st)
	s := f.identity
	suffix := domain.NewID("")[:10]
	admin := domain.User{ID: domain.NewID("u_"), Username: "admin-" + suffix, Email: "Admin-" + suffix + "@Example.test", Name: "Admin"}
	maintainer := domain.User{ID: domain.NewID("u_"), Username: "maint-" + suffix, Email: "maint-" + suffix + "@example.test", Name: "Maintainer"}
	repositoryOwner := domain.User{ID: domain.NewID("u_"), Username: "rowner-" + suffix, Email: "rowner-" + suffix + "@example.test", Name: "Repository Owner"}
	for _, user := range []domain.User{admin, maintainer, repositoryOwner} {
		if err := st.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpdateOrganizationMember(ctx, f.owner.ID, f.organization.ID, admin.ID, domain.OrganizationAdmin); err != nil {
		t.Fatal(err)
	}
	for user, role := range map[string]domain.MemberRole{maintainer.ID: domain.RoleMaintainer, repositoryOwner.ID: domain.RoleOwner} {
		if err := st.AddMember(ctx, domain.Membership{RepositoryID: f.repository.ID, UserID: user, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	// A shared database can hold e-mail of earlier runs that falls due now:
	// only the current request's e-mail is looked at, by its idempotency key.
	var mailer *fakeInvitationMailer
	sentFor := func(requestID string) []domain.EmailMessage {
		mailer.mu.Lock()
		defer mailer.mu.Unlock()
		var out []domain.EmailMessage
		for i, key := range mailer.keys {
			if strings.HasPrefix(key, "setting-change/"+requestID+"/") {
				out = append(out, mailer.messages[i])
			}
		}
		return out
	}
	repositoryAsk := SettingChangeRequestInput{Kind: "repository", TargetID: f.repository.ID, Setting: "visibility", Value: "public", Message: "We would like to <b>publish</b> it.\r\nThanks"}
	organizationAsk := SettingChangeRequestInput{Kind: "organization", TargetID: f.organization.ID, Setting: "repository_creation", Value: "members"}

	// Without e-mail a request is refused: it would reach no one.
	if _, err := s.RequestSettingChange(ctx, maintainer, repositoryAsk); !errors.Is(err, domain.ErrEmailUnavailable) {
		t.Fatalf("without e-mail: %v", err)
	}
	mailer = &fakeInvitationMailer{}
	if err := s.ConfigureInvitationEmail(mailer, "CXTHub <from@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}

	// Who may not ask: a non-member, one who can change it themselves, and
	// an ask for a setting or value that does not exist.
	for name, c := range map[string]struct {
		who  domain.User
		in   SettingChangeRequestInput
		want error
	}{
		"an outsider, of a repository":       {f.outsider, repositoryAsk, domain.ErrForbidden},
		"an outsider, of an organization":    {f.outsider, organizationAsk, domain.ErrForbidden},
		"a repository owner":                 {repositoryOwner, repositoryAsk, domain.ErrConflict},
		"an organization admin":              {admin, organizationAsk, domain.ErrConflict},
		"an unknown setting":                 {maintainer, SettingChangeRequestInput{Kind: "repository", TargetID: f.repository.ID, Setting: "webhook_url", Value: "https://x.test"}, domain.ErrValidation},
		"a value the setting cannot take":    {maintainer, SettingChangeRequestInput{Kind: "repository", TargetID: f.repository.ID, Setting: "visibility", Value: "internal"}, domain.ErrValidation},
		"a message that is too long":         {maintainer, SettingChangeRequestInput{Kind: "repository", TargetID: f.repository.ID, Setting: "visibility", Value: "public", Message: strings.Repeat("a", domain.SettingChangeMessageLimit+1)}, domain.ErrValidation},
		"a message with a control character": {maintainer, SettingChangeRequestInput{Kind: "repository", TargetID: f.repository.ID, Setting: "visibility", Value: "public", Message: "a\x1bb"}, domain.ErrValidation},
	} {
		if _, err := s.RequestSettingChange(ctx, c.who, c.in); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v, want %v", name, err, c.want)
		}
	}

	// Anyone may read a public repository, but only its members may ask.
	public := domain.VisibilityPublic
	open, err := s.CreateRepository(ctx, f.owner, "Open-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRepositorySettings(ctx, f.owner.ID, open.ID, RepositoryPatch{Visibility: &public}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RequestSettingChange(ctx, f.outsider, SettingChangeRequestInput{Kind: "repository", TargetID: open.ID, Setting: "visibility", Value: "private"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a reader of a public repository asked: %v", err)
	}

	// A repository maintainer asks the repository's owners: its owner member
	// and the organization's owner, who owns every repository of it.
	request, err := s.RequestSettingChange(ctx, maintainer, repositoryAsk)
	if err != nil {
		t.Fatal(err)
	}
	if request.Message != "We would like to <b>publish</b> it.\nThanks" || request.RequesterID != maintainer.ID {
		t.Fatalf("request = %+v", request)
	}
	worker := s.SettingChangeEmailWorker()
	sendAllSettingChangeEmails(t, worker)
	got := []string{}
	for _, message := range sentFor(request.ID) {
		got = append(got, message.To[0])
		if !strings.Contains(message.Text, "Maintainer (@"+maintainer.Username+")") || !strings.Contains(message.Text, "Setting: visibility") ||
			!strings.Contains(message.Text, "Requested value: public") || !strings.Contains(message.Text, request.CreatedAt.UTC().Format(time.RFC3339)) ||
			!strings.Contains(message.Text, "https://example.test/acme-") || !strings.Contains(message.Text, "<b>publish</b>") {
			t.Fatalf("text:\n%s", message.Text)
		}
		if strings.Contains(message.HTML, "<b>publish</b>") || !strings.Contains(message.HTML, "&lt;b&gt;publish&lt;/b&gt;") {
			t.Fatalf("the note is not escaped:\n%s", message.HTML)
		}
		if message.Subject != "CXTHub setting change request" {
			t.Fatal(message.Subject)
		}
	}
	slices.Sort(got)
	if want := []string{f.owner.Email, repositoryOwner.Email}; !slices.Equal(got, want) {
		t.Fatalf("told %v, want the repository's owners %v", got, want)
	}
	for _, recipient := range []string{f.owner.ID, repositoryOwner.ID} {
		if j, err := st.GetSettingChangeEmail(ctx, request.ID, recipient); err != nil || j.State != "accepted" || j.Attempts != 1 {
			t.Fatalf("e-mail to %s: %+v %v", recipient, j, err)
		}
	}
	if _, err := st.GetSettingChangeEmail(ctx, request.ID, maintainer.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the requester was told: %v", err)
	}
	if keys := slices.DeleteFunc(slices.Clone(mailer.keys), func(key string) bool { return !strings.HasPrefix(key, "setting-change/"+request.ID+"/") }); len(slices.Compact(slices.Sorted(slices.Values(keys)))) != 2 {
		t.Fatalf("idempotency keys %v", keys)
	}

	// An organization member asks its admins and owners; the address is
	// normalized as an invitation's is.
	request, err = s.RequestSettingChange(ctx, f.member, organizationAsk)
	if err != nil {
		t.Fatal(err)
	}
	sendAllSettingChangeEmails(t, worker)
	got = got[:0]
	for _, message := range sentFor(request.ID) {
		got = append(got, message.To[0])
		if !strings.Contains(message.Text, "https://example.test/"+f.organization.Slug+"?tab=policies") {
			t.Fatalf("text:\n%s", message.Text)
		}
	}
	slices.Sort(got)
	if want := []string{strings.ToLower(admin.Email), f.owner.Email}; !slices.Equal(got, want) {
		t.Fatalf("told %v, want the organization's admins and owners %v", got, want)
	}

	// The default repository role is an owner's alone: an admin may ask, and
	// only the owner is told.
	request, err = s.RequestSettingChange(ctx, admin, SettingChangeRequestInput{Kind: "organization", TargetID: f.organization.ID, Setting: "default_repository_role", Value: "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	sendAllSettingChangeEmails(t, worker)
	if told := sentFor(request.ID); len(told) != 1 || told[0].To[0] != f.owner.Email {
		t.Fatalf("told %+v, want the owner alone", told)
	}

	// A recipient who may no longer change the setting when the e-mail is
	// due is not told.
	request, err = s.RequestSettingChange(ctx, f.member, organizationAsk)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateOrganizationMember(ctx, f.owner.ID, f.organization.ID, admin.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	sendAllSettingChangeEmails(t, worker)
	if told := sentFor(request.ID); len(told) != 1 || told[0].To[0] != f.owner.Email {
		t.Fatalf("told %+v, want the owner alone", told)
	}
	if j, err := st.GetSettingChangeEmail(ctx, request.ID, admin.ID); err != nil || j.State != "cancelled" || j.Reason != "recipient_not_authorized" {
		t.Fatalf("e-mail to the former admin: %+v %v", j, err)
	}

	// A failed send is retried later.
	mailer.err = &outbound.EmailDeliveryError{Reason: "transport_failed", Retryable: true}
	request, err = s.RequestSettingChange(ctx, maintainer, repositoryAsk)
	if err != nil {
		t.Fatal(err)
	}
	sendAllSettingChangeEmails(t, worker)
	if j, err := st.GetSettingChangeEmail(ctx, request.ID, f.owner.ID); err != nil || j.State != "retrying" || j.Attempts != 1 || !j.NextAttempt.After(time.Now()) {
		t.Fatalf("after a failed send: %+v %v", j, err)
	}

	// Each request is in the organization's audit, with what was asked.
	events, err := s.ListOrganizationAudit(ctx, f.owner.ID, f.organization.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, event := range events {
		switch event.Action {
		case "repository.setting_change.requested":
			if event.ActorID != maintainer.ID || event.TargetID != f.repository.ID || event.Reason != "visibility -> public" {
				t.Fatalf("audit %+v", event)
			}
		case "organization.setting_change.requested":
			if event.TargetID != f.organization.ID || !strings.HasPrefix(event.Reason, "repository_creation -> ") && !strings.HasPrefix(event.Reason, "default_repository_role -> ") {
				t.Fatalf("audit %+v", event)
			}
		default:
			continue
		}
		seen[event.Action]++
	}
	if seen["repository.setting_change.requested"] != 2 || seen["organization.setting_change.requested"] != 3 {
		t.Fatalf("audit counts %v", seen)
	}
}

func TestSettingChangeMessageNormalization(t *testing.T) {
	for in, want := range map[string]string{"  hi  ": "hi", "a\r\nb\rc": "a\nb\nc", "": ""} {
		if got, err := domain.NormalizeSettingChangeMessage(in); err != nil || got != want {
			t.Fatalf("%q = %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"a\tb", "a‮b", strings.Repeat("é", domain.SettingChangeMessageLimit+1)} {
		if _, err := domain.NormalizeSettingChangeMessage(in); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("%q accepted", in)
		}
	}
	if _, err := domain.NormalizeSettingChangeMessage(strings.Repeat("é", domain.SettingChangeMessageLimit)); err != nil {
		t.Fatal("a note of exactly the limit was refused", err)
	}
}
