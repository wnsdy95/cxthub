package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// CollectorStore keeps what the collectors of a repository said about
// themselves, the pushes they said their clones made, how long the
// repository's unclaimed pushes wait for them, and the names members gave
// their collectors.
type CollectorStore interface {
	// PutCollectorReport stores a collector in place of what was stored for
	// the same account and machine, and its claims: a push nobody claimed
	// yet is claimed, and one that is claimed already is merged by
	// domain.MergeClaimedPush. The collector is waited for again: a stop
	// stored for it is cleared. The repository's collectors of short-lived
	// computers not heard from for domain.ShortLivedCollectorKeptFor before
	// this one are deleted.
	PutCollectorReport(ctx context.Context, repo domain.ContentHash, collector domain.ReportedCollector, claims []domain.ClaimedPush) error
	// ListReportedCollectors lists the collectors by account, then machine.
	ListReportedCollectors(ctx context.Context, repo domain.ContentHash) ([]domain.ReportedCollector, error)
	// ListClaimedPushes lists at most limit claimed pushes, the one pushed
	// last first.
	ListClaimedPushes(ctx context.Context, repo domain.ContentHash, limit int) ([]domain.ClaimedPush, error)
	// StopWaitingForCollector records that by stopped waiting for the
	// collector of account under machine at at. It is domain.ErrNotFound
	// when the repository has no such collector.
	StopWaitingForCollector(ctx context.Context, repo domain.ContentHash, account, machine string, at time.Time, by string) error
	// PushOriginWaitDays is the repository's wait period, and
	// domain.DefaultPushOriginWaitDays when it chose none.
	PushOriginWaitDays(ctx context.Context, repo domain.ContentHash) (int, error)
	// SetPushOriginWaitDays stores the repository's wait period.
	SetPushOriginWaitDays(ctx context.Context, repo domain.ContentHash, days int) error
	// CollectorNames lists the names the accounts gave their collectors.
	CollectorNames(ctx context.Context, accounts []string) ([]domain.CollectorName, error)
	// SetCollectorName stores the name an account gave a collector; the
	// empty name removes it.
	SetCollectorName(ctx context.Context, name domain.CollectorName) error
}
