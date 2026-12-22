package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// AccountRemovalStore empties an account that is deleted. It needs the
// migration credential: the server's own has no right on the archive of the
// deletions.
type AccountRemovalStore interface {
	// ReadAccountRemoval answers what the deletion of an account would do.
	ReadAccountRemoval(ctx context.Context, userID string) (domain.AccountRemoval, error)
	// EmptyAccount deletes the personal data of an account and gives it
	// handle, in the caller's identity transaction. The person's personal
	// repositories are deleted before, and what only the person could
	// restore is finalized.
	EmptyAccount(ctx context.Context, userID, handle string) error
}
