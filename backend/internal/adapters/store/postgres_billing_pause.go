//go:build postgres

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const billingPauseColumns = `id,provider,subscription_id,deletion_id,kind,name,state,renews,restored_at,forced,period_end,ended_at,next_attempt,leased_until,alerted_at,attempts,last_error,version,created_at,updated_at`

func scanBillingPause(row pgx.CollectableRow) (domain.BillingPause, error) {
	var p domain.BillingPause
	err := row.Scan(&p.ID, &p.Provider, &p.SubscriptionID, &p.DeletionID, &p.Kind, &p.Name, &p.State, &p.Renews, &p.RestoredAt, &p.Forced, &p.PeriodEnd, &p.EndedAt,
		&p.NextAttempt, &p.LeasedUntil, &p.AlertedAt, &p.Attempts, &p.LastError, &p.Version, &p.CreatedAt, &p.UpdatedAt)
	for _, at := range []*time.Time{p.RestoredAt, p.PeriodEnd, p.EndedAt, p.NextAttempt, p.LeasedUntil, p.AlertedAt, &p.CreatedAt, &p.UpdatedAt} {
		if at != nil {
			*at = at.UTC()
		}
	}
	return p, err
}

func (s *PostgresStore) billingPause(ctx context.Context, query string, args ...any) (domain.BillingPause, error) {
	rows, err := s.db(ctx).Query(ctx, query, args...)
	if err != nil {
		return domain.BillingPause{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, scanBillingPause)
	return p, mapNoRows(err)
}

func (s *PostgresStore) AddBillingPause(ctx context.Context, p domain.BillingPause) error {
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO billing_pauses(`+billingPauseColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,1,$18,$18)`,
		p.ID, p.Provider, p.SubscriptionID, p.DeletionID, string(p.Kind), p.Name, string(p.State), p.Renews, p.RestoredAt, p.Forced, p.PeriodEnd, p.EndedAt,
		p.NextAttempt, p.LeasedUntil, p.AlertedAt, p.Attempts, p.LastError, p.CreatedAt)
	return mapPGConstraint(err)
}

func (s *PostgresStore) ChangeBillingPause(ctx context.Context, p domain.BillingPause) error {
	if p.State == domain.BillingPauseDone {
		// Nothing is left to do, and nothing names what it was for.
		p.Name, p.NextAttempt, p.LeasedUntil = "", nil, nil
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_pauses SET deletion_id=$3, kind=$4, name=$5, state=$6, renews=$7, restored_at=$8, forced=$9, period_end=$10, ended_at=$11,
			next_attempt=$12, leased_until=$13, alerted_at=$14, attempts=$15, last_error=$16, updated_at=$17, version=version+1
		WHERE id=$1 AND version=$2`,
		p.ID, p.Version, p.DeletionID, string(p.Kind), p.Name, string(p.State), p.Renews, p.RestoredAt, p.Forced, p.PeriodEnd, p.EndedAt,
		p.NextAttempt, p.LeasedUntil, p.AlertedAt, p.Attempts, p.LastError, p.UpdatedAt)
	if err == nil && tag.RowsAffected() != 1 {
		return domain.ErrBillingPauseMoved
	}
	return mapPGConstraint(err)
}

func (s *PostgresStore) OpenBillingPause(ctx context.Context, provider, subscriptionID string) (domain.BillingPause, error) {
	return s.billingPause(ctx, `SELECT `+billingPauseColumns+` FROM billing_pauses WHERE provider=$1 AND subscription_id=$2 AND state<>'done'`, provider, subscriptionID)
}

func (s *PostgresStore) ListBillingPauses(ctx context.Context, deletionID string) ([]domain.BillingPause, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT `+billingPauseColumns+` FROM billing_pauses WHERE CASE WHEN $1='' THEN state<>'done' ELSE deletion_id=$1 END ORDER BY created_at, id`, deletionID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanBillingPause)
}

func (s *PostgresStore) PausedPlansOf(ctx context.Context, account string) ([]domain.BillingPause, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT `+billingPauseColumns+` FROM billing_pauses WHERE state='paused' AND provider=$1
		AND subscription_id IN (SELECT subscription_id FROM billing_subscriptions WHERE provider=$1 AND created_by=$2) ORDER BY created_at, id`, domain.BillingProviderPayPal, account)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanBillingPause)
}

func (s *PostgresStore) ClaimBillingPause(ctx context.Context, now, lease time.Time) (domain.BillingPause, error) {
	return s.billingPause(ctx, `UPDATE billing_pauses SET leased_until=$2, attempts=attempts+1, version=version+1, updated_at=$1
		WHERE id=(SELECT id FROM billing_pauses WHERE state<>'done' AND next_attempt<=$1 AND (leased_until IS NULL OR leased_until<=$1)
			ORDER BY next_attempt, id LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING `+billingPauseColumns, now, lease)
}

func (s *PostgresStore) WakeBillingPause(ctx context.Context, id string, now time.Time) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE billing_pauses SET next_attempt=$2 WHERE id=$1 AND state<>'done' AND (next_attempt IS NULL OR next_attempt>$2)`, id, now)
	return err
}

func (s *PostgresStore) ReopenBillingSubscription(ctx context.Context, p domain.BillingPause, status domain.BillingStatus, now time.Time) (bool, error) {
	tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_subscriptions SET ended_at=NULL, status=$4, updated_at=$5 WHERE provider=$1 AND subscription_id=$2 AND ended_at=$3`,
		p.Provider, p.SubscriptionID, p.EndedAt, string(status), now)
	return tag.RowsAffected() == 1, mapPGConstraint(err)
}

// BillingPauseRightsMissing checks the rights the script of 0211 gives the
// API.
func (s *PostgresStore) BillingPauseRightsMissing(ctx context.Context) ([]string, error) {
	return s.tableRightsMissing(ctx, "public.", []tableRight{
		{"billing_pauses", "SELECT"}, {"billing_pauses", "INSERT"}, {"billing_pauses", "UPDATE"},
	})
}
