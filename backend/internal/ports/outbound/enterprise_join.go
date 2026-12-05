package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// EnterpriseJoinStore keeps the requests for an organization to join an
// enterprise.
type EnterpriseJoinStore interface {
	// PutEnterpriseJoinRequest stores a new request, or the new state of a
	// pending one. It refuses (domain.ErrConflict) a second pending request
	// between an organization and an enterprise, and a change to a request
	// already answered.
	PutEnterpriseJoinRequest(context.Context, domain.EnterpriseJoinRequest) error
	GetEnterpriseJoinRequest(context.Context, string) (domain.EnterpriseJoinRequest, error)
	// ListEnterpriseJoinRequests answers, newest first, the requests of the
	// given enterprises and organizations changed since since; a pending
	// request counts until it expires.
	ListEnterpriseJoinRequests(ctx context.Context, enterprises, organizations []string, since time.Time) ([]domain.EnterpriseJoinRequest, error)
}

// NamespaceStorageReader answers what each space holds now.
type NamespaceStorageReader interface {
	NamespaceStorageBytes(ctx context.Context, namespaces []string) (map[string]int64, error)
}

// StorageSizeReader answers what one repository holds, and what one space
// holds against the limit of its policy (0: none).
type StorageSizeReader interface {
	RepositoryStorageBytes(ctx context.Context, repositoryID string) (int64, error)
	NamespaceStorageLimit(ctx context.Context, namespaceID string) (current, limit int64, err error)
}
