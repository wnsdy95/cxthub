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

// The retention periods of enterprises and the legal holds on their
// repositories (migration 0201).

var _ outbound.EnterpriseRetentionStore = (*PostgresStore)(nil)

// retentionScope joins the live organizations eo of an enterprise with the
// live CXTHub repositories w they own; the caller filters on
// eo.enterprise_id.
const retentionScope = `enterprise_organizations eo
 JOIN organizations o ON o.id=eo.organization_id AND o.deleted_at IS NULL
 JOIN namespaces n ON n.kind='organization' AND n.organization_id=eo.organization_id
 JOIN repositories w ON w.owner_namespace_id=n.id AND w.deleted_at IS NULL`

// retentionScopeHeld is the condition, on retentionScope, that the
// enterprise holds w.
const retentionScopeHeld = `EXISTS (SELECT 1 FROM repository_legal_holds h WHERE h.repository_id=w.id AND h.enterprise_id=eo.enterprise_id)`

// repositoryLegallyHeld is the condition that the CXTHub repository w is
// under a hold of the enterprise its organization belongs to now. A hold of
// an enterprise the organization has left holds nothing.
const repositoryLegallyHeld = `EXISTS (SELECT 1 FROM repository_legal_holds h
 JOIN namespaces hn ON hn.id=w.owner_namespace_id AND hn.kind='organization'
 JOIN enterprise_organizations heo ON heo.organization_id=hn.organization_id AND heo.enterprise_id=h.enterprise_id
 WHERE h.repository_id=w.id)`

const enterpriseRetentionColumns = `enterprise_id,revision,retention_days,coalesce(previous_days,0),effective_at,set_by,set_at,next_run_at,last_run_at,last_run_sessions,last_run_reports,last_run_failed`

func scanEnterpriseRetention(row pgx.Row) (domain.EnterpriseRetention, error) {
	var p domain.EnterpriseRetention
	if err := row.Scan(&p.EnterpriseID, &p.Revision, &p.Days, &p.PreviousDays, &p.EffectiveAt, &p.SetBy, &p.SetAt, &p.NextRunAt, &p.LastRunAt,
		&p.LastRunSessions, &p.LastRunReports, &p.LastRunFailed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.EnterpriseRetention{}, domain.ErrNotFound
		}
		return domain.EnterpriseRetention{}, err
	}
	p.EffectiveAt, p.SetAt, p.NextRunAt = p.EffectiveAt.UTC(), p.SetAt.UTC(), p.NextRunAt.UTC()
	if p.LastRunAt != nil {
		at := p.LastRunAt.UTC()
		p.LastRunAt = &at
	}
	if !domain.ValidRetentionDays(p.Days) || domain.ValidateRetentionRevision(p.Revision) != nil {
		return domain.EnterpriseRetention{}, fmt.Errorf("%w: invalid stored retention period", domain.ErrIntegrity)
	}
	return p, nil
}

func (s *PostgresStore) GetEnterpriseRetention(ctx context.Context, enterpriseID string) (domain.EnterpriseRetention, error) {
	if err := domain.ValidateEnterpriseID(enterpriseID); err != nil {
		return domain.EnterpriseRetention{}, err
	}
	return scanEnterpriseRetention(s.db(ctx).QueryRow(ctx, `SELECT `+enterpriseRetentionColumns+` FROM enterprise_retention_policies WHERE enterprise_id=$1`, enterpriseID))
}

func (s *PostgresStore) PutEnterpriseRetention(ctx context.Context, p domain.EnterpriseRetention) error {
	if err := domain.ValidateEnterpriseID(p.EnterpriseID); err != nil {
		return err
	}
	if !domain.ValidRetentionDays(p.Days) || domain.ValidateRetentionRevision(p.Revision) != nil || (p.PreviousDays != 0 && p.PreviousDays <= p.Days) {
		return fmt.Errorf("%w: retention period", domain.ErrValidation)
	}
	var previous *int
	if p.PreviousDays != 0 {
		previous = &p.PreviousDays
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO enterprise_retention_policies(enterprise_id,revision,retention_days,previous_days,effective_at,set_by,set_at,next_run_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT (enterprise_id) DO UPDATE SET revision=EXCLUDED.revision, retention_days=EXCLUDED.retention_days, previous_days=EXCLUDED.previous_days,
  effective_at=EXCLUDED.effective_at, set_by=EXCLUDED.set_by, set_at=EXCLUDED.set_at, next_run_at=EXCLUDED.next_run_at`,
		p.EnterpriseID, p.Revision, p.Days, previous, p.EffectiveAt.UTC(), p.SetBy, p.SetAt.UTC(), p.NextRunAt.UTC())
	return err
}

func (s *PostgresStore) DeleteEnterpriseRetention(ctx context.Context, enterpriseID string) error {
	if err := domain.ValidateEnterpriseID(enterpriseID); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM enterprise_retention_policies WHERE enterprise_id=$1`, enterpriseID)
	return err
}

func (s *PostgresStore) ListRetentionRepositories(ctx context.Context, enterpriseID string, limit int) ([]domain.RetentionRepository, bool, error) {
	if err := domain.ValidateEnterpriseID(enterpriseID); err != nil {
		return nil, false, err
	}
	if limit <= 0 {
		return nil, false, fmt.Errorf("%w: limit", domain.ErrValidation)
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT w.id, n.slug, coalesce(w.slug,''), h.held_by, h.held_at FROM `+retentionScope+`
 LEFT JOIN repository_legal_holds h ON h.repository_id=w.id AND h.enterprise_id=eo.enterprise_id
 WHERE eo.enterprise_id=$1 ORDER BY n.slug, w.slug, w.id LIMIT $2`, enterpriseID, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []domain.RetentionRepository{}
	for rows.Next() {
		var repository domain.RetentionRepository
		var heldBy *string
		var heldAt *time.Time
		if err := rows.Scan(&repository.ID, &repository.Organization, &repository.Slug, &heldBy, &heldAt); err != nil {
			return nil, false, err
		}
		if heldBy != nil && heldAt != nil {
			repository.Hold = &domain.RepositoryLegalHold{RepositoryID: repository.ID, EnterpriseID: enterpriseID, HeldBy: *heldBy, HeldAt: heldAt.UTC()}
		}
		out = append(out, repository)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

func (s *PostgresStore) PreviewEnterpriseRetention(ctx context.Context, enterpriseID string, cutoff time.Time) (domain.RetentionPreview, error) {
	if err := domain.ValidateEnterpriseID(enterpriseID); err != nil {
		return domain.RetentionPreview{}, err
	}
	preview := domain.RetentionPreview{Cutoff: cutoff.UTC()}
	err := s.db(ctx).QueryRow(ctx, `WITH scope AS (SELECT w.id AS repository_id, r.id AS repo_id, `+retentionScopeHeld+` AS held
  FROM `+retentionScope+` JOIN repos r ON r.repository_id=w.id WHERE eo.enterprise_id=$1),
 past AS (SELECT sc.repository_id, sc.held, 1 AS sessions, 0 AS reports FROM scope sc JOIN anchored_sessions a ON a.repo_id=sc.repo_id WHERE a.updated_at < $2
  UNION ALL
  SELECT sc.repository_id, sc.held, 0, 1 FROM scope sc JOIN anchored_session_replaced_reports k ON k.repo_id=sc.repo_id WHERE k.replaced_at < $2)
 SELECT coalesce(sum(sessions) FILTER (WHERE NOT held),0), coalesce(sum(reports) FILTER (WHERE NOT held),0), count(DISTINCT repository_id) FILTER (WHERE NOT held),
  coalesce(sum(sessions) FILTER (WHERE held),0), count(DISTINCT repository_id) FILTER (WHERE held) FROM past`, enterpriseID, cutoff.UTC()).
		Scan(&preview.Sessions, &preview.Reports, &preview.Repositories, &preview.HeldSessions, &preview.HeldRepos)
	return preview, err
}

func (s *PostgresStore) PutRepositoryLegalHold(ctx context.Context, hold domain.RepositoryLegalHold) (bool, error) {
	if err := domain.ValidateEnterpriseID(hold.EnterpriseID); err != nil {
		return false, err
	}
	if err := domain.ValidateRepositoryID(hold.RepositoryID); err != nil {
		return false, err
	}
	if err := domain.ValidateRetentionHoldActor(hold.HeldBy); err != nil {
		return false, err
	}
	var inScope bool
	if err := s.db(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+retentionScope+` WHERE eo.enterprise_id=$1 AND w.id=$2)`, hold.EnterpriseID, hold.RepositoryID).Scan(&inScope); err != nil {
		return false, err
	}
	if !inScope {
		return false, domain.ErrNotFound
	}
	// A repository moved in from another enterprise may still carry that
	// enterprise's hold, which holds nothing here: this one replaces it.
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO repository_legal_holds(repository_id,enterprise_id,held_by,held_at) VALUES($1,$2,$3,$4)
 ON CONFLICT (repository_id) DO UPDATE SET enterprise_id=EXCLUDED.enterprise_id, held_by=EXCLUDED.held_by, held_at=EXCLUDED.held_at
 WHERE repository_legal_holds.enterprise_id<>EXCLUDED.enterprise_id`, hold.RepositoryID, hold.EnterpriseID, hold.HeldBy, hold.HeldAt.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *PostgresStore) DeleteRepositoryLegalHold(ctx context.Context, enterpriseID, repositoryID string) (bool, error) {
	if err := domain.ValidateEnterpriseID(enterpriseID); err != nil {
		return false, err
	}
	if err := domain.ValidateRepositoryID(repositoryID); err != nil {
		return false, err
	}
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM repository_legal_holds WHERE repository_id=$1 AND enterprise_id=$2`, repositoryID, enterpriseID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s *PostgresStore) ContentUnderLegalHold(ctx context.Context, repo domain.ContentHash) (bool, error) {
	if err := validateHash(repo); err != nil {
		return false, err
	}
	var held bool
	err := s.db(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=$1 AND `+repositoryLegallyHeld+`)`, repo).Scan(&held)
	return held, err
}

func (s *PostgresStore) ClaimEnterpriseRetentionRun(ctx context.Context, now time.Time, lease time.Duration) (domain.EnterpriseRetention, error) {
	if lease <= 0 {
		return domain.EnterpriseRetention{}, fmt.Errorf("%w: lease", domain.ErrValidation)
	}
	return scanEnterpriseRetention(s.db(ctx).QueryRow(ctx, `UPDATE enterprise_retention_policies p SET lease_until=$1::timestamptz + make_interval(secs => $2)
 WHERE p.enterprise_id = (SELECT q.enterprise_id FROM enterprise_retention_policies q JOIN enterprises e ON e.id=q.enterprise_id AND e.deleted_at IS NULL
  WHERE q.next_run_at <= $1 AND (q.lease_until IS NULL OR q.lease_until <= $1) AND (q.effective_at <= $1 OR q.previous_days IS NOT NULL)
  ORDER BY q.next_run_at, q.enterprise_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED)
 RETURNING `+enterpriseRetentionColumns, now.UTC(), lease.Seconds()))
}

func (s *PostgresStore) ListEnterpriseRetentionTargets(ctx context.Context, enterpriseID string, cutoff time.Time, limit int) ([]domain.RetentionTarget, error) {
	if err := domain.ValidateEnterpriseID(enterpriseID); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("%w: limit", domain.ErrValidation)
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT r.id, w.id, a.provider, a.session_id, a.updated_at FROM `+retentionScope+`
 JOIN repos r ON r.repository_id=w.id JOIN anchored_sessions a ON a.repo_id=r.id
 WHERE eo.enterprise_id=$1 AND a.updated_at < $2 AND NOT `+retentionScopeHeld+`
 ORDER BY a.updated_at, r.id, a.provider, a.session_id LIMIT $3`, enterpriseID, cutoff.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RetentionTarget{}
	for rows.Next() {
		var target domain.RetentionTarget
		if err := rows.Scan(&target.Repo, &target.RepositoryID, &target.Provider, &target.SessionID, &target.UpdatedAt); err != nil {
			return nil, err
		}
		target.UpdatedAt = target.UpdatedAt.UTC()
		out = append(out, target)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ListEnterpriseRetentionReportRepos(ctx context.Context, enterpriseID string, cutoff time.Time, limit int) ([]domain.ContentHash, error) {
	if err := domain.ValidateEnterpriseID(enterpriseID); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("%w: limit", domain.ErrValidation)
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT r.id FROM `+retentionScope+` JOIN repos r ON r.repository_id=w.id
 WHERE eo.enterprise_id=$1 AND NOT `+retentionScopeHeld+`
  AND EXISTS (SELECT 1 FROM anchored_session_replaced_reports k WHERE k.repo_id=r.id AND k.replaced_at < $2)
 ORDER BY r.id LIMIT $3`, enterpriseID, cutoff.UTC(), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[domain.ContentHash])
}

func (s *PostgresStore) PurgeRetainedReplacedReports(ctx context.Context, repo domain.ContentHash, cutoff time.Time) (domain.AnchoredReplacedPurge, error) {
	if err := validateHash(repo); err != nil {
		return domain.AnchoredReplacedPurge{}, err
	}
	return s.purgeReplacedIn(ctx, repo, anchoredReplacedRetained, cutoff.UTC())
}

func (s *PostgresStore) FinishEnterpriseRetentionRun(ctx context.Context, enterpriseID string, run domain.RetentionRun, at, next time.Time) error {
	if err := domain.ValidateEnterpriseID(enterpriseID); err != nil {
		return err
	}
	recorded := run.Sessions+run.Reports+run.Failed > 0
	return s.WithinIdentity(ctx, func(ctx context.Context) error {
		var err error
		if recorded {
			_, err = s.db(ctx).Exec(ctx, `UPDATE enterprise_retention_policies SET lease_until=NULL, next_run_at=$2, last_run_at=$3,
 last_run_sessions=$4, last_run_reports=$5, last_run_failed=$6 WHERE enterprise_id=$1`, enterpriseID, next.UTC(), at.UTC(), run.Sessions, run.Reports, run.Failed)
		} else {
			_, err = s.db(ctx).Exec(ctx, `UPDATE enterprise_retention_policies SET lease_until=NULL, next_run_at=$2 WHERE enterprise_id=$1`, enterpriseID, next.UTC())
		}
		if err != nil || !recorded {
			return err
		}
		return s.AppendEnterpriseAudit(ctx, domain.EnterpriseAuditEvent{ID: domain.NewID("aud_"), EnterpriseID: enterpriseID, ActorID: domain.RetentionSystemActor,
			Action: "enterprise.retention.run", TargetID: run.AuditTarget(), CreatedAt: at.UTC()})
	})
}
