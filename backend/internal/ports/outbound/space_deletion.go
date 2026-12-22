package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// SpaceDeletionStore deletes repositories, organizations and enterprises. A
// deleted one keeps its row as a tombstone that every reader answers as not
// found, and its name can be used again at once. The three deletions run
// within IdentityTransactions, after the caller decided the authority and
// ended the billing; each refuses what is deleted already with
// domain.ErrNotFound.
type SpaceDeletionStore interface {
	// DeleteRepositoryRecord deletes a repository and what grants anything
	// on it. Its content goes once its grace has ended
	// (domain.DeletionGraceEnds, PurgeNextDeletedRepository).
	DeleteRepositoryRecord(ctx context.Context, repositoryID, actor string, at time.Time) error
	// DeleteOrganizationRecord deletes an organization, its namespace and
	// what grants anything on them. Its repositories are deleted first.
	DeleteOrganizationRecord(ctx context.Context, organizationID string, at time.Time) error
	// DeleteEnterpriseRecord deletes an enterprise and what grants anything
	// on it. Its organizations are deleted first.
	DeleteEnterpriseRecord(ctx context.Context, enterpriseID string, at time.Time) error
	// BillingSubjectDeleted says whether a billing subject was deleted.
	BillingSubjectDeleted(ctx context.Context, subject domain.BillingSubject) (bool, error)
}

// DeletedRepositoryPurgeStore deletes the content of deleted repositories
// whose grace has ended, a bounded batch per call, and the audit sinks of
// deleted enterprises once their outbox is delivered.
type DeletedRepositoryPurgeStore interface {
	PurgeNextDeletedRepository(ctx context.Context, after string) (domain.DeletedRepositoryPurge, error)
	DropDeletedEnterpriseAuditSinks(ctx context.Context, now time.Time) (int, error)
}
