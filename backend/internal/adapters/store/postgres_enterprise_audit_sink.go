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

const enterpriseAuditSinkColumns = `enterprise_id, revision, origin, url_hint, sealed_url, header_name, sealed_header, sealed_secret, sealed_previous_secret, previous_secret_until,
	failures, failing_since, next_attempt, batch_limit, rejections, refused_event, suspended_at, lease_id, lease_until,
	last_attempt_at, coalesce(last_status, 0), last_error, last_delivered_at, created_by, created_at, updated_at`

func scanEnterpriseAuditSink(row pgx.Row) (domain.EnterpriseAuditSink, error) {
	var s domain.EnterpriseAuditSink
	err := row.Scan(&s.EnterpriseID, &s.Revision, &s.Origin, &s.URLHint, &s.SealedURL, &s.HeaderName, &s.SealedHeader, &s.SealedSecret, &s.SealedPreviousSecret, &s.PreviousSecretUntil,
		&s.Failures, &s.FailingSince, &s.NextAttempt, &s.BatchLimit, &s.Rejections, &s.RefusedEvent, &s.SuspendedAt, &s.LeaseID, &s.LeaseUntil,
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
	if domain.ValidateEnterpriseID(sink.EnterpriseID) != nil || domain.ValidateAuditSinkRevision(sink.Revision) != nil || !strings.HasPrefix(sink.Origin, "https://") ||
		sink.SealedURL == "" || sink.SealedSecret == "" || (sink.HeaderName == "") != (sink.SealedHeader == "") ||
		(sink.SealedPreviousSecret == "") != (sink.PreviousSecretUntil == nil) || strings.TrimSpace(sink.CreatedBy) == "" || sink.CreatedAt.IsZero() || sink.UpdatedAt.IsZero() {
		return domain.ErrValidation
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO enterprise_audit_sinks (enterprise_id, revision, origin, url_hint, sealed_url, header_name, sealed_header, sealed_secret,
			sealed_previous_secret, previous_secret_until, next_attempt, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $11)
		ON CONFLICT (enterprise_id) DO UPDATE SET revision=excluded.revision, origin=excluded.origin, url_hint=excluded.url_hint, sealed_url=excluded.sealed_url,
			header_name=excluded.header_name, sealed_header=excluded.sealed_header, sealed_secret=excluded.sealed_secret,
			sealed_previous_secret=excluded.sealed_previous_secret, previous_secret_until=excluded.previous_secret_until,
			failures=0, failing_since=NULL, next_attempt=excluded.next_attempt, batch_limit=100, rejections=0, refused_event='', suspended_at=NULL,
			lease_id='', lease_until=NULL, last_error='', updated_at=excluded.updated_at`,
		sink.EnterpriseID, sink.Revision, sink.Origin, sink.URLHint, sink.SealedURL, sink.HeaderName, sink.SealedHeader, sink.SealedSecret,
		sink.SealedPreviousSecret, sink.PreviousSecretUntil, sink.UpdatedAt, sink.CreatedBy, sink.CreatedAt)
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

func (s *PostgresStore) EnterpriseAuditPending(ctx context.Context, enterpriseID string, limit int) (int, error) {
	var n int
	err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM enterprise_audit_outbox WHERE enterprise_id=$1 LIMIT $2) pending`, enterpriseID, limit).Scan(&n)
	return n, err
}

func (s *PostgresStore) ClaimEnterpriseAuditDelivery(ctx context.Context, now time.Time, lease time.Duration) (domain.EnterpriseAuditDelivery, error) {
	if lease <= 0 {
		return domain.EnterpriseAuditDelivery{}, domain.ErrValidation
	}
	leaseID := domain.NewID("lease_")
	// FOR NO KEY UPDATE takes no lock that conflicts with the key-share lock
	// an outbox insert takes on its sink.
	sink, err := scanEnterpriseAuditSink(s.db(ctx).QueryRow(ctx, `UPDATE enterprise_audit_sinks SET lease_id=$2, lease_until=$3, last_attempt_at=$1
		WHERE enterprise_id = (
			SELECT k.enterprise_id FROM enterprise_audit_sinks k
			WHERE k.suspended_at IS NULL AND k.next_attempt <= $1 AND (k.lease_until IS NULL OR k.lease_until < $1)
			  AND EXISTS (SELECT 1 FROM enterprise_audit_outbox o WHERE o.enterprise_id = k.enterprise_id)
			ORDER BY k.next_attempt, k.enterprise_id LIMIT 1 FOR NO KEY UPDATE SKIP LOCKED)
		RETURNING `+enterpriseAuditSinkColumns, now, leaseID, now.Add(lease)))
	if err != nil {
		return domain.EnterpriseAuditDelivery{}, err
	}
	out := domain.EnterpriseAuditDelivery{Sink: sink, Events: []domain.EnterpriseAuditEvent{}}
	// After an event was refused on its own too often, the event after it is
	// sent alone: the probe. Without another event, the refused one is sent
	// again.
	if sink.RefusedEvent != "" {
		if out.Events, err = s.enterpriseAuditOutbox(ctx, sink.EnterpriseID, sink.RefusedEvent, 1); err != nil {
			return domain.EnterpriseAuditDelivery{}, err
		}
		if len(out.Events) > 0 {
			out.Probing = sink.RefusedEvent
		}
	}
	if len(out.Events) == 0 {
		if out.Events, err = s.enterpriseAuditOutbox(ctx, sink.EnterpriseID, "", min(max(sink.BatchLimit, 1), domain.AuditSinkBatch)); err != nil {
			return domain.EnterpriseAuditDelivery{}, err
		}
	}
	if len(out.Events) == 0 {
		// The outbox emptied in between (the sink was removed or suspended):
		// release the lease and send nothing.
		if _, err := s.db(ctx).Exec(ctx, `UPDATE enterprise_audit_sinks SET lease_id='', lease_until=NULL WHERE enterprise_id=$1 AND lease_id=$2`, sink.EnterpriseID, leaseID); err != nil {
			return domain.EnterpriseAuditDelivery{}, err
		}
		return domain.EnterpriseAuditDelivery{}, domain.ErrNotFound
	}
	return out, nil
}

// enterpriseAuditOutbox answers the oldest events still to deliver to an
// enterprise's sink, but the one named by except.
func (s *PostgresStore) enterpriseAuditOutbox(ctx context.Context, enterpriseID, except string, limit int) ([]domain.EnterpriseAuditEvent, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT e.id, e.enterprise_id, e.actor_id, e.action, e.target_id, e.created_at
		FROM enterprise_audit_outbox o JOIN enterprise_audit_events e ON e.id = o.event_id AND e.enterprise_id = o.enterprise_id
		WHERE o.enterprise_id=$1 AND o.event_id <> $2 ORDER BY o.created_at, o.event_id LIMIT $3`, enterpriseID, except, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []domain.EnterpriseAuditEvent{}
	for rows.Next() {
		var e domain.EnterpriseAuditEvent
		if err := rows.Scan(&e.ID, &e.EnterpriseID, &e.ActorID, &e.Action, &e.TargetID, &e.CreatedAt); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *PostgresStore) FinishEnterpriseAuditDelivery(ctx context.Context, sink domain.EnterpriseAuditSink, result domain.AuditSinkResult, now time.Time) (bool, error) {
	if sink.LeaseID == "" || !domain.ValidAuditSinkError(result.Error) || result.BatchLimit < 1 || result.BatchLimit > domain.AuditSinkBatch || result.Failures < 0 || result.Rejections < 0 {
		return false, domain.ErrValidation
	}
	finished := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var delivered, status, suspended any
		if result.Error == "" {
			delivered = now
		}
		if result.Status > 0 {
			status = result.Status
		}
		if result.Suspend {
			suspended = now
		}
		tag, err := tx.Exec(ctx, `UPDATE enterprise_audit_sinks SET lease_id='', lease_until=NULL, failures=$3, failing_since=$4, next_attempt=$5, batch_limit=$6, rejections=$7,
				suspended_at=coalesce($8, suspended_at), last_status=$9, last_error=$10, last_delivered_at=coalesce($11, last_delivered_at), refused_event=$12
			WHERE enterprise_id=$1 AND lease_id=$2`,
			sink.EnterpriseID, sink.LeaseID, result.Failures, result.FailingSince, result.NextAttempt, result.BatchLimit, result.Rejections,
			suspended, status, result.Error, delivered, result.RefusedEvent)
		if err != nil || tag.RowsAffected() != 1 {
			return err
		}
		finished = true
		if result.Suspend {
			_, err = tx.Exec(ctx, `DELETE FROM enterprise_audit_outbox WHERE enterprise_id=$1`, sink.EnterpriseID)
			return err
		}
		if gone := append(append([]string{}, result.Delivered...), result.Skipped...); len(gone) > 0 {
			_, err = tx.Exec(ctx, `DELETE FROM enterprise_audit_outbox WHERE enterprise_id=$1 AND event_id = ANY($2)`, sink.EnterpriseID, gone)
		}
		return err
	})
	return finished, err
}

func (s *PostgresStore) ResetEnterpriseAuditBackoff(ctx context.Context, enterpriseID, revision string, now time.Time) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE enterprise_audit_sinks SET failures=0, failing_since=NULL, rejections=0, next_attempt=$3
		WHERE enterprise_id=$1 AND revision=$2 AND suspended_at IS NULL`, enterpriseID, revision, now)
	return err
}

// AuditSinkRightsMissing checks the rights that recording an enterprise
// audit event (which reads the sinks and queues the event) and delivering it
// need: without them every enterprise change, SSO sign-ins included, fails.
func (s *PostgresStore) AuditSinkRightsMissing(ctx context.Context) ([]string, error) {
	var missing []string
	for _, right := range []struct{ table, privilege string }{
		{"enterprise_audit_sinks", "SELECT"}, {"enterprise_audit_sinks", "INSERT"}, {"enterprise_audit_sinks", "UPDATE"}, {"enterprise_audit_sinks", "DELETE"},
		{"enterprise_audit_outbox", "SELECT"}, {"enterprise_audit_outbox", "INSERT"}, {"enterprise_audit_outbox", "UPDATE"}, {"enterprise_audit_outbox", "DELETE"},
	} {
		var held bool
		err := s.db(ctx).QueryRow(ctx, `SELECT has_table_privilege(current_user, $1, $2)`, "public."+right.table, right.privilege).Scan(&held)
		var pgErr interface{ SQLState() string }
		if errors.As(err, &pgErr) && pgErr.SQLState() == "42P01" {
			held, err = false, nil
		}
		if err != nil {
			return nil, err
		}
		if !held {
			missing = append(missing, right.privilege+" on "+right.table)
		}
	}
	return missing, nil
}
