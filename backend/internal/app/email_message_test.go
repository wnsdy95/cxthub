package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func emailService(t *testing.T) *IdentityService {
	t.Helper()
	s := NewIdentityService(nil, store.NewFSStore(t.TempDir()))
	if err := s.ConfigureInvitationEmail(&fakeInvitationMailer{}, "CXTHub <from@example.test>", "http://localhost:5173/"); err != nil {
		t.Fatal(err)
	}
	return s
}

// Each case of an e-mail has all the values its template names, and the words
// of the design.
func TestEmailWords(t *testing.T) {
	s := emailService(t)
	at := time.Date(2026, time.December, 17, 16, 43, 0, 0, time.FixedZone("KST", 9*3600))
	ends := time.Date(2028, time.January, 3, 1, 0, 0, 0, time.UTC)
	repository := domain.SpaceDeletion{Kind: domain.SpaceRepository, Name: "acme/app", DeletedAt: at}
	organization := domain.SpaceDeletion{Kind: domain.SpaceOrganization, Name: "acme", DeletedAt: at}
	enterprise := domain.SpaceDeletion{Kind: domain.SpaceEnterprise, Name: "group", DeletedAt: at}
	for _, c := range []struct {
		name     string
		deletion domain.SpaceDeletion
		kind     domain.DeletionMailKind
		cause    domain.DeletionCause
		subject  string
		text     []string
	}{
		{"deleted", repository, domain.DeletionMailDeleted, "", "A repository was deleted on CXTHub", []string{"acme/app was deleted\n", "Deleted: December 17, 2026", "for good from: March 17, 2027", "itself on: January 3, 2028", "http://localhost:5173/settings/deletions"}},
		{"ready", organization, domain.DeletionMailReady, "", "You can now decide about a deleted organization", []string{"for good on January 3, 2028"}},
		{"ready, repository", repository, domain.DeletionMailReady, "", "You can now decide about a deleted repository", []string{"counts towards your storage again"}},
		{"last", enterprise, domain.DeletionMailLast, "", "Last notice: a deleted enterprise will be deleted for good", []string{"January 3, 2028: group will be deleted for good\n", "was deleted on December 17, 2026. You can still restore it until January 3, 2028, 1:00 AM UTC.\n\nAfter that, everything"}},
		{"by an owner", enterprise, domain.DeletionMailFinal, domain.DeletionRequested, "An enterprise was deleted for good", []string{"because an owner asked for it."}},
		{"by an owner or an admin", repository, domain.DeletionMailFinal, domain.DeletionRequested, "A repository was deleted for good", []string{"because an owner or an admin asked for it."}},
		{"by the operator", organization, domain.DeletionMailFinal, domain.DeletionByOperator, "An organization was deleted for good", []string{"because an owner asked us for it in an online meeting."}},
		{"after a year", organization, domain.DeletionMailFinal, domain.DeletionExpired, "An organization was deleted for good", []string{"because nobody decided about it in time."}},
		{"with its parent", repository, domain.DeletionMailFinal, domain.DeletionWithParent, "A repository was deleted for good", []string{"because what it belonged to was deleted for good."}},
	} {
		m, err := s.deletionMessage(c.deletion, c.kind, string(c.cause), ends, nil, "owner@example.test")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if m.Subject != c.subject {
			t.Errorf("%s: subject %q", c.name, m.Subject)
		}
		for _, want := range append(c.text, DefaultEmailContact) {
			if !strings.Contains(m.Text, want) {
				t.Errorf("%s lacks %q:\n%s", c.name, want, m.Text)
			}
		}
	}
	m, err := s.auditSinkSuspendedMessage(domain.Enterprise{Name: "Acme", Slug: "acme"}, "logs.example.test", "", at, "owner@example.test")
	if err != nil || !strings.Contains(m.Text, "Last error: unknown\nStopped: December 17, 2026, 7:43 AM UTC") {
		t.Errorf("the audit log: %v\n%s", err, m.Text)
	}
}

// What the e-mails about a paused plan promise: until when, who pays, and why
// a payment does not go on only when that is known.
func TestPlanEmailWords(t *testing.T) {
	s := emailService(t)
	at := time.Date(2026, time.December, 22, 16, 43, 0, 0, time.UTC)
	until := time.Date(2027, time.January, 14, 9, 0, 0, 0, time.UTC)
	deleted := domain.SpaceDeletion{Kind: domain.SpaceRepository, Name: "acme/app", DeletedAt: at}
	group := domain.SpaceDeletion{Kind: domain.SpaceEnterprise, Name: "group", DeletedAt: at}
	pause := domain.BillingPause{Kind: domain.SpaceRepository, Name: "acme/app", RestoredAt: &at}
	sub := domain.BillingSubscription{Tier: domain.BillingTierBasic, CurrentPeriodEnd: &until}
	const why = "You no longer have access to it"
	stopped := []string{"The plan of acme/app is not renewed\n", "nothing more will be charged", "It is paid for until January 14, 2027 and is not renewed after that.", "Plan: Basic\nRestored: December 22, 2026\nPaid until: January 14, 2027", "an owner of the repository can subscribe again"}
	for _, c := range []struct {
		name    string
		write   func() (domain.EmailMessage, error)
		subject string
		text    []string
		without []string
	}{
		{"deleted", func() (domain.EmailMessage, error) {
			return s.deletionMessage(deleted, domain.DeletionMailDeleted, "", until, map[string]string{"plan": "Basic", "paid_until": emailTime(until)}, "owner@example.test")
		}, "A repository was deleted on CXTHub", []string{"Its Basic plan is paused", "If you restore it before January 14, 2027, 9:00 AM UTC, the plan goes on.", "unless they have no access any more. After that time the plan does not come back", "Paid until: January 14, 2027, 9:00 AM UTC\n"}, []string{"At least one"}},
		{"deleted, a plan in it", func() (domain.EmailMessage, error) {
			return s.deletionMessage(group, domain.DeletionMailDeleted, "", until, map[string]string{"inner": "organization or repository"}, "owner@example.test")
		}, "An enterprise was deleted on CXTHub", []string{"you can restore it.\n\nAt least one organization or repository in it has a paid plan of its own.", "charged for it while the enterprise is deleted", "if you restore the enterprise before that plan's paid time ends.", "Settings > Deleted says until when.\n\nDeleted: "}, []string{"Its ", "Paid until"}},
		{"deleted, a plan of its own and one in it", func() (domain.EmailMessage, error) {
			return s.deletionMessage(group, domain.DeletionMailDeleted, "", until, map[string]string{"plan": "Enterprise", "paid_until": emailTime(until), "inner": "repository"}, "owner@example.test")
		}, "An enterprise was deleted on CXTHub", []string{"Its Enterprise plan is paused", "the payments are cancelled.\n\nAt least one repository in it has a paid plan of its own.", "Paid until: January 14, 2027, 9:00 AM UTC\n"}, nil},
		{"goes on", func() (domain.EmailMessage, error) {
			return s.billingPauseMessage(pause, sub, &until, false, "buyer@example.test")
		}, "Payments continue for a restored repository", []string{"The plan of acme/app goes on\n", "You pay for it by PayPal", "Next payment: January 14, 2027", "http://localhost:5173/settings/billing"}, []string{why}},
		{"stopped", func() (domain.EmailMessage, error) {
			return s.billingPauseMessage(pause, sub, nil, false, "buyer@example.test")
		}, "Payments stopped for a restored repository", stopped, []string{why, "http://localhost:5173/settings/billing"}},
		{"stopped without access", func() (domain.EmailMessage, error) {
			return s.billingPauseMessage(pause, sub, nil, true, "buyer@example.test")
		}, "Payments stopped for a restored repository", append([]string{why + ", so your payment does not go on."}, stopped...), nil},
	} {
		m, err := c.write()
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if m.Subject != c.subject {
			t.Errorf("%s: subject %q", c.name, m.Subject)
		}
		for _, want := range c.text {
			if !strings.Contains(m.Text, want) {
				t.Errorf("%s lacks %q:\n%s", c.name, want, m.Text)
			}
		}
		for _, not := range c.without {
			if strings.Contains(m.Text+m.HTML, not) {
				t.Errorf("%s has %q", c.name, not)
			}
		}
	}
	sub.CurrentPeriodEnd = nil
	if _, err := s.billingPauseMessage(pause, sub, nil, false, "buyer@example.test"); err == nil {
		t.Error("a date nobody knows")
	}
}

// The e-mail about lost access opens the changes, and a group's name, which the
// identity provider chooses, is text.
func TestGroupLossMessage(t *testing.T) {
	c := domain.IdentityGroupChange{ID: "idgchg_1", GroupName: "R&D <all>", Ended: 24, CreatedAt: time.Date(2026, time.December, 22, 16, 43, 0, 0, time.UTC)}
	m, err := emailService(t).groupLossMessage(domain.Enterprise{Name: "Acme Group", Slug: "acme-group"}, c, false, "owner@example.test")
	if err != nil {
		t.Fatal(err)
	}
	link := "http://localhost:5173/enterprises/acme-group?tab=settings#group-changes"
	if m.Subject != "People lost access in your enterprise" || len(m.To) != 1 || m.To[0] != "owner@example.test" {
		t.Errorf("subject %q to %v", m.Subject, m.To)
	}
	for _, want := range []string{"At least 24 people lost access\n", "in Acme Group through the group R&D <all> of", "Started: December 22, 2026, 4:43 PM UTC\nChange: idgchg_1\n", link + "\n"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("the text lacks %q:\n%s", want, m.Text)
		}
	}
	if !strings.Contains(m.HTML, `href="`+link+`"`) || !strings.Contains(m.HTML, "R&amp;D &lt;all&gt;") || strings.Contains(m.HTML, "<all>") {
		t.Errorf("the page:\n%s", m.HTML)
	}
}

// The words for a setting are those of the web app, and the default contact
// address is the one its terms show.
func TestEmailWordsAreTheWebApps(t *testing.T) {
	read := func(path string) string {
		content, err := os.ReadFile("../../../frontend/web/src/" + path)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	words := read("i18n/locales/en.ts")
	for kind, settings := range settingWords {
		for setting, name := range settings {
			if !strings.Contains(words, ": '"+name+"',") {
				t.Errorf("the web app has no words %q for %s of a %s", name, setting, kind)
			}
		}
	}
	if !strings.Contains(read("legal.ts"), "contact: '"+DefaultEmailContact+"'") {
		t.Error("the terms show another contact address")
	}
	if settingName("repository", "new_one") != "new_one" {
		t.Error("a setting without words")
	}
}

func TestEmailContact(t *testing.T) {
	s := emailService(t)
	for _, address := range []string{"", "nobody", "Us <us@example.test>", "us@example.test\r\n"} {
		if s.ConfigureEmailContact(address) == nil {
			t.Errorf("took %q", address)
		}
	}
	if err := s.ConfigureEmailContact("us@example.test"); err != nil {
		t.Fatal(err)
	}
	m, err := s.deletionMessage(domain.SpaceDeletion{Kind: domain.SpaceRepository, Name: "a/b"}, domain.DeletionMailFinal, "", time.Time{}, nil, "o@example.test")
	if err != nil || !strings.Contains(m.Text, "Write to us@example.test.") || strings.Contains(m.HTML, DefaultEmailContact) {
		t.Fatal(err, m.Text)
	}
}

// An invitation whose inviter's account is gone names nobody.
func TestInvitationWithoutInviter(t *testing.T) {
	st := store.NewFSStore(t.TempDir())
	f := makeTeamFixture(t, st)
	ctx := systemTestContext()
	if err := f.identity.ConfigureInvitationEmail(&fakeInvitationMailer{}, "from@example.test", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	i, err := f.identity.CreateCollaborationInvitation(ctx, f.owner.ID, "organization", f.organization.ID, f.outsider.Email, domain.OrganizationAdmin, 7)
	if err != nil {
		t.Fatal(err)
	}
	invite := i.CollaborationInvite
	invite.ID, invite.CreatedBy = domain.NewID("ci_"), domain.NewID("usr_")
	if err := f.identity.enqueueInvitationEmail(ctx, invite); err != nil {
		t.Fatal(err)
	}
	job, err := st.GetInvitationEmail(ctx, invite.ID)
	if err != nil || !strings.Contains(job.Message.Text, "\nYou are invited to ") || strings.Contains(job.Message.Text, "invited you") || !strings.Contains(job.Message.Text, "Invited as: Admin\n") {
		t.Fatal(err, job.Message.Text)
	}
}

// What the e-mails about GitHub teams say: how to leave, why the teams cannot
// be read and when access ends.
func TestGitHubTeamEmailWords(t *testing.T) {
	s := emailService(t)
	lost := time.Date(2026, time.December, 22, 16, 43, 0, 0, time.UTC)
	organization := domain.Organization{ID: "org_1", Name: "Acme <Labs>"}
	enterprise := domain.Enterprise{Name: "Acme Group", Slug: "acme-group"}
	unreadable := func(reason string) (domain.EmailMessage, error) {
		return s.githubTeamsLostMessage(enterprise, organization, domain.GitHubGroupSource{LostAt: &lost, LostReason: reason}, false, "owner@example.test")
	}
	ended := func(cause domain.IdentityGroupCause, provisioned bool) func() (domain.EmailMessage, error) {
		return func() (domain.EmailMessage, error) {
			c := domain.IdentityGroupChange{ID: "idgchg_1", Source: domain.IdentityGroupGitHub, Cause: cause, GroupName: "Platform", Ended: 24, CreatedAt: lost}
			return s.groupLossMessage(enterprise, c, provisioned, "owner@example.test")
		}
	}
	for _, c := range []struct {
		name    string
		write   func() (domain.EmailMessage, error)
		subject string
		text    []string
	}{
		{"joined", func() (domain.EmailMessage, error) {
			return s.githubTeamJoinedMessage(organization, "R&D", "person@example.test")
		}, "You are now a member of an organization", []string{"You are now a member of Acme <Labs>\n", "is in the GitHub team R&D, and", "http://localhost:5173/settings/organizations\n", "Leave this organization:\nhttp://localhost:5173/settings/organizations?leave=org_1\n"}},
		{"removed", func() (domain.EmailMessage, error) { return unreadable("removed") }, "GitHub teams cannot be read",
			[]string{"Install it again and connect. Nobody has lost access yet.", "give ends. " + githubComebackText(false) + "\n", "Since: December 22, 2026, 4:43 PM UTC\nAccess ends: December 29, 2026, 4:43 PM UTC\n", "http://localhost:5173/connect/github\n", "http://localhost:5173/enterprises/acme-group?tab=settings#group-changes\n", "owner or admin of Acme Group."}},
		{"removed, with an identity provider", func() (domain.EmailMessage, error) {
			return s.githubTeamsLostMessage(enterprise, organization, domain.GitHubGroupSource{LostAt: &lost, LostReason: "removed"}, true, "owner@example.test")
		}, "GitHub teams cannot be read", []string{"give ends. When we can read the teams again, it comes back by itself only for the people your identity provider has named. An enterprise owner can undo the change within 30 days, which brings back the others too.\n"}},
		{"lost", ended(domain.IdentityGroupMembersChanged, false), "People lost access in your enterprise",
			[]string{"in Acme Group through the GitHub team Platform, and a change ended it.", "GitHub team: Platform\nPeople: at least 24\n"}},
		{"lost, the team could not be read", ended(domain.IdentityGroupSourceLost, false), "People lost access in your enterprise",
			[]string{"in Acme Group through the GitHub team Platform. We could not read that team for seven days, so the access it gave ended.\n", "\n" + githubComebackText(false) + "\n", "GitHub team: Platform\nPeople: at least 24\n", "Open GitHub connections:\nhttp://localhost:5173/connect/github\n", "Review the change:\nhttp://localhost:5173/enterprises/acme-group?tab=settings#group-changes\n"}},
		{"lost, the team could not be read, with an identity provider", ended(domain.IdentityGroupSourceLost, true), "People lost access in your enterprise", []string{"\n" + githubComebackText(true) + "\n"}},
	} {
		m, err := c.write()
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if m.Subject != c.subject {
			t.Errorf("%s: subject %q", c.name, m.Subject)
		}
		for _, want := range c.text {
			if !strings.Contains(m.Text, want) {
				t.Errorf("%s lacks %q:\n%s", c.name, want, m.Text)
			}
		}
		if strings.Contains(m.HTML, "<Labs>") {
			t.Errorf("%s: a name is not escaped", c.name)
		}
	}
	for _, reason := range []string{"disconnected", "suspended", "removed", "refused", "unreachable"} {
		if githubLossText[reason] == "" {
			t.Errorf("nothing says what %s means", reason)
		}
		if _, err := unreadable(reason); err != nil {
			t.Errorf("%s: %v", reason, err)
		}
	}
}
