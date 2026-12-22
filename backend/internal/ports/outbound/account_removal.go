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
	// SignOutAccount ends every sign-in and token of an account, so that no
	// program of the person uploads any more.
	SignOutAccount(ctx context.Context, userID string) error
	// ForgetAccountComputers takes the names of the person's computers out
	// of the reports they uploaded to other people's repositories, one
	// transaction each, and answers how many it changed.
	ForgetAccountComputers(ctx context.Context, userID string) (int, error)
	// EmptyAccount deletes the personal data of an account and gives it
	// handle, in the caller's identity transaction. The person's personal
	// repositories are deleted before, and what only the person could
	// restore is finalized.
	EmptyAccount(ctx context.Context, userID, handle string) error
}
