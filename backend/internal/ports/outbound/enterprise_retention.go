package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// EnterpriseRetentionStore keeps the enterprises' retention periods and the
// legal holds on their repositories (migration 0201). Settings run in the
// identity transaction; the worker's claims and finishes are their own.
type EnterpriseRetentionStore interface {
	// GetEnterpriseRetention answers the enterprise's period, or
	// domain.ErrNotFound.
	GetEnterpriseRetention(ctx context.Context, enterpriseID string) (domain.EnterpriseRetention, error)
	// PutEnterpriseRetention inserts or replaces the period; the next run is
	// due at its NextRunAt.
	PutEnterpriseRetention(ctx context.Context, policy domain.EnterpriseRetention) error
	// DeleteEnterpriseRetention removes the period; none is not an error.
	DeleteEnterpriseRetention(ctx context.Context, enterpriseID string) error
	// ListRetentionRepositories lists up to limit repositories of the
	// enterprise's organizations, each with its hold, and says whether
	// there are more.
	ListRetentionRepositories(ctx context.Context, enterpriseID string, limit int) ([]domain.RetentionRepository, bool, error)
	// PreviewEnterpriseRetention counts the sessions and the kept reports of
	// the enterprise's repositories that were uploaded (replaced) before
	// cutoff, apart for held repositories.
	PreviewEnterpriseRetention(ctx context.Context, enterpriseID string, cutoff time.Time) (domain.RetentionPreview, error)
	// PutRepositoryLegalHold places the hold, on a repository of one of the
	// enterprise's organizations (domain.ErrNotFound otherwise). A hold in
	// place stays as it is; it says whether it placed one.
	PutRepositoryLegalHold(ctx context.Context, hold domain.RepositoryLegalHold) (bool, error)
	// DeleteRepositoryLegalHold releases the enterprise's hold; it says
	// whether there was one.
	DeleteRepositoryLegalHold(ctx context.Context, enterpriseID, repositoryID string) (bool, error)
	// ContentUnderLegalHold says whether the CXTHub repository of the repos
	// row is under a hold of the enterprise its organization belongs to.
	ContentUnderLegalHold(ctx context.Context, repo domain.ContentHash) (bool, error)

	// ClaimEnterpriseRetentionRun takes, for lease, the run of an
	// enterprise whose run is due at now and whose period deletes at now,
	// or answers domain.ErrNotFound.
	ClaimEnterpriseRetentionRun(ctx context.Context, now time.Time, lease time.Duration) (domain.EnterpriseRetention, error)
	// ListEnterpriseRetentionTargets lists up to limit sessions of the
	// enterprise's repositories that are not held and were last uploaded
	// before cutoff, oldest first.
	ListEnterpriseRetentionTargets(ctx context.Context, enterpriseID string, cutoff time.Time, limit int) ([]domain.RetentionTarget, error)
	// ListEnterpriseRetentionReportRepos lists up to limit repos rows of the
	// enterprise's repositories that are not held and keep a report replaced
	// before cutoff.
	ListEnterpriseRetentionReportRepos(ctx context.Context, enterpriseID string, cutoff time.Time, limit int) ([]domain.ContentHash, error)
	// PurgeRetainedReplacedReports deletes the repository's kept reports
	// replaced before cutoff, with the documents only they named, as the
	// retention of replaced reports does, in one bounded batch, unless the
	// repository is held.
	PurgeRetainedReplacedReports(ctx context.Context, repo domain.ContentHash, cutoff time.Time) (domain.AnchoredReplacedPurge, error)
	// FinishEnterpriseRetentionRun releases the run's lease and makes the
	// next run due at next; a run that deleted or failed something is
	// recorded as the last run and in the enterprise's audit log, in the
	// same transaction.
	FinishEnterpriseRetentionRun(ctx context.Context, enterpriseID string, run domain.RetentionRun, at, next time.Time) error
}
