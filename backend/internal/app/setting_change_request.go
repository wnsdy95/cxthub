package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"slices"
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

// SettingChangeRequestView is a request as a person who may answer it, or the
// person who made it, reads it in the app. The note is shown only here, to a
// signed-in reader, never in the e-mail.
type SettingChangeRequestView struct {
	ID                string    `json:"id"`
	Kind              string    `json:"kind"`
	TargetID          string    `json:"target_id"`
	TargetName        string    `json:"target_name"`
	TargetPath        string    `json:"target_path"`
	Setting           string    `json:"setting"`
	Value             string    `json:"value"`
	Message           string    `json:"message,omitempty"`
	RequesterUsername string    `json:"requester_username"`
	CreatedAt         time.Time `json:"created_at"`
}

// settingChangeTarget is what a request is about, as the e-mail and the app
// name it: its address (owner/slug or the organization's slug, never a
// display name) and the path of its settings.
type settingChangeTarget struct {
	name, path, organizationID string
}

// settingChangeCandidate is someone who may change the setting, with how long
// they have held the role that lets them.
type settingChangeCandidate struct {
	id    string
	owner bool
	since time.Time
}

// RequestSettingChange records that requester asks the people who may change a
// setting to change it, and queues one e-mail to each of at most
// SettingChangeRecipientLimit of them, in one transaction. Only a member of the
// target who may not change the setting may ask, and a target (with its
// organization) takes at most SettingChangeTargetHourly requests an hour,
// counted from the requests it accepted. The answer never names a recipient.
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
	if in.Kind == "organization" {
		request.OrganizationID = in.TargetID
	}
	if err := domain.ValidateSettingChangeRequest(request); err != nil {
		return domain.SettingChangeRequest{}, err
	}
	return identityResult(ctx, s, func(ctx context.Context) (domain.SettingChangeRequest, error) {
		member, err := s.settingChangeMember(ctx, request, requester.ID)
		if err != nil {
			return domain.SettingChangeRequest{}, err
		}
		if !member {
			return domain.SettingChangeRequest{}, domain.ErrForbidden
		}
		if may, err := s.mayChangeSetting(ctx, request, requester.ID); err != nil {
			return domain.SettingChangeRequest{}, err
		} else if may {
			return domain.SettingChangeRequest{}, domain.ErrSettingChangeAllowed
		}
		target, err := s.settingChangeTarget(ctx, request)
		if err != nil {
			return domain.SettingChangeRequest{}, err
		}
		request.OrganizationID = target.organizationID
		// Only requests that passed the checks above count: a refused one
		// never uses up a target's hour.
		since := request.CreatedAt.Add(-domain.SettingChangeWindow)
		counts := [][2]string{{request.Kind, request.TargetID}}
		if request.OrganizationID != "" && request.Kind != "organization" {
			counts = append(counts, [2]string{"", request.OrganizationID})
		} else if request.Kind == "organization" {
			counts = [][2]string{{"", request.OrganizationID}}
		}
		for _, count := range counts {
			n, err := queue.CountSettingChangeRequests(ctx, count[0], count[1], since)
			if err != nil {
				return domain.SettingChangeRequest{}, err
			}
			if n >= domain.SettingChangeTargetHourly {
				return domain.SettingChangeRequest{}, domain.ErrSettingChangeRateLimited
			}
		}
		recipients, err := s.settingChangeRecipients(ctx, request)
		if err != nil {
			return domain.SettingChangeRequest{}, err
		}
		if len(recipients) == 0 {
			return domain.SettingChangeRequest{}, domain.ErrSettingChangeNoRecipient
		}
		if err := queue.PutSettingChangeRequest(ctx, request); err != nil {
			return domain.SettingChangeRequest{}, err
		}
		for _, recipient := range recipients {
			email := domain.SettingChangeEmail{
				RequestID: request.ID, RecipientID: recipient.ID,
				EmailDelivery: domain.EmailDelivery{State: "queued", NextAttempt: request.CreatedAt},
				Message:       s.settingChangeMessage(requester, request, target, recipient.Email),
			}
			sent, err := queue.CountSettingChangeEmailsTo(ctx, recipient.ID, since)
			if err != nil {
				return domain.SettingChangeRequest{}, err
			}
			if sent >= domain.SettingChangeRecipientHourly {
				// Kept, with the reason, but never sent.
				email.State, email.Reason = "cancelled", "recipient_rate_limited"
			}
			if err := queue.PutSettingChangeEmail(ctx, email); err != nil {
				return domain.SettingChangeRequest{}, err
			}
		}
		return request, s.settingChangeAudit(ctx, request)
	})
}

// settingChangeMember says whether a person is a member of the request's
// target: holds a role on the repository, or belongs to the organization. A
// lookup that fails for another reason than "no such role" is an error.
func (s *IdentityService) settingChangeMember(ctx context.Context, request domain.SettingChangeRequest, userID string) (bool, error) {
	if request.Kind == "organization" {
		_, ok, err := s.settingChangeOrganizationRole(ctx, request.TargetID, userID)
		return ok, err
	}
	_, ok, err := s.settingChangeRepositoryRole(ctx, request.TargetID, userID)
	return ok, err
}

// mayChangeSetting says whether a person may change the requested setting now,
// by the same rules as the settings page.
func (s *IdentityService) mayChangeSetting(ctx context.Context, request domain.SettingChangeRequest, userID string) (bool, error) {
	if request.Kind == "organization" {
		role, ok, err := s.settingChangeOrganizationRole(ctx, request.TargetID, userID)
		return ok && role.AtLeast(domain.SettingChangeRole(request.Setting)), err
	}
	role, ok, err := s.settingChangeRepositoryRole(ctx, request.TargetID, userID)
	return ok && role == domain.RoleOwner, err
}

func (s *IdentityService) settingChangeOrganizationRole(ctx context.Context, organizationID, userID string) (domain.OrganizationRole, bool, error) {
	if s.organization == nil || userID == "" {
		return "", false, nil
	}
	member, err := s.organization.GetOrganizationMembership(ctx, organizationID, userID)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrForbidden) || errors.Is(err, domain.ErrValidation) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return member.Role, domain.ValidOrganizationRole(member.Role), nil
}

func (s *IdentityService) settingChangeRepositoryRole(ctx context.Context, repositoryID, userID string) (domain.MemberRole, bool, error) {
	if userID == "" {
		return "", false, nil
	}
	repository, err := s.repositories.GetRepository(ctx, repositoryID)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrValidation) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	role, ok, err := repositoryRoleFor(ctx, s.repositories, repository, userID)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrForbidden) {
		return "", false, nil
	}
	return role, ok, err
}

// settingChangeTarget names the request's target by its address.
func (s *IdentityService) settingChangeTarget(ctx context.Context, request domain.SettingChangeRequest) (settingChangeTarget, error) {
	if request.Kind == "organization" {
		organization, err := s.organization.GetOrganization(ctx, request.TargetID)
		if err != nil {
			return settingChangeTarget{}, err
		}
		return settingChangeTarget{name: organization.Slug, path: "/" + url.PathEscape(organization.Slug) + "?tab=policies", organizationID: organization.ID}, nil
	}
	repository, err := s.repositories.GetRepository(ctx, request.TargetID)
	if err != nil {
		return settingChangeTarget{}, err
	}
	organization, _ := s.repositoryOrganizationID(ctx, repository)
	return settingChangeTarget{
		name:           repository.OwnerUsername + "/" + repository.Slug,
		path:           "/" + url.PathEscape(repository.OwnerUsername) + "/" + url.PathEscape(repository.Slug) + "?tab=settings",
		organizationID: organization,
	}, nil
}

// settingChangeRecipients finds who is told: the people who may change the
// setting, but not the requester, owners first, then admins, each oldest
// member first, at most SettingChangeRecipientLimit of them, and only those
// with an address that can receive e-mail.
func (s *IdentityService) settingChangeRecipients(ctx context.Context, request domain.SettingChangeRequest) ([]domain.User, error) {
	var candidates []settingChangeCandidate
	switch request.Kind {
	case "organization":
		needed := domain.SettingChangeRole(request.Setting)
		members, err := s.organization.ListOrganizationMembers(ctx, request.TargetID)
		if err != nil {
			return nil, err
		}
		for _, member := range members {
			if member.Role.AtLeast(needed) {
				candidates = append(candidates, settingChangeCandidate{member.UserID, member.Role == domain.OrganizationOwner, member.CreatedAt})
			}
		}
	default:
		members, err := s.repositories.ListMembers(ctx, request.TargetID)
		if err != nil {
			return nil, err
		}
		for _, member := range members {
			if member.Role == domain.RoleOwner {
				candidates = append(candidates, settingChangeCandidate{member.UserID, true, member.CreatedAt})
			}
		}
		if request.OrganizationID != "" {
			members, err := s.organization.ListOrganizationMembers(ctx, request.OrganizationID)
			if err != nil {
				return nil, err
			}
			for _, member := range members {
				if member.Role == domain.OrganizationOwner {
					candidates = append(candidates, settingChangeCandidate{member.UserID, true, member.CreatedAt})
				}
			}
		}
	}
	slices.SortStableFunc(candidates, func(a, b settingChangeCandidate) int {
		if a.owner != b.owner {
			if a.owner {
				return -1
			}
			return 1
		}
		if c := a.since.Compare(b.since); c != 0 {
			return c
		}
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})
	var recipients []domain.User
	seen := map[string]bool{request.RequesterID: true}
	for _, candidate := range candidates {
		if len(recipients) == domain.SettingChangeRecipientLimit {
			break
		}
		if seen[candidate.id] {
			continue
		}
		seen[candidate.id] = true
		// Whoever is told may change the setting today, by the settings page's rule.
		if may, err := s.mayChangeSetting(ctx, request, candidate.id); err != nil {
			return nil, err
		} else if !may {
			continue
		}
		user, err := s.repositories.GetUser(ctx, candidate.id)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		address, err := domain.NormalizeInvitationEmail(user.Email)
		if err != nil {
			continue
		}
		user.Email = address
		recipients = append(recipients, user)
	}
	return recipients, nil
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

// settingChangeMessage writes the e-mail. It carries nothing the requester
// typed: the requester is named by their handle, the target by its address,
// the setting and value come from a closed list, and the note is read in the
// app after signing in. The subject is fixed.
func (s *IdentityService) settingChangeMessage(requester domain.User, request domain.SettingChangeRequest, target settingChangeTarget, to string) domain.EmailMessage {
	who := "@" + requester.Username
	when := request.CreatedAt.UTC().Format(time.RFC3339)
	link := s.invitationEmail.baseURL + "/settings/requests/" + request.ID
	text := fmt.Sprintf("%s asked to change the setting %s of the %s %s to %s, at %s.\n\nSign in to CXTHub to read the request: %s\n\nYou receive this because you may change this setting. Nothing changes unless you change it.",
		who, request.Setting, request.Kind, target.name, request.Value, when, link)
	body := fmt.Sprintf(`<h1>CXTHub setting change request</h1><p>%s asked to change the setting <code>%s</code> of the %s <strong>%s</strong> to <code>%s</code>, at %s.</p><p><a href="%s">Sign in to read the request</a></p><p>You receive this because you may change this setting. Nothing changes unless you change it.</p>`,
		html.EscapeString(who), html.EscapeString(request.Setting), request.Kind, html.EscapeString(target.name), html.EscapeString(request.Value), when, html.EscapeString(link))
	return domain.EmailMessage{From: s.invitationEmail.from, To: []string{to}, Subject: "CXTHub setting change request", Text: text, HTML: body}
}

// SettingChangeRequestView answers a request to the person who made it and to
// anyone who may change its setting now; to anyone else it does not exist.
func (s *IdentityService) SettingChangeRequestView(ctx context.Context, viewerID, id string) (SettingChangeRequestView, error) {
	queue, ok := s.repositories.(outbound.SettingChangeRequestStore)
	if !ok || domain.ValidateSettingChangeRequestID(id) != nil {
		return SettingChangeRequestView{}, domain.ErrNotFound
	}
	request, err := queue.GetSettingChangeRequest(ctx, id)
	if err != nil {
		return SettingChangeRequestView{}, err
	}
	if request.RequesterID != viewerID {
		may, err := s.mayChangeSetting(ctx, request, viewerID)
		if err != nil {
			return SettingChangeRequestView{}, err
		}
		if !may {
			return SettingChangeRequestView{}, domain.ErrNotFound
		}
	}
	target, err := s.settingChangeTarget(ctx, request)
	if err != nil {
		return SettingChangeRequestView{}, err
	}
	requester, err := s.repositories.GetUser(ctx, request.RequesterID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return SettingChangeRequestView{}, err
	}
	return SettingChangeRequestView{
		ID: request.ID, Kind: request.Kind, TargetID: request.TargetID, TargetName: target.name, TargetPath: target.path,
		Setting: request.Setting, Value: request.Value, Message: request.Message, RequesterUsername: requester.Username, CreatedAt: request.CreatedAt,
	}, nil
}

// settingChangeAudit records the request where the target's audit is kept:
// the organization's audit for an organization and for its repositories. A
// personal repository has no audit of its own; its request row is the record.
func (s *IdentityService) settingChangeAudit(ctx context.Context, request domain.SettingChangeRequest) error {
	if request.OrganizationID == "" {
		return nil
	}
	reason := request.Setting + " -> " + request.Value
	action, targetType := "repository.setting_change.requested", "repository"
	if request.Kind == "organization" {
		action, targetType = "organization.setting_change.requested", "organization"
	}
	return s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, request.OrganizationID, request.RequesterID, action, targetType, request.TargetID, reason, request.CreatedAt))
}
