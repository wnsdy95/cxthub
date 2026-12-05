package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// RepositoryBindings keeps the one-to-one product/sync identity mapping explicit.
// Resolving an alias never bypasses the caller's repository authorization.
type RepositoryBindings interface {
	GetBoundRepo(context.Context, string) (domain.Repo, error)
	InviteTargets(context.Context, string) ([]string, error)
}

// RepositoryPathReleaser gives up the old address of repositories that moved
// away: the reserved paths at the given namespace keys stop leading to them,
// so that another repository of the namespace can take the address. The
// address a repository has now is never released (ErrConflict). It answers
// how many reservations it removed.
type RepositoryPathReleaser interface {
	ReleaseRepositoryPath(ctx context.Context, keys []string, path string) (int, error)
}
