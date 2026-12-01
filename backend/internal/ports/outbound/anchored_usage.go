package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// AnchoredUsageStore keeps the token usage of each session, as its uploader's
// CLI counted it, and adds one person's usage up. A session's usage is
// replaced whole and goes with the session. Each slot carries whether it is
// open: whether the records it counts lie in the session's open spans. The
// store keeps that right on both paths that change it: a replacement of the
// usage computes it from the spans given, and PutAnchoredPublication computes
// it again from the ranges it stores.
type AnchoredUsageStore interface {
	// PutAnchoredSessionUsage replaces the session's usage with slots, of
	// uploader, and answers how many are stored. open is the session's
	// merged open spans [first, end) (domain.PublishedOrdinals). A session
	// that is not stored is refused.
	PutAnchoredSessionUsage(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID, uploader string, slots []domain.AnchoredUsageSlot, open [][2]int) (int, error)
	// ListTokenUsageRepos lists the repositories in which uploader has usage
	// in [from, to), in order.
	ListTokenUsageRepos(ctx context.Context, uploader string, from, to time.Time) ([]domain.ContentHash, error)
	// SumTokenUsage adds up what the query selects under the counting rule
	// (domain.SumTokenUsage), per slot in order of time.
	SumTokenUsage(ctx context.Context, query domain.TokenUsageQuery) ([]domain.TokenUsageSlot, error)
}
