package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type RepositoryConnection struct {
	RepositoryID  string             `json:"repository_id"`
	RepoID        domain.ContentHash `json:"repo_id"`
	RemoteURL     string             `json:"remote_url"`
	CanonicalPath string             `json:"canonical_path"`
}

// ResolveRepositoryConnection answers a cxt that derives a repository's
// content ID from its address: it is given the address the ID was derived
// from, for as long as that address names the repository. A repository whose
// ID no address gives, or whose first address was taken over, needs a cxt
// that keeps the ID it is given (ErrClientUpdateRequired).
func (s *IdentityService) ResolveRepositoryConnection(ctx context.Context, actor, raw string) (RepositoryConnection, error) {
	return s.resolveRepositoryConnection(ctx, actor, raw, false)
}

// ResolveKeptRepositoryConnection answers a cxt that keeps the content ID the
// server gives it: the repository's address now, and its ID, which never
// changes when the repository moves.
func (s *IdentityService) ResolveKeptRepositoryConnection(ctx context.Context, actor, raw string) (RepositoryConnection, error) {
	return s.resolveRepositoryConnection(ctx, actor, raw, true)
}

func (s *IdentityService) resolveRepositoryConnection(ctx context.Context, actor, raw string, keepsID bool) (RepositoryConnection, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
		return RepositoryConnection{}, domain.ErrValidation
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || len(parts) > 3 {
		return RepositoryConnection{}, domain.ErrValidation
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return RepositoryConnection{}, domain.ErrValidation
		}
	}
	repository, err := s.repositoryByNamespacePath(ctx, parts[0], strings.Join(parts[1:], "/"))
	if err != nil {
		return RepositoryConnection{}, err
	}
	role, member := s.RoleOf(ctx, repository.ID, actor)
	if !member || !role.AtLeast(domain.RolePuller) {
		if !repository.IsPublic() || repository.PublicRole != "puller" {
			return RepositoryConnection{}, domain.ErrNotFound
		}
	}
	bindings, ok := s.repositories.(outbound.RepositoryBindings)
	if !ok {
		return RepositoryConnection{}, domain.ErrIntegrity
	}
	bound, err := bindings.GetBoundRepo(ctx, repository.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return RepositoryConnection{}, err
	}
	path := "/" + repository.OwnerUsername + "/" + repository.Slug
	u.Path = path
	u.RawPath = ""
	current := u.String()
	if errors.Is(err, domain.ErrNotFound) {
		if !member || !role.AtLeast(domain.RoleMember) {
			return RepositoryConnection{}, domain.ErrForbidden
		}
		repos, ok := s.repositories.(storedRepos)
		if !ok {
			return RepositoryConnection{}, domain.ErrIntegrity
		}
		id, assigned, err := repoIDForNewConnection(ctx, repos, repository.ID, current)
		if err != nil {
			return RepositoryConnection{}, err
		}
		if assigned && !keepsID {
			return RepositoryConnection{}, fmt.Errorf("%w: %s was the address of a repository that moved; run cxt update, then cxt setup again", domain.ErrClientUpdateRequired, current)
		}
		return RepositoryConnection{RepositoryID: repository.ID, RepoID: id, RemoteURL: current, CanonicalPath: path}, nil
	}
	if keepsID {
		return RepositoryConnection{RepositoryID: repository.ID, RepoID: bound.ID, RemoteURL: current, CanonicalPath: path}, nil
	}
	// A cxt that derives the ID from the address gets the address the ID came
	// from, while that address still names this repository.
	if domain.HashContent([]byte(normalizeGitURL(bound.RemoteURL))) != bound.ID || !s.addressNames(ctx, bound.RemoteURL, repository.ID) {
		return RepositoryConnection{}, fmt.Errorf("%w: run cxt update, then cxt setup %s", domain.ErrClientUpdateRequired, current)
	}
	return RepositoryConnection{RepositoryID: repository.ID, RepoID: bound.ID, RemoteURL: bound.RemoteURL, CanonicalPath: path}, nil
}

// ConnectionAddressNames says whether a connection address leads to the
// repository now. The first address of a repository that moved leads to it
// until another repository takes the address over.
func (s *IdentityService) ConnectionAddressNames(ctx context.Context, address, repositoryID string) bool {
	return s.addressNames(ctx, address, repositoryID)
}

func (s *IdentityService) addressNames(ctx context.Context, address, repositoryID string) bool {
	repository, err := s.repositoryAtAddress(ctx, address)
	return err == nil && repository.ID == repositoryID
}

// ConnectionAddressNamesAnother says whether a connection address leads to
// another repository than the one given, and to one the actor may see.
func (s *IdentityService) ConnectionAddressNamesAnother(ctx context.Context, actor, address, repositoryID string) bool {
	repository, err := s.repositoryAtAddress(ctx, address)
	if err != nil || repository.ID == repositoryID {
		return false
	}
	role, ok := s.RoleOf(ctx, repository.ID, actor)
	return ok && role.AtLeast(domain.RoleViewer)
}

func (s *IdentityService) repositoryAtAddress(ctx context.Context, address string) (domain.Repository, error) {
	u, err := url.Parse(address)
	if err != nil {
		return domain.Repository{}, domain.ErrValidation
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || len(parts) > 3 {
		return domain.Repository{}, domain.ErrNotFound
	}
	return s.repositoryByNamespacePath(ctx, parts[0], strings.Join(parts[1:], "/"))
}

// GitOriginConnection is a CXTHub repository whose connected Git origin is
// the one a cxt asked about. The address is the server's own path: cxt joins
// it to the server it asked.
type GitOriginConnection struct {
	RepositoryID  string             `json:"repository_id"`
	RepoID        domain.ContentHash `json:"repo_id"`
	CanonicalPath string             `json:"canonical_path"`
}

// gitOriginLimit bounds the Git origin a lookup takes.
const gitOriginLimit = 2048

// RepositoryConnectionsForGitOrigin lists the repositories the actor can
// write to whose connected Git origin is the one given, after the same
// normalization the server compares origins with. It lets cxt connect a
// clone of a repository that is already on CXTHub without being told where.
// A repository the actor can only read, an archived one and one that no
// clone has connected yet are not listed, and nothing is created.
func (s *IdentityService) RepositoryConnectionsForGitOrigin(ctx context.Context, actor, raw string) ([]GitOriginConnection, error) {
	want := normalizeGitURL(raw)
	if actor == "" {
		return nil, domain.ErrUnauthorized
	}
	if want == "" || len(raw) > gitOriginLimit {
		return nil, domain.ErrValidation
	}
	bindings, ok := s.repositories.(outbound.RepositoryBindings)
	if !ok {
		return nil, domain.ErrIntegrity
	}
	list, err := s.ListRepositories(ctx, actor)
	if err != nil {
		return nil, err
	}
	out := []GitOriginConnection{}
	for _, repository := range list {
		if repository.Slug == "" || repository.OwnerUsername == "" {
			continue
		}
		role, member := s.RoleOf(ctx, repository.ID, actor)
		if !domain.CanWriteRepositoryContext(repository, role, member, "") {
			continue
		}
		bound, err := bindings.GetBoundRepo(ctx, repository.ID)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if bound.GitRemoteURL == "" || normalizeGitURL(bound.GitRemoteURL) != want {
			continue
		}
		out = append(out, GitOriginConnection{RepositoryID: repository.ID, RepoID: bound.ID, CanonicalPath: "/" + repository.OwnerUsername + "/" + repository.Slug})
	}
	return out, nil
}
