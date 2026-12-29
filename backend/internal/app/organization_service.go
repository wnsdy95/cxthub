package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func (s *IdentityService) ensurePersonalNamespace(ctx context.Context, user domain.User) (domain.Namespace, error) {
	if s.organization == nil {
		return domain.Namespace{}, fmt.Errorf("%w: organization storage unavailable", domain.ErrForbidden)
	}
	if !domain.ValidNamespaceSlug(user.Username) {
		return domain.Namespace{}, domain.ErrValidation
	}
	if existing, err := s.organization.GetNamespaceBySlug(ctx, user.Username); err == nil {
		if existing.Kind != domain.NamespaceUser || existing.UserID != user.ID {
			return domain.Namespace{}, domain.ErrConflict
		}
		return existing, nil
	}
	ns := domain.Namespace{
		ID:        domain.NewID("ns_"),
		Slug:      user.Username,
		Kind:      domain.NamespaceUser,
		UserID:    user.ID,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.organization.CreateNamespace(ctx, ns); err != nil {
		// Concurrent login may have created the same personal namespace.
		if existing, getErr := s.organization.GetNamespaceBySlug(ctx, user.Username); getErr == nil && existing.Kind == domain.NamespaceUser && existing.UserID == user.ID {
			return existing, nil
		}
		return domain.Namespace{}, err
	}
	return ns, nil
}

func organizationAudit(ctx context.Context, organizationID, actorID, action, targetType, targetID, reason string, now time.Time) domain.OrganizationAuditEvent {
	return domain.OrganizationAuditEvent{
		ID:             domain.NewID("aud_"),
		CorrelationID:  inbound.Correlation(ctx),
		OrganizationID: organizationID,
		ActorID:        actorID,
		Action:         action,
		TargetType:     targetType,
		TargetID:       targetID,
		Reason:         reason,
		CreatedAt:      now,
	}
}

func (s *IdentityService) mutateCreateOrganization(ctx context.Context, creator domain.User, name, requestedSlug string) (domain.Organization, error) {
	if s.organization == nil {
		return domain.Organization{}, fmt.Errorf("%w: organization storage unavailable", domain.ErrForbidden)
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 {
		return domain.Organization{}, domain.ErrValidation
	}
	slug := strings.ToLower(strings.TrimSpace(requestedSlug))
	if slug == "" {
		slug = domain.Slugify(name, "organization")
	}
	if !domain.ValidNamespaceSlug(slug) || reservedHandle(slug) {
		return domain.Organization{}, domain.ErrValidation
	}
	if _, err := s.organization.GetNamespaceBySlug(ctx, slug); err == nil {
		return domain.Organization{}, domain.ErrConflict
	}
	// FS records created before namespace support are also checked. PostgreSQL
	// migration backfills them, but this closes the lazy/local compatibility gap.
	if user, err := s.repositories.GetUserByUsername(ctx, slug); err == nil && user.ID != "" {
		return domain.Organization{}, domain.ErrConflict
	}
	now := time.Now().UTC()
	organizationRecord := domain.Organization{
		ID:          domain.NewID("ent_"),
		NamespaceID: domain.NewID("ns_"),
		Name:        name,
		Slug:        slug,
		CreatedBy:   creator.ID,
		CreatedAt:   now,
	}
	ns := domain.Namespace{ID: organizationRecord.NamespaceID, Slug: slug, Kind: domain.NamespaceOrganization, OrganizationID: organizationRecord.ID, CreatedAt: now}
	owner := domain.OrganizationMembership{OrganizationID: organizationRecord.ID, UserID: creator.ID, Role: domain.OrganizationOwner, CreatedAt: now}
	policy := domain.DefaultOrganizationPolicy(organizationRecord.ID)
	policy.UpdatedBy, policy.UpdatedAt = creator.ID, now
	audit := organizationAudit(ctx, organizationRecord.ID, creator.ID, "organization.created", "organization", organizationRecord.ID, "", now)
	if err := s.organization.CreateOrganization(ctx, organizationRecord, ns, owner, policy, audit); err != nil {
		return domain.Organization{}, err
	}
	return organizationRecord, nil
}

func (s *IdentityService) ListOrganizations(ctx context.Context, userID string) ([]domain.Organization, error) {
	if s.organization == nil {
		return []domain.Organization{}, nil
	}
	return s.organization.ListOrganizationsForUser(ctx, userID)
}

func (s *IdentityService) GetOrganization(ctx context.Context, organizationID string) (domain.Organization, error) {
	if s.organization == nil {
		return domain.Organization{}, domain.ErrNotFound
	}
	return s.organization.GetOrganization(ctx, organizationID)
}

// UpdateOrganizationProfile changes display-only organization metadata. The
// namespace slug is intentionally excluded: renaming a namespace changes every
// canonical repository URL and requires a dedicated alias-aware flow.
func (s *IdentityService) mutateUpdateOrganizationProfile(ctx context.Context, actorID, organizationID string, name, logo *string) (domain.Organization, error) {
	role, ok := s.OrganizationRoleOf(ctx, organizationID, actorID)
	if !ok || !role.AtLeast(domain.OrganizationAdmin) {
		return domain.Organization{}, domain.ErrForbidden
	}
	organizationRecord, err := s.organization.GetOrganization(ctx, organizationID)
	if err != nil {
		return domain.Organization{}, err
	}
	if name != nil {
		organizationRecord.Name = strings.TrimSpace(*name)
	}
	if logo != nil {
		organizationRecord.Logo = strings.TrimSpace(*logo)
	}
	if err := domain.ValidateOrganizationRecord(organizationRecord); err != nil {
		return domain.Organization{}, err
	}
	now := time.Now().UTC()
	audit := organizationAudit(ctx, organizationID, actorID, "organization.profile.updated", "organization", organizationID, "", now)
	if err := s.organization.UpdateOrganizationWithAudit(ctx, organizationRecord, audit); err != nil {
		return domain.Organization{}, err
	}
	return organizationRecord, nil
}

// PublicOrganization is an organization's page. Its name, its slug and its
// public repositories, the oldest first, are for everyone. Record and
// ViewerRole are set for a member only: what else is known of an organization,
// now or later, is there and reaches nobody outside it.
type PublicOrganization struct {
	Name         string
	Slug         string
	Repositories []domain.Repository
	Record       *domain.Organization
	// ViewerRole lets a member's page ask the organization's own reads at
	// once, not after listing every organization the viewer belongs to.
	ViewerRole domain.OrganizationRole
}

// PublicOrganization answers an organization's page by its slug. To someone
// who is not a member, signed in or not, an organization without a public
// repository does not exist (domain.ErrNotFound).
func (s *IdentityService) PublicOrganization(ctx context.Context, slug, viewerID string) (PublicOrganization, error) {
	if s.organization == nil {
		return PublicOrganization{}, domain.ErrNotFound
	}
	organizationRecord, err := s.organization.GetVisibleOrganization(ctx, slug, viewerID)
	if err != nil {
		return PublicOrganization{}, err
	}
	repositories, err := s.organization.ListRepositoriesForNamespace(ctx, organizationRecord.NamespaceID)
	if err != nil {
		return PublicOrganization{}, err
	}
	public := make([]domain.Repository, 0, len(repositories))
	for _, repository := range repositories {
		if repository.IsPublic() {
			public = append(public, repository)
		}
	}
	page := PublicOrganization{Name: organizationRecord.Name, Slug: organizationRecord.Slug, Repositories: public}
	if role, ok := s.OrganizationRoleOf(ctx, organizationRecord.ID, viewerID); ok {
		page.Record, page.ViewerRole = &organizationRecord, role
	} else if len(public) == 0 {
		// The last one was made private or deleted between the two reads.
		return PublicOrganization{}, domain.ErrNotFound
	}
	return page, nil
}

func (s *IdentityService) OrganizationRoleOf(ctx context.Context, organizationID, userID string) (domain.OrganizationRole, bool) {
	return organizationRoleFromReader(ctx, s.organization, organizationID, userID)
}

func (s *IdentityService) ListOrganizationMembers(ctx context.Context, actorID, organizationID string) ([]domain.OrganizationMembership, error) {
	if role, ok := s.OrganizationRoleOf(ctx, organizationID, actorID); !ok || !role.AtLeast(domain.OrganizationMember) {
		return nil, domain.ErrForbidden
	}
	return s.organization.ListOrganizationMembers(ctx, organizationID)
}

func (s *IdentityService) mutateUpdateOrganizationMember(ctx context.Context, actorID, organizationID, targetID string, role domain.OrganizationRole) error {
	return s.mutateOrganizationMember(ctx, actorID, organizationID, targetID, role, false)
}

// mutateOrganizationMember sets a person's role in an organization. With
// membersOnly, as for every change an owner or admin asks for, it refuses
// someone who is not a member yet: they join only by accepting an
// invitation (domain.ErrInvitationRequired). Without it, it also adds them:
// what an accepted invitation does.
func (s *IdentityService) mutateOrganizationMember(ctx context.Context, actorID, organizationID, targetID string, role domain.OrganizationRole, membersOnly bool) error {
	if !domain.ValidOrganizationRole(role) {
		return domain.ErrValidation
	}
	actorRole, ok := s.OrganizationRoleOf(ctx, organizationID, actorID)
	if !ok || !actorRole.AtLeast(domain.OrganizationAdmin) {
		return domain.ErrForbidden
	}
	resolved, err := s.memberSubject(ctx, targetID)
	if err != nil {
		return err
	}
	targetID = resolved
	targetRole, targetExists := s.OrganizationRoleOf(ctx, organizationID, targetID)
	if membersOnly && !targetExists {
		return domain.ErrInvitationRequired
	}
	if actorRole != domain.OrganizationOwner {
		// Admins manage ordinary members only. Admin/Owner promotion,
		// demotion, and removal stay inside the Owner boundary.
		if role != domain.OrganizationMember || targetExists && targetRole != domain.OrganizationMember {
			return domain.ErrForbidden
		}
	}
	if targetExists && targetRole == domain.OrganizationOwner && role != domain.OrganizationOwner {
		members, err := s.organization.ListOrganizationMembers(ctx, organizationID)
		if err != nil {
			return err
		}
		owners := 0
		for _, member := range members {
			if member.Role == domain.OrganizationOwner {
				owners++
			}
		}
		if owners <= 1 {
			return domain.ErrConflict
		}
	}
	if err := s.checkOrganizationDocumentIdentities(ctx, organizationID); err != nil {
		return err
	}
	now := time.Now().UTC()
	membership := domain.OrganizationMembership{OrganizationID: organizationID, UserID: targetID, Role: role, CreatedAt: now}
	audit := organizationAudit(ctx, organizationID, actorID, "organization.member.updated", "user", targetID, string(role), now)
	return s.organization.AddOrganizationMemberWithAudit(ctx, membership, audit)
}

func (s *IdentityService) checkOrganizationRemoval(ctx context.Context, actorID, organizationID, targetID string) error {
	actorRole, ok := s.OrganizationRoleOf(ctx, organizationID, actorID)
	if !ok || !actorRole.AtLeast(domain.OrganizationAdmin) {
		return domain.ErrForbidden
	}
	targetRole, exists := s.OrganizationRoleOf(ctx, organizationID, targetID)
	if !exists {
		return domain.ErrNotFound
	}
	if actorRole != domain.OrganizationOwner && targetRole != domain.OrganizationMember {
		return domain.ErrForbidden
	}
	if targetRole == domain.OrganizationOwner {
		members, err := s.organization.ListOrganizationMembers(ctx, organizationID)
		if err != nil {
			return err
		}
		owners := 0
		for _, member := range members {
			if member.Role == domain.OrganizationOwner {
				owners++
			}
		}
		if owners <= 1 {
			return domain.ErrConflict
		}
	}
	return nil
}
func (s *IdentityService) GetOrganizationPolicy(ctx context.Context, actorID, organizationID string) (domain.OrganizationPolicy, error) {
	if role, ok := s.OrganizationRoleOf(ctx, organizationID, actorID); !ok || !role.AtLeast(domain.OrganizationMember) {
		return domain.OrganizationPolicy{}, domain.ErrForbidden
	}
	return s.organization.GetOrganizationPolicy(ctx, organizationID)
}

func (s *IdentityService) mutateUpdateOrganizationPolicy(ctx context.Context, actorID string, policy domain.OrganizationPolicy) (domain.OrganizationPolicy, error) {
	role, ok := s.OrganizationRoleOf(ctx, policy.OrganizationID, actorID)
	if !ok || !role.AtLeast(domain.OrganizationAdmin) {
		return domain.OrganizationPolicy{}, domain.ErrForbidden
	}
	current, err := s.organization.GetOrganizationPolicy(ctx, policy.OrganizationID)
	if err != nil {
		return domain.OrganizationPolicy{}, err
	}
	if current.DefaultRepositoryRole != policy.DefaultRepositoryRole && role != domain.OrganizationOwner {
		return domain.OrganizationPolicy{}, domain.ErrForbidden
	}
	if !policy.UpdatedAt.IsZero() && !policy.UpdatedAt.Equal(current.UpdatedAt) {
		return domain.OrganizationPolicy{}, domain.ErrConflict
	}
	// PostgreSQL persists microseconds. Return that exact precision so a fresh
	// response is a usable editing baseline on nanosecond-resolution hosts too.
	// Keep revisions distinct even if the clock repeats or moves backwards.
	revision := time.Now().UTC().Truncate(time.Microsecond)
	if !revision.After(current.UpdatedAt) {
		revision = current.UpdatedAt.UTC().Truncate(time.Microsecond).Add(time.Microsecond)
	}
	policy.UpdatedBy, policy.UpdatedAt = actorID, revision
	if err := domain.ValidateOrganizationPolicy(policy); err != nil {
		return domain.OrganizationPolicy{}, err
	}
	if err := s.checkOrganizationDocumentIdentities(ctx, policy.OrganizationID); err != nil {
		return domain.OrganizationPolicy{}, err
	}
	audit := organizationAudit(ctx, policy.OrganizationID, actorID, "organization.policy.updated", "organization", policy.OrganizationID, "", policy.UpdatedAt)
	if err := s.organization.PutOrganizationPolicyWithAudit(ctx, policy, audit); err != nil {
		return domain.OrganizationPolicy{}, err
	}
	return policy, nil
}

func (s *IdentityService) mutateCreateOrganizationRepository(ctx context.Context, actor domain.User, organizationID, name string, takeOver bool) (domain.Repository, error) {
	if s.organization == nil {
		return domain.Repository{}, domain.ErrForbidden
	}
	role, ok := s.OrganizationRoleOf(ctx, organizationID, actor.ID)
	if !ok {
		return domain.Repository{}, domain.ErrForbidden
	}
	policy, err := s.effectiveOrganizationPolicy(ctx, organizationID)
	if err != nil {
		return domain.Repository{}, err
	}
	required := domain.OrganizationAdmin
	if policy.RepositoryCreation == domain.OrganizationRepositoryMembers {
		required = domain.OrganizationMember
	}
	if !role.AtLeast(required) {
		return domain.Repository{}, domain.ErrForbidden
	}
	name = strings.TrimSpace(name)
	if !domain.ValidRepositoryName(name) {
		return domain.Repository{}, domain.ErrValidation
	}
	organizationRecord, err := s.organization.GetOrganization(ctx, organizationID)
	if err != nil {
		return domain.Repository{}, err
	}
	slug, taken, err := s.uniqueNamespaceRepositorySlug(ctx, actor.ID, organizationRecord.NamespaceID, organizationRecord.Slug, name, "", takeOver)
	if err != nil {
		return domain.Repository{}, err
	}
	now := time.Now().UTC()
	repository := domain.Repository{
		ID:               domain.NewID("ws_"),
		Name:             name,
		OwnerID:          actor.ID,
		OwnerUsername:    organizationRecord.Slug,
		OwnerNamespaceID: organizationRecord.NamespaceID,
		Slug:             slug,
		Visibility:       policy.DefaultRepositoryVisibility,
		CreatedAt:        now,
	}
	owner := domain.Membership{RepositoryID: repository.ID, UserID: actor.ID, Role: domain.RoleOwner, CreatedAt: now}
	reason := ""
	if taken != nil {
		reason = fmt.Sprintf("took over the old address %s/%s of repository %s", organizationRecord.Slug, slug, taken.ID)
	}
	audit := organizationAudit(ctx, organizationID, actor.ID, "organization.repository.created", "repository", repository.ID, reason, now)
	if err := s.organization.CreateOrganizationRepositoryWithAudit(ctx, repository, owner, audit); err != nil {
		return domain.Repository{}, err
	}
	return repository, nil
}

// uniqueNamespaceRepositorySlug picks the address a new repository gets in a
// namespace from its name. A name a repository of the namespace has now gets
// -2, -3 and so on. A name that is the old address of a repository that moved
// away is refused (ErrRepositoryAddressInUse) unless the caller takes the
// address over (takeOver): it then leads to the new repository, and no longer
// to the one that moved. It answers the repository whose old address was
// taken, if one was.
func (s *IdentityService) uniqueNamespaceRepositorySlug(ctx context.Context, actorID, namespaceID, ownerHandle, name, selfID string, takeOver bool) (string, *domain.Repository, error) {
	base := domain.RepositorySlug(name)
	candidate := base
	for suffix := 2; ; suffix++ {
		existing, err := s.repositories.GetRepositoryByNamespacePath(ctx, namespaceID, candidate)
		if errors.Is(err, domain.ErrNotFound) || err == nil && existing.ID == selfID {
			return candidate, nil, nil
		}
		if err != nil {
			return "", nil, err
		}
		if candidate == base && (existing.OwnerNamespaceID != namespaceID || existing.Slug != candidate) {
			if err := s.takeOldAddress(ctx, actorID, namespaceID, ownerHandle, candidate, existing, takeOver); err != nil {
				return "", nil, err
			}
			return candidate, &existing, nil
		}
		tail := fmt.Sprintf("-%d", suffix)
		candidate = base[:min(len(base), 64-len(tail))] + tail
	}
}

// ownsNamespace says whether actor owns the namespace: the person of a
// personal one, an owner of an organization's.
func (s *IdentityService) ownsNamespace(ctx context.Context, actorID, namespaceID string) bool {
	if s.organization == nil || namespaceID == "" || actorID == "" {
		return false
	}
	namespace, err := s.organization.GetNamespace(ctx, namespaceID)
	if err != nil {
		return false
	}
	switch {
	case namespace.UserID != "":
		return namespace.UserID == actorID
	case namespace.OrganizationID != "":
		role, ok := s.OrganizationRoleOf(ctx, namespace.OrganizationID, actorID)
		return ok && role == domain.OrganizationOwner
	}
	return false
}

// takeOldAddress handles a repository given the address path in a namespace
// that is the old address of moved, a repository that moved away. Without
// takeOver it is refused, naming where moved is now when the actor may see
// it. With takeOver the old address is released: from then on it leads to the
// repository given it, and a clone still connected through it is stopped
// instead of uploading to moved.
func (s *IdentityService) takeOldAddress(ctx context.Context, actorID, namespaceID, ownerHandle, path string, moved domain.Repository, takeOver bool) error {
	if !takeOver {
		if role, ok := s.RoleOf(ctx, moved.ID, actorID); moved.IsPublic() || ok && role.AtLeast(domain.RoleViewer) {
			return fmt.Errorf("%w: %s/%s is the old address of %s/%s; take the address over to give it to this repository", domain.ErrRepositoryAddressInUse, ownerHandle, path, moved.OwnerUsername, moved.Slug)
		}
		return fmt.Errorf("%w: %s/%s is the old address of a repository that moved; take the address over to give it to this repository", domain.ErrRepositoryAddressInUse, ownerHandle, path)
	}
	// Taking an address over ends where it led: only an owner of the
	// namespace may, not everyone who may create or rename a repository in it
	// (an organization member may have no role on the repository that moved).
	if !s.ownsNamespace(ctx, actorID, namespaceID) {
		return fmt.Errorf("%w: only an owner of %s takes over the old address of a repository that moved", domain.ErrForbidden, ownerHandle)
	}
	releaser, ok := s.repositories.(outbound.RepositoryPathReleaser)
	if !ok {
		return domain.ErrForbidden
	}
	keys := []string{"handle:" + ownerHandle}
	if namespaceID != "" {
		keys = append([]string{namespaceID}, keys...)
	}
	_, err := releaser.ReleaseRepositoryPath(ctx, keys, path)
	return err
}

func (s *IdentityService) ListOrganizationRepositories(ctx context.Context, actorID, organizationID string) ([]domain.Repository, error) {
	if role, ok := s.OrganizationRoleOf(ctx, organizationID, actorID); !ok || !role.AtLeast(domain.OrganizationMember) {
		return nil, domain.ErrForbidden
	}
	organizationRecord, err := s.organization.GetOrganization(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	return s.organization.ListRepositoriesForNamespace(ctx, organizationRecord.NamespaceID)
}

func (s *IdentityService) mutateCreateBreakGlassGrant(ctx context.Context, actorID, organizationID, repositoryID, reason string, minutes int) (domain.BreakGlassGrant, error) {
	role, ok := s.OrganizationRoleOf(ctx, organizationID, actorID)
	if !ok || role != domain.OrganizationOwner {
		return domain.BreakGlassGrant{}, domain.ErrForbidden
	}
	policy, err := s.effectiveOrganizationPolicy(ctx, organizationID)
	if err != nil {
		return domain.BreakGlassGrant{}, err
	}
	if !policy.BreakGlassEnabled || minutes < 1 || minutes > policy.BreakGlassMaxMinutes {
		return domain.BreakGlassGrant{}, domain.ErrForbidden
	}
	organizationRecord, err := s.organization.GetOrganization(ctx, organizationID)
	if err != nil {
		return domain.BreakGlassGrant{}, err
	}
	repository, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return domain.BreakGlassGrant{}, err
	}
	if repository.OwnerNamespaceID != organizationRecord.NamespaceID {
		return domain.BreakGlassGrant{}, domain.ErrForbidden
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, repositoryID); err != nil {
		return domain.BreakGlassGrant{}, err
	}
	now := time.Now().UTC()
	grant := domain.BreakGlassGrant{
		ID:             domain.NewID("bg_"),
		OrganizationID: organizationID,
		RepositoryID:   repositoryID,
		UserID:         actorID,
		Reason:         strings.TrimSpace(reason),
		CreatedAt:      now,
		ExpiresAt:      now.Add(time.Duration(minutes) * time.Minute),
	}
	if err := domain.ValidateBreakGlassGrant(grant); err != nil {
		return domain.BreakGlassGrant{}, err
	}
	created := organizationAudit(ctx, organizationID, actorID, "organization.break_glass.created", "repository", repositoryID, grant.Reason, now)
	if err := s.organization.CreateBreakGlassGrantWithAudit(ctx, grant, created); err != nil {
		return domain.BreakGlassGrant{}, err
	}
	return grant, nil
}

func (s *IdentityService) HasBreakGlassAccess(ctx context.Context, repositoryID, userID string) (bool, error) {
	return identityResult(ctx, s, func(ctx context.Context) (bool, error) { return s.hasBreakGlassAccess(ctx, repositoryID, userID) })
}
func (s *IdentityService) hasBreakGlassAccess(ctx context.Context, repositoryID, userID string) (bool, error) {
	grant, err := s.useBreakGlassAccess(ctx, repositoryID, userID)
	return grant.ID != "", err
}

func (s *IdentityService) breakGlassOrganization(ctx context.Context, repositoryID, userID string) (string, error) {
	if s.organization == nil || repositoryID == "" || userID == "" {
		return "", nil
	}
	repository, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil || repository.OwnerNamespaceID == "" {
		return "", err
	}
	ns, err := s.organization.GetNamespace(ctx, repository.OwnerNamespaceID)
	if err != nil || ns.Kind != domain.NamespaceOrganization {
		return "", err
	}
	role, ok := s.OrganizationRoleOf(ctx, ns.OrganizationID, userID)
	if !ok || role != domain.OrganizationOwner {
		return "", nil
	}
	policy, err := s.effectiveOrganizationPolicy(ctx, ns.OrganizationID)
	if err != nil {
		return "", err
	}
	if !policy.BreakGlassEnabled {
		return "", nil
	}
	return ns.OrganizationID, nil
}

func (s *IdentityService) useBreakGlassAccess(ctx context.Context, repositoryID, userID string) (domain.BreakGlassGrant, error) {
	organizationID, err := s.breakGlassOrganization(ctx, repositoryID, userID)
	if err != nil || organizationID == "" {
		return domain.BreakGlassGrant{}, err
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, repositoryID); err != nil {
		return domain.BreakGlassGrant{}, err
	}
	now := time.Now().UTC()
	used := organizationAudit(ctx, organizationID, userID, "organization.break_glass.used", "repository", repositoryID, "", now)
	grant, err := s.organization.UseActiveBreakGlassGrant(ctx, organizationID, repositoryID, userID, now, used)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.BreakGlassGrant{}, nil
		}
		return domain.BreakGlassGrant{}, err
	}
	return grant, nil
}

func (s *IdentityService) ListOrganizationAudit(ctx context.Context, actorID, organizationID string, limit int) ([]domain.OrganizationAuditEvent, error) {
	if role, ok := s.OrganizationRoleOf(ctx, organizationID, actorID); !ok || !role.AtLeast(domain.OrganizationAdmin) {
		return nil, domain.ErrForbidden
	}
	return s.organization.ListOrganizationAudit(ctx, organizationID, limit)
}

// OffboardOrganizationMember requires the administrator to choose whether direct
// collaborator grants survive as outside access. Team access is always removed.
func (s *IdentityService) OffboardOrganizationMember(ctx context.Context, actor, org, target, access string) error {
	return s.withIdentity(ctx, func(ctx context.Context) error {
		if access != "revoke" && access != "retain" {
			return fmt.Errorf("%w: choose revoke or retain for direct repository access", domain.ErrValidation)
		}
		if err := s.checkOrganizationRemoval(ctx, actor, org, target); err != nil {
			return err
		}
		if err := s.refuseManagedByGroup(ctx, org, "", target); err != nil {
			return err
		}
		if err := s.checkOrganizationDocumentIdentities(ctx, org); err != nil {
			return err
		}
		var direct []string
		if access == "revoke" {
			organization, err := s.organization.GetOrganization(ctx, org)
			if err != nil {
				return err
			}
			repositories, err := s.organization.ListRepositoriesForNamespace(ctx, organization.NamespaceID)
			if err != nil {
				return err
			}
			for _, repository := range repositories {
				if repository.OwnerID == target {
					return fmt.Errorf("%w: transfer repository %s to another owner before revoking access", domain.ErrConflict, repository.Slug)
				}
				members, err := s.repositories.ListMembers(ctx, repository.ID)
				if err != nil {
					return err
				}
				for _, member := range members {
					if member.UserID == target {
						direct = append(direct, repository.ID)
					}
				}
			}
		}
		// The production identity transaction commits membership, team cascade,
		// direct grants, and audit together, including every affected repository.
		for _, id := range direct {
			if err := s.repositories.RemoveMember(ctx, id, target); err != nil {
				return err
			}
		}
		reason := "repository_access=" + access
		if store, err := s.deletionStore(); err == nil && access == "revoke" {
			// A deleted repository cannot be transferred, so one they created
			// goes to another owner here; the record says so.
			created, err := store.ForgetArchivedAccess(ctx, org, target)
			if err != nil {
				return err
			}
			moved, kept := 0, 0
			for _, repository := range created {
				if repository.Heir != "" {
					moved++
				} else {
					kept++
				}
			}
			if moved > 0 {
				reason += fmt.Sprintf("; deleted repositories that went to another owner: %d", moved)
			}
			if kept > 0 {
				reason += fmt.Sprintf("; still the creator of deleted repositories: %d", kept)
			}
		}
		audit := organizationAudit(ctx, org, actor, "organization.member.removed", "user", target, reason, time.Now().UTC())
		return s.organization.RemoveOrganizationMemberWithAudit(ctx, org, target, audit)
	})
}
