package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// IdentityService implements authentication (Firebase) + repository/membership/invitation use-cases.
//
// Dependencies: IdentityVerifier (token→User), RepositoryStore (persistence). Visibility boundary = repository.
// Invitations use the "share link/code" model — tokens are reusable until revoked (member addition is idempotent).
type IdentityService struct {
	verifier                 outbound.IdentityVerifier
	repositories             outbound.RepositoryStore
	repositoryMetadata       outbound.RepositoryMetadataTransactions
	userPreferences          outbound.UserPreferencesStore
	transactionalPreferences bool
	organization             outbound.OrganizationStore
	teams                    outbound.TeamStore
	invitationEmail          *invitationEmailConfig
	emailEvents              outbound.EmailEventReader
	domainResolver           outbound.DomainTXTResolver
	federation               *federationConfig
	saml                     *samlConfig
	auditSink                *auditSinkConfig
	scim                     *scimConfig
	auditSinkMail            auditSinkMailLimiter
	ipDenialAudit            bool
	enterpriseSettings       EnterpriseSettingsPolicy
	repositoryStorage        RepositoryStoragePolicy
	deletionBilling          SpaceDeletionBilling
	// deletionRepositoryLimit replaces deletionRepositoryLimit in tests.
	deletionRepositoryLimit int
	// accessDenials remembers when this process last tried to audit a
	// refusal under an Enterprise access policy (enterprise_access.go).
	accessDenials sync.Map
	// accessDenialRunner runs a refusal's audit; nil runs it in a goroutine.
	accessDenialRunner func(func())
	// accessDenialAuditOff is set by a process that records no Enterprise
	// audit event (the MCP server).
	accessDenialAuditOff bool
}

// NewIdentityService creates an IdentityService.
func NewIdentityService(verifier outbound.IdentityVerifier, repositories outbound.RepositoryStore) *IdentityService {
	organization, _ := repositories.(outbound.OrganizationStore)
	teams, _ := repositories.(outbound.TeamStore)
	userPreferences, _ := repositories.(outbound.UserPreferencesStore)
	repositoryMetadata, _ := repositories.(outbound.RepositoryMetadataTransactions)
	_, transactionalPreferences := repositories.(outbound.IdentityTransactions)
	return &IdentityService{
		verifier: verifier, repositories: repositories, organization: organization, teams: teams,
		userPreferences: userPreferences, transactionalPreferences: transactionalPreferences, repositoryMetadata: repositoryMetadata,
	}
}

// Authenticate validates a token, upserts the user, and returns it (login entry point).
// For the first login, a unique username (handle) is automatically assigned from the email local part —
// becomes the first segment of the user's personal namespace URL.
func (service *IdentityService) Authenticate(ctx context.Context, idToken string) (domain.User, error) {
	verified, err := service.verifier.Verify(ctx, idToken)
	if err != nil {
		return domain.User{}, err
	}
	user, _, err := service.authenticateVerified(ctx, verified)
	return user, err
}

// authenticatedUser is the user a verified token signed in as, and whether
// that sign-in created the account.
type authenticatedUser struct {
	user    domain.User
	created bool
}

// authenticateVerified upserts the user of an already verified token. It also
// says whether the account was created by this call: no user with the
// token's ID was stored before it.
func (service *IdentityService) authenticateVerified(ctx context.Context, verified domain.User) (domain.User, bool, error) {
	result, err := identityResult(ctx, service, func(ctx context.Context) (authenticatedUser, error) {
		user := verified
		existing, readErr := service.repositories.GetUser(ctx, verified.ID)
		created := false
		if readErr == nil {
			if existing.AccountRemoved() {
				return authenticatedUser{}, fmt.Errorf("%w: this account was deleted", domain.ErrUnauthorized)
			}
			user = existing
			user.Email = verified.Email
			user.Name = verified.Name
		} else if errors.Is(readErr, domain.ErrNotFound) {
			created = true
		} else {
			return authenticatedUser{}, readErr
		}
		if user.CreatedAt.IsZero() {
			user.CreatedAt = time.Now().UTC()
		}
		if user.Username == "" {
			var err error
			user.Username, err = service.uniqueUsername(ctx, user)
			if err != nil {
				return authenticatedUser{}, err
			}
		}
		if err := service.repositories.UpsertUser(ctx, user); err != nil {
			return authenticatedUser{}, err
		}
		if service.organization != nil {
			if _, err := service.ensurePersonalNamespace(ctx, user); err != nil {
				return authenticatedUser{}, err
			}
		}
		return authenticatedUser{user: user, created: created}, nil
	})
	return result.user, result.created, err
}

// reservedUsernames are reserved words that conflict with URL segments (routing disruption prevention — sync with front RESERVED).
// They are the first segments the site serves itself: its pages, the API and MCP, the install scripts (/install,
// /install.ps1) and the files under public/ (/landing/...). Names with a dot need no entry, since no name may hold one.
// A reservation stops new claims only: an account or organization that already holds the name keeps it.
var reservedUsernames = map[string]bool{
	"api": true, "invite": true, "w": true, "login": true, "settings": true,
	"assets": true, "public": true, "admin": true, "static": true, "cxt": true,
	"pricing": true, "legal": true, "connect": true, "oauth": true, "mcp": true, "enterprises": true,
	"install": true, "landing": true, "guide": true,
}

// reservedHandle says whether no account or organization can take a slug: a
// word the site serves itself, or what a deleted account is shown as.
func reservedHandle(slug string) bool {
	return reservedUsernames[slug] || domain.DeletedAccountHandle(slug)
}

// uniqueUsername creates a global unique handle from the email local part (or name if none) — collision handling (-2, -3, ...).
func (s *IdentityService) uniqueUsername(ctx context.Context, u domain.User) (string, error) {
	seed := u.Email
	if at := strings.IndexByte(seed, '@'); at > 0 {
		seed = seed[:at]
	}
	if seed == "" {
		seed = u.Name
	}
	base := domain.Slugify(seed, "user")
	if !domain.ValidNamespaceSlug(base) {
		base = "user"
	}
	cand := base
	for n := 2; ; n++ {
		if !reservedHandle(cand) {
			other, err := s.repositories.GetUserByUsername(ctx, cand)
			userAvailable := errors.Is(err, domain.ErrNotFound) || err == nil && other.ID == u.ID
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return "", err
			}
			namespaceAvailable := true
			if s.organization != nil {
				claimed, namespaceErr := s.organization.GetNamespaceBySlug(ctx, cand)
				namespaceAvailable = errors.Is(namespaceErr, domain.ErrNotFound) ||
					namespaceErr == nil && claimed.Kind == domain.NamespaceUser && claimed.UserID == u.ID
				if namespaceErr != nil && !errors.Is(namespaceErr, domain.ErrNotFound) {
					return "", namespaceErr
				}
			}
			if userAvailable && namespaceAvailable {
				return cand, nil
			}
		}
		suffix := "-" + strconv.Itoa(n)
		trimmed := base
		if len(trimmed)+len(suffix) > 64 {
			trimmed = strings.TrimRight(trimmed[:64-len(suffix)], "-")
		}
		cand = trimmed + suffix
	}
}

// UpdateProfile updates account settings. Nil fields are not changed.
//
//   - nickname: display alias — free change (empty string = remove).
//   - username: personal Namespace first segment. The previous slug is retained
//     as an alias so existing URL-derived RepoIDs and CLI remotes keep working.
func (service *IdentityService) mutateUpdateProfile(ctx context.Context, user domain.User, username *string, patch domain.UserPreferencesPatch) (domain.User, error) {
	original, err := service.repositories.GetUser(ctx, user.ID)
	if err != nil {
		return domain.User{}, err
	}
	user, err = domain.ApplyUserPreferences(original, patch)
	if err != nil {
		return domain.User{}, err
	}
	var personalNamespace domain.Namespace
	usernameChanged := false
	if username != nil {
		next := domain.Slugify(strings.TrimSpace(*username), "")
		if next == "" {
			return domain.User{}, domain.ErrValidation
		}
		if next != user.Username {
			if reservedHandle(next) {
				return domain.User{}, domain.ErrConflict // reserved word (route conflict)
			}
			if other, err := service.repositories.GetUserByUsername(ctx, next); err == nil && other.ID != user.ID {
				return domain.User{}, domain.ErrConflict // handle already in use
			}
			if err := service.checkPersonalDocumentIdentities(ctx, user.ID); err != nil {
				return domain.User{}, err
			}
			if service.organization != nil {
				var err error
				personalNamespace, err = service.ensurePersonalNamespace(ctx, user)
				if err != nil {
					return domain.User{}, err
				}
				if claimed, claimErr := service.organization.GetNamespaceBySlug(ctx, next); claimErr == nil && claimed.ID != personalNamespace.ID {
					return domain.User{}, domain.ErrConflict
				}
			}
			user.Username = next
			usernameChanged = true
		}
	}
	if err := service.repositories.UpsertUser(ctx, user); err != nil {
		return domain.User{}, err
	}
	if usernameChanged {
		if service.organization != nil {
			if err := service.organization.RenameNamespace(ctx, personalNamespace.ID, user.Username); err != nil {
				_ = service.repositories.UpsertUser(ctx, original)
				return domain.User{}, err
			}
		}
		// Normalize only personal namespace paths. Organization repositories keep the
		// company slug even when their human creator renames a personal handle.
		if list, err := service.repositories.ListRepositoriesForUser(ctx, user.ID); err != nil {
			return domain.User{}, err
		} else {
			for _, repository := range list {
				if repository.OwnerID != user.ID || repository.OwnerUsername == user.Username {
					continue
				}
				if repository.OwnerNamespaceID != "" && service.organization != nil {
					namespace, namespaceErr := service.organization.GetNamespace(ctx, repository.OwnerNamespaceID)
					if namespaceErr != nil {
						return domain.User{}, namespaceErr
					}
					if namespace.Kind == domain.NamespaceOrganization {
						continue
					}
				}
				repository.OwnerUsername = user.Username
				if err := service.repositories.CreateRepository(ctx, repository); err != nil {
					return domain.User{}, err
				}
			}
		}
	}
	return user, nil
}

// RepositoryPatch updates repository settings. Nil fields do not change.
type RepositoryPatch struct {
	Visibility       *domain.Visibility // private|public
	SecretsPolicy    *string            // ""|members(role-based)|owner
	SettingsPolicy   *string            // value meaning same
	GHVisibilitySync *bool              // GitHub public state sync on/off
	Archived         *bool              // Archive (read-only) on/off
	WebhookURL       *string            // Alert webhook (empty string = disabled)
	Slug             *string            // URL segment manual change (heavy — owner unique slug validation)
	PublicRole       *string            // Public role for non-members ("", viewer, puller)
	// ReplacedReportRetentionDays is how many days the server keeps a session
	// report that a report dropping records replaced: 0 keeps them with no
	// time limit, otherwise 1 to domain.MaxReplacedReportRetentionDays.
	ReplacedReportRetentionDays *int
	// TakeOverAddress gives the new Slug to this repository when it is the old
	// address of a repository that moved away; without it that is refused.
	TakeOverAddress bool
}

// UpdateRepositorySettings updates repository settings (public scope, permission policy) — only owner can do this.
func (s *IdentityService) mutateUpdateRepositorySettings(ctx context.Context, userID, repositoryID string, p RepositoryPatch) (domain.Repository, error) {
	repositoryRecord, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return domain.Repository{}, err
	}
	if !s.IsOwner(ctx, repositoryID, userID) {
		return domain.Repository{}, domain.ErrForbidden // Repository settings are owner exclusive
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, repositoryID); err != nil {
		return domain.Repository{}, err
	}
	if p.GHVisibilitySync != nil {
		repositoryRecord.GHVisibilitySync = *p.GHVisibilitySync
	}
	if p.Visibility != nil {
		if repositoryRecord.GHVisibilitySync {
			return domain.Repository{}, domain.ErrConflict // Manual settings locked during sync (to prevent truth conflict)
		}
		if *p.Visibility != domain.VisibilityPrivate && *p.Visibility != domain.VisibilityPublic {
			return domain.Repository{}, domain.ErrValidation
		}
		if *p.Visibility == domain.VisibilityPublic && repositoryRecord.OwnerNamespaceID != "" && s.organization != nil {
			if namespace, nerr := s.organization.GetNamespace(ctx, repositoryRecord.OwnerNamespaceID); nerr == nil && namespace.Kind == domain.NamespaceOrganization {
				policy, perr := s.effectiveOrganizationPolicy(ctx, namespace.OrganizationID)
				if perr != nil || !policy.AllowPublicRepositories {
					return domain.Repository{}, domain.ErrForbidden
				}
			}
		}
		repositoryRecord.Visibility = *p.Visibility
	}
	validPolicy := func(v string) bool { return v == "" || v == "members" || v == "owner" }
	if p.SecretsPolicy != nil {
		if !validPolicy(*p.SecretsPolicy) {
			return domain.Repository{}, domain.ErrValidation
		}
		repositoryRecord.SecretsPolicy = *p.SecretsPolicy
	}
	if p.SettingsPolicy != nil {
		if !validPolicy(*p.SettingsPolicy) {
			return domain.Repository{}, domain.ErrValidation
		}
		repositoryRecord.SettingsPolicy = *p.SettingsPolicy
	}
	if p.Archived != nil {
		repositoryRecord.Archived = *p.Archived
	}
	if p.PublicRole != nil {
		if !domain.ValidPublicRole(*p.PublicRole) {
			return domain.Repository{}, domain.ErrValidation // Only "" | viewer | puller allowed
		}
		repositoryRecord.PublicRole = *p.PublicRole
	}
	if p.WebhookURL != nil {
		repositoryRecord.WebhookURL = strings.TrimSpace(*p.WebhookURL)
	}
	if p.ReplacedReportRetentionDays != nil {
		if !domain.ValidReplacedReportRetentionDays(*p.ReplacedReportRetentionDays) {
			return domain.Repository{}, domain.ErrValidation
		}
		repositoryRecord.ReplacedReportRetentionDays = *p.ReplacedReportRetentionDays
	}
	if p.Slug != nil {
		next := strings.ToLower(strings.TrimSpace(*p.Slug))
		if !domain.ValidRepositorySlug(next) {
			return domain.Repository{}, domain.ErrValidation
		}
		if next != repositoryRecord.Slug {
			// Namespace-unique check (excluding self). Organization repositories may
			// have different human creators, so owner_id alone is insufficient.
			var list []domain.Repository
			var lerr error
			if repositoryRecord.OwnerNamespaceID != "" && s.organization != nil {
				list, lerr = s.organization.ListRepositoriesForNamespace(ctx, repositoryRecord.OwnerNamespaceID)
			} else {
				list, lerr = s.repositories.ListRepositoriesForUser(ctx, repositoryRecord.OwnerID)
			}
			if lerr == nil {
				for _, w := range list {
					if w.ID != repositoryRecord.ID && w.Slug == next {
						return domain.Repository{}, domain.ErrConflict
					}
				}
			}
			// The old address of a repository that moved away is given only
			// when the owner takes it over.
			if repositoryRecord.OwnerNamespaceID != "" {
				existing, err := s.repositories.GetRepositoryByNamespacePath(ctx, repositoryRecord.OwnerNamespaceID, next)
				if err == nil && existing.ID != repositoryRecord.ID {
					if err := s.takeOldAddress(ctx, userID, repositoryRecord.OwnerNamespaceID, repositoryRecord.OwnerUsername, next, existing, p.TakeOverAddress); err != nil {
						return domain.Repository{}, err
					}
				} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
					return domain.Repository{}, err
				}
			}
			repositoryRecord.Slug = next
		}
	}
	if err := s.repositories.CreateRepository(ctx, repositoryRecord); err != nil { // upsert meaning
		return domain.Repository{}, err
	}
	return repositoryRecord, nil
}

// TransferOwnership changes the primary owner (OwnerID) of an organization
// repository to an existing member, authorized by the current primary owner
// or an Organization Owner.
//
//   - The organization stays the repository's creator, and its address does
//     not change; only the primary owner, the owner nobody can remove or
//     demote, changes.
//   - The new primary owner is given the owner role, and the previous one
//     keeps their owner membership, which can then be changed or removed.
//   - A personal repository's primary owner is its creator, the user whose
//     name is in its address. Changing it moves the repository to another
//     address, which happens only by a transfer request the destination
//     accepts (RequestRepositoryTransfer), never here.
func (s *IdentityService) mutateTransferOwnership(ctx context.Context, actorID, repositoryID, targetID string) (domain.Repository, error) {
	repositoryRecord, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return domain.Repository{}, err
	}
	organizationAccess, err := repositoryOrganizationAccess(ctx, s.repositories, repositoryID, actorID)
	if err != nil {
		return domain.Repository{}, err
	}
	if !domain.CanTransferRepository(repositoryRecord, actorID, organizationAccess) {
		return domain.Repository{}, domain.ErrForbidden
	}
	if !s.organizationRepository(ctx, repositoryRecord) {
		return domain.Repository{}, fmt.Errorf("%w: a personal repository changes its creator only by a transfer request the destination accepts", domain.ErrConflict)
	}
	if targetID == repositoryRecord.OwnerID {
		return domain.Repository{}, domain.ErrValidation
	}
	if _, err := s.repositories.GetUser(ctx, targetID); err != nil {
		return domain.Repository{}, domain.ErrNotFound
	}
	if ok, err := s.repositories.IsMember(ctx, repositoryID, targetID); err != nil || !ok {
		return domain.Repository{}, domain.ErrNotFound // only existing members can transfer
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, repositoryID); err != nil {
		return domain.Repository{}, err
	}
	repositoryRecord.OwnerID = targetID
	if err := s.repositories.CreateRepository(ctx, repositoryRecord); err != nil { // upsert
		return domain.Repository{}, err
	}
	// Promote the new primary owner to the owner role (the previous one's owner membership remains unchanged).
	if err := s.repositories.AddMember(ctx, domain.Membership{RepositoryID: repositoryID, UserID: targetID, Role: domain.RoleOwner, CreatedAt: time.Now().UTC()}); err != nil {
		return domain.Repository{}, err
	}
	return repositoryRecord, nil
}

// organizationRepository says whether a repository is in an organization's
// space. A store without organizations has only personal repositories.
func (s *IdentityService) organizationRepository(ctx context.Context, repository domain.Repository) bool {
	if repository.OwnerNamespaceID == "" || s.organization == nil {
		return false
	}
	namespace, err := s.organization.GetNamespace(ctx, repository.OwnerNamespaceID)
	return err == nil && namespace.Kind == domain.NamespaceOrganization
}

// GetRepository retrieves a repository (used in policy decisions etc. at the delivery boundary).
func (s *IdentityService) GetRepository(ctx context.Context, repositoryID string) (domain.Repository, error) {
	return s.repositories.GetRepository(ctx, repositoryID)
}

// RoleOf combines direct/team grants and current Organization Owner authority.
func (s *IdentityService) RoleOf(ctx context.Context, repositoryID, userID string) (domain.MemberRole, bool) {
	return repositoryRole(ctx, s.repositories, repositoryID, userID)
}

// IsOwner includes inherited Organization Owner permissions.
// Changes to settings, policy-enforced owner restrictions, and member management use this determination.
func (s *IdentityService) IsOwner(ctx context.Context, repositoryID, userID string) bool {
	role, ok := s.RoleOf(ctx, repositoryID, userID)
	return ok && role == domain.RoleOwner
}

// CanTransferOwnership says whether an account may change the primary owner
// of an organization repository: its current primary owner or an
// Organization Owner. A personal repository has none to change; it moves to
// another creator by a transfer request.
func (s *IdentityService) CanTransferOwnership(ctx context.Context, repositoryID, actor string) bool {
	repository, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil || !s.organizationRepository(ctx, repository) {
		return false
	}
	organization, err := repositoryOrganizationAccess(ctx, s.repositories, repositoryID, actor)
	return err == nil && domain.CanTransferRepository(repository, actor, organization)
}

// UpdateMemberRole changes a member's role — only owner can do this.
// The constructor's role cannot be changed (to prevent orphaned ownership — transfer is a separate feature).
func (s *IdentityService) mutateUpdateMemberRole(ctx context.Context, actorID, repositoryID, targetID string, role domain.MemberRole) error {
	if !domain.ValidRole(role) {
		return domain.ErrValidation
	}
	if !s.IsOwner(ctx, repositoryID, actorID) {
		return domain.ErrForbidden
	}
	repositoryRecord, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return err
	}
	if targetID == repositoryRecord.OwnerID {
		return domain.ErrConflict // Constructor role is fixed
	}
	ok, err := s.repositories.IsMember(ctx, repositoryID, targetID)
	if err != nil {
		return err
	}
	if !ok {
		return domain.ErrNotFound
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, repositoryID); err != nil {
		return err
	}
	return s.repositories.AddMember(ctx, domain.Membership{RepositoryID: repositoryID, UserID: targetID, Role: role, CreatedAt: time.Now().UTC()})
}

// RemoveMember removes a member. Owner can remove anyone, members can remove themselves.
// Repository constructor (OwnerID) cannot be removed.
func (s *IdentityService) mutateRemoveMember(ctx context.Context, actorID, repositoryID, targetID string) error {
	repositoryRecord, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return err
	}
	if targetID == repositoryRecord.OwnerID {
		return domain.ErrConflict // Owner cannot be removed
	}
	if actorID != targetID && !s.IsOwner(ctx, repositoryID, actorID) {
		return domain.ErrForbidden // Removing others is only for owner
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, repositoryID); err != nil {
		return err
	}
	return s.repositories.RemoveMember(ctx, repositoryID, targetID)
}

// PublicUser returns public information for a user profile (/<username>): user + publicly visible
// repositories (those owned by the user). For others/anonymous, only public; for the user (viewerID==user.ID), full.
// email is filled in only for the user.
func (s *IdentityService) PublicUser(ctx context.Context, username, viewerID string) (domain.User, []domain.Repository, error) {
	u, err := s.repositories.GetUserByUsername(ctx, username)
	if err != nil {
		return domain.User{}, nil, domain.ErrNotFound
	}
	list, err := s.repositories.ListRepositoriesForUser(ctx, u.ID)
	if err != nil {
		return domain.User{}, nil, err
	}
	self := viewerID != "" && viewerID == u.ID
	personalNamespaceID := ""
	if s.organization != nil {
		if ns, nsErr := s.organization.GetNamespaceBySlug(ctx, u.Username); nsErr == nil && ns.Kind == domain.NamespaceUser && ns.UserID == u.ID {
			personalNamespaceID = ns.ID
		}
	}
	out := make([]domain.Repository, 0, len(list))
	for _, w := range list {
		if w.OwnerID != u.ID { // profiles list only owned repositories, not repositories joined as a member
			continue
		}
		// Organization Repository creation records the human creator as OwnerID so
		// Repository authorization has an initial owner. It still belongs on the
		// Organization namespace profile, never on that creator's personal profile.
		if w.OwnerNamespaceID != "" && w.OwnerNamespaceID != personalNamespaceID {
			continue
		}
		if w.IsPublic() || self {
			out = append(out, w)
		}
	}
	if !self {
		u.Email = "" // Privacy — email is only for the user
	}
	return u, out, nil
}

// PublicNamespace is what a profile address (/<name>) names: an organization,
// or a person. Exactly one of Organization and User is set; Repositories are
// the person's.
type PublicNamespace struct {
	Organization *PublicOrganization
	User         *domain.User
	Repositories []domain.Repository
}

// PublicNamespace resolves a profile address in one read, so a page need not
// ask PublicOrganization and PublicUser in turn: the organization with that
// name, as PublicOrganization answers it, else the person with that handle,
// as PublicUser answers them to the viewer, else ErrNotFound. Nothing is read
// for a caller beyond what those two reads would give the same caller.
// PostgreSQL gives a name one owner; where a store holds both, the
// organization comes first, as the web has shown it and as a repository
// address resolves. A name that cannot be an organization's slug may still be
// a handle; any other failure of the organization read is returned rather
// than taken for its absence.
func (s *IdentityService) PublicNamespace(ctx context.Context, name, viewerID string) (PublicNamespace, error) {
	organization, err := s.PublicOrganization(ctx, name, viewerID)
	if err == nil {
		return PublicNamespace{Organization: &organization}, nil
	}
	if !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrValidation) {
		return PublicNamespace{}, err
	}
	user, repositories, err := s.PublicUser(ctx, name, viewerID)
	if err != nil {
		return PublicNamespace{}, err
	}
	return PublicNamespace{User: &user, Repositories: repositories}, nil
}

func (s *IdentityService) repositoryByNamespacePath(ctx context.Context, namespace, slug string) (domain.Repository, error) {
	if s.organization != nil {
		ns, err := s.organization.GetNamespaceBySlug(ctx, namespace)
		if err == nil {
			repository, lookupErr := s.repositories.GetRepositoryByNamespacePath(ctx, ns.ID, slug)
			if errors.Is(lookupErr, domain.ErrNotFound) {
				return s.repositories.GetRepositoryByPath(ctx, namespace, slug)
			}
			return repository, lookupErr
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return domain.Repository{}, err
		}
		// Exact recorded aliases can predate the namespace registry, including
		// an old owner handle. Resolve their target, then authorize that target.
		// The store never guesses a container child or grants access by URL.
		return s.repositories.GetRepositoryByPath(ctx, namespace, slug)
	}
	return s.repositories.GetRepositoryByPath(ctx, namespace, slug)
}

// ReadableRepository resolves a public path without leaking private Repository
// existence. Break-glass is a narrow viewer exception and never creates a
// durable Repository membership.
func (s *IdentityService) ReadableRepository(ctx context.Context, namespace, slug, viewerID string) (domain.Repository, error) {
	repositoryRecord, err := s.repositoryByNamespacePath(ctx, namespace, slug)
	if err != nil {
		return domain.Repository{}, domain.ErrNotFound
	}
	if repositoryRecord.IsPublic() {
		return repositoryRecord, nil
	}
	if viewerID == "" {
		return domain.Repository{}, domain.ErrNotFound
	}
	if role, ok := s.RoleOf(ctx, repositoryRecord.ID, viewerID); ok && role.AtLeast(domain.RoleViewer) {
		return repositoryRecord, nil
	}
	if allowed, accessErr := s.HasBreakGlassAccess(ctx, repositoryRecord.ID, viewerID); accessErr != nil {
		return domain.Repository{}, accessErr
	} else if allowed {
		return repositoryRecord, nil
	}
	return domain.Repository{}, domain.ErrNotFound
}

// cliTokenPrefix is the prefix for CLI token sessions (distinguishes from web sessions "sess_" for listing).
const cliTokenPrefix = "sess_cli_"

// CLITokenInfo is a token list item — only the suffix is stored, as the full value is only exposed once at issuance.
type CLITokenInfo struct {
	Suffix    string    `json:"suffix"`          // Last 8 characters (identifier for display and disposal)
	Label     string    `json:"label,omitempty"` // Device display name (host name/browser summary)
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// sessionKind determines the type of storage record (new uses Kind field, legacy uses plain prefix).
func sessionKind(sess domain.Session) string {
	if sess.Kind != "" {
		return sess.Kind
	}
	if strings.HasPrefix(sess.Token, cliTokenPrefix) {
		return "cli"
	}
	if strings.HasPrefix(sess.Token, "sess_") {
		return "web"
	}
	return ""
}

// sessionHint returns the display suffix (new uses Hint, legacy uses plain token suffix).
func sessionHint(sess domain.Session) string {
	if sess.Hint != "" {
		return sess.Hint
	}
	return domain.TokenHint(sess.Token)
}

// ListCLITokens returns the user's CLI token list (token values are masked — only hint).
func (s *IdentityService) ListCLITokens(ctx context.Context, userID string) ([]CLITokenInfo, error) {
	return s.listSessions(ctx, userID, "cli")
}

func (s *IdentityService) listSessions(ctx context.Context, userID, kind string) ([]CLITokenInfo, error) {
	sessions, err := s.repositories.ListSessionsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []CLITokenInfo
	for _, sess := range sessions {
		if sessionKind(sess) != kind {
			continue
		}
		out = append(out, CLITokenInfo{Suffix: sessionHint(sess), Label: sess.Label, CreatedAt: sess.CreatedAt, ExpiresAt: sess.ExpiresAt})
	}
	return out, nil
}

// RevokeCLIToken revokes the user's CLI token by suffix (last 8 characters).
func (s *IdentityService) RevokeCLIToken(ctx context.Context, userID, suffix string) error {
	return s.revokeSession(ctx, userID, suffix, true)
}

// ListWebSessions returns the list of web login sessions (device management — only hint exposed).
func (s *IdentityService) ListWebSessions(ctx context.Context, userID string) ([]CLITokenInfo, error) {
	return s.listSessions(ctx, userID, "web")
}

// RevokeWebSession revokes the user's web session by suffix (logs out from other devices).
func (s *IdentityService) RevokeWebSession(ctx context.Context, userID, suffix string) error {
	return s.revokeSession(ctx, userID, suffix, false)
}

// revokeSession deletes the user's session by hint (original suffix 8 characters) based on CLI flag.
func (s *IdentityService) revokeSession(ctx context.Context, userID, suffix string, cli bool) error {
	kind := "web"
	if cli {
		kind = "cli"
	}
	sessions, err := s.repositories.ListSessionsForUser(ctx, userID)
	if err != nil {
		return err
	}
	for _, sess := range sessions {
		if sessionKind(sess) != kind {
			continue
		}
		if sessionHint(sess) == suffix {
			return s.repositories.DeleteSession(ctx, sess.Token)
		}
	}
	return domain.ErrNotFound
}

// EndOtherWebSessions signs the user out of every browser but the one whose
// session token is kept. The CLI's tokens and the applications connected
// through MCP stay: they are listed and ended on their own.
func (s *IdentityService) EndOtherWebSessions(ctx context.Context, userID, kept string) error {
	sessions, err := s.repositories.ListSessionsForUser(ctx, userID)
	if err != nil {
		return err
	}
	keep := domain.HashToken(kept)
	for _, sess := range sessions {
		if sessionKind(sess) != "web" || sess.Token == keep || sess.Token == kept {
			continue
		}
		if err := s.repositories.DeleteSession(ctx, sess.Token); err != nil {
			return err
		}
	}
	return nil
}

// cliTokenTTL is the lifespan of a CLI token (time-to-live).
const cliTokenTTL = 365 * 24 * time.Hour

const (
	mcpAccessTokenTTL  = time.Hour
	mcpRefreshTokenTTL = 30 * 24 * time.Hour
)

// CreateCLIToken issues a CLI token session (issued from web → cxt login <token>).
// It follows the "sess_" format, which ResolveUser interprets directly. The original token is exposed only once here, and the server stores only a hash (at-rest encryption).
// The label is the device display name (device flow uses CLI host name, web issuance can be empty).
func (s *IdentityService) CreateCLIToken(ctx context.Context, userID, label string) (domain.Session, error) {
	return s.issueSession(ctx, userID, "sess_cli_", "cli", label, cliTokenTTL)
}

// IssueMCPTokenPair issues a short-lived read-only MCP access token and a
// client-bound refresh token. Both are stored only by hash through the
// existing session store. The refresh token deliberately does not use the
// sess_ prefix, so it cannot be presented to ordinary API/MCP bearer gates.
func (s *IdentityService) IssueMCPTokenPair(ctx context.Context, userID, clientID string, resources ...string) (domain.OAuthTokenPair, error) {
	resource := ""
	if len(resources) > 0 {
		if len(resources) != 1 || resources[0] == "" {
			return domain.OAuthTokenPair{}, domain.ErrValidation
		}
		resource = resources[0]
	}
	return identityResult(ctx, s, func(ctx context.Context) (domain.OAuthTokenPair, error) {
		return s.issueMCPTokenPair(ctx, userID, clientID, resource)
	})
}

// issueSession issues a session: storage is HashToken(original)+hint+kind+label, the returned Token is the original.
// Device display labels are truncated to 64 bytes; MCP client IDs remain exact.
func (s *IdentityService) issueSession(ctx context.Context, userID, prefix, kind, label string, ttl time.Duration) (domain.Session, error) {
	return s.issueGrantedSession(ctx, userID, prefix, kind, label, ttl, "")
}

func (s *IdentityService) issueGrantedSession(ctx context.Context, userID, prefix, kind, label string, ttl time.Duration, grantID string) (domain.Session, error) {
	now := time.Now().UTC()
	raw := domain.NewID(prefix)
	if kind != "mcp_access" && kind != "mcp_refresh" {
		if label = strings.TrimSpace(label); len(label) > 64 {
			label = label[:64]
		}
	}
	stored := domain.Session{
		GrantID:   grantID,
		Token:     domain.HashToken(raw),
		UserID:    userID,
		Hint:      domain.TokenHint(raw),
		Kind:      kind,
		Label:     label,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	if err := s.repositories.CreateSession(ctx, stored); err != nil {
		return domain.Session{}, err
	}
	stored.Token = raw // Only the original token is passed to the caller (cookie/issue response)
	return stored, nil
}

// CreateRepository creates a repository and registers its creator as an owner member.
// It derives the URL slug from the name, making it unique within the owner via -2, -3, and so on.
func (s *IdentityService) mutateCreateRepository(ctx context.Context, owner domain.User, name string, takeOver bool) (domain.Repository, error) {
	name = strings.TrimSpace(name)
	// Naming rules (enforced in English): starts with a letter, ends with a letter or number, middle can only contain [A-Za-z0-9_-].
	if !domain.ValidRepositoryName(name) {
		return domain.Repository{}, domain.ErrValidation
	}
	now := time.Now().UTC()
	var namespaceID string
	if s.organization != nil {
		namespace, err := s.ensurePersonalNamespace(ctx, owner)
		if err != nil {
			return domain.Repository{}, err
		}
		namespaceID = namespace.ID
	}
	slug := s.uniqueSlug(ctx, owner.ID, name, "")
	if namespaceID != "" {
		var err error
		slug, _, err = s.uniqueNamespaceRepositorySlug(ctx, owner.ID, namespaceID, owner.Username, name, "", takeOver)
		if err != nil {
			return domain.Repository{}, err
		}
	}
	repositoryRecord := domain.Repository{
		ID:               domain.NewID("ws_"),
		Name:             name,
		OwnerID:          owner.ID,
		Slug:             slug,
		OwnerUsername:    owner.Username,
		OwnerNamespaceID: namespaceID,
		CreatedAt:        now,
	}
	if err := s.repositories.CreateRepository(ctx, repositoryRecord); err != nil {
		return domain.Repository{}, err
	}
	if err := s.repositories.AddMember(ctx, domain.Membership{RepositoryID: repositoryRecord.ID, UserID: owner.ID, Role: domain.RoleOwner, CreatedAt: now}); err != nil {
		return domain.Repository{}, err
	}
	return repositoryRecord, nil
}

// uniqueSlug generates a unique slug among the owner's repositories.
// selfID is a value to exclude self collisions during backfill (new creation is "").
func (s *IdentityService) uniqueSlug(ctx context.Context, ownerID, name, selfID string) string {
	taken := map[string]bool{}
	if list, err := s.repositories.ListRepositoriesForUser(ctx, ownerID); err == nil {
		for _, w := range list {
			if w.OwnerID == ownerID && w.ID != selfID && w.Slug != "" {
				taken[w.Slug] = true
			}
		}
	}
	base := domain.RepositorySlug(name)
	cand := base
	for n := 2; taken[cand]; n++ {
		cand = base + "-" + strconv.Itoa(n)
	}
	return cand
}

// ListRepositories returns the list of repositories the user belongs to.
// Legacy repositories without slugs are lazily backfilled here (self-healing in query paths).
func (s *IdentityService) ListRepositories(ctx context.Context, userID string) ([]domain.Repository, error) {
	list, err := s.repositories.ListRepositoriesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i, w := range list {
		if w.Slug != "" && w.OwnerUsername != "" {
			continue
		}
		if fixed, ferr := s.backfillRepository(ctx, w); ferr == nil {
			list[i] = fixed
		}
	}
	return list, nil
}

// backfillRepository fills in legacy records with slug/owner_username.
func (s *IdentityService) backfillRepository(ctx context.Context, w domain.Repository) (domain.Repository, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.Repository, error) {
		current, err := s.repositories.GetRepository(ctx, w.ID)
		if err != nil {
			return domain.Repository{}, err
		}
		if err := s.checkRepositoryDocumentIdentities(ctx, w.ID); err != nil {
			return domain.Repository{}, err
		}
		return s.backfillRepositoryCommand(ctx, current)
	})
}

func (s *IdentityService) backfillRepositoryCommand(ctx context.Context, w domain.Repository) (domain.Repository, error) {
	owner, err := s.repositories.GetUser(ctx, w.OwnerID)
	if err != nil {
		return w, err
	}
	if owner.Username == "" { // Heals legacy users too.
		owner.Username, err = s.uniqueUsername(ctx, owner)
		if err != nil {
			return w, err
		}
		if err := s.repositories.UpsertUser(ctx, owner); err != nil {
			return w, err
		}
	}
	if w.Slug == "" {
		w.Slug = s.uniqueSlug(ctx, w.OwnerID, w.Name, w.ID)
	}
	personalNamespace := true
	if w.OwnerNamespaceID != "" && s.organization != nil {
		if namespace, nerr := s.organization.GetNamespace(ctx, w.OwnerNamespaceID); nerr == nil && namespace.Kind == domain.NamespaceOrganization {
			personalNamespace = false
		}
	}
	if personalNamespace {
		w.OwnerUsername = owner.Username
	}
	if w.OwnerNamespaceID == "" && s.organization != nil {
		if namespace, nerr := s.ensurePersonalNamespace(ctx, owner); nerr == nil {
			w.OwnerNamespaceID = namespace.ID
		}
	}
	if err := s.repositories.CreateRepository(ctx, w); err != nil { // Upsert in FS/PG.
		return w, err
	}
	return w, nil
}

// Invite creates a repository invitation (share token) — maintainer level (5-rung ladder).
// If email=="" anyone can join, otherwise only that email can accept.
// If ttl>0 it expires after that time (AcceptInvite checks), 0 is indefinite. Negative values reject.
func (s *IdentityService) mutateInvite(ctx context.Context, userID, repositoryID, email string, role domain.MemberRole, ttl time.Duration) (domain.Invite, error) {
	actor, ok := s.RoleOf(ctx, repositoryID, userID)
	if !ok || !actor.AtLeast(domain.RoleMaintainer) {
		return domain.Invite{}, domain.ErrForbidden
	}
	if !domain.ValidRole(role) {
		return domain.Invite{}, domain.ErrValidation // Reject invalid/ruined role values (RoleOf fail-closed and consistent).
	}
	// Prevent role upgrades: higher roles than own cannot be granted directly.
	// Especially owner grants are blocked via this gate (maintainer circumvents owner invites).
	// UpdateMemberRole is owner-only — invites cannot be backdoors.
	if !actor.AtLeast(role) {
		return domain.Invite{}, domain.ErrForbidden
	}
	if ttl < 0 {
		return domain.Invite{}, domain.ErrValidation
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, repositoryID); err != nil {
		return domain.Invite{}, err
	}
	var expires *time.Time
	if ttl > 0 {
		t := time.Now().UTC().Add(ttl)
		expires = &t
	}
	inv := domain.Invite{
		Token:        domain.NewID("inv_"),
		RepositoryID: repositoryID,
		Email:        strings.TrimSpace(email),
		Role:         role,
		Status:       domain.InvitePending,
		CreatedBy:    userID,
		CreatedAt:    time.Now().UTC(),
		ExpiresAt:    expires,
	}
	if err := s.repositories.CreateInvite(ctx, inv); err != nil {
		return domain.Invite{}, err
	}
	return inv, nil
}

// AcceptInvite serializes membership changes and their notification in one transaction.
func (s *IdentityService) AcceptInvite(ctx context.Context, user domain.User, token string) (out domain.Repository, err error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.Repository, error) {
		inv, err := s.repositories.GetInvite(ctx, token)
		if err != nil {
			return domain.Repository{}, err
		}
		if tx, ok := s.repositories.(outbound.RepositoryMetadataTransactions); ok {
			var result domain.Repository
			err = tx.WithinRepositoryMetadata(ctx, inv.RepositoryID, func(ctx context.Context) error { result, err = s.acceptInvite(ctx, user, token); return err })
			return result, err
		}
		return s.acceptInvite(ctx, user, token)
	})
}

// AcceptInvite joins a repository by token (member addition is idempotent — link reuse possible).
func (s *IdentityService) acceptInvite(ctx context.Context, user domain.User, token string) (domain.Repository, error) {
	inv, err := s.repositories.GetInvite(ctx, token)
	if err != nil {
		return domain.Repository{}, err // ErrNotFound
	}
	if inv.Status != domain.InvitePending {
		return domain.Repository{}, domain.ErrConflict // Revoked/expired.
	}
	if inv.ExpiresAt != nil && time.Now().After(*inv.ExpiresAt) {
		return domain.Repository{}, domain.ErrConflict
	}
	if inv.Email != "" && !strings.EqualFold(inv.Email, user.Email) {
		return domain.Repository{}, domain.ErrForbidden // Invite to specific email target
	}
	targets := []string{inv.RepositoryID}
	if bindings, ok := s.repositories.(outbound.RepositoryBindings); ok {
		targets, err = bindings.InviteTargets(ctx, token)
		if err != nil {
			return domain.Repository{}, err
		}
	}
	if len(targets) == 0 {
		return domain.Repository{}, domain.ErrIntegrity
	}
	// Validate every target before the first write (development adapters have no rollback).
	for _, id := range targets {
		if _, err := s.repositories.GetRepository(ctx, id); err != nil {
			return domain.Repository{}, err
		}
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, targets...); err != nil {
		return domain.Repository{}, err
	}
	var result domain.Repository
	for _, id := range targets {
		joined, err := s.acceptRepositoryInvite(ctx, user, inv, id)
		if err != nil {
			return domain.Repository{}, err
		}
		if id == inv.RepositoryID {
			result = joined
		}
	}
	if result.ID == "" {
		return domain.Repository{}, domain.ErrIntegrity
	}
	return result, nil
}

func (s *IdentityService) acceptRepositoryInvite(ctx context.Context, user domain.User, inv domain.Invite, repositoryID string) (domain.Repository, error) {
	repository, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return domain.Repository{}, err
	}
	members, err := s.repositories.ListMembers(ctx, repositoryID)
	if err != nil {
		return domain.Repository{}, err
	}
	var existingRole domain.MemberRole
	wasMember := false
	for _, member := range members {
		if member.UserID == user.ID {
			if !domain.ValidRole(member.Role) {
				return domain.Repository{}, domain.ErrIntegrity
			}
			existingRole, wasMember = member.Role, true
			break
		}
	}
	if repository.OwnerID == user.ID {
		existingRole, wasMember = domain.RoleOwner, true
	}
	// Reinviting an old low role invite does not downgrade the current permissions. For existing members,
	// an invite is upserted only if it explicitly promotes, and is a no-op if it is equal or lower.
	if !wasMember || !existingRole.AtLeast(inv.Role) {
		if err := s.repositories.AddMember(ctx, domain.Membership{
			RepositoryID: repositoryID,
			UserID:       user.ID,
			Role:         inv.Role,
			CreatedAt:    time.Now().UTC(),
		}); err != nil {
			return domain.Repository{}, err
		}
		if err := appendRepositoryAudit(ctx, s.repositories, user.ID, repositoryID, "repository.invitation.accepted"); err != nil {
			return domain.Repository{}, err
		}
	}
	repositoryRecord, err := s.repositories.GetRepository(ctx, repositoryID)
	if err != nil {
		return domain.Repository{}, err
	}
	// Legacy records are immediately healed for redirect URL (/<owner_username>/<slug>) for join redirection.
	if repositoryRecord.Slug == "" || repositoryRecord.OwnerUsername == "" {
		if fixed, ferr := s.backfillRepository(ctx, repositoryRecord); ferr == nil {
			repositoryRecord = fixed
		}
	}
	// Only new joins are notified — invite links are idempotent (accept), so re-clicks by existing members are silent.
	if !wasMember {
		// The notice leaves for an address the repository's managers chose, such as a chat: it never carries an e-mail address.
		who := user.Username
		if who == "" {
			who = "someone without a username"
		}
		if err := enqueueRepositoryNotification(ctx, s.repositories, repositoryRecord, "member_joined", fmt.Sprintf("cxthub: %s — %s joined as %s", repositoryRecord.Name, who, inv.Role)); err != nil {
			return domain.Repository{}, err
		}
	}
	return repositoryRecord, nil
}

// ListMembers returns the list of repository members (caller must be a member).
func (s *IdentityService) ListMembers(ctx context.Context, userID, repositoryID string) ([]domain.Membership, error) {
	_, ok := s.RoleOf(ctx, repositoryID, userID)
	if !ok {
		return nil, domain.ErrForbidden
	}
	return s.repositories.ListMembers(ctx, repositoryID)
}

// RevokeInvite invalidates the invite — requires maintainer or higher (same gate as creation). Blocks token reuse.
func (s *IdentityService) mutateRevokeInvite(ctx context.Context, userID, repositoryID, token string) error {
	inv, err := s.repositories.GetInvite(ctx, token)
	if err != nil {
		return err
	}
	if inv.RepositoryID != repositoryID {
		return domain.ErrNotFound
	}
	actor, ok := s.RoleOf(ctx, inv.RepositoryID, userID)
	if !ok || !actor.AtLeast(domain.RoleMaintainer) {
		return domain.ErrForbidden
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, repositoryID); err != nil {
		return err
	}
	return s.repositories.UpdateInviteStatus(ctx, token, domain.InviteRevoked)
}

// ListInvites returns the list of repository invites — requires maintainer or higher (for invite management screen).
func (s *IdentityService) ListInvites(ctx context.Context, userID, repositoryID string) ([]domain.Invite, error) {
	actor, ok := s.RoleOf(ctx, repositoryID, userID)
	if !ok || !actor.AtLeast(domain.RoleMaintainer) {
		return nil, domain.ErrForbidden
	}
	return s.repositories.ListInvites(ctx, repositoryID)
}

// sessionTTL is the server session lifetime.
const sessionTTL = 30 * 24 * time.Hour

// Login validates and upserts an IDP token (Firebase ID token / dev token), issuing a server session (stored in DB).
// label is the device display name (browser/OS summary — derived from UA in the delivery layer).
func (s *IdentityService) Login(ctx context.Context, idpToken, label string) (domain.User, domain.Session, error) {
	u, sess, _, err := s.LoginAdmitted(ctx, idpToken, label, nil)
	return u, sess, err
}

// LoginAdmitted is Login with an admission check between token verification and
// the first write. admit receives the verified user ID, so a caller can limit
// logins per account without trusting client-supplied addresses. An admit error is
// returned unchanged and nothing is written. The boolean says whether this sign-in
// created the account.
func (s *IdentityService) LoginAdmitted(ctx context.Context, idpToken, label string, admit func(context.Context, string) error) (domain.User, domain.Session, bool, error) {
	verified, err := s.verifier.Verify(ctx, idpToken)
	if err != nil {
		return domain.User{}, domain.Session{}, false, err
	}
	if admit != nil {
		if err := admit(ctx, verified.ID); err != nil {
			return domain.User{}, domain.Session{}, false, err
		}
	}
	u, created, err := s.authenticateVerified(ctx, verified)
	if err != nil {
		return domain.User{}, domain.Session{}, false, err
	}
	sess, err := s.issueSession(ctx, u.ID, "sess_", "web", label, sessionTTL)
	if err != nil {
		return domain.User{}, domain.Session{}, false, err
	}
	return u, sess, created, nil
}

// Logout deletes the session (idempotent — deletes hash record and legacy plaintext record).
func (s *IdentityService) Logout(ctx context.Context, sessionToken string) error {
	return s.repositories.DeleteSession(ctx, sessionToken)
}

// ResolveSession interprets a session token as a user. Expired/invalid → domain.ErrUnauthorized.
// The storage is queried by hash, and legacy plaintext records are promoted to hash records lazily (migration — existing login/CLI tokens do not break).
func (s *IdentityService) resolveSessionRecord(ctx context.Context, token string) (domain.Session, domain.User, error) {
	sess, err := s.repositories.GetSession(ctx, domain.HashToken(token))
	if errors.Is(err, domain.ErrNotFound) {
		sess, err = s.repositories.MigrateSession(ctx, token)
	}
	if err != nil {
		return domain.Session{}, domain.User{}, domain.ErrUnauthorized
	}
	if time.Now().After(sess.ExpiresAt) {
		_ = s.repositories.DeleteSession(ctx, sess.Token)
		return domain.Session{}, domain.User{}, domain.ErrUnauthorized
	}
	u, err := s.repositories.GetUser(ctx, sess.UserID)
	if err != nil {
		return domain.Session{}, domain.User{}, domain.ErrUnauthorized
	}
	return sess, u, nil
}

func (s *IdentityService) ResolveSession(ctx context.Context, token string) (domain.User, error) {
	sess, user, err := s.resolveSessionRecord(ctx, token)
	if err != nil || sess.Kind == "mcp_access" || sess.Kind == "mcp_refresh" {
		return domain.User{}, domain.ErrUnauthorized
	}
	return user, nil
}

// RequireWebSession refuses an account that is not signed in on the web with
// this token: a CLI, an upload token and an AI tool are not the person's own
// hand.
func (s *IdentityService) RequireWebSession(ctx context.Context, actor, token string) error {
	if actor == "" || !strings.HasPrefix(token, "sess_") {
		return domain.ErrForbidden
	}
	sess, user, err := s.resolveSessionRecord(ctx, token)
	if err != nil {
		return err
	}
	if sess.Kind != "web" || user.ID != actor {
		return domain.ErrForbidden
	}
	return nil
}

// ResolveUser interprets a Bearer token as a user: "sess_" prefix indicates a server session, otherwise validates and upserts an IDP token.
// The requireUser middleware is used on all protected routes.
func (s *IdentityService) ResolveUser(ctx context.Context, bearer string) (domain.User, error) {
	if bearer == "" {
		return domain.User{}, domain.ErrUnauthorized
	}
	// OAuth refresh capabilities are accepted only by /oauth/token. Sending one
	// to an API or MCP bearer gate must not fall through to the external IDP.
	// An upload token is accepted only in its own header, on the upload
	// routes (ResolveUploadToken); as a bearer it is refused here and never
	// sent on to the external IDP.
	if strings.HasPrefix(bearer, "refresh_") || strings.HasPrefix(bearer, domain.UploadTokenPrefix) {
		return domain.User{}, domain.ErrUnauthorized
	}
	if strings.HasPrefix(bearer, "sess_") {
		sess, user, err := s.resolveSessionRecord(ctx, bearer)
		if err != nil || sess.Kind == "mcp_access" || sess.Kind == "mcp_refresh" {
			return domain.User{}, domain.ErrUnauthorized
		}
		return user, nil
	}
	return s.Authenticate(ctx, bearer)
}

// ResolveMCPUser accepts only short-lived MCP access sessions. It deliberately
// excludes web, CLI, refresh, and raw IDP tokens so the remote connector has a
// separate authentication boundary from the mutation-capable REST API.
func (s *IdentityService) ResolveMCPUser(ctx context.Context, bearer string, resources ...string) (domain.User, error) {
	if !strings.HasPrefix(bearer, "sess_") {
		return domain.User{}, domain.ErrUnauthorized
	}
	sess, user, err := s.resolveSessionRecord(ctx, bearer)
	if err != nil || sess.Kind != "mcp_access" {
		return domain.User{}, domain.ErrUnauthorized
	}
	if err := s.checkMCPGrant(ctx, sess, resources...); err != nil {
		return domain.User{}, err
	}
	return user, nil
}
