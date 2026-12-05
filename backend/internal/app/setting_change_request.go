package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// SettingChangeRequestInput is what a requester asks: one setting of one
// repository or organization, the value they want, and an optional note.
type SettingChangeRequestInput struct {
	Kind     string
	TargetID string
	Setting  string
	Value    string
	Message  string
}

// settingChangeTarget is what the e-mail names: the target's display name, its
// address on the web, and the people who may change the setting.
type settingChangeTarget struct {
	name, path string
	recipients []domain.User
}

// RequestSettingChange records that requester asks the people who may change a
// setting to change it, and queues one e-mail to each of them, in one
// transaction. Only a member of the target who may not change the setting may
// ask. The answer never names a recipient: who manages a target, and their
// addresses, stay unknown to the requester.
func (s *IdentityService) RequestSettingChange(ctx context.Context, requester domain.User, in SettingChangeRequestInput) (domain.SettingChangeRequest, error) {
	if s.invitationEmail == nil {
		return domain.SettingChangeRequest{}, domain.ErrEmailUnavailable
	}
	queue, ok := s.repositories.(outbound.SettingChangeRequestStore)
	if !ok {
		return domain.SettingChangeRequest{}, domain.ErrEmailUnavailable
	}
	message, err := domain.NormalizeSettingChangeMessage(in.Message)
	if err != nil {
		return domain.SettingChangeRequest{}, fmt.Errorf("%w: the message is too long or holds control characters", domain.ErrValidation)
	}
	if !domain.ValidSettingChange(in.Kind, in.Setting, in.Value) {
		return domain.SettingChangeRequest{}, fmt.Errorf("%w: unknown setting or value", domain.ErrValidation)
	}
	request := domain.SettingChangeRequest{
		ID: domain.NewID("scr_"), Kind: in.Kind, TargetID: in.TargetID, RequesterID: requester.ID,
		Setting: in.Setting, Value: in.Value, Message: message, CreatedAt: time.Now().UTC(),
	}
	if err := domain.ValidateSettingChangeRequest(request); err != nil {
		return domain.SettingChangeRequest{}, err
	}
	return identityResult(ctx, s, func(ctx context.Context) (domain.SettingChangeRequest, error) {
		target, err := s.settingChangeTarget(ctx, requester.ID, request)
		if err != nil {
			return domain.SettingChangeRequest{}, err
		}
		if err := queue.PutSettingChangeRequest(ctx, request); err != nil {
			return domain.SettingChangeRequest{}, err
		}
		for _, recipient := range target.recipients {
			address, err := domain.NormalizeInvitationEmail(recipient.Email)
			if err != nil {
				continue
			}
			email := domain.SettingChangeEmail{
				RequestID: request.ID, RecipientID: recipient.ID, State: "queued", NextAttempt: request.CreatedAt,
				Message: s.settingChangeMessage(requester, request, target, address),
			}
			if err := queue.PutSettingChangeEmail(ctx, email); err != nil {
				return domain.SettingChangeRequest{}, err
			}
		}
		return request, s.settingChangeAudit(ctx, request)
	})
}

// settingChangeTarget checks that the requester may ask and finds who is told.
func (s *IdentityService) settingChangeTarget(ctx context.Context, requesterID string, request domain.SettingChangeRequest) (settingChangeTarget, error) {
	var target settingChangeTarget
	var candidates []string
	switch request.Kind {
	case "repository":
		role, ok := s.RoleOf(ctx, request.TargetID, requesterID)
		if !ok {
			return target, domain.ErrForbidden
		}
		if role == domain.RoleOwner {
			return target, fmt.Errorf("%w: you can change this setting yourself", domain.ErrConflict)
		}
		repository, err := s.repositories.GetRepository(ctx, request.TargetID)
		if err != nil {
			return target, err
		}
		target.name = repository.OwnerUsername + "/" + repository.Slug
		target.path = "/" + url.PathEscape(repository.OwnerUsername) + "/" + url.PathEscape(repository.Slug) + "?tab=settings"
		members, err := s.repositories.ListMembers(ctx, request.TargetID)
		if err != nil {
			return target, err
		}
		for _, member := range members {
			if member.Role == domain.RoleOwner {
				candidates = append(candidates, member.UserID)
			}
		}
		if organization, ok := s.repositoryOrganizationID(ctx, repository); ok {
			members, err := s.organization.ListOrganizationMembers(ctx, organization)
			if err != nil {
				return target, err
			}
			for _, member := range members {
				if member.Role == domain.OrganizationOwner {
					candidates = append(candidates, member.UserID)
				}
			}
		}
		// Whoever is told may change the setting today, by the same check the
		// settings page makes.
		candidates = slices.DeleteFunc(candidates, func(id string) bool { return !s.IsOwner(ctx, request.TargetID, id) })
	case "organization":
		if s.organization == nil {
			return target, domain.ErrForbidden
		}
		role, ok := s.OrganizationRoleOf(ctx, request.TargetID, requesterID)
		if !ok {
			return target, domain.ErrForbidden
		}
		needed := domain.SettingChangeRole(request.Setting)
		if role.AtLeast(needed) {
			return target, fmt.Errorf("%w: you can change this setting yourself", domain.ErrConflict)
		}
		organization, err := s.organization.GetOrganization(ctx, request.TargetID)
		if err != nil {
			return target, err
		}
		target.name = organization.Name
		target.path = "/" + url.PathEscape(organization.Slug) + "?tab=policies"
		members, err := s.organization.ListOrganizationMembers(ctx, request.TargetID)
		if err != nil {
			return target, err
		}
		for _, member := range members {
			if member.Role.AtLeast(needed) {
				candidates = append(candidates, member.UserID)
			}
		}
	default:
		return target, domain.ErrValidation
	}
	slices.Sort(candidates)
	for _, id := range slices.Compact(candidates) {
		if id == requesterID {
			continue
		}
		user, err := s.repositories.GetUser(ctx, id)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return target, err
		}
		target.recipients = append(target.recipients, user)
	}
	if len(target.recipients) == 0 {
		return target, fmt.Errorf("%w: no one who may change this setting can be reached", domain.ErrConflict)
	}
	return target, nil
}

func (s *IdentityService) repositoryOrganizationID(ctx context.Context, repository domain.Repository) (string, bool) {
	if s.organization == nil || repository.OwnerNamespaceID == "" {
		return "", false
	}
	namespace, err := s.organization.GetNamespace(ctx, repository.OwnerNamespaceID)
	if err != nil || namespace.Kind != domain.NamespaceOrganization {
		return "", false
	}
	return namespace.OrganizationID, true
}

// settingChangeMessage writes the e-mail. Names and the note are the
// requester's own text: HTML is escaped, and the subject is fixed.
func (s *IdentityService) settingChangeMessage(requester domain.User, request domain.SettingChangeRequest, target settingChangeTarget, to string) domain.EmailMessage {
	who := requester.Name
	if requester.Username != "" {
		who = fmt.Sprintf("%s (@%s)", requester.Name, requester.Username)
	}
	when := request.CreatedAt.UTC().Format(time.RFC3339)
	link := s.invitationEmail.baseURL + target.path
	kind := "repository"
	if request.Kind == "organization" {
		kind = "organization"
	}
	text := fmt.Sprintf("%s asked to change a setting of the %s %s on CXTHub.\n\nSetting: %s\nRequested value: %s\nAsked at: %s\n", who, kind, target.name, request.Setting, request.Value, when)
	body := fmt.Sprintf(`<h1>CXTHub setting change request</h1><p><strong>%s</strong> asked to change a setting of the %s <strong>%s</strong>.</p><ul><li>Setting: <code>%s</code></li><li>Requested value: <code>%s</code></li><li>Asked at: %s</li></ul>`,
		html.EscapeString(who), kind, html.EscapeString(target.name), html.EscapeString(request.Setting), html.EscapeString(request.Value), when)
	if request.Message != "" {
		text += "\nTheir message:\n" + request.Message + "\n"
		body += `<p>Their message:</p><blockquote style="white-space:pre-wrap">` + html.EscapeString(request.Message) + `</blockquote>`
	}
	text += fmt.Sprintf("\nOpen the settings: %s\n\nYou receive this because you may change this setting. Nothing changes unless you change it.", link)
	body += fmt.Sprintf(`<p><a href="%s">Open the settings</a></p><p>You receive this because you may change this setting. Nothing changes unless you change it.</p>`, html.EscapeString(link))
	return domain.EmailMessage{From: s.invitationEmail.from, To: []string{to}, Subject: "CXTHub setting change request", Text: strings.TrimSpace(text), HTML: body}
}

// settingChangeAudit records the request where the target's audit is kept:
// the organization's audit for an organization and for its repositories. A
// personal repository has no audit of its own; its request row is the record.
func (s *IdentityService) settingChangeAudit(ctx context.Context, request domain.SettingChangeRequest) error {
	reason := request.Setting + " -> " + request.Value
	switch request.Kind {
	case "organization":
		return s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, request.TargetID, request.RequesterID, "organization.setting_change.requested", "organization", request.TargetID, reason, request.CreatedAt))
	default:
		repository, err := s.repositories.GetRepository(ctx, request.TargetID)
		if err != nil {
			return err
		}
		organization, ok := s.repositoryOrganizationID(ctx, repository)
		if !ok {
			return nil
		}
		return s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, organization, request.RequesterID, "repository.setting_change.requested", "repository", request.TargetID, reason, request.CreatedAt))
	}
}
