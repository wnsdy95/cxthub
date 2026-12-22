//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// Deleting a repository, organization or enterprise (migration 0196) keeps
// its row as a tombstone and scrubs its name, in the identity transaction;
// the content of a deleted repository stays until its grace ends
// (domain.DeletionGraceEnds) and then goes, a batch at a time
// (PurgeNextDeletedRepository).

var (
	_ outbound.SpaceDeletionStore          = (*PostgresStore)(nil)
	_ outbound.DeletedRepositoryPurgeStore = (*PostgresStore)(nil)
)

// purgeDeletedKey marks the context of the purge, the one caller for which
// WithinRepository opens the content of a deleted repository.
type purgeDeletedKey struct{}

// deletedRepositoryPurgeBatch is how many rows one purge transaction
// deletes, and deletedRepositoryPurgeLockTimeout how long it waits for a
// lock: every removed blob grant, session or note updates the space's
// storage row, which uploads to the space wait on until the batch commits.
const (
	deletedRepositoryPurgeBatch       = 200
	deletedRepositoryPurgeLockTimeout = "500ms"
)

// deletionGraceEnds is domain.DeletionGraceEnds of the column deleted_at. The
// months are counted in UTC, not in the time zone of the connection.
var deletionGraceEnds = fmt.Sprintf(`((deleted_at AT TIME ZONE 'UTC') + interval '%d months') AT TIME ZONE 'UTC'`, domain.DeletionGraceMonths)

// requireIdentityTransaction refuses a deletion outside WithinIdentity: the
// authority it was decided on holds only under the identity lock.
func (s *PostgresStore) requireIdentityTransaction(ctx context.Context) error {
	tx, ok := ctx.Value(repositoryTxKey{}).(*repositoryTx)
	if !ok || tx.owner != s || !tx.identity || tx.readOnly {
		return fmt.Errorf("%w: a deletion runs in the identity transaction", domain.ErrConflict)
	}
	return nil
}

// ArchiveDeletion copies what a deletion takes away (migration 0208).
func (s *PostgresStore) ArchiveDeletion(ctx context.Context, d domain.SpaceDeletion, repositories, organizations []string) error {
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `SELECT cxt_archive_deletion($1,$2,$3,$4,$5,$6,$7::text[],$8::text[])`,
		d.ID, string(d.Kind), d.SubjectID, d.Name, d.DeletedBy, d.DeletedAt.UTC(), repositories, organizations)
	return mapPGConstraint(err)
}

// RestoreDeletion puts back what ArchiveDeletion copied.
func (s *PostgresStore) RestoreDeletion(ctx context.Context, id string, names map[string]string, without []string, at time.Time) (map[string]int64, error) {
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return nil, err
	}
	if names == nil {
		names = map[string]string{}
	}
	if without == nil {
		without = []string{}
	}
	leftOut := map[string]int64{}
	err := s.db(ctx).QueryRow(ctx, `SELECT cxt_restore_deletion($1,$2,$3::text[],$4)`, id, names, without, at.UTC()).Scan(&leftOut)
	return leftOut, mapPGConstraint(err)
}

// DeleteRepositoryRecord tombstones a repository: it answers 404 from then
// on, its address can be used again at once, and what granted anything on it
// (memberships, team grants, invites, old addresses, pending notifications)
// is deleted. Its content stays, out of reach, until the grace ends.
func (s *PostgresStore) DeleteRepositoryRecord(ctx context.Context, repositoryID, actor string, at time.Time) error {
	if err := domain.ValidateRepositoryID(repositoryID); err != nil {
		return err
	}
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return err
	}
	// The reservation trigger keeps the old address as an alias when the
	// slug changes; the definer function deletes every alias after it. The
	// webhook URL may hold a secret: it goes too.
	tag, err := s.db(ctx).Exec(ctx, `UPDATE repositories SET deleted_at=$2, deleted_by=$3, slug='', owner_username='', webhook_url=''
		WHERE id=$1 AND deleted_at IS NULL`, repositoryID, at.UTC(), actor)
	if err != nil {
		return mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	_, err = s.db(ctx).Exec(ctx, `SELECT cxt_release_deleted_repository($1)`, repositoryID)
	return mapPGConstraint(err)
}

// DeleteOrganizationRecord tombstones an organization and its namespace,
// whose repositories are all deleted already: the slug becomes
// domain.DeletedSlug, and its members, teams, policies, aliases (the old
// addresses kept under its namespace and slugs among them), GitHub
// connection, enterprise link, join requests and invitations are deleted.
// Its audit log stays. The definer function reads the slugs it releases, so
// it runs before they are scrubbed.
func (s *PostgresStore) DeleteOrganizationRecord(ctx context.Context, organizationID string, at time.Time) error {
	if err := domain.ValidateOrganizationID(organizationID); err != nil {
		return err
	}
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return err
	}
	var namespaceID string
	err := s.db(ctx).QueryRow(ctx, `UPDATE organizations SET deleted_at=$2 WHERE id=$1 AND deleted_at IS NULL RETURNING namespace_id`,
		organizationID, at.UTC()).Scan(&namespaceID)
	if err != nil {
		return mapPGConstraint(mapNoRows(err))
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE namespaces SET deleted_at=$2 WHERE id=$1 AND organization_id=$3 AND deleted_at IS NULL`,
		namespaceID, at.UTC(), organizationID)
	if err != nil {
		return mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: the organization's namespace is missing", domain.ErrIntegrity)
	}
	if _, err := s.db(ctx).Exec(ctx, `SELECT cxt_release_deleted_organization($1)`, organizationID); err != nil {
		return mapPGConstraint(err)
	}
	if _, err := s.db(ctx).Exec(ctx, `UPDATE organizations SET slug=$2 WHERE id=$1`, organizationID, domain.DeletedSlug(organizationID)); err != nil {
		return mapPGConstraint(err)
	}
	_, err = s.db(ctx).Exec(ctx, `UPDATE namespaces SET slug=$2 WHERE id=$1`, namespaceID, domain.DeletedSlug(namespaceID))
	return mapPGConstraint(err)
}

// DeleteEnterpriseRecord tombstones an enterprise whose organizations are
// all deleted already: the slug becomes domain.DeletedSlug, and its members,
// aliases, domains, identity connections with their sealed secrets, owner
// recovery, join requests and invitations are deleted. Its live SCIM tokens
// are revoked, so that a request that was authenticated before adds nobody.
// What else the tables newer than that function hold is kept and acts on
// nothing. Its audit log stays; its audit sink stays until the outbox is
// delivered (DropDeletedEnterpriseAuditSinks).
func (s *PostgresStore) DeleteEnterpriseRecord(ctx context.Context, enterpriseID string, at time.Time) error {
	if err := domain.ValidateEnterpriseID(enterpriseID); err != nil {
		return err
	}
	if err := s.requireIdentityTransaction(ctx); err != nil {
		return err
	}
	slug := domain.DeletedSlug(enterpriseID)
	tag, err := s.db(ctx).Exec(ctx, `UPDATE enterprises SET deleted_at=$2, slug=$3, record=jsonb_set(record, '{slug}', to_jsonb($3::text))
		WHERE id=$1 AND deleted_at IS NULL`, enterpriseID, at.UTC(), slug)
	if err != nil {
		return mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	if _, err = s.db(ctx).Exec(ctx, `SELECT cxt_release_deleted_enterprise($1)`, enterpriseID); err != nil {
		return mapPGConstraint(err)
	}
	_, err = s.db(ctx).Exec(ctx, `UPDATE enterprise_scim_tokens SET revoked_at=$2, revoked_by='system' WHERE enterprise_id=$1 AND revoked_at IS NULL`, enterpriseID, at.UTC())
	return mapPGConstraint(err)
}

// BillingSubjectDeleted says whether a billing subject was deleted. A
// subject the store does not hold is not.
func (s *PostgresStore) BillingSubjectDeleted(ctx context.Context, subject domain.BillingSubject) (bool, error) {
	var query string
	switch subject.Kind {
	case domain.BillingSubjectNamespace:
		query = `SELECT deleted_at IS NOT NULL FROM namespaces WHERE id=$1`
	case domain.BillingSubjectEnterprise:
		query = `SELECT deleted_at IS NOT NULL FROM enterprises WHERE id=$1`
	case domain.BillingSubjectRepository:
		query = `SELECT deleted_at IS NOT NULL FROM repositories WHERE id=$1`
	default:
		return false, domain.ErrValidation
	}
	var deleted bool
	err := s.db(ctx).QueryRow(ctx, query, subject.ID).Scan(&deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return deleted, err
}

// DropDeletedEnterpriseAuditSinks deletes, with its sealed URL and secrets,
// the audit sink of each deleted enterprise once its outbox is delivered, or
// at once when the sink is suspended (no owner is left to resume it; its
// outbox goes with it). A sink leased to a delivery is left to the next
// pass.
func (s *PostgresStore) DropDeletedEnterpriseAuditSinks(ctx context.Context, now time.Time) (int, error) {
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM enterprise_audit_sinks k USING enterprises e
		WHERE e.id=k.enterprise_id AND e.deleted_at IS NOT NULL
		  AND (k.lease_until IS NULL OR k.lease_until < $1)
		  AND (k.suspended_at IS NOT NULL OR NOT EXISTS (SELECT 1 FROM enterprise_audit_outbox o WHERE o.enterprise_id=k.enterprise_id))`, now.UTC())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// PurgeNextDeletedRepository takes one step of the purge of the first
// deleted repository after after, in identifier order, whose grace has ended,
// which no legal hold keeps and whose content is not purged yet. Any hold
// counts, also one of an enterprise deleted since: the deletion takes away
// the links that say whether the hold still applies (repositoryLegallyHeld).
// One step is one transaction that deletes at most
// deletedRepositoryPurgeBatch rows and waits at most
// deletedRepositoryPurgeLockTimeout for a lock. The steps, per content store
// (repos row) of the repository: its blob grants, with each blob no
// repository is granted any more (a blob another repository holds stays);
// then its sessions, notes, reports, document jobs, Git records and the
// other rows it holds, children first; its secrets and settings; then the
// store itself. Once it holds none, the repository is marked purged. The
// caller pauses between calls.
func (s *PostgresStore) PurgeNextDeletedRepository(ctx context.Context, after string) (domain.DeletedRepositoryPurge, error) {
	var purge domain.DeletedRepositoryPurge
	err := s.db(ctx).QueryRow(ctx, `SELECT id, deleted_at FROM repositories
		WHERE deleted_at IS NOT NULL AND purged_at IS NULL AND id>$1 AND `+deletionGraceEnds+`<=now()
		  AND NOT EXISTS (SELECT 1 FROM repository_legal_holds h WHERE h.repository_id=repositories.id) ORDER BY id LIMIT 1`, after).Scan(&purge.Repository, &purge.DeletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DeletedRepositoryPurge{}, nil
	}
	if err != nil {
		return domain.DeletedRepositoryPurge{}, err
	}
	var repo domain.ContentHash
	err = s.db(ctx).QueryRow(ctx, `SELECT id FROM repos WHERE repository_id=$1 ORDER BY id LIMIT 1`, purge.Repository).Scan(&repo)
	if errors.Is(err, pgx.ErrNoRows) {
		tag, err := s.db(ctx).Exec(ctx, `UPDATE repositories SET purged_at=now()
			WHERE id=$1 AND deleted_at IS NOT NULL AND purged_at IS NULL
			  AND NOT EXISTS (SELECT 1 FROM repos WHERE repository_id=$1)`, purge.Repository)
		if err != nil {
			return purge, err
		}
		purge.Purged = tag.RowsAffected() == 1
		purge.Left = !purge.Purged
		return purge, nil
	}
	if err != nil {
		return purge, err
	}
	if err := validateHash(repo); err != nil {
		return purge, err
	}
	purge.Left = true
	bound := context.WithValue(ctx, purgeDeletedKey{}, true)
	err = s.WithinRepository(bound, repo, func(ctx context.Context) error {
		if _, err := s.db(ctx).Exec(ctx, `SET LOCAL lock_timeout='`+deletedRepositoryPurgeLockTimeout+`'`); err != nil {
			return err
		}
		grants, blobs, err := s.purgeDeletedRepoBlobs(ctx, repo)
		if err != nil || grants > 0 {
			purge.Grants, purge.Blobs = grants, blobs
			return err
		}
		if err := s.db(ctx).QueryRow(ctx, `SELECT cxt_purge_deleted_repo_rows($1, $2)`, string(repo), deletedRepositoryPurgeBatch).Scan(&purge.Rows); err != nil || purge.Rows > 0 {
			return err
		}
		if err := s.purgeDeletedRepoObjects(ctx, repo); err != nil {
			return err
		}
		var gone bool
		if err := s.db(ctx).QueryRow(ctx, `SELECT cxt_purge_deleted_repo($1)`, string(repo)).Scan(&gone); err != nil {
			return err
		}
		if gone {
			purge.Stores = 1
		}
		return nil
	})
	if err != nil {
		return purge, mapPGConstraint(err)
	}
	return purge, nil
}

// purgeDeletedRepoBlobs deletes at most deletedRepositoryPurgeBatch blob
// grants of a deleted repository's content store, and each of their blobs
// that no repository is granted any more, as deleteDocs does: under the
// exclusive lock of each hash, so that no writer grants one again in
// between. Blobs are shared between repositories: a blob another repository
// is granted stays.
func (s *PostgresStore) purgeDeletedRepoBlobs(ctx context.Context, repo domain.ContentHash) (int, int, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT kind, hash FROM repo_blobs WHERE repo_id=$1 ORDER BY hash, kind LIMIT $2`, string(repo), deletedRepositoryPurgeBatch)
	if err != nil {
		return 0, 0, err
	}
	var kinds, keys []string
	var hashes []domain.ContentHash
	exclusive := map[domain.ContentHash]bool{}
	for rows.Next() {
		var kind, hash string
		if err := rows.Scan(&kind, &hash); err != nil {
			rows.Close()
			return 0, 0, err
		}
		kinds, keys = append(kinds, kind), append(keys, hash)
		if !exclusive[domain.ContentHash(hash)] {
			exclusive[domain.ContentHash(hash)] = true
			hashes = append(hashes, domain.ContentHash(hash))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(keys) == 0 {
		return 0, 0, err
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer rollbackPG(tx)
	attempt := &rawRepresentationAttempt{exclusive: exclusive}
	if err := attempt.lock(ctx, tx, "", attempt.order(hashes)); err != nil {
		return 0, 0, err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM blobs WHERE hash = ANY($1::text[]) ORDER BY hash FOR UPDATE`, keys); err != nil {
		return 0, 0, err
	}
	granted, err := tx.Exec(ctx, `DELETE FROM repo_blobs rb USING unnest($2::text[], $3::text[]) AS g(kind, hash)
		WHERE rb.repo_id=$1 AND rb.kind=g.kind AND rb.hash=g.hash`, string(repo), kinds, keys)
	if err != nil {
		return 0, 0, err
	}
	removed, err := tx.Exec(ctx, `DELETE FROM blobs b WHERE b.hash = ANY($1::text[])
		AND NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash=b.hash)`, keys)
	if err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, storageWriteError(err)
	}
	return int(granted.RowsAffected()), int(removed.RowsAffected()), nil
}

// purgeDeletedRepoObjects is where the purge of a deleted repository's
// content store will delete what the store keeps in object storage, before
// the store itself goes. Every body lives in Postgres today, where the purge
// deletes it, and nothing in production keeps objects elsewhere yet, so it
// deletes nothing; it must not call DeleteDocumentBody, which removes a body
// other repositories may still hold.
func (s *PostgresStore) purgeDeletedRepoObjects(context.Context, domain.ContentHash) error {
	return nil
}
