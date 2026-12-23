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
	// ArchiveDeletion records a deletion and copies what it takes away, so
	// that RestoreDeletion can put it back. It comes before anything of it
	// is changed; repositories and organizations are the IDs of all of those
	// it deletes.
	ArchiveDeletion(ctx context.Context, deletion domain.SpaceDeletion, repositories, organizations []string) error
	// RestoreDeletion puts a waiting deletion back, under the names it had
	// or those names gives by ID, and without what the accounts in without
	// held. It answers how many rows of which table it left out. A name
	// taken meanwhile and an organization or enterprise without an owner
	// are domain.ErrConflict. The caller decided the authority.
	RestoreDeletion(ctx context.Context, id string, names map[string]string, without []string, at time.Time) (map[string]int64, error)
	// DeletionAccounts answers what accounts hold over the deletions that
	// are not over: of one deletion and one account, or of all with "".
	DeletionAccounts(ctx context.Context, deletionID, userID string) ([]domain.DeletionAccount, error)
	ReadDeletion(ctx context.Context, id string) (domain.DeletionDetail, error)
	// DeletionParents answers the organization and the enterprise a deletion
	// belongs to, deleted or not, each "" when there is none.
	DeletionParents(ctx context.Context, id string) (organization, enterprise string, err error)
	// ForgetArchivedAccess takes the direct access of someone who left an
	// organization out of its deleted repositories, and ForgetArchivedAccount
	// all access of a deprovisioned account out of what was deleted on its
	// own in an enterprise. Both answer the repositories the person created
	// and what the person keeps.
	ForgetArchivedAccess(ctx context.Context, organizationID, userID string) ([]domain.ArchivedCreation, error)
	ForgetArchivedAccount(ctx context.Context, enterpriseID, userID string) ([]domain.ArchivedCreation, error)
	ListWaitingDeletions(ctx context.Context, after string, limit int) ([]domain.WaitingDeletion, error)
	// FinalizeDeletion decides that a waiting deletion is deleted for good,
	// with those inside it. domain.ErrDeletionHeld: a legal hold keeps it.
	FinalizeDeletion(ctx context.Context, id string, cause domain.DeletionCause, actor string, at time.Time) error
	// ReleaseDeletionHolds releases the legal holds of enterprises actor
	// owns or owned; every one with actor "" (the operator).
	ReleaseDeletionHolds(ctx context.Context, id, actor string) ([]domain.DeletionHold, error)
	// WaiveDeletionStorage leaves a waiting deletion's content out of the
	// storage count or counts it again, and answers the spaces to recount
	// (RecountSpaceStorage, outside the identity transaction).
	WaiveDeletionStorage(ctx context.Context, id string, waived bool) ([]string, error)
	RecountSpaceStorage(ctx context.Context, namespaceID, deletionID string) error
	// QueueDeletionEmails queues e-mails about a deletion. One replaces the
	// last of its kind to the same owner, unless that may still go out.
	QueueDeletionEmails(ctx context.Context, emails []domain.DeletionEmail, at time.Time) error
	// DropDeletionEmails forgets the e-mails of one kind about a deletion.
	DropDeletionEmails(ctx context.Context, id string, kind domain.DeletionMailKind) error
	// DeletionMails answers what became of the last e-mail of a kind to each
	// owner; of every kind with kind "".
	DeletionMails(ctx context.Context, id string, kind domain.DeletionMailKind) ([]domain.DeletionMail, error)
	// ClaimDeletionEmail takes the next due e-mail, as claim changes it at
	// the storage's time; domain.ErrNotFound when none is due.
	// FinishDeletionEmail records what became of the attempt, unless another
	// has taken over since.
	ClaimDeletionEmail(ctx context.Context, claim EmailClaim) (domain.DeletionEmail, error)
	FinishDeletionEmail(ctx context.Context, email domain.DeletionEmail, attempt int) error
	// DeleteRepositoryRecord deletes a repository and what grants anything
	// on it. Its content goes once it is deleted for good
	// (FinalizeDeletion, PurgeNextDeletedRepository).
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
// that were deleted for good, a bounded batch per call, the audit sinks of
// deleted enterprises once their outbox is delivered, and the audit logs of
// deleted organizations and enterprises a year after that.
type DeletedRepositoryPurgeStore interface {
	PurgeNextDeletedRepository(ctx context.Context, after string) (domain.DeletedRepositoryPurge, error)
	// FinishDeletion ends one deletion whose repositories hold nothing any
	// more; "" when none is ready.
	FinishDeletion(ctx context.Context) (string, error)
	DropDeletedEnterpriseAuditSinks(ctx context.Context, now time.Time) (int, error)
	// EraseDeletedAudit erases one batch of the audit events of
	// organizations and enterprises that were deleted for good more than a
	// year ago; 0 when none is left for now.
	EraseDeletedAudit(ctx context.Context) (int, error)
}
