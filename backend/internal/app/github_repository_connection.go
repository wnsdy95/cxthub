package app

import (
	"context"
	"errors"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// RepositoryConnection says whether the server reads a repository on GitHub
// through an installation of the GitHub App at this moment. A binding is
// accepted by the rule the reader of GitHub is given its credential by, so
// what a reader of the repository is told is what the server does.
func (worker *GitHubWorker) RepositoryConnection(ctx context.Context, repoID domain.ContentHash) (bool, error) {
	_, _, connected, err := worker.repositoryBinding(ctx, repoID)
	return connected, err
}

// repositoryBinding is the connection and the binding through which the
// server reads a repository on GitHub, when it does.
func (worker *GitHubWorker) repositoryBinding(ctx context.Context, repoID domain.ContentHash) (domain.GitHubConnection, domain.GitHubBinding, bool, error) {
	if _, err := worker.metadata.GetRepo(ctx, repoID); err != nil {
		return domain.GitHubConnection{}, domain.GitHubBinding{}, false, err
	}
	connection, err := worker.store.FindGitHubBinding(ctx, repoID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.GitHubConnection{}, domain.GitHubBinding{}, false, nil
	}
	if err != nil {
		return domain.GitHubConnection{}, domain.GitHubBinding{}, false, err
	}
	for _, binding := range connection.Bindings {
		if binding.ContextRepoID != repoID {
			continue
		}
		if _, err = worker.binding(ctx, connection, binding); err == nil {
			return connection, binding, true, nil
		}
		if !errors.Is(err, domain.ErrForbidden) && !errors.Is(err, domain.ErrConflict) {
			return domain.GitHubConnection{}, domain.GitHubBinding{}, false, err
		}
	}
	return domain.GitHubConnection{}, domain.GitHubBinding{}, false, nil
}

// RepositoryConnection answers for the API server, which holds no worker of
// its own.
func (connections *GitHubConnections) RepositoryConnection(ctx context.Context, repoID domain.ContentHash) (bool, error) {
	return connections.worker().RepositoryConnection(ctx, repoID)
}

// RepositoryPairing is what a maintainer of a repository is told of its
// pairing with GitHub: the repository on GitHub it is read from and the
// CXTHub owner space whose connection pairs it. A repository that is not
// read on GitHub has an empty pairing.
func (connections *GitHubConnections) RepositoryPairing(ctx context.Context, repoID domain.ContentHash) (domain.GitHubRepositoryPairing, error) {
	connection, binding, connected, err := connections.worker().repositoryBinding(ctx, repoID)
	if err != nil || !connected {
		return domain.GitHubRepositoryPairing{}, err
	}
	pairing := domain.GitHubRepositoryPairing{Connected: true}
	for _, repository := range connection.Repositories {
		if repository.ID == binding.ExternalID {
			pairing.GitHubRepository = repository.FullName
		}
	}
	if namespace, err := connections.id.organization.GetNamespace(ctx, connection.NamespaceID); err == nil {
		pairing.ConnectedThrough = namespace.Slug
	} else if !errors.Is(err, domain.ErrNotFound) {
		return domain.GitHubRepositoryPairing{}, err
	}
	return pairing, nil
}
