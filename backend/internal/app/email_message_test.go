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
		{"last", enterprise, domain.DeletionMailLast, "", "Last notice: a deleted enterprise will be deleted for good", []string{"January 3, 2028: group will be deleted for good", "was deleted on December 17, 2026"}},
		{"by an owner", enterprise, domain.DeletionMailFinal, domain.DeletionRequested, "An enterprise was deleted for good", []string{"because an owner asked for it."}},
		{"by the operator", organization, domain.DeletionMailFinal, domain.DeletionByOperator, "An organization was deleted for good", []string{"because an owner asked us for it in an online meeting."}},
		{"after a year", organization, domain.DeletionMailFinal, domain.DeletionExpired, "An organization was deleted for good", []string{"because nobody decided about it in time."}},
		{"with its parent", repository, domain.DeletionMailFinal, domain.DeletionWithParent, "A repository was deleted for good", []string{"because what it belonged to was deleted for good."}},
	} {
		m, err := s.deletionMessage(c.deletion, c.kind, string(c.cause), ends, "owner@example.test")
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

// The e-mail about lost access opens the changes, and a group's name, which the
// identity provider chooses, is text.
func TestGroupLossMessage(t *testing.T) {
	c := domain.IdentityGroupChange{ID: "idgchg_1", GroupName: "R&D <all>", Ended: 24, CreatedAt: time.Date(2026, time.December, 22, 16, 43, 0, 0, time.UTC)}
	m, err := emailService(t).groupLossMessage(domain.Enterprise{Name: "Acme Group", Slug: "acme-group"}, c, "owner@example.test")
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
	m, err := s.deletionMessage(domain.SpaceDeletion{Kind: domain.SpaceRepository, Name: "a/b"}, domain.DeletionMailFinal, "", time.Time{}, "o@example.test")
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
