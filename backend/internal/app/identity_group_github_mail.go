package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// queueGroupNotice queues an e-mail in the caller's transaction, so that it is
// sent exactly when what it says happened. An address that no e-mail can go to
// stops nothing.
func (s *IdentityService) queueGroupNotice(ctx context.Context, id string, message domain.EmailMessage) error {
	err := s.queueNotice(ctx, id, message)
	if errors.Is(err, domain.ErrValidation) {
		log.Printf("identity groups: the e-mail %s was not queued: %v", id, err)
		return nil
	}
	return err
}

// tellGitHubTeamJoined tells the people whom a GitHub team just made members
// of an organization, without an invitation, that they can leave. One e-mail
// a day for each organization is enough, however often they leave and return:
// a loop must not use up what the service may send.
func (s *IdentityService) tellGitHubTeamJoined(ctx context.Context, given []domain.IdentityGroupAccess) error {
	if s.invitationEmail == nil {
		return nil
	}
	organizations, day := map[string]domain.Organization{}, time.Now().UTC().Format(time.DateOnly)
	for _, a := range given {
		if a.TeamID != "" || a.Source != domain.IdentityGroupGitHub {
			continue
		}
		o, known := organizations[a.OrganizationID]
		if !known {
			var err error
			if o, err = s.organization.GetOrganization(ctx, a.OrganizationID); err != nil {
				return err
			}
			organizations[o.ID] = o
		}
		u, err := s.repositories.GetUser(ctx, a.UserID)
		if err != nil {
			return err
		}
		message, err := s.githubTeamJoinedMessage(o, a.GroupName, u.Email)
		if err != nil {
			return err
		}
		if err := s.queueGroupNotice(ctx, "github-team-joined/"+day+"/"+domain.HashToken(a.OrganizationID+"/"+a.UserID), message); err != nil {
			return err
		}
	}
	return nil
}

func (s *IdentityService) githubTeamJoinedMessage(o domain.Organization, team, to string) (domain.EmailMessage, error) {
	return s.emailMessage("github-team-joined", to, map[string]string{"organization": o.Name, "team": team, "id": o.ID})
}

// githubLossText says why the teams cannot be read, and what helps.
var githubLossText = map[string]string{
	"disconnected": "The connection to the GitHub organization was ended or changed. Connect it again.",
	"suspended":    "The CXTHub App is suspended on GitHub. Unsuspend it there.",
	"removed":      "The CXTHub App is no longer installed on GitHub, or the GitHub organization is gone. Install it again and connect.",
	"refused":      "GitHub refuses to show the teams. Give the CXTHub App the permission to read members.",
	"unreachable":  "GitHub has not answered us for more than a day. We keep trying.",
}

// githubComebackText says how the access that ended comes back. While the
// enterprise has an active SCIM token (provisioned), a read gives it only to
// people the identity provider has named; an owner's undo gives it to the
// others too.
func githubComebackText(provisioned bool) string {
	if provisioned {
		return "When we can read the teams again, it comes back by itself only for the people your identity provider has named. An enterprise owner can undo the change within 30 days, which brings back the others too."
	}
	return "It comes back when we can read the teams again, and an enterprise owner can undo the change within 30 days."
}

// provisioned says whether the enterprise has an active SCIM token.
func (s *IdentityService) provisioned(ctx context.Context, enterpriseID string) (bool, error) {
	scim, err := s.scimStore()
	if err != nil {
		return false, err
	}
	tokens, err := scim.ListSCIMTokens(ctx, enterpriseID)
	return slices.ContainsFunc(tokens, func(t domain.SCIMToken) bool { return t.RevokedAt == nil }), err
}

func (s *IdentityService) githubTeamsLostMessage(e domain.Enterprise, o domain.Organization, src domain.GitHubGroupSource, provisioned bool, to string) (domain.EmailMessage, error) {
	return s.emailMessage("github-teams-unreadable", to, map[string]string{
		"organization": o.Name, "enterprise": e.Name, "slug": e.Slug, "reason": githubLossText[src.LostReason],
		"since": emailTime(*src.LostAt), "ends": emailTime(src.EndsAt()), "comeback": githubComebackText(provisioned),
	})
}

// tellGitHubTeamsLost tells the enterprise's owners and admins at once that an
// organization's GitHub teams cannot be read, and when their access ends.
func (s *IdentityService) tellGitHubTeamsLost(ctx context.Context, src domain.GitHubGroupSource) error {
	if s.invitationEmail == nil {
		return nil
	}
	enterprises, err := s.enterpriseStore()
	if err != nil {
		return err
	}
	e, err := enterprises.GetEnterprise(ctx, src.EnterpriseID)
	if err != nil {
		return err
	}
	o, err := s.organization.GetOrganization(ctx, src.OrganizationID)
	if err != nil {
		return err
	}
	provisioned, err := s.provisioned(ctx, src.EnterpriseID)
	if err != nil {
		return err
	}
	recipients, err := s.auditSinkRecipients(ctx, src.EnterpriseID)
	if err != nil {
		return err
	}
	for _, to := range recipients {
		message, err := s.githubTeamsLostMessage(e, o, src, provisioned, to.Email)
		if err != nil {
			return err
		}
		id := fmt.Sprintf("github-teams-lost/%s/%d/%s", src.OrganizationID, src.LostAt.Unix(), domain.HashToken(to.ID))
		if err := s.queueGroupNotice(ctx, id, message); err != nil {
			return err
		}
	}
	return nil
}
