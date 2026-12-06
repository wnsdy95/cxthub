//go:build postgres

package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.EnterpriseAuditSinkStore = (*PostgresStore)(nil)

const enterpriseAuditSinkColumns = `enterprise_id, revision, url, header_name, sealed_header, sealed_secret, failures, next_attempt, lease_id, lease_until,
	last_attempt_at, coalesce(last_status, 0), last_error, last_delivered_at, created_by, created_at, updated_at`

func scanEnterpriseAuditSink(row pgx.Row) (domain.EnterpriseAuditSink, error) {
	var s domain.EnterpriseAuditSink
	err := row.Scan(&s.EnterpriseID, &s.Revision, &s.URL, &s.HeaderName, &s.SealedHeader, &s.SealedSecret, &s.Failures, &s.NextAttempt, &s.LeaseID, &s.LeaseUntil,
		&s.LastAttemptAt, &s.LastStatus, &s.LastError, &s.LastDeliveredAt, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, domain.ErrNotFound
	}
	return s, err
}

func (s *PostgresStore) GetEnterpriseAuditSink(ctx context.Context, enterpriseID string) (domain.EnterpriseAuditSink, error) {
	if domain.ValidateEnterpriseID(enterpriseID) != nil {
		return domain.EnterpriseAuditSink{}, domain.ErrValidation
	}
	return scanEnterpriseAuditSink(s.db(ctx).QueryRow(ctx, `SELECT `+enterpriseAuditSinkColumns+` FROM enterprise_audit_sinks WHERE enterprise_id=$1`, enterpriseID))
}

func (s *PostgresStore) PutEnterpriseAuditSink(ctx context.Context, sink domain.EnterpriseAuditSink) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	if domain.ValidateEnterpriseID(sink.EnterpriseID) != nil || domain.ValidateAuditSinkRevision(sink.Revision) != nil || domain.ValidateAuditSinkURL(sink.URL) != nil ||
		sink.SealedSecret == "" || (sink.HeaderName == "") != (sink.SealedHeader == "") || strings.TrimSpace(sink.CreatedBy) == "" || sink.CreatedAt.IsZero() || sink.UpdatedAt.IsZero() {
		return domain.ErrValidation
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO enterprise_audit_sinks (enterprise_id, revision, url, header_name, sealed_header, sealed_secret, next_attempt, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $7)
		ON CONFLICT (enterprise_id) DO UPDATE SET revision=excluded.revision, url=excluded.url, header_name=excluded.header_name, sealed_header=excluded.sealed_header,
			sealed_secret=excluded.sealed_secret, failures=0, next_attempt=excluded.next_attempt, lease_id='', lease_until=NULL, last_error='', updated_at=excluded.updated_at`,
		sink.EnterpriseID, sink.Revision, sink.URL, sink.HeaderName, sink.SealedHeader, sink.SealedSecret, sink.UpdatedAt, sink.CreatedBy, sink.CreatedAt)
	return mapPGConstraint(err)
}

func (s *PostgresStore) DeleteEnterpriseAuditSink(ctx context.Context, enterpriseID string) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM enterprise_audit_sinks WHERE enterprise_id=$1`, enterpriseID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *PostgresStore) EnterpriseAuditPending(ctx context.Context, enterpriseID string) (int, error) {
	var n int
	err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM enterprise_audit_outbox WHERE enterprise_id=$1`, enterpriseID).Scan(&n)
	return n, err
}

func (s *PostgresStore) ClaimEnterpriseAuditDelivery(ctx context.Context, now time.Time, lease time.Duration, limit int) (domain.EnterpriseAuditDelivery, error) {
	if limit < 1 || limit > domain.AuditSinkBatch || lease <= 0 {
		return domain.EnterpriseAuditDelivery{}, domain.ErrValidation
	}
	sink, err := scanEnterpriseAuditSink(s.db(ctx).QueryRow(ctx, `UPDATE enterprise_audit_sinks SET lease_id=$2, lease_until=$3, last_attempt_at=$1
		WHERE enterprise_id = (
			SELECT k.enterprise_id FROM enterprise_audit_sinks k
			WHERE k.next_attempt <= $1 AND (k.lease_until IS NULL OR k.lease_until < $1)
			  AND EXISTS (SELECT 1 FROM enterprise_audit_outbox o WHERE o.enterprise_id = k.enterprise_id)
			ORDER BY k.next_attempt, k.enterprise_id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+enterpriseAuditSinkColumns, now, domain.NewID("lease_"), now.Add(lease)))
	if err != nil {
		return domain.EnterpriseAuditDelivery{}, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT e.id, e.enterprise_id, e.actor_id, e.action, e.target_id, e.created_at
		FROM enterprise_audit_outbox o JOIN enterprise_audit_events e ON e.id = o.event_id
		WHERE o.enterprise_id=$1 ORDER BY o.created_at, o.event_id LIMIT $2`, sink.EnterpriseID, limit)
	if err != nil {
		return domain.EnterpriseAuditDelivery{}, err
	}
	defer rows.Close()
	out := domain.EnterpriseAuditDelivery{Sink: sink, Events: []domain.EnterpriseAuditEvent{}}
	for rows.Next() {
		var e domain.EnterpriseAuditEvent
		if err := rows.Scan(&e.ID, &e.EnterpriseID, &e.ActorID, &e.Action, &e.TargetID, &e.CreatedAt); err != nil {
			return domain.EnterpriseAuditDelivery{}, err
		}
		out.Events = append(out.Events, e)
	}
	return out, rows.Err()
}

func (s *PostgresStore) FinishEnterpriseAuditDelivery(ctx context.Context, sink domain.EnterpriseAuditSink, outcome domain.AuditSinkOutcome, now time.Time) (bool, error) {
	if sink.LeaseID == "" || !domain.ValidAuditSinkError(outcome.Error) || (outcome.Error == "") != (len(outcome.Delivered) > 0) {
		return false, domain.ErrValidation
	}
	finished := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		failures, next := 0, now
		var delivered any
		if outcome.Error != "" {
			failures = sink.Failures + 1
			next = now.Add(domain.AuditSinkBackoff(failures, outcome.RetryAfter))
		} else {
			delivered = now
		}
		var status any
		if outcome.Status > 0 {
			status = outcome.Status
		}
		tag, err := tx.Exec(ctx, `UPDATE enterprise_audit_sinks SET lease_id='', lease_until=NULL, failures=$3, next_attempt=$4, last_status=$5, last_error=$6,
			last_delivered_at=coalesce($7, last_delivered_at) WHERE enterprise_id=$1 AND lease_id=$2`,
			sink.EnterpriseID, sink.LeaseID, failures, next, status, outcome.Error, delivered)
		if err != nil || tag.RowsAffected() != 1 {
			return err
		}
		finished = true
		if len(outcome.Delivered) == 0 {
			return nil
		}
		_, err = tx.Exec(ctx, `DELETE FROM enterprise_audit_outbox WHERE enterprise_id=$1 AND event_id = ANY($2)`, sink.EnterpriseID, outcome.Delivered)
		return err
	})
	return finished, err
}
