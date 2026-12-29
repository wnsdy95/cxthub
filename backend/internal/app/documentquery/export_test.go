package documentquery

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// ReadDocToolsUsedWithin is ReadDocToolsUsed with another number of bytes one
// count goes through.
func (queries *Queries) ReadDocToolsUsedWithin(ctx context.Context, repo, hash domain.ContentHash, offset, limit, budget int) (domain.ToolsUsed, error) {
	return queries.readDocToolsUsed(ctx, repo, hash, offset, limit, budget)
}
