package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// A repository's creator is the account or organization whose name is in its
// address. Moving a repository to another creator is a request the creator
// side makes and the destination answers:
//
//   - the creator side asks: the user of a personal repository, or an owner
//     of the organization of an organization repository;
//   - the destination accepts or declines: the user, or any owner of the
//     destination organization;
//   - the creator side may cancel while the request is open; a request is
//     open for domain.RepositoryTransferLifetime, and a repository has at
//     most one open request;
//   - only an acceptance moves the repository, after everything is checked
//     again: the repository is still at the address the request was made
//     for, the person who asked still speaks for its creator, the
//     destination's policy admits it and its name is free there.
//
// The move keeps content IDs, bound sync IDs, direct collaborators and the
// historical URL aliases (the old address keeps resolving); source
// organization inheritance and team grants do not travel. The primary owner
// becomes somebody who speaks for the destination, and the GitHub
// installations of other spaces stop reading into the repository.

// repositoryTransferHistory is how long an answered request stays in the
// lists, so that the person who asked sees the answer.
const repositoryTransferHistory = 30 * 24 * time.Hour

// RepositoryTransferView is a request as one account sees it.
type RepositoryTransferView struct {
	domain.RepositoryTransfer
	// CanAnswer: the viewer may accept or decline. CanCancel: the viewer may
	// withdraw it.
	CanAnswer bool `json:"can_answer"`
	CanCancel bool `json:"can_cancel"`
	// RepositoryBytes is what the repository holds now, for either side
	// (where storage is counted). DestinationBytes and DestinationLimitBytes
	// are what the destination holds and its policy's cap (0: none), for the
	// side that answers only, so that it sees before accepting whether the
	// repository fits; the side that asks learns nothing of the destination.
	RepositoryBytes       *int64 `json:"repository_bytes,omitempty"`
	DestinationBytes      *int64 `json:"destination_bytes,omitempty"`
	DestinationLimitBytes *int64 `json:"destination_limit_bytes,omitempty"`
}

// RepositoryTransfers are the requests an account receives (for its personal
// space and the organizations it owns) and the ones its spaces sent.
type RepositoryTransfers struct {
	Incoming []RepositoryTransferView `json:"incoming"`
	Outgoing []RepositoryTransferView `json:"outgoing"`
}

func (s *IdentityService) repositoryTransferStore() (outbound.RepositoryTransferStore, error) {
	st, ok := s.repositories.(outbound.RepositoryTransferStore)
	if !ok || s.organization == nil {
		return nil, domain.ErrForbidden
	}
	return st, nil
}

// speaksFor says whether an account acts for a space: the user of a personal
// space, an owner of an organization's.
func (s *IdentityService) speaksFor(ctx context.Context, actor string, ns domain.Namespace) bool {
	if actor == "" {
		return false
	}
	if ns.Kind == domain.NamespaceOrganization {
		role, _ := s.OrganizationRoleOf(ctx, ns.OrganizationID, actor)
		return role == domain.OrganizationOwner
	}
	return ns.Kind == domain.NamespaceUser && ns.UserID == actor
}

// transferDestinationAdmits checks what the destination decides about a
// repository moving in: its policy, and that the address is free. It runs
// when the destination accepts, for the destination: the answers name its
// private repositories and its policy.
func (s *IdentityService) transferDestinationAdmits(ctx context.Context, repo domain.Repository, next domain.Namespace) error {
	if next.Kind == domain.NamespaceOrganization {
		policy, err := s.effectiveOrganizationPolicy(ctx, next.OrganizationID)
		if err != nil {
			return err
		}
		if repo.IsPublic() && !policy.AllowPublicRepositories {
			return fmt.Errorf("%w: the destination organization does not allow public repositories", domain.ErrConflict)
		}
	}
	existing, err := s.repositories.GetRepositoryByNamespacePath(ctx, next.ID, repo.Slug)
	if err == nil && existing.ID != repo.ID {
		return fmt.Errorf("%w: the destination already has a repository at this address", domain.ErrConflict)
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	return nil
}

func (s *IdentityService) repositoryTransferAudit(ctx context.Context, t domain.RepositoryTransfer, actor, action string, now time.Time) error {
	seen := map[string]bool{}
	for _, id := range []string{t.SourceNamespaceID, t.DestinationNamespaceID} {
		ns, err := s.organization.GetNamespace(ctx, id)
		if err != nil {
			return err
		}
		if ns.Kind != domain.NamespaceOrganization || seen[ns.OrganizationID] {
			continue
		}
		seen[ns.OrganizationID] = true
		reason := t.SourceSlug + "/" + t.RepositorySlug + " -> " + t.DestinationSlug
		if err := s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, ns.OrganizationID, actor, action, "repository", t.RepositoryID, reason, now)); err != nil {
			return err
		}
	}
	return nil
}

func (s *IdentityService) repositoryTransferView(ctx context.Context, actor string, t domain.RepositoryTransfer, now time.Time) RepositoryTransferView {
	v := RepositoryTransferView{RepositoryTransfer: t}
	v.Status = t.StatusAt(now)
	if !t.Open(now) {
		return v
	}
	if next, err := s.organization.GetNamespace(ctx, t.DestinationNamespaceID); err == nil {
		v.CanAnswer = s.speaksFor(ctx, actor, next)
	}
	if source, err := s.organization.GetNamespace(ctx, t.SourceNamespaceID); err == nil {
		v.CanCancel = s.speaksFor(ctx, actor, source)
	}
	// A public repository counts nothing in a space's storage (migration
	// 0204): there is no size to weigh against the destination's limit.
	if repo, err := s.repositories.GetRepository(ctx, t.RepositoryID); err == nil && repo.IsPublic() {
		return v
	}
	if sizes, ok := s.repositories.(outbound.StorageSizeReader); ok {
		if bytes, err := sizes.RepositoryStorageBytes(ctx, t.RepositoryID); err == nil {
			v.RepositoryBytes = &bytes
		}
		if v.CanAnswer {
			if current, limit, err := sizes.NamespaceStorageLimit(ctx, t.DestinationNamespaceID); err == nil {
				v.DestinationBytes, v.DestinationLimitBytes = &current, &limit
			}
		}
	}
	return v
}

// RepositoryStorageBytes answers what a repository holds to its owners, nil
// where storage is not counted: what a transfer would move.
func (s *IdentityService) RepositoryStorageBytes(ctx context.Context, actor, repositoryID string) (*int64, error) {
	if !s.IsOwner(ctx, repositoryID, actor) {
		return nil, domain.ErrForbidden
	}
	sizes, ok := s.repositories.(outbound.StorageSizeReader)
	if !ok {
		return nil, nil
	}
	bytes, err := sizes.RepositoryStorageBytes(ctx, repositoryID)
	if err != nil {
		return nil, err
	}
	return &bytes, nil
}

// RequestRepositoryTransfer asks the destination (a user's or an
// organization's slug) to take a repository. expectedNamespace and
// expectedSlug are the address the caller saw; a repository that has moved
// since is a conflict.
func (s *IdentityService) RequestRepositoryTransfer(ctx context.Context, actor, id, expectedNamespace, expectedSlug, destination string) (RepositoryTransferView, error) {
	return identityResult(ctx, s, func(ctx context.Context) (RepositoryTransferView, error) {
		st, err := s.repositoryTransferStore()
		if err != nil {
			return RepositoryTransferView{}, err
		}
		repo, err := s.repositories.GetRepository(ctx, id)
		if err != nil {
			return RepositoryTransferView{}, err
		}
		if repo.OwnerNamespaceID != expectedNamespace || repo.Slug != expectedSlug {
			return RepositoryTransferView{}, domain.ErrConflict
		}
		source, err := s.organization.GetNamespace(ctx, repo.OwnerNamespaceID)
		if err != nil {
			return RepositoryTransferView{}, err
		}
		if !s.speaksFor(ctx, actor, source) {
			return RepositoryTransferView{}, fmt.Errorf("%w: only the repository's creator asks to transfer it", domain.ErrForbidden)
		}
		if err := s.checkRepositoryDocumentIdentities(ctx, id); err != nil {
			return RepositoryTransferView{}, err
		}
		slug := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(destination), "@")))
		next, err := s.organization.GetNamespaceBySlug(ctx, slug)
		if errors.Is(err, domain.ErrNotFound) {
			// A user who has not made a repository yet has no space; the
			// request makes it, as the user's first repository would.
			user, uerr := s.repositories.GetUserByUsername(ctx, slug)
			if uerr != nil {
				return RepositoryTransferView{}, err
			}
			next, err = s.ensurePersonalNamespace(ctx, user)
		}
		if err != nil {
			return RepositoryTransferView{}, err
		}
		if next.ID == source.ID {
			return RepositoryTransferView{}, fmt.Errorf("%w: the repository is already there", domain.ErrValidation)
		}
		if next.Kind != domain.NamespaceUser && next.Kind != domain.NamespaceOrganization {
			return RepositoryTransferView{}, domain.ErrValidation
		}
		// What the destination decides (its policy, and whether the name is
		// free there) is checked when it answers, not now: the person asking
		// may not see the destination's private repositories or its
		// policy, and a refusal here would tell them.
		now := time.Now().UTC()
		earlier, err := st.ListRepositoryTransfers(ctx, id, nil, time.Time{})
		if err != nil {
			return RepositoryTransferView{}, err
		}
		for _, t := range earlier {
			if t.Status != domain.RepositoryTransferPending {
				continue
			}
			if t.Open(now) {
				return RepositoryTransferView{}, fmt.Errorf("%w: the repository already has an open transfer request", domain.ErrConflict)
			}
			// A request past its expiry no longer holds the repository. It
			// changed when it expired, which is what the lists count from.
			t.Status, t.UpdatedAt = domain.RepositoryTransferExpired, t.ExpiresAt
			if err := st.PutRepositoryTransfer(ctx, t); err != nil {
				return RepositoryTransferView{}, err
			}
		}
		t := domain.RepositoryTransfer{
			ID: domain.NewID("rt_"), RepositoryID: id, RepositoryName: repo.Name,
			SourceNamespaceID: source.ID, SourceSlug: source.Slug, RepositorySlug: repo.Slug,
			DestinationNamespaceID: next.ID, DestinationSlug: next.Slug, DestinationKind: string(next.Kind),
			Status: domain.RepositoryTransferPending, CreatedBy: actor,
			CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(domain.RepositoryTransferLifetime),
		}
		if err := st.PutRepositoryTransfer(ctx, t); err != nil {
			return RepositoryTransferView{}, err
		}
		if err := s.repositoryTransferAudit(ctx, t, actor, "repository.transfer.requested", now); err != nil {
			return RepositoryTransferView{}, err
		}
		return s.repositoryTransferView(ctx, actor, t, now), nil
	})
}

// ListRepositoryTransfers answers the open requests an account may answer
// or withdraw, with the ones answered or expired in the last 30 days.
func (s *IdentityService) ListRepositoryTransfers(ctx context.Context, actor string) (RepositoryTransfers, error) {
	out := RepositoryTransfers{Incoming: []RepositoryTransferView{}, Outgoing: []RepositoryTransferView{}}
	st, err := s.repositoryTransferStore()
	if err != nil {
		return out, err
	}
	mine := map[string]bool{}
	if u, err := s.repositories.GetUser(ctx, actor); err == nil && u.Username != "" {
		if ns, err := s.organization.GetNamespaceBySlug(ctx, u.Username); err == nil && ns.Kind == domain.NamespaceUser && ns.UserID == actor {
			mine[ns.ID] = true
		}
	} else if err != nil {
		return out, err
	}
	orgs, err := s.organization.ListOrganizationsForUser(ctx, actor)
	if err != nil {
		return out, err
	}
	for _, org := range orgs {
		if role, _ := s.OrganizationRoleOf(ctx, org.ID, actor); role == domain.OrganizationOwner {
			mine[org.NamespaceID] = true
		}
	}
	if len(mine) == 0 {
		return out, nil
	}
	namespaces := make([]string, 0, len(mine))
	for id := range mine {
		namespaces = append(namespaces, id)
	}
	now := time.Now().UTC()
	list, err := st.ListRepositoryTransfers(ctx, "", namespaces, now.Add(-repositoryTransferHistory))
	if err != nil {
		return out, err
	}
	for _, t := range list {
		v := s.repositoryTransferView(ctx, actor, t, now)
		if mine[t.DestinationNamespaceID] {
			out.Incoming = append(out.Incoming, v)
		}
		if mine[t.SourceNamespaceID] {
			out.Outgoing = append(out.Outgoing, v)
		}
	}
	return out, nil
}

// RepositoryTransferRequest answers the latest request for a repository
// (open, or answered or expired in the last 30 days) to its owners, nil for
// none.
func (s *IdentityService) RepositoryTransferRequest(ctx context.Context, actor, repositoryID string) (*RepositoryTransferView, error) {
	st, err := s.repositoryTransferStore()
	if err != nil {
		return nil, err
	}
	if !s.IsOwner(ctx, repositoryID, actor) {
		return nil, domain.ErrForbidden
	}
	now := time.Now().UTC()
	list, err := st.ListRepositoryTransfers(ctx, repositoryID, nil, now.Add(-repositoryTransferHistory))
	if err != nil || len(list) == 0 {
		return nil, err
	}
	v := s.repositoryTransferView(ctx, actor, list[0], now)
	return &v, nil
}

// openRepositoryTransfer reads a request that can still be answered.
func (s *IdentityService) openRepositoryTransfer(ctx context.Context, id string, now time.Time) (outbound.RepositoryTransferStore, domain.RepositoryTransfer, error) {
	st, err := s.repositoryTransferStore()
	if err != nil {
		return nil, domain.RepositoryTransfer{}, err
	}
	t, err := st.GetRepositoryTransfer(ctx, id)
	if err != nil {
		return nil, domain.RepositoryTransfer{}, err
	}
	switch t.StatusAt(now) {
	case domain.RepositoryTransferPending:
		return st, t, nil
	case domain.RepositoryTransferExpired:
		return nil, domain.RepositoryTransfer{}, fmt.Errorf("%w: the transfer request expired", domain.ErrConflict)
	}
	return nil, domain.RepositoryTransfer{}, fmt.Errorf("%w: the transfer request was already answered", domain.ErrConflict)
}

// AcceptRepositoryTransfer moves the repository to the destination, which
// the caller speaks for, after checking the request again.
func (s *IdentityService) AcceptRepositoryTransfer(ctx context.Context, actor, id string) (domain.Repository, error) {
	return identityResult(ctx, s, func(ctx context.Context) (domain.Repository, error) {
		now := time.Now().UTC()
		st, t, err := s.openRepositoryTransfer(ctx, id, now)
		if err != nil {
			return domain.Repository{}, err
		}
		next, err := s.organization.GetNamespace(ctx, t.DestinationNamespaceID)
		if err != nil {
			return domain.Repository{}, err
		}
		if !s.speaksFor(ctx, actor, next) {
			return domain.Repository{}, fmt.Errorf("%w: only the destination accepts a transfer", domain.ErrForbidden)
		}
		repo, err := s.repositories.GetRepository(ctx, t.RepositoryID)
		if err != nil {
			return domain.Repository{}, err
		}
		if repo.OwnerNamespaceID != t.SourceNamespaceID || repo.Slug != t.RepositorySlug {
			return domain.Repository{}, fmt.Errorf("%w: the repository has moved since the request", domain.ErrConflict)
		}
		source, err := s.organization.GetNamespace(ctx, t.SourceNamespaceID)
		if err != nil {
			return domain.Repository{}, err
		}
		if !s.speaksFor(ctx, t.CreatedBy, source) {
			return domain.Repository{}, fmt.Errorf("%w: the person who asked no longer speaks for the repository's creator", domain.ErrConflict)
		}
		moved, err := s.moveRepositoryNamespace(ctx, actor, repo, source, next)
		if err != nil {
			return domain.Repository{}, err
		}
		t.Status, t.ResolvedBy, t.UpdatedAt = domain.RepositoryTransferAccepted, actor, now
		if err := st.PutRepositoryTransfer(ctx, t); err != nil {
			return domain.Repository{}, err
		}
		// Its limit follows its new space at once (a Pro organization covers
		// it; a personal space puts Free on it).
		if err := s.putRepositoryStoragePolicy(ctx, moved.ID); err != nil {
			return domain.Repository{}, err
		}
		return moved, nil
	})
}

// DeclineRepositoryTransfer refuses a request for the destination.
func (s *IdentityService) DeclineRepositoryTransfer(ctx context.Context, actor, id string) (RepositoryTransferView, error) {
	return s.closeRepositoryTransfer(ctx, actor, id, domain.RepositoryTransferDeclined)
}

// CancelRepositoryTransfer withdraws a request for the creator side.
func (s *IdentityService) CancelRepositoryTransfer(ctx context.Context, actor, id string) (RepositoryTransferView, error) {
	return s.closeRepositoryTransfer(ctx, actor, id, domain.RepositoryTransferCancelled)
}

func (s *IdentityService) closeRepositoryTransfer(ctx context.Context, actor, id, status string) (RepositoryTransferView, error) {
	return identityResult(ctx, s, func(ctx context.Context) (RepositoryTransferView, error) {
		now := time.Now().UTC()
		st, t, err := s.openRepositoryTransfer(ctx, id, now)
		if err != nil {
			return RepositoryTransferView{}, err
		}
		side, action := t.DestinationNamespaceID, "repository.transfer.declined"
		if status == domain.RepositoryTransferCancelled {
			side, action = t.SourceNamespaceID, "repository.transfer.cancelled"
		}
		ns, err := s.organization.GetNamespace(ctx, side)
		if err != nil {
			return RepositoryTransferView{}, err
		}
		if !s.speaksFor(ctx, actor, ns) {
			return RepositoryTransferView{}, domain.ErrForbidden
		}
		t.Status, t.ResolvedBy, t.UpdatedAt = status, actor, now
		if err := st.PutRepositoryTransfer(ctx, t); err != nil {
			return RepositoryTransferView{}, err
		}
		if err := s.repositoryTransferAudit(ctx, t, actor, action, now); err != nil {
			return RepositoryTransferView{}, err
		}
		return s.repositoryTransferView(ctx, actor, t, now), nil
	})
}

// moveRepositoryNamespace moves a repository from old to next for an
// accepted request; actor is the account that accepted. Existing direct
// collaborators stay; source-organization inheritance and team grants do not
// travel. Content IDs, bound sync IDs, and historical URL aliases stay fixed.
//
// The primary owner (OwnerID) is an owner nobody can remove or demote, so
// after the move it is somebody who speaks for the destination. A primary
// owner who already does (the destination user, or an owner of the
// destination organization) stays, and the person accepting gains nothing
// beyond what the destination gives them. Otherwise the person who accepted
// becomes the primary owner (for a personal destination, its user), with an
// owner membership as the creator of an organization repository has, and the
// previous primary owner stays a direct owner, which the destination may now
// change or remove like any other membership.
func (s *IdentityService) moveRepositoryNamespace(ctx context.Context, actor string, repo domain.Repository, old, next domain.Namespace) (domain.Repository, error) {
	if err := s.transferDestinationAdmits(ctx, repo, next); err != nil {
		return domain.Repository{}, err
	}
	if err := s.checkRepositoryDocumentIdentities(ctx, repo.ID); err != nil {
		return domain.Repository{}, err
	}
	now := time.Now().UTC()
	previous := repo.OwnerID
	repo.OwnerNamespaceID, repo.OwnerUsername = next.ID, next.Slug
	if !s.speaksFor(ctx, previous, next) {
		// Only the destination user, or an owner of the destination
		// organization, accepts.
		repo.OwnerID = actor
	}
	if err := s.repositories.CreateRepository(ctx, repo); err != nil {
		return domain.Repository{}, err
	}
	if repo.OwnerID != previous {
		for _, id := range []string{repo.OwnerID, previous} {
			if err := s.ensureDirectOwner(ctx, repo.ID, id, now); err != nil {
				return domain.Repository{}, err
			}
		}
	}
	if old.Kind == domain.NamespaceOrganization {
		if s.teams == nil {
			return domain.Repository{}, domain.ErrForbidden
		}
		teams, err := s.teams.ListTeams(ctx, old.OrganizationID)
		if err != nil {
			return domain.Repository{}, err
		}
		for _, team := range teams {
			if err := s.teams.RemoveTeamRepositoryGrant(ctx, team.ID, repo.ID); err != nil {
				return domain.Repository{}, err
			}
		}
	}
	if err := s.endForeignGitHubBindings(ctx, actor, repo, next, now); err != nil {
		return domain.Repository{}, err
	}
	for _, ns := range []domain.Namespace{old, next} {
		if ns.Kind == domain.NamespaceOrganization {
			if err := s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, ns.OrganizationID, actor, "repository.transferred", "repository", repo.ID, old.Slug+" -> "+next.Slug, now)); err != nil {
				return domain.Repository{}, err
			}
		}
	}
	return repo, nil
}

// ensureDirectOwner gives an account a direct owner membership unless it
// has one.
func (s *IdentityService) ensureDirectOwner(ctx context.Context, repositoryID, userID string, now time.Time) error {
	if userID == "" {
		return nil
	}
	members, err := s.repositories.ListMembers(ctx, repositoryID)
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.UserID == userID && m.Role == domain.RoleOwner {
			return nil
		}
	}
	return s.repositories.AddMember(ctx, domain.Membership{RepositoryID: repositoryID, UserID: userID, Role: domain.RoleOwner, CreatedAt: now})
}

// endForeignGitHubBindings stops every GitHub installation but the
// destination's own from reading into a repository that changed creator. An
// installation reads a repository because someone who managed it and
// maintained the repository asked for it under the previous creator; after
// the move its people may no longer decide about the repository, and could
// not remove the binding. Whoever maintains the repository under its new
// creator binds it again through an installation they manage.
func (s *IdentityService) endForeignGitHubBindings(ctx context.Context, actor string, repo domain.Repository, next domain.Namespace, now time.Time) error {
	github, ok := s.repositories.(outbound.GitHubStore)
	if !ok {
		return nil
	}
	connections, err := github.ListGitHubConnections(ctx)
	if err != nil {
		return err
	}
	for _, c := range connections {
		if c.NamespaceID == next.ID {
			continue
		}
		kept := make([]domain.GitHubBinding, 0, len(c.Bindings))
		for _, b := range c.Bindings {
			if b.RepositoryID != repo.ID {
				kept = append(kept, b)
			}
		}
		if len(kept) == len(c.Bindings) {
			continue
		}
		c.Bindings = kept
		c.Generation++
		if err := github.PutGitHubConnection(ctx, c); err != nil {
			return err
		}
		if ns, err := s.organization.GetNamespace(ctx, c.NamespaceID); err != nil {
			return err
		} else if ns.Kind == domain.NamespaceOrganization {
			if err := s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, ns.OrganizationID, actor, "github.unbind", "repository", repo.ID, "the repository moved to "+next.Slug, now)); err != nil {
				return err
			}
		}
	}
	return nil
}
