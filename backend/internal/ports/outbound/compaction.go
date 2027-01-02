package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// CompactionStore finds the memories coding tools wrote of conversations
// without reading the documents that hold them.
type CompactionStore interface {
	// ReadDocCompactions says of each of the documents the repository holds and has indexed where the memories of the tool
	// stand in it, and where the agent first speaks. One it has not indexed, or does not hold, is not in the answer.
	ReadDocCompactions(ctx context.Context, repo domain.ContentHash, docs []domain.ContentHash) (map[domain.ContentHash]domain.DocCompactions, error)
}
