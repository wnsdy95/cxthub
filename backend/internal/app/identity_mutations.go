package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type identityMutationKey struct{}

var localIdentityMutation sync.Mutex

func (s *IdentityService) withIdentity(ctx context.Context, fn func(context.Context) error) error {
	transactions, _ := s.repositories.(outbound.IdentityTransactions)
	return withIdentityTransactions(ctx, transactions, fn)
}
func identityResult[T any](ctx context.Context, s *IdentityService, fn func(context.Context) (T, error)) (T, error) {
	transactions, _ := s.repositories.(outbound.IdentityTransactions)
	return identityResultWithTransactions(ctx, transactions, fn)
}

func repositoryRole(ctx context.Context, repositories outbound.RepositoryStore, id, actor string) (domain.MemberRole, bool) {
	if repositories == nil || actor == "" {
		return "", false
	}
	repository, err := repositories.GetRepository(ctx, id)
	if err != nil {
		return "", false
	}
	role, ok, _ := repositoryRoleFor(ctx, repositories, repository, actor)
	return role, ok
}

func repositoryOrganizationAccess(ctx context.Context, repositories outbound.RepositoryStore, id, actor string) (domain.OrganizationRepositoryAccess, error) {
	if reader, ok := repositories.(outbound.RepositoryOrganizationAccess); ok {
		return reader.RepositoryOrganizationAccess(ctx, id, actor)
	}
	return domain.OrganizationRepositoryAccess{}, nil
}

func repositoryRoleFor(ctx context.Context, repositories outbound.RepositoryStore, repository domain.Repository, actor string) (domain.MemberRole, bool, error) {
	sources, err := repositoryRoleSourcesFromRepositories(repositories)
	if err != nil {
		return "", false, err
	}
	return sources.roleFor(ctx, repository, actor)
}

func (service *IdentityService) UpdateProfile(ctx context.Context, user domain.User, username, nickname, avatar, locale *string) (domain.User, error) {
	return service.UpdateAccount(ctx, user, username, domain.UserPreferencesPatch{Nickname: nickname, Avatar: avatar, Locale: locale})
}

// UpdateAccount updates account settings: the handle when username is set,
// and the preferences the patch sets. Nil fields are not changed.
func (service *IdentityService) UpdateAccount(ctx context.Context, user domain.User, username *string, patch domain.UserPreferencesPatch) (domain.User, error) {
	if username == nil && service.userPreferences != nil && service.transactionalPreferences {
		return service.userPreferences.UpdateUserPreferences(ctx, user.ID, patch)
	}
	return identityResult(ctx, service, func(ctx context.Context) (domain.User, error) {
		if username == nil && service.userPreferences != nil {
			return service.userPreferences.UpdateUserPreferences(ctx, user.ID, patch)
		}
		updated, err := service.mutateUpdateProfile(ctx, user, username, patch)
		if err != nil || (patch.ShowTokenActivity == nil && patch.ShowComputerName == nil && patch.MarketingConsent == nil) {
			return updated, err
		}
		// Storing the user leaves the token activity and computer name
		// settings and the consent to advertising as they were; they change
		// only as preferences, here in the same transaction.
		if service.userPreferences == nil {
			return domain.User{}, fmt.Errorf("%w: account preferences unavailable", domain.ErrConflict)
		}
		return service.userPreferences.UpdateUserPreferences(ctx, user.ID, domain.UserPreferencesPatch{ShowTokenActivity: patch.ShowTokenActivity,
			ShowComputerName: patch.ShowComputerName, MarketingConsent: patch.MarketingConsent})
	})
}

// MarketingConsent answers what an account last said about advertising by
// e-mail, nil when it never said anything or this server does not keep it.
func (service *IdentityService) MarketingConsent(ctx context.Context, account string) (*domain.MarketingConsent, error) {
	consents, ok := service.repositories.(outbound.MarketingConsentStore)
	if !ok {
		return nil, nil
	}
	consent, err := consents.MarketingConsent(ctx, account)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &consent, nil
}

func (s *IdentityService) UpdateRepositorySettings(ctx context.Context, userID, repositoryID string, p RepositoryPatch) (domain.Repository, error) {
	return repositoryIdentityResult(ctx, s, repositoryID, func(ctx context.Context) (domain.Repository, error) {
		before, err := s.repositories.GetRepository(ctx, repositoryID)
		if err != nil {
			return domain.Repository{}, err
		}
		result, err := s.mutateUpdateRepositorySettings(ctx, userID, repositoryID, p)
		if err == nil {
			err = appendRepositoryAudit(ctx, s.repositories, userID, repositoryID, "repository.access_settings.updated")
		}
		if err == nil && result.ReplacedReportRetentionDays != before.ReplacedReportRetentionDays {
			err = appendRepositoryAuditReason(ctx, s.repositories, userID, repositoryID, "repository.replaced_report_retention.updated",
				replacedReportRetentionAuditReason(before.ReplacedReportRetentionDays, result.ReplacedReportRetentionDays))
		}
		// A public repository is free with no storage limit; a private one
		// has its plan's. The new limit is put in the same transaction.
		if err == nil && result.IsPublic() != before.IsPublic() {
			err = s.putRepositoryStoragePolicy(ctx, repositoryID)
		}
		return result, err
	})
}

func (s *IdentityService) TransferOwnership(ctx context.Context, actorID, repositoryID, targetID string) (domain.Repository, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.Repository, error) {
		result, err := s.mutateTransferOwnership(ctx, actorID, repositoryID, targetID)
		if err == nil {
			err = appendRepositoryAudit(ctx, s.repositories, actorID, repositoryID, "repository.ownership.updated")
		}
		return result, err
	})
}

func (s *IdentityService) UpdateMemberRole(ctx context.Context, actorID, repositoryID, targetID string, role domain.MemberRole) error {
	return s.withRepositoryMetadata(ctx, repositoryID, func(ctx context.Context) error {
		if err := s.mutateUpdateMemberRole(ctx, actorID, repositoryID, targetID, role); err != nil {
			return err
		}
		return appendRepositoryAudit(ctx, s.repositories, actorID, repositoryID, "repository.member.updated")
	})
}

func (s *IdentityService) RemoveMember(ctx context.Context, actorID, repositoryID, targetID string) error {
	return s.withRepositoryMetadata(ctx, repositoryID, func(ctx context.Context) error {
		if err := s.mutateRemoveMember(ctx, actorID, repositoryID, targetID); err != nil {
			return err
		}
		return appendRepositoryAudit(ctx, s.repositories, actorID, repositoryID, "repository.member.removed")
	})
}

func (s *IdentityService) CreateRepository(ctx context.Context, owner domain.User, name string) (domain.Repository, error) {
	return s.createRepository(ctx, owner, name, false)
}

// CreateRepositoryTakingAddress creates a repository whose name may be the old
// address of a repository that moved away: the address is taken over, and
// leads to the new repository from then on.
func (s *IdentityService) CreateRepositoryTakingAddress(ctx context.Context, owner domain.User, name string) (domain.Repository, error) {
	return s.createRepository(ctx, owner, name, true)
}

func (s *IdentityService) createRepository(ctx context.Context, owner domain.User, name string, takeOver bool) (domain.Repository, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.Repository, error) {
		repository, err := s.mutateCreateRepository(ctx, owner, name, takeOver)
		if err != nil {
			return repository, err
		}
		return repository, s.putRepositoryStoragePolicy(ctx, repository.ID)
	})
}

func (s *IdentityService) Invite(ctx context.Context, userID, repositoryID, email string, role domain.MemberRole, ttl time.Duration) (domain.Invite, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.Invite, error) {
		return s.mutateInvite(ctx, userID, repositoryID, email, role, ttl)
	})
}

func (s *IdentityService) RevokeInvite(ctx context.Context, userID, repositoryID, token string) error {
	return s.withIdentity(ctx, func(ctx context.Context) error { return s.mutateRevokeInvite(ctx, userID, repositoryID, token) })
}

func (s *IdentityService) CreateOrganization(ctx context.Context, creator domain.User, name, requestedSlug string) (domain.Organization, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.Organization, error) {
		return s.mutateCreateOrganization(ctx, creator, name, requestedSlug)
	})
}

func (s *IdentityService) UpdateOrganizationProfile(ctx context.Context, actorID, organizationID string, name, logo *string) (domain.Organization, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.Organization, error) {
		return s.mutateUpdateOrganizationProfile(ctx, actorID, organizationID, name, logo)
	})
}

// UpdateOrganizationMember sets a person's role in an organization and adds
// them when they are not a member. No route calls it: what an owner or admin
// asks for goes through ChangeOrganizationMemberRole, and a person joins by
// accepting an invitation. It stays for the server's own fixtures.
func (s *IdentityService) UpdateOrganizationMember(ctx context.Context, actorID, organizationID, targetID string, role domain.OrganizationRole) error {
	return s.withIdentity(ctx, func(ctx context.Context) error {
		return s.mutateUpdateOrganizationMember(ctx, actorID, organizationID, targetID, role)
	})
}

// ChangeOrganizationMemberRole changes the role of a member of an
// organization, as an owner or admin asks. It adds nobody: a person who is
// not a member is refused with domain.ErrInvitationRequired and joins only by
// accepting an invitation.
func (s *IdentityService) ChangeOrganizationMemberRole(ctx context.Context, actorID, organizationID, targetID string, role domain.OrganizationRole) error {
	return s.withIdentity(ctx, func(ctx context.Context) error {
		return s.mutateOrganizationMember(ctx, actorID, organizationID, targetID, role, true)
	})
}

func (s *IdentityService) UpdateOrganizationPolicy(ctx context.Context, actorID string, policy domain.OrganizationPolicy) (domain.OrganizationPolicy, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.OrganizationPolicy, error) {
		return s.mutateUpdateOrganizationPolicy(ctx, actorID, policy)
	})
}

func (s *IdentityService) CreateOrganizationRepository(ctx context.Context, actor domain.User, organizationID, name string) (domain.Repository, error) {
	return s.createOrganizationRepository(ctx, actor, organizationID, name, false)
}

// CreateOrganizationRepositoryTakingAddress is CreateRepositoryTakingAddress
// in an organization.
func (s *IdentityService) CreateOrganizationRepositoryTakingAddress(ctx context.Context, actor domain.User, organizationID, name string) (domain.Repository, error) {
	return s.createOrganizationRepository(ctx, actor, organizationID, name, true)
}

func (s *IdentityService) createOrganizationRepository(ctx context.Context, actor domain.User, organizationID, name string, takeOver bool) (domain.Repository, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.Repository, error) {
		repository, err := s.mutateCreateOrganizationRepository(ctx, actor, organizationID, name, takeOver)
		if err != nil {
			return repository, err
		}
		return repository, s.putRepositoryStoragePolicy(ctx, repository.ID)
	})
}

func (s *IdentityService) CreateBreakGlassGrant(ctx context.Context, actorID, organizationID, repositoryID, reason string, minutes int) (domain.BreakGlassGrant, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.BreakGlassGrant, error) {
		return s.mutateCreateBreakGlassGrant(ctx, actorID, organizationID, repositoryID, reason, minutes)
	})
}

// Administration accepts an explicit @handle as well as IDs returned by member
// lists. Resolution stays behind the caller's administration gate.
func (s *IdentityService) memberSubject(ctx context.Context, subject string) (string, error) {
	if strings.HasPrefix(subject, "@") {
		user, err := s.repositories.GetUserByUsername(ctx, strings.TrimPrefix(subject, "@"))
		return user.ID, err
	}
	user, err := s.repositories.GetUser(ctx, subject)
	return user.ID, err
}
