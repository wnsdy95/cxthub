package app

import (
	"context"
	"fmt"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// RequireStorageWritable refuses an upload to a repository that is
// read-only, or whose space is: it holds what its plan includes (Free's or
// Basic's for the repository, Pro's for its space), or more after a
// plan was lowered, past any grace. What it holds stays readable. Growth past the plan within one upload is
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
	if usage.RepositoryID != "" && usage.Policy.Plan == domain.RepositoryStorageBasic {
		return fmt.Errorf("%w: this repository holds %s and Basic includes %s for the repository; nothing more is uploaded to it until it holds less (remove sessions, notes or documents it no longer needs) or its space is on Pro (Settings > Billing)",
			domain.ErrStorageLimit, formatBytes(usage.CurrentBytes), formatBytes(storageCap(usage.Policy)))
	}
	if usage.RepositoryID != "" {
		return fmt.Errorf("%w: this repository holds %s and Free includes %s for each repository; nothing more is uploaded to it until it holds less (remove sessions, notes or documents it no longer needs), it is on Basic, or its space is on Pro (Settings > Billing)",
			domain.ErrStorageLimit, formatBytes(usage.CurrentBytes), formatBytes(storageCap(usage.Policy)))
	}
	return fmt.Errorf("%w: this space holds %s and its plan includes %s; nothing more is uploaded to it until it holds less (remove sessions, notes or documents it no longer needs) or its plan includes more, such as more Pro seats (Settings > Billing)",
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
