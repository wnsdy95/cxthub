package domain

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ErrEmailUnavailable is answered when the server sends no e-mail: a request
// that exists only to reach people by e-mail is then refused, not kept unsent.
var ErrEmailUnavailable = errors.New("this server does not send e-mail")

var (
	// ErrSettingChangeAllowed: the requester may change the setting themselves.
	ErrSettingChangeAllowed = errors.New("you can change this setting yourself")
	// ErrSettingChangeNoRecipient: no one who may change the setting can be told.
	ErrSettingChangeNoRecipient = errors.New("no one who may change this setting can be reached")
	// ErrSettingChangeRateLimited: the target, or its organization, was asked
	// too often in the last hour.
	ErrSettingChangeRateLimited = errors.New("this was asked too often; try again later")
)

const (
	// SettingChangeMessageLimit is the most characters a requester's note may hold.
	SettingChangeMessageLimit = 500
	// SettingChangeRecipientLimit is the most people one request tells.
	SettingChangeRecipientLimit = 5
	// SettingChangeRecipientHourly is the most request e-mails one person is
	// sent in an hour, across every request; past it an e-mail is not sent.
	SettingChangeRecipientHourly = 5
	// SettingChangeTargetHourly is the most requests a repository, or an
	// organization with its repositories, accepts in an hour.
	SettingChangeTargetHourly = 20
	// SettingChangeWindow is the window of the hourly limits.
	SettingChangeWindow = time.Hour
)

// SettingChangeRequest is one ask, by a person who may not change a setting of
// a repository or an organization, that the people who may change it do so.
// It changes nothing by itself: it is the record of who asked what, and when.
type SettingChangeRequest struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"` // "repository" or "organization"
	TargetID    string `json:"target_id"`
	RequesterID string `json:"requester_id"`
	// OrganizationID is the organization of the target: the organization
	// itself, or the organization of an organization repository; empty for a
	// personal repository. Requests are limited per organization too.
	OrganizationID string    `json:"organization_id,omitempty"`
	Setting        string    `json:"setting"`
	Value          string    `json:"value"`
	Message        string    `json:"message,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// settingChangeValues lists, per kind, the settings a request may name and
// the values each may ask for. Only settings with a closed set of values are
// listed, so a request never carries free text but the requester's note.
var settingChangeValues = map[string]map[string][]string{
	"repository": {
		"visibility":         {"private", "public"},
		"public_role":        {"viewer", "puller"},
		"secrets_policy":     {"members", "owner"},
		"settings_policy":    {"members", "owner"},
		"gh_visibility_sync": {"on", "off"},
	},
	"organization": {
		"repository_creation":           {"admins", "members"},
		"default_repository_visibility": {"private", "public"},
		"allow_public_repositories":     {"true", "false"},
		"default_repository_role":       {"none", "viewer", "puller", "member", "maintainer", "owner"},
	},
}

// SettingChangeRole is the organization role that may change an organization
// setting: the default repository role is an owner's alone, the others are
// an admin's too.
func SettingChangeRole(setting string) OrganizationRole {
	if setting == "default_repository_role" {
		return OrganizationOwner
	}
	return OrganizationAdmin
}

func ValidateSettingChangeRequestID(id string) error { return validatePrefixedHexID(id, "scr_", 32) }

// NormalizeSettingChangeMessage trims a requester's note and folds its line
// breaks to "\n". It keeps tabs and the joiners and soft hyphen that ordinary
// text needs (U+200C, U+200D, U+00AD), and refuses other control characters,
// the characters that reorder text (bidirectional controls), and a note longer
// than SettingChangeMessageLimit characters.
func NormalizeSettingChangeMessage(message string) (string, error) {
	message = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(message, "\r\n", "\n"), "\r", "\n"))
	if !utf8.ValidString(message) || utf8.RuneCountInString(message) > SettingChangeMessageLimit {
		return "", ErrValidation
	}
	for _, r := range message {
		switch {
		case r == '\n' || r == '\t':
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return "", ErrValidation
		}
	}
	return message, nil
}

// ValidSettingChange says whether a kind of target has the setting and the
// setting may take the value.
func ValidSettingChange(kind, setting, value string) bool {
	return slices.Contains(settingChangeValues[kind][setting], value)
}

func ValidateSettingChangeRequest(r SettingChangeRequest) error {
	if ValidateSettingChangeRequestID(r.ID) != nil || ValidateExternalID(r.RequesterID) != nil || r.CreatedAt.IsZero() {
		return ErrValidation
	}
	switch r.Kind {
	case "repository":
		if ValidateRepositoryID(r.TargetID) != nil || (r.OrganizationID != "" && ValidateOrganizationID(r.OrganizationID) != nil) {
			return ErrValidation
		}
	case "organization":
		if ValidateOrganizationID(r.TargetID) != nil || r.OrganizationID != r.TargetID {
			return ErrValidation
		}
	default:
		return ErrValidation
	}
	if !ValidSettingChange(r.Kind, r.Setting, r.Value) {
		return ErrValidation
	}
	if message, err := NormalizeSettingChangeMessage(r.Message); err != nil || message != r.Message {
		return ErrValidation
	}
	return nil
}

// SettingChangeEmail is the e-mail that tells one recipient of a request about
// it. Its message is frozen when the request is made: retrying never changes
// what was written or to whom. Its states are those of InvitationEmail.
type SettingChangeEmail struct {
	RequestID    string       `json:"request_id"`
	RecipientID  string       `json:"recipient_id"`
	Message      EmailMessage `json:"message"`
	State        string       `json:"state"`
	Reason       string       `json:"reason,omitempty"`
	ProviderID   string       `json:"provider_id,omitempty"`
	Attempts     int          `json:"attempts"`
	FirstAttempt time.Time    `json:"first_attempt,omitempty"`
	NextAttempt  time.Time    `json:"next_attempt"`
}

func (j SettingChangeEmail) Ready(now time.Time) bool {
	return (j.State == "queued" || j.State == "retrying" || j.State == "sending") && !j.NextAttempt.After(now)
}

func ValidateSettingChangeEmail(j SettingChangeEmail) error {
	if ValidateSettingChangeRequestID(j.RequestID) != nil || ValidateExternalID(j.RecipientID) != nil {
		return ErrValidation
	}
	if j.Attempts < 0 || j.NextAttempt.IsZero() || len(j.Message.To) != 1 || j.Message.From == "" || j.Message.Text == "" || j.Message.Subject == "" {
		return ErrValidation
	}
	if email, err := NormalizeInvitationEmail(j.Message.To[0]); err != nil || email != j.Message.To[0] {
		return ErrValidation
	}
	if (j.Attempts == 0) != j.FirstAttempt.IsZero() {
		return ErrValidation
	}
	switch j.State {
	case "queued":
		if j.Attempts != 0 {
			return ErrValidation
		}
	case "sending", "retrying", "attention":
		if j.Attempts == 0 {
			return ErrValidation
		}
	case "accepted":
		if j.Attempts == 0 || j.ProviderID == "" {
			return ErrValidation
		}
	case "cancelled":
	default:
		return ErrValidation
	}
	return nil
}
