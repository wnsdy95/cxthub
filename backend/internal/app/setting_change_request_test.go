package app

import (
	"errors"
	"reflect"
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

// sendAllSettingChangeEmails runs the worker until nothing is due. A shared
// database can hold e-mail of earlier runs that falls due too.
func sendAllSettingChangeEmails(t *testing.T, worker *SettingChangeEmailWorker) {
	t.Helper()
	for range 5000 {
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
		"a repository owner":                 {repositoryOwner, repositoryAsk, domain.ErrSettingChangeAllowed},
		"an organization admin":              {admin, organizationAsk, domain.ErrSettingChangeAllowed},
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
		// Nothing the requester typed: the handle, the address, the setting
		// and value from the closed list, the time, and a link to sign in.
		if !strings.Contains(message.Text, "@"+maintainer.Username+" asked for a change in the repository "+f.repository.OwnerUsername+"/"+f.repository.Slug+".\n\nSetting: Visibility\nAsked value: public\nAsked: "+request.CreatedAt.UTC().Format("January 2, 2006, 3:04 PM UTC")) ||
			!strings.Contains(message.Text, "https://example.test/settings/requests/"+request.ID) {
			t.Fatalf("text:\n%s", message.Text)
		}
		for _, typed := range []string{"publish", "Maintainer"} {
			if strings.Contains(message.Text, typed) || strings.Contains(message.HTML, typed) {
				t.Fatalf("the e-mail carries %q:\n%s\n%s", typed, message.Text, message.HTML)
			}
		}
		if message.Subject != "Someone asked you to change a setting on CXTHub" {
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

	// The note is read in the app, by the requester and by those who may
	// change the setting; to anyone else the request does not exist.
	for _, reader := range []string{maintainer.ID, f.owner.ID, repositoryOwner.ID} {
		view, err := s.SettingChangeRequestView(ctx, reader, request.ID)
		if err != nil || view.Message != request.Message || view.RequesterUsername != maintainer.Username || view.TargetPath != "/"+f.repository.OwnerUsername+"/"+f.repository.Slug+"?tab=settings" {
			t.Fatalf("view for %s: %+v %v", reader, view, err)
		}
	}
	for _, reader := range []string{f.member.ID, admin.ID, f.outsider.ID, ""} {
		if _, err := s.SettingChangeRequestView(ctx, reader, request.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("view for %q: %v", reader, err)
		}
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
		if !strings.Contains(message.Text, "in the organization "+f.organization.Slug+".\n\nSetting: Who can create repositories\nAsked value: members") {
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

	// A requester who is no longer a member when the e-mail is due tells no one.
	request, err = s.RequestSettingChange(ctx, maintainer, SettingChangeRequestInput{Kind: "repository", TargetID: f.repository.ID, Setting: "public_role", Value: "puller"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, f.owner.ID, f.repository.ID, maintainer.ID); err != nil {
		t.Fatal(err)
	}
	sendAllSettingChangeEmails(t, worker)
	if told := sentFor(request.ID); len(told) != 0 {
		t.Fatalf("told %+v after the requester left", told)
	}
	if j, err := st.GetSettingChangeEmail(ctx, request.ID, f.owner.ID); err != nil || j.State != "cancelled" || j.Reason != "requester_not_member" {
		t.Fatalf("e-mail after the requester left: %+v %v", j, err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: f.repository.ID, UserID: maintainer.ID, Role: domain.RoleMaintainer, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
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
			if event.ActorID != maintainer.ID || event.TargetID != f.repository.ID || event.Reason != "visibility -> public" && event.Reason != "public_role -> puller" {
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
	if seen["repository.setting_change.requested"] != 3 || seen["organization.setting_change.requested"] != 3 {
		t.Fatalf("audit counts %v", seen)
	}
}

func TestSettingChangeMessageNormalization(t *testing.T) {
	for in, want := range map[string]string{
		"  hi  ": "hi", "a\r\nb\rc": "a\nb\nc", "": "",
		"a\tb": "a\tb", "👩\u200d💻": "👩\u200d💻", "می\u200cخواهم": "می\u200cخواهم", "co\u00adoperate": "co\u00adoperate",
	} {
		if got, err := domain.NormalizeSettingChangeMessage(in); err != nil || got != want {
			t.Fatalf("%q = %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"a\x1bb", "a\u202eb", "a\u2066b", "a\u200fb", strings.Repeat("é", domain.SettingChangeMessageLimit+1)} {
		if _, err := domain.NormalizeSettingChangeMessage(in); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("%q accepted", in)
		}
	}
	if _, err := domain.NormalizeSettingChangeMessage(strings.Repeat("é", domain.SettingChangeMessageLimit)); err != nil {
		t.Fatal("a note of exactly the limit was refused", err)
	}
}

func TestSettingChangeLimits(t *testing.T) {
	runSettingChangeLimits(t, store.NewFSStore(t.TempDir()))
}

// runSettingChangeLimits checks what keeps a request from becoming a way to
// mail many people: at most five recipients, owners first and oldest first;
// at most five request e-mails an hour to one person; and at most twenty
// accepted requests an hour to an organization with its repositories, which
// refused requests never use up.
func runSettingChangeLimits(t *testing.T, st settingChangeTestStore) {
	ctx := systemTestContext()
	f := makeTeamFixture(t, st)
	s := f.identity
	if err := s.ConfigureInvitationEmail(&fakeInvitationMailer{}, "CXTHub <from@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	suffix := domain.NewID("")[:10]
	var admins []domain.User
	for i := range 7 {
		admin := domain.User{ID: domain.NewID("u_"), Username: "adm" + string(rune('a'+i)) + "-" + suffix, Email: "adm" + string(rune('a'+i)) + "-" + suffix + "@example.test", Name: "Admin"}
		if err := st.UpsertUser(ctx, admin); err != nil {
			t.Fatal(err)
		}
		if err := s.UpdateOrganizationMember(ctx, f.owner.ID, f.organization.ID, admin.ID, domain.OrganizationAdmin); err != nil {
			t.Fatal(err)
		}
		admins = append(admins, admin)
		time.Sleep(2 * time.Millisecond) // a distinct membership time each
	}
	maintainer := domain.User{ID: domain.NewID("u_"), Username: "maint-" + suffix, Email: "maint-" + suffix + "@example.test", Name: "Maintainer"}
	if err := st.UpsertUser(ctx, maintainer); err != nil {
		t.Fatal(err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: f.repository.ID, UserID: maintainer.ID, Role: domain.RoleMaintainer, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	ask := func(who domain.User, kind, target string) (domain.SettingChangeRequest, error) {
		in := SettingChangeRequestInput{Kind: kind, TargetID: target, Setting: "repository_creation", Value: "members"}
		if kind == "repository" {
			in.Setting, in.Value = "visibility", "public"
		}
		return s.RequestSettingChange(ctx, who, in)
	}
	recipients := func(request domain.SettingChangeRequest) map[string]string {
		out := map[string]string{}
		for _, user := range append([]domain.User{f.owner, f.member, maintainer}, admins...) {
			if j, err := st.GetSettingChangeEmail(ctx, request.ID, user.ID); err == nil {
				out[user.ID] = j.State + "/" + j.Reason
			} else if !errors.Is(err, domain.ErrNotFound) {
				t.Fatal(err)
			}
		}
		return out
	}

	// Five recipients: the owner, then the four admins who joined first.
	request, err := ask(f.member, "organization", f.organization.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{f.owner.ID: "queued/"}
	for _, admin := range admins[:4] {
		want[admin.ID] = "queued/"
	}
	if got := recipients(request); !reflect.DeepEqual(got, want) {
		t.Fatalf("recipients %v, want the owner and the four oldest admins %v", got, want)
	}

	// Refused requests use up nothing of the organization's hour.
	for range domain.SettingChangeTargetHourly + 5 {
		if _, err := ask(f.outsider, "organization", f.organization.ID); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("an outsider asked: %v", err)
		}
	}

	// One person gets at most five request e-mails an hour: the sixth is kept,
	// cancelled with the reason, and never sent.
	for n := 2; n <= domain.SettingChangeRecipientHourly; n++ {
		if request, err = ask(f.member, "organization", f.organization.ID); err != nil {
			t.Fatal(n, err)
		}
	}
	if got := recipients(request)[f.owner.ID]; got != "queued/" {
		t.Fatalf("the fifth e-mail to the owner: %s", got)
	}
	if request, err = ask(f.member, "organization", f.organization.ID); err != nil {
		t.Fatal(err)
	}
	if got := recipients(request)[f.owner.ID]; got != "cancelled/recipient_rate_limited" {
		t.Fatalf("the sixth e-mail to the owner: %s", got)
	}

	// The organization, with its repositories, accepts twenty an hour.
	accepted := domain.SettingChangeRecipientHourly + 1
	for ; accepted < domain.SettingChangeTargetHourly; accepted++ {
		if _, err := ask(f.member, "organization", f.organization.ID); err != nil {
			t.Fatal(accepted, err)
		}
	}
	if _, err := ask(f.member, "organization", f.organization.ID); !errors.Is(err, domain.ErrSettingChangeRateLimited) {
		t.Fatalf("the 21st request to the organization: %v", err)
	}
	if _, err := ask(maintainer, "repository", f.repository.ID); !errors.Is(err, domain.ErrSettingChangeRateLimited) {
		t.Fatalf("a request to a repository of the organization past its hour: %v", err)
	}
	// Leave nothing due for a later test on the same database.
	sendAllSettingChangeEmails(t, s.SettingChangeEmailWorker())
}
