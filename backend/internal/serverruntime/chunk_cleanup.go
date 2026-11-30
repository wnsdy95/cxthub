package serverruntime

import (
	"fmt"
	"os"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// ChunkCleanupFromEnvironment reads CXT_CHUNK_CLEANUP, what the orphan
// document chunk cleanup on PostgreSQL may do: off, report or delete. Unset or
// empty is report, so nothing is deleted until an operator has read the
// reports and chosen delete. Any other value fails startup.
func ChunkCleanupFromEnvironment() (domain.DocChunkCleanup, error) {
	cleanup, err := domain.ParseDocChunkCleanup(os.Getenv("CXT_CHUNK_CLEANUP"))
	if err != nil {
		return "", fmt.Errorf("%w: CXT_CHUNK_CLEANUP must be off, report or delete", domain.ErrValidation)
	}
	return cleanup, nil
}
