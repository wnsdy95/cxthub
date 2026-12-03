package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// RepositoryTransferStore keeps the requests to move a repository to another
// creator. Writes run within IdentityTransactions along with the move and its
// audit records.
type RepositoryTransferStore interface {
	// PutRepositoryTransfer stores a new request, or the new state of a
	// pending one. A second pending request for the same repository, or a
	// change to a request that is no longer pending, is domain.ErrConflict.
	PutRepositoryTransfer(context.Context, domain.RepositoryTransfer) error
	GetRepositoryTransfer(context.Context, string) (domain.RepositoryTransfer, error)
	// ListRepositoryTransfers answers, newest first, the requests of a
	// repository (repositoryID set) or the requests whose source or
	// destination is one of namespaces, that changed at or after since. A
	// pending request changes when it expires: an open one is always
	// listed, and one past its expiry only while since is not after
	// ExpiresAt. The zero since lists every request.
	ListRepositoryTransfers(ctx context.Context, repositoryID string, namespaces []string, since time.Time) ([]domain.RepositoryTransfer, error)
}
