package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"sort"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// toolArgs is what a tool call may carry. A session is named by its tool and
// identifier, a part of it by its segment number or "rest", and a commit by its
// full number.
type toolArgs struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
	Limit      int    `json:"limit"`
	Events     int    `json:"events"`
	Query      string `json:"query"`
	Cursor     string `json:"cursor"`
	Provider   string `json:"provider"`
	Session    string `json:"session"`
	Segment    string `json:"segment"`
	Commit     string `json:"commit"`
	FromEvent  *int   `json:"from_event"`
}

func (s *Server) runTool(ctx context.Context, user domain.User, name string, raw json.RawMessage) (string, error) {
	// This adapter reads through the current server binary; a remote MCP
	// caller cannot select which document identities are read.
	identities := s.documentIdentities
	if len(identities) == 0 {
		identities = []domain.DocumentIdentity{domain.DocumentIdentityLegacy}
	}
	ctx = inbound.WithDocumentIdentities(ctx, identities)
	var args toolArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("invalid arguments")
		}
	}
	switch name {
	case "repository_list":
		return s.repositoryPage(ctx, user, args)
	case "session_list", "session_read", "session_commit", "session_summaries", "session_search":
	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}
	if strings.TrimSpace(args.Repository) == "" {
		return "", fmt.Errorf("repository is required; call repository_list first")
	}
	repo, err := s.resolveRepository(ctx, user, args.Repository)
	if err != nil {
		return "", err
	}
	if err := s.checkRepositoryNetwork(ctx, user, repo); err != nil {
		return "", networkToolError(err)
	}
	text, err := s.sessionTool(ctx, user, repo, name, args)
	if err == nil && name != "session_search" {
		// Whoever reads here mostly searches next. What that reads first, when
		// the server has just started, is read while the caller thinks.
		s.anchored.PrepareAnchoredSearch(repo.ID)
	}
	return text, err
}

// Repository addresses are a server identity projection, not a derivation from
// the immutable historical connection URL.
type listedRepository struct {
	domain.Repo
	Path string
}

func repositoryPath(repo listedRepository) string { return repo.Path }

// readableRepository answers the record of a repository the user may read.
func (s *Server) readableRepository(ctx context.Context, user domain.User, repo domain.Repo) (domain.Repository, bool, error) {
	if repo.RepositoryID == "" {
		return domain.Repository{}, false, nil
	}
	repository, err := s.identity.GetRepository(ctx, repo.RepositoryID)
	if err != nil {
		return domain.Repository{}, false, err
	}
	if repository.IsPublic() {
		return repository, true, nil
	}
	if role, ok := s.identity.RoleOf(ctx, repo.RepositoryID, user.ID); ok && role.AtLeast(domain.RoleViewer) {
		return repository, true, nil
	}
	allowed, err := s.identity.HasBreakGlassAccess(ctx, repo.RepositoryID, user.ID)
	return repository, allowed, err
}

func (s *Server) visibleRepositories(ctx context.Context, user domain.User) ([]listedRepository, error) {
	repos, err := s.repositories.ListRepos(ctx, "default")
	if err != nil {
		return nil, err
	}
	visible := make([]listedRepository, 0, len(repos))
	for _, repo := range repos {
		metadata, allowed, err := s.readableRepository(ctx, user, repo)
		// One repository that was deleted since it was listed, or whose
		// record cannot be read, is left out: it must not keep anybody from
		// the others. Any other error is the server's and is answered.
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if errors.Is(err, domain.ErrIntegrity) {
			log.Printf("MCP: repository %s is left out of the list: its record is not valid", repo.RepositoryID)
			continue
		}
		if err != nil {
			return nil, err
		}
		if allowed {
			visible = append(visible, listedRepository{Repo: repo, Path: metadata.OwnerUsername + "/" + metadata.Slug})
		}
	}
	sort.Slice(visible, func(i, j int) bool { return repositoryPath(visible[i]) < repositoryPath(visible[j]) })
	return visible, nil
}

func (s *Server) resolveRepository(ctx context.Context, user domain.User, selector string) (domain.Repo, error) {
	selector = strings.Trim(strings.TrimSpace(selector), "/")
	if parsed, err := url.Parse(selector); err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" {
		selector = strings.Trim(parsed.Path, "/")
	}
	repos, err := s.visibleRepositories(ctx, user)
	if err != nil {
		return domain.Repo{}, fmt.Errorf("repository authorization unavailable")
	}
	for _, repo := range repos {
		if selector == string(repo.ID) || strings.EqualFold(selector, repositoryPath(repo)) {
			return s.passRepositoryCredential(ctx, user, repo.Repo)
		}
	}
	parts := strings.SplitN(selector, "/", 2)
	if len(parts) == 2 {
		metadata, err := s.identity.ReadableRepository(ctx, parts[0], parts[1], user.ID)
		if err == nil {
			for _, repo := range repos {
				if repo.RepositoryID == metadata.ID {
					return s.passRepositoryCredential(ctx, user, repo.Repo)
				}
			}
		}
	}
	return domain.Repo{}, fmt.Errorf("repository not found or not authorized")
}

// credentialChecker is the identity backend's Enterprise access policy check.
type credentialChecker interface {
	RepositoryCredentialCheck() inbound.RepositoryCredentialCheck
}

// withCredential records the MCP access token that authenticated the request
// for the Enterprise access policy check.
func (s *Server) withCredential(ctx context.Context, token string) context.Context {
	if checker, ok := s.identity.(credentialChecker); ok {
		return inbound.WithRepositoryCredential(ctx, token, checker.RepositoryCredentialCheck())
	}
	return ctx
}

// passRepositoryCredential applies the access policy of the repository's
// Enterprise to this MCP connection. A repository the caller reads only
// because it is public is never refused for it. The listing still names
// every readable repository, as the web's lists do; its content needs an
// approved connection.
func (s *Server) passRepositoryCredential(ctx context.Context, user domain.User, repo domain.Repo) (domain.Repo, error) {
	repository, err := s.identity.GetRepository(ctx, repo.RepositoryID)
	if err != nil {
		return domain.Repo{}, fmt.Errorf("repository authorization unavailable")
	}
	if repository.IsPublic() {
		return repo, nil
	}
	if err := inbound.CheckRepositoryCredential(ctx, repo.RepositoryID, user.ID); err != nil {
		var credential *domain.EnterpriseCredentialError
		if errors.As(err, &credential) {
			return domain.Repo{}, credential
		}
		return domain.Repo{}, fmt.Errorf("repository authorization unavailable")
	}
	return repo, nil
}

func defaultBranch(repo domain.Repo) string {
	if strings.TrimSpace(repo.DefaultBranch) == "" {
		return "main"
	}
	return repo.DefaultBranch
}
