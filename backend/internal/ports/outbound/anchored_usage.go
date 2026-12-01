package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// AnchoredUsageStore keeps the token usage of each session, as its uploader's
// CLI counted it, and adds one person's usage up. A session's usage is
// replaced whole and goes with the session. Each slot carries whether it is
// open: whether the records it counts lie in the session's open spans. A
// replacement of the usage computes it from the spans given,
// PutAnchoredPublication computes it again from the honoured ranges it
// stores (domain.PublishedOrdinals), and RefreshAnchoredUsageOpen from the
// spans given: the application gives what counts of a session's ranges
// (domain.AnchoredSessionBody.CountedRanges), which only it can tell, as it
// rests on the session's parents too.
type AnchoredUsageStore interface {
	// PutAnchoredSessionUsage replaces the session's usage with slots, of
	// uploader, and answers how many are stored. open is the session's
	// merged open spans [first, end) (domain.PublishedOrdinals). A session
	// that is not stored is refused.
	PutAnchoredSessionUsage(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID, uploader string, slots []domain.AnchoredUsageSlot, open [][2]int) (int, error)
	// RefreshAnchoredUsageOpen computes the open flag of each slot of the
	// session's usage again from open, its merged open spans [first, end).
	// A session without usage changes nothing.
	RefreshAnchoredUsageOpen(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, open [][2]int) error
	// ListTokenUsageRepos lists the repositories in which uploader has usage
	// in [from, to), in order.
	ListTokenUsageRepos(ctx context.Context, uploader string, from, to time.Time) ([]domain.ContentHash, error)
	// SumTokenUsage adds up what the query selects under the counting rule
	// (domain.SumTokenUsage), per slot in order of time.
	SumTokenUsage(ctx context.Context, query domain.TokenUsageQuery) ([]domain.TokenUsageSlot, error)
}
