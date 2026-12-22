package app

import (
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app/emailtemplate"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// DefaultEmailContact is the contact address of the terms, which every e-mail
// names for answers.
const DefaultEmailContact = "contact@dlyks.io"

// ConfigureEmailContact sets the address e-mails name for answers. It is
// startup-only, after ConfigureInvitationEmail; without a mailer it only
// checks the address.
func (s *IdentityService) ConfigureEmailContact(address string) error {
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Address != address {
		return fmt.Errorf("CXT_CONTACT_EMAIL must be a plain e-mail address")
	}
	if s.invitationEmail == nil {
		return nil
	}
	s.invitationEmail.templates, err = emailtemplate.New(s.invitationEmail.baseURL, address)
	return err
}

// emailMessage fills a template of the design system for one recipient.
func (s *IdentityService) emailMessage(name, to string, values map[string]string) (domain.EmailMessage, error) {
	m, err := s.invitationEmail.templates.Render(name, values)
	return domain.EmailMessage{From: s.invitationEmail.from, To: []string{to}, Subject: m.Subject, Text: m.Text, HTML: m.HTML}, err
}

// emailDay and emailTime write a day and a moment as the e-mails do.
func emailDay(at time.Time) string  { return at.UTC().Format("January 2, 2006") }
func emailTime(at time.Time) string { return at.UTC().Format("January 2, 2006, 3:04 PM UTC") }

// spaceKindWords is a kind with its article: "an organization".
func spaceKindWords(kind string) string {
	if kind == string(domain.SpaceRepository) {
		return "a " + kind
	}
	return "an " + kind
}

func capitalized(word string) string {
	if word == "" {
		return ""
	}
	return strings.ToUpper(word[:1]) + word[1:]
}

// settingWords are the names the settings pages of the web app give the
// settings a request may name.
var settingWords = map[string]map[string]string{
	"repository": {
		"visibility":         "Visibility",
		"public_role":        "Default non-member role",
		"secrets_policy":     ".cxtsecrets settings",
		"settings_policy":    "Team settings (.claude/.agents/.codex) upload",
		"gh_visibility_sync": "Sync with GitHub repo visibility",
	},
	"organization": {
		"repository_creation":           "Who can create repositories",
		"default_repository_visibility": "Default visibility",
		"allow_public_repositories":     "Allow public repositories",
		"default_repository_role":       "Base repository permission",
	},
}

func settingName(kind, setting string) string {
	if words, ok := settingWords[kind][setting]; ok {
		return words
	}
	return setting
}
