package app

import (
	"context"
	"fmt"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// RequireStorageWritable refuses an upload to a repository whose space is
// read-only: it holds what its plan includes, or more after a plan was
// lowered (for an enterprise's organizations, what they hold together). What
// the space holds stays readable. Growth past the plan within one upload is
// refused by the storage quota when the upload commits.
func (s *IdentityService) RequireStorageWritable(ctx context.Context, repo domain.ContentHash) error {
	state, ok := s.repositories.(outbound.StorageWriteState)
	if !ok {
		return nil
	}
	usage, found, err := state.StorageWriteState(ctx, repo)
	if err != nil || !found || usage.State != "read_only" {
		return err
	}
	return fmt.Errorf("%w: this space holds %s and its plan includes %s; nothing is uploaded until it holds less or its plan includes more (billing settings)",
		domain.ErrStorageLimit, formatBytes(usage.CurrentBytes), formatBytes(storageCap(usage.Policy)))
}

func storageCap(p domain.StoragePolicy) int64 {
	if p.PayAsYouGo && p.MaxBytes != nil {
		return *p.MaxBytes
	}
	if p.MaxBytes != nil {
		return min(p.IncludedBytes, *p.MaxBytes)
	}
	return p.IncludedBytes
}

func formatBytes(n int64) string {
	switch {
	case n >= domain.TiB:
		return fmt.Sprintf("%.1f TiB", float64(n)/float64(domain.TiB))
	case n >= domain.GiB:
		return fmt.Sprintf("%.1f GiB", float64(n)/float64(domain.GiB))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	}
	return fmt.Sprintf("%d bytes", n)
}
