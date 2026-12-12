package backendclient

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func (c *BackendClient) ConfirmAuthenticatedConnection(ctx context.Context) error {
	var account struct {
		ID string `json:"id"`
	}
	if err := c.doLimited(ctx, http.MethodGet, "/me", nil, &account, 1<<20); err != nil || account.ID == "" {
		return fmt.Errorf("destination login could not be verified")
	}
	return nil
}

// ResolveRepositoryConnection asks the server which repository an address
// names. This cxt keeps the content ID it is given (X-Cxt-Repo-Id-Source:
// server), so it is given the repository's address now and its ID, which
// never changes when the repository moves.
func (c *BackendClient) ResolveRepositoryConnection(ctx context.Context, remote string) (domain.RepositoryConnection, error) {
	var out domain.RepositoryConnection
	err := c.request(ctx, "GET", "/repository-connections?remote_url="+url.QueryEscape(remote), nil, &out, 0, map[string]string{"X-Cxt-Repo-Id-Source": "server"})
	return out, err
}

// GitOriginConnection is a repository the server lists for a Git origin:
// its path on that server (/<owner>/<repository>).
type GitOriginConnection struct {
	RepositoryID  string `json:"repository_id"`
	RepoID        string `json:"repo_id"`
	CanonicalPath string `json:"canonical_path"`
}

// RepositoryConnectionsForGitOrigin asks the server which repositories the
// signed-in person can write to are connected to the Git origin.
func (c *BackendClient) RepositoryConnectionsForGitOrigin(ctx context.Context, gitOrigin string) ([]GitOriginConnection, error) {
	var out struct {
		Connections []GitOriginConnection `json:"connections"`
	}
	err := c.doLimited(ctx, http.MethodGet, "/repository-connections/by-git-origin?git_origin="+url.QueryEscape(gitOrigin), nil, &out, 1<<20)
	return out.Connections, err
}
