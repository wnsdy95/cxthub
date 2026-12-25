package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Mutations participate in IdentityTransactions. Identity and installation
// uniqueness is also enforced by storage, not just application preflight.
type GitHubStore interface {
	GetGitHubConnection(context.Context, string) (domain.GitHubConnection, error)
	ListGitHubConnections(context.Context) ([]domain.GitHubConnection, error)
	// FindGitHubBinding returns the connection one of whose bindings names
	// the stored repository, and ErrNotFound when none does. A repository is
	// bound in at most one connection.
	FindGitHubBinding(context.Context, domain.ContentHash) (domain.GitHubConnection, error)
	PutGitHubConnection(context.Context, domain.GitHubConnection) error
	PutGitHubIdentity(context.Context, domain.GitHubIdentity) error
	ListGitHubIdentities(context.Context) ([]domain.GitHubIdentity, error)
	// DeleteGitHubIdentity forgets a person's GitHub account and every team
	// membership that was synchronized for it.
	DeleteGitHubIdentity(ctx context.Context, userID string) error
	// ListGitHubGivenTeams is the teams a person is in now only through
	// GitHub, by organization and team name.
	ListGitHubGivenTeams(ctx context.Context, userID string) ([]domain.GitHubGivenTeam, error)
	GetGitHubRequest(context.Context, string) (domain.GitHubConnectRequest, error)
	PutGitHubRequest(context.Context, domain.GitHubConnectRequest) error
	GetGitHubDelivery(context.Context, string) (domain.GitHubDelivery, error)
	PutGitHubDelivery(context.Context, domain.GitHubDelivery) error
	ListGitHubDeliveries(context.Context) ([]domain.GitHubDelivery, error)
	ReplaceGitHubTeamMembers(context.Context, string, []domain.GitHubTeamMember) error
	// DropGitHubTeamMembers forgets who one team was given through GitHub.
	// The other teams of the namespace keep theirs.
	DropGitHubTeamMembers(ctx context.Context, namespaceID, teamID string) error
}

type GitHubAuthorization struct {
	Identity     domain.GitHubIdentity
	Installation domain.GitHubInstallation
}

// No access token is returned to application callers or persisted as profile
// data. The adapter exchanges and discards user tokens within authorization.
type GitHubApp interface {
	InstallURL(string) string
	AuthorizeURL(string, string) string
	Authorize(context.Context, string, string, int64) (GitHubAuthorization, error)
	Installation(context.Context, int64) (domain.GitHubInstallation, error)
	Repositories(context.Context, int64) ([]domain.GitHubRepository, error)
	Teams(context.Context, int64, string) ([]domain.GitHubTeam, error)
	TeamMembers(context.Context, int64, string, string) ([]int64, error)
	Invalidate(int64)
}

// GitRepositoryScope is set by application use-cases, never read from headers.
// It selects installation credentials without relying on mutable origin names.
type gitRepositoryScope struct{}

func WithGitRepository(ctx context.Context, id domain.ContentHash) context.Context {
	return context.WithValue(ctx, gitRepositoryScope{}, id)
}
func GitRepository(ctx context.Context) domain.ContentHash {
	id, _ := ctx.Value(gitRepositoryScope{}).(domain.ContentHash)
	return id
}
