package outbound

import (
	"context"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"time"
)

// StorageAccounting is authoritative in production PostgreSQL. Reconciliation
// records corrections, never deletes customer objects or rewrites prior entries.
type StorageAccounting interface {
	ReadStorageUsage(context.Context, string, time.Time, time.Time) (domain.StorageUsage, error)
	ReconcileStorageUsage(context.Context, string) error
	ConfigureStoragePolicy(context.Context, string, string, int64, domain.StoragePolicy, string, string) error
}

// RepositoryStorageReader answers what a repository's settings show of its
// storage: its own limit, its space's shared one, or none.
type RepositoryStorageReader interface {
	RepositoryStorage(ctx context.Context, repositoryID string) (domain.RepositoryStorage, error)
}
