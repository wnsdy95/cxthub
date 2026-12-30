package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// RestShareStore keeps, per repository, who shows teammates what is not
// pushed yet. The store itself ends a share when the repository becomes
// public, is archived, deleted or moved, and when the person's membership in
// the repository, its organization or a team that gave it ends: such a share
// stays, with its EndedAt set.
type RestShareStore interface {
	// ListRestShares lists every share of a repository, the ended ones too.
	ListRestShares(context.Context, domain.ContentHash) ([]domain.RestShare, error)
	// PutRestShare turns it on. One that is on keeps its beginning; one that
	// ended begins anew.
	PutRestShare(context.Context, domain.RestShare) error
	// DeleteRestShare turns it off. No share is no error.
	DeleteRestShare(ctx context.Context, repo domain.ContentHash, account string) error
}
