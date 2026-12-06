package inbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// CollectorReports takes what a member's collector says about itself, and
// tells a reader of the repository where its pushes came from. It also stops
// waiting for a collector, sets how long pushes wait, and names a collector.
type CollectorReports interface {
	ReportCollector(ctx context.Context, repo domain.ContentHash, report domain.CollectorReport) error
	PushOrigins(ctx context.Context, repo domain.ContentHash) (domain.PushOriginView, error)
	StopWaitingForCollector(ctx context.Context, repo domain.ContentHash, id string) error
	SetPushOriginWait(ctx context.Context, repo domain.ContentHash, days int) (int, error)
	NameCollector(ctx context.Context, repo domain.ContentHash, id, name string) error
}
