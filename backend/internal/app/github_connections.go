package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// GitHubConnections owns binding policy. External permissions never become local roles.
type GitHubConnections struct {
	id     *IdentityService
	core   *Service
	store  outbound.GitHubStore
	remote outbound.GitHubApp
}

func NewGitHubConnections(id *IdentityService, core *Service, store outbound.GitHubStore, remote outbound.GitHubApp) *GitHubConnections {
	return &GitHubConnections{id: id, core: core, store: store, remote: remote}
}
func (g *GitHubConnections) owner(ctx context.Context, actor, nsID string) (domain.Namespace, error) {
	ns, err := g.id.organization.GetNamespace(ctx, nsID)
	if err != nil {
		return ns, err
	}
	switch ns.Kind {
	case domain.NamespaceUser:
		if ns.UserID == actor {
			return ns, nil
		}
	case domain.NamespaceOrganization:
		r, ok := g.id.OrganizationRoleOf(ctx, ns.OrganizationID, actor)
		if ok && r.AtLeast(domain.OrganizationAdmin) {
			return ns, nil
		}
	}
	return ns, domain.ErrForbidden
}

// maintains says whether a person decides what a repository is connected to:
// a maintainer or an owner of a repository that is not archived. The owner
// space the repository is in does not matter.
func (g *GitHubConnections) maintains(ctx context.Context, repository domain.Repository, actor string) bool {
	role, ok := g.id.RoleOf(ctx, repository.ID, actor)
	return ok && role.AtLeast(domain.RoleMaintainer) && !repository.Archived
}
func opaqueGitHub() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func githubHash(v string) string { s := sha256.Sum256([]byte(v)); return hex.EncodeToString(s[:]) }

type GitHubStart struct {
	URL string `json:"url"`
}

// Start begins an authorization on GitHub: of an installation for the owner
// space ns, or, without ns, of the person's own account. teamAccess says that
// the page told them what their GitHub teams may give; it is for their own
// account only.
func (g *GitHubConnections) Start(ctx context.Context, actor, ns string, installationID int64, teamAccess bool) (out GitHubStart, err error) {
	state, verifier := opaqueGitHub(), opaqueGitHub()
	err = g.id.withIdentity(ctx, func(tx context.Context) error {
		var gen int64
		if ns != "" {
			if _, e := g.owner(tx, actor, ns); e != nil {
				return e
			}
			c, e := g.store.GetGitHubConnection(tx, ns)
			if e == nil {
				gen = c.Generation
			} else if !errors.Is(e, domain.ErrNotFound) {
				return e
			}
		}
		if installationID < 0 || ns == "" && installationID != 0 || ns != "" && teamAccess {
			return domain.ErrValidation
		}
		return g.store.PutGitHubRequest(tx, domain.GitHubConnectRequest{Hash: githubHash(state), ActorID: actor, NamespaceID: ns, InstallationID: installationID, Verifier: verifier, Generation: gen, TeamAccess: teamAccess, ExpiresAt: time.Now().Add(10 * time.Minute)})
	})
	if err != nil {
		return
	}
	out.URL = g.remote.AuthorizeURL(state, verifier)
	if ns != "" && installationID == 0 {
		out.URL = g.remote.InstallURL(state)
	}
	return
}

// stateFailure marks an error about the request the browser came back with:
// unknown, expired, used, or another account's.
func stateFailure(err error) error {
	return &domain.GitHubError{Reason: domain.GitHubFailureState, Err: err}
}

// permissionFailure marks an error of the person's right to manage the space
// the connection is for.
func permissionFailure(err error) error {
	if errors.Is(err, domain.ErrForbidden) {
		return &domain.GitHubError{Reason: domain.GitHubFailurePermission, Err: err}
	}
	return err
}

func (g *GitHubConnections) request(ctx context.Context, actor, state string) (domain.GitHubConnectRequest, error) {
	if len(state) != 43 {
		return domain.GitHubConnectRequest{}, stateFailure(domain.ErrValidation)
	}
	p, err := g.store.GetGitHubRequest(ctx, githubHash(state))
	if errors.Is(err, domain.ErrNotFound) {
		return p, stateFailure(err)
	}
	if err != nil {
		return p, err
	}
	if p.ActorID != actor || p.Consumed || !p.ExpiresAt.After(time.Now()) {
		return p, stateFailure(domain.ErrForbidden)
	}
	if p.NamespaceID != "" {
		_, err = g.owner(ctx, actor, p.NamespaceID)
	}
	return p, permissionFailure(err)
}
func (g *GitHubConnections) Setup(ctx context.Context, actor, state string, id int64) (out GitHubStart, err error) {
	err = g.id.withIdentity(ctx, func(tx context.Context) error {
		p, e := g.request(tx, actor, state)
		if e != nil {
			return e
		}
		if p.NamespaceID == "" || id <= 0 || p.InstallationID != 0 {
			return stateFailure(domain.ErrValidation)
		}
		p.InstallationID = id
		if e = g.store.PutGitHubRequest(tx, p); e != nil {
			return e
		}
		out.URL = g.remote.AuthorizeURL(state, p.Verifier)
		return nil
	})
	return
}
func (g *GitHubConnections) Complete(ctx context.Context, actor, state, code string) (string, error) {
	var p domain.GitHubConnectRequest
	err := g.id.withIdentity(ctx, func(tx context.Context) error {
		var e error
		p, e = g.request(tx, actor, state)
		if e != nil {
			return e
		}
		if p.NamespaceID != "" && p.InstallationID <= 0 {
			return stateFailure(domain.ErrValidation)
		}
		consumed := p
		consumed.Consumed = true
		consumed.Verifier = ""
		return g.store.PutGitHubRequest(tx, consumed)
	})
	if err != nil {
		return "", err
	}
	proof, err := g.remote.Authorize(ctx, code, p.Verifier, p.InstallationID)
	if err != nil {
		return "", err
	}
	proof.Identity.UserID = actor
	if proof.Identity.ExternalID <= 0 {
		return "", domain.ErrIntegrity
	}
	err = g.id.withIdentity(ctx, func(tx context.Context) error {
		all, e := g.store.ListGitHubIdentities(tx)
		if e != nil {
			return e
		}
		var old domain.GitHubIdentity
		taken := false
		for _, i := range all {
			if i.UserID == actor {
				old = i
			} else if i.ExternalID == proof.Identity.ExternalID {
				taken = true
			}
		}
		// Which account to sign in to on GitHub comes first: it solves both.
		if old.ExternalID != 0 && old.ExternalID != proof.Identity.ExternalID {
			return &domain.GitHubError{Reason: domain.GitHubFailureAnotherAccount, Err: domain.ErrConflict}
		}
		if taken {
			return &domain.GitHubError{Reason: domain.GitHubFailureTaken, Err: domain.ErrConflict}
		}
		proof.Identity.TeamAccessAt = old.TeamAccessAt
		if p.NamespaceID == "" {
			if p.TeamAccess && old.TeamAccessAt == nil {
				now := time.Now().UTC().Truncate(time.Second)
				proof.Identity.TeamAccessAt = &now
			}
			if e = g.store.PutGitHubIdentity(tx, proof.Identity); e != nil {
				return e
			}
			return g.id.githubPersonGroupAccess(tx, domain.IdentityGroupIdentity, actor)
		}
		ns, e := g.owner(tx, actor, p.NamespaceID)
		if e != nil {
			return permissionFailure(e)
		}
		inst := proof.Installation
		if inst.ID != p.InstallationID || inst.Suspended || inst.AccountID <= 0 {
			return domain.ErrForbidden
		}
		if ns.Kind == domain.NamespaceUser && (inst.Kind != "User" || inst.AccountID != proof.Identity.ExternalID) || ns.Kind == domain.NamespaceOrganization && inst.Kind != "Organization" {
			return domain.ErrForbidden
		}
		c, e := g.store.GetGitHubConnection(tx, ns.ID)
		if e != nil && !errors.Is(e, domain.ErrNotFound) {
			return e
		}
		if c.Generation != p.Generation {
			return domain.ErrConflict
		}
		if c.Installation.ID != 0 && c.Installation.AccountID != inst.AccountID {
			return domain.ErrConflict
		}
		c.NamespaceID = ns.ID
		c.Installation = inst
		c.Generation++
		c.Enabled = true
		c.Status = "pending"
		c.UpdatedBy = actor
		c.NextSync = time.Now().UTC()
		if c.Bindings == nil {
			c.Bindings = []domain.GitHubBinding{}
		}
		if c.Repositories == nil {
			c.Repositories = []domain.GitHubRepository{}
		}
		if c.Teams == nil {
			c.Teams = []domain.GitHubTeam{}
		}
		if c.Mappings == nil {
			c.Mappings = []domain.GitHubTeamMapping{}
		}
		if e = g.store.PutGitHubIdentity(tx, proof.Identity); e != nil {
			return e
		}
		return g.store.PutGitHubConnection(tx, c)
	})
	return p.NamespaceID, err
}

// identity is the GitHub account a person verified with the App.
func (g *GitHubConnections) identity(ctx context.Context, actor string) (domain.GitHubIdentity, error) {
	all, err := g.store.ListGitHubIdentities(ctx)
	if err != nil {
		return domain.GitHubIdentity{}, err
	}
	for _, i := range all {
		if i.UserID == actor {
			return i, nil
		}
	}
	return domain.GitHubIdentity{}, domain.ErrNotFound
}

// AllowTeamAccess records that a person whose account was verified before
// agrees to what their GitHub teams may give.
func (g *GitHubConnections) AllowTeamAccess(ctx context.Context, actor string) error {
	return g.id.withIdentity(ctx, func(tx context.Context) error {
		i, err := g.identity(tx, actor)
		if err != nil || i.TeamAccessAt != nil {
			return err
		}
		now := time.Now().UTC().Truncate(time.Second)
		i.TeamAccessAt = &now
		if err = g.store.PutGitHubIdentity(tx, i); err != nil {
			return err
		}
		return g.id.githubPersonGroupAccess(tx, domain.IdentityGroupIdentity, actor)
	})
}

// Unlink forgets the GitHub account a person verified. They leave the teams
// they are in only through GitHub, at once; memberships given by hand stay,
// and so do installations they connected, which belong to the owner space.
func (g *GitHubConnections) Unlink(ctx context.Context, actor string) error {
	return g.id.withIdentity(ctx, func(tx context.Context) error {
		teams, err := g.store.ListGitHubGivenTeams(tx, actor)
		if err != nil {
			return err
		}
		if err = g.store.DeleteGitHubIdentity(tx, actor); err != nil {
			return err
		}
		now := time.Now().UTC()
		for _, t := range teams {
			if err = g.id.organization.AppendOrganizationAudit(tx, organizationAudit(tx, t.OrganizationID, actor, "team.member.removed", "team", t.TeamID, actor+": unlinked their GitHub account", now)); err != nil {
				return err
			}
		}
		return g.id.githubPersonGroupAccess(tx, domain.IdentityGroupAccountUnlinked, actor)
	})
}

type GitHubOwnerView struct {
	Namespace    domain.Namespace         `json:"namespace"`
	Connection   *domain.GitHubConnection `json:"connection"`
	Repositories []domain.Repository      `json:"repositories"`
	ContextRepos []domain.Repo            `json:"context_repos"`
	Teams        []domain.Team            `json:"teams"`
}
type GitHubOverview struct {
	Enabled  bool                   `json:"enabled"`
	Identity *domain.GitHubIdentity `json:"identity"`
	// IdentityTeams is the teams the person is in only through that account.
	IdentityTeams []domain.GitHubGivenTeam `json:"identity_teams"`
	Owners        []GitHubOwnerView        `json:"owners"`
}

func (g *GitHubConnections) Overview(ctx context.Context, actor string) (out GitHubOverview, err error) {
	out = GitHubOverview{Enabled: true, IdentityTeams: []domain.GitHubGivenTeam{}, Owners: []GitHubOwnerView{}}
	u, err := g.id.repositories.GetUser(ctx, actor)
	if err != nil {
		return out, err
	}
	personal, err := g.id.ensurePersonalNamespace(ctx, u)
	if err != nil {
		return out, err
	}
	namespaces := []domain.Namespace{personal}
	orgs, err := g.id.ListOrganizations(ctx, actor)
	if err != nil {
		return out, err
	}
	for _, o := range orgs {
		ns, e := g.owner(ctx, actor, o.NamespaceID)
		if e == nil {
			namespaces = append(namespaces, ns)
		} else if !errors.Is(e, domain.ErrForbidden) {
			return out, e
		}
	}
	if i, err := g.identity(ctx, actor); err == nil {
		out.Identity = &i
		if out.IdentityTeams, err = g.store.ListGitHubGivenTeams(ctx, actor); err != nil {
			return out, err
		}
	} else if !errors.Is(err, domain.ErrNotFound) {
		return out, err
	}
	all, err := g.core.meta.ListRepos(ctx, "default")
	if err != nil {
		return out, err
	}
	// What a person binds is a repository they maintain, in whichever owner
	// space it is. Whoever manages an installation without maintaining a
	// repository neither binds it nor is shown that it is bound.
	candidates, err := g.id.repositories.ListRepositoriesForUser(ctx, actor)
	if err != nil {
		return out, err
	}
	maintained, manageable := []domain.Repository{}, make(map[string]bool)
	for _, local := range candidates {
		if g.maintains(ctx, local, actor) {
			maintained = append(maintained, local)
			manageable[local.ID] = true
		}
	}
	stores := []domain.Repo{}
	for _, r := range all {
		if manageable[r.RepositoryID] {
			stores = append(stores, r)
		}
	}
	for _, ns := range namespaces {
		v := GitHubOwnerView{Namespace: ns, Repositories: maintained, ContextRepos: stores, Teams: []domain.Team{}}
		c, e := g.store.GetGitHubConnection(ctx, ns.ID)
		if e == nil {
			v.Connection = &c
		} else if !errors.Is(e, domain.ErrNotFound) {
			return out, e
		}
		if v.Connection != nil {
			visible := []domain.GitHubBinding{}
			for _, b := range c.Bindings {
				if manageable[b.RepositoryID] {
					visible = append(visible, b)
				}
			}
			c.Bindings = visible
			c.PRPages = nil // Internal reconciliation cursors are not a UI contract.
		}
		if ns.OrganizationID != "" {
			v.Teams, e = g.id.teams.ListTeams(ctx, ns.OrganizationID)
			if e != nil {
				return out, e
			}
		}
		out.Owners = append(out.Owners, v)
	}
	return
}
func (g *GitHubConnections) Edit(ctx context.Context, actor, ns string, generation int64, action string, binding domain.GitHubBinding, mapping domain.GitHubTeamMapping) error {
	return g.id.withIdentity(ctx, func(tx context.Context) error {
		owner, err := g.owner(tx, actor, ns)
		if err != nil {
			return err
		}
		c, err := g.store.GetGitHubConnection(tx, ns)
		if err != nil {
			return err
		}
		if c.Generation != generation {
			return domain.ErrConflict
		}
		switch action {
		case "disconnect":
			c.Enabled = false
			c.Status = "disconnected"
			c.Repositories = []domain.GitHubRepository{}
			c.Teams = []domain.GitHubTeam{}
			if err = g.store.ReplaceGitHubTeamMembers(tx, ns, nil); err != nil {
				return err
			}
			g.remote.Invalidate(c.Installation.ID)
		case "refresh":
			if !c.Enabled {
				return domain.ErrConflict
			}
		case "bind":
			if !c.Enabled || (c.Status != "connected" && c.Status != "team_access_required") {
				return domain.ErrConflict
			}
			local, e := g.id.repositories.GetRepository(tx, binding.RepositoryID)
			if e != nil {
				return e
			}
			if !g.maintains(tx, local, actor) {
				return domain.ErrForbidden
			}
			repo, e := g.core.meta.GetRepo(tx, binding.ContextRepoID)
			if e != nil {
				return e
			}
			if repo.RepositoryID != local.ID {
				return domain.ErrForbidden
			}
			found := false
			for _, r := range c.Repositories {
				if r.ID == binding.ExternalID && r.AccountID == c.Installation.AccountID {
					found = true
					if normalizeGitURL(repo.GitRemoteURL) != normalizeGitURL("https://github.com/"+r.FullName) {
						return domain.ErrConflict
					}
				}
			}
			if !found {
				return domain.ErrForbidden
			}
			// A repository is read through one installation: it is bound once
			// among all connections, and a GitHub repository once in its own.
			if _, e := g.store.FindGitHubBinding(tx, binding.ContextRepoID); e == nil {
				return domain.ErrConflict
			} else if !errors.Is(e, domain.ErrNotFound) {
				return e
			}
			for _, b := range c.Bindings {
				if b.ExternalID == binding.ExternalID {
					return domain.ErrConflict
				}
			}
			binding.GitOrigin = repo.GitRemoteURL
			c.Bindings = append(c.Bindings, binding)
			// The server did not read the repository before it was bound: its
			// first read through the installation starts when this is committed.
			if e := requestRemoteGitSync(tx, g.core.meta, binding.ContextRepoID, time.Now().UTC()); e != nil {
				return e
			}
		case "unbind":
			next := []domain.GitHubBinding{}
			for _, b := range c.Bindings {
				if b.ContextRepoID == binding.ContextRepoID {
					local, e := g.id.repositories.GetRepository(tx, b.RepositoryID)
					if e != nil {
						return e
					}
					if !g.maintains(tx, local, actor) {
						return domain.ErrForbidden
					}
					continue
				}
				next = append(next, b)
			}
			c.Bindings = next
		case "map-team":
			if !c.Enabled || c.Status != "connected" || owner.OrganizationID == "" {
				return domain.ErrForbidden
			}
			team, e := g.id.teams.GetTeam(tx, mapping.TeamID)
			if e != nil {
				return e
			}
			if team.OrganizationID != owner.OrganizationID {
				return domain.ErrForbidden
			}
			found := false
			for _, t := range c.Teams {
				if t.ID == mapping.ExternalID {
					found = true
				}
			}
			if !found {
				return domain.ErrForbidden
			}
			next := []domain.GitHubTeamMapping{}
			for _, m := range c.Mappings {
				if m.TeamID != mapping.TeamID {
					next = append(next, m)
				}
			}
			c.Mappings = append(next, mapping)
			if err = g.store.DropGitHubTeamMembers(tx, ns, mapping.TeamID); err != nil {
				return err
			}
		case "unmap-team":
			next := []domain.GitHubTeamMapping{}
			for _, m := range c.Mappings {
				if m.TeamID != mapping.TeamID {
					next = append(next, m)
				}
			}
			c.Mappings = next
			if err = g.store.DropGitHubTeamMembers(tx, ns, mapping.TeamID); err != nil {
				return err
			}
		default:
			return domain.ErrValidation
		}
		c.Generation++
		c.UpdatedBy = actor
		c.NextSync = time.Now().UTC()
		if owner.OrganizationID != "" {
			if err = g.id.organization.AppendOrganizationAudit(tx, organizationAudit(tx, owner.OrganizationID, actor, "github."+action, "namespace", ns, "", time.Now().UTC())); err != nil {
				return err
			}
		}
		return g.store.PutGitHubConnection(tx, c)
	})
}

type GitHubEnterpriseConnection struct {
	OrganizationID string    `json:"organization_id"`
	NamespaceID    string    `json:"namespace_id"`
	Slug           string    `json:"slug"`
	Status         string    `json:"status"`
	CheckedAt      time.Time `json:"checked_at"`
	CanManage      bool      `json:"can_manage"`
}

func (g *GitHubConnections) Enterprise(ctx context.Context, actor, id string) ([]GitHubEnterpriseConnection, error) {
	orgs, err := g.id.ListEnterpriseOrganizations(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	out := []GitHubEnterpriseConnection{}
	for _, o := range orgs {
		v := GitHubEnterpriseConnection{OrganizationID: o.ID, NamespaceID: o.NamespaceID, Slug: o.Slug, Status: "not_connected"}
		_, e := g.owner(ctx, actor, o.NamespaceID)
		v.CanManage = e == nil
		c, e := g.store.GetGitHubConnection(ctx, o.NamespaceID)
		if e == nil {
			v.Status = c.Status
			v.CheckedAt = c.CheckedAt
		} else if !errors.Is(e, domain.ErrNotFound) {
			return nil, e
		}
		out = append(out, v)
	}
	return out, nil
}

// EvidenceInstallation resolves immutable repository identity, then rewrites
// only the checked repository prefix after a GitHub rename. Stored Git history
// and its origin are not rewritten.
func (connections *GitHubConnections) EvidenceInstallation(ctx context.Context, path string) (int64, string, error) {
	return connections.worker().EvidenceInstallation(ctx, path)
}
