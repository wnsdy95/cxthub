//go:build postgres

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// BillingCoveredPlans answers the organizations' own subscriptions that
// entitle while their enterprise's Enterprise plan covers them.
func (s *PostgresStore) BillingCoveredPlans(ctx context.Context, scope *domain.BillingSubject, now time.Time) ([]domain.BillingCoveredPlan, error) {
	query := `SELECT n.id, eo.enterprise_id FROM namespaces n
		JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id`
	var args []any
	switch {
	case scope == nil:
	case scope.Kind == domain.BillingSubjectNamespace:
		query += ` WHERE n.id=$1`
		args = append(args, scope.ID)
	case scope.Kind == domain.BillingSubjectEnterprise:
		query += ` WHERE eo.enterprise_id=$1`
		args = append(args, scope.ID)
	default:
		return nil, nil
	}
	rows, err := s.db(ctx).Query(ctx, query+` ORDER BY n.id`, args...)
	if err != nil {
		return nil, err
	}
	var spaces []billingSpaceRow
	for rows.Next() {
		var r billingSpaceRow
		if err := rows.Scan(&r.namespace, &r.enterprise); err != nil {
			rows.Close()
			return nil, err
		}
		spaces = append(spaces, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(spaces) == 0 {
		return nil, err
	}
	subs, err := s.billingEntitlingSubscriptions(ctx, now)
	if err != nil {
		return nil, err
	}
	var out []domain.BillingCoveredPlan
	for _, space := range spaces {
		enterprise := domain.BestEntitlement(subs[domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: space.enterprise}], now)
		if enterprise.Tier != domain.BillingTierEnterprise {
			continue
		}
		for _, sub := range subs[domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: space.namespace}] {
			if sub.Entitles(now) && sub.Tier != domain.BillingTierEnterprise {
				out = append(out, domain.BillingCoveredPlan{Subscription: sub, EnterpriseID: space.enterprise})
			}
		}
	}
	return out, nil
}

const billingRefundColumns = `provider,subscription_id,subject_kind,subject_id,enterprise_id,ended_at,state,coalesce(capture_id,''),coalesce(currency,''),coalesce(paid_cents,0),coalesce(refund_cents,0),coalesce(refund_id,''),period_start,period_end,attempts,coalesce(last_error,''),created_at,updated_at`

func scanCoverageRefund(row pgx.Row) (domain.BillingCoverageRefund, error) {
	var r domain.BillingCoverageRefund
	var kind, state string
	err := row.Scan(&r.Provider, &r.SubscriptionID, &kind, &r.Subject.ID, &r.EnterpriseID, &r.EndedAt, &state, &r.CaptureID, &r.Currency, &r.PaidCents, &r.RefundCents,
		&r.RefundID, &r.PeriodStart, &r.PeriodEnd, &r.Attempts, &r.LastError, &r.CreatedAt, &r.UpdatedAt)
	r.Subject.Kind, r.State = domain.BillingSubjectKind(kind), domain.BillingRefundState(state)
	return r, err
}

// EndBillingSubscription ends a subscription and records its refund in one
// transaction (the caller's, when there is one).
func (s *PostgresStore) EndBillingSubscription(ctx context.Context, r domain.BillingCoverageRefund) (bool, error) {
	if r.Subject.Kind != domain.BillingSubjectNamespace || r.EnterpriseID == "" || r.EndedAt.IsZero() ||
		(r.State != domain.BillingRefundPending && r.State != domain.BillingRefundNone) {
		return false, domain.ErrValidation
	}
	ended := false
	err := s.WithinBilling(ctx, func(ctx context.Context) error {
		tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_subscriptions SET ended_at=$3, updated_at=$3
			WHERE provider=$1 AND subscription_id=$2 AND subject_kind=$4 AND subject_id=$5 AND ended_at IS NULL`,
			r.Provider, r.SubscriptionID, r.EndedAt, string(r.Subject.Kind), r.Subject.ID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		ended = true
		_, err = s.db(ctx).Exec(ctx, `INSERT INTO billing_coverage_refunds(provider,subscription_id,subject_kind,subject_id,enterprise_id,ended_at,state,created_at,updated_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$6,$6) ON CONFLICT DO NOTHING`,
			r.Provider, r.SubscriptionID, string(r.Subject.Kind), r.Subject.ID, r.EnterpriseID, r.EndedAt, string(r.State))
		return mapPGConstraint(err)
	})
	return ended, err
}

func (s *PostgresStore) PendingCoverageRefunds(ctx context.Context, limit int) ([]domain.BillingCoverageRefund, error) {
	// Each refund answered is claimed for five minutes: another process's
	// pass does not settle it at the same time.
	rows, err := s.db(ctx).Query(ctx, `UPDATE billing_coverage_refunds SET claimed_until=clock_timestamp()+interval '5 minutes'
		WHERE (provider, subscription_id) IN (SELECT provider, subscription_id FROM billing_coverage_refunds
		  WHERE state='pending' AND (claimed_until IS NULL OR claimed_until<=clock_timestamp())
		  ORDER BY updated_at, subscription_id LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING `+billingRefundColumns, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.BillingCoverageRefund
	for rows.Next() {
		r, err := scanCoverageRefund(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveCoverageRefund records how a pending refund was settled, or another
// attempt at it; a settled refund does not change.
func (s *PostgresStore) SaveCoverageRefund(ctx context.Context, r domain.BillingCoverageRefund) error {
	switch r.State {
	case domain.BillingRefundPending, domain.BillingRefundNone, domain.BillingRefundManual:
	case domain.BillingRefundRefunded:
		if r.RefundID == "" || r.RefundCents <= 0 {
			return domain.ErrValidation
		}
	default:
		return domain.ErrValidation
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE billing_coverage_refunds SET state=$3, capture_id=NULLIF($4,''), currency=NULLIF($5,''), paid_cents=$6, refund_cents=$7,
		refund_id=NULLIF($8,''), period_start=$9, period_end=$10, attempts=$11, last_error=NULLIF($12,''), updated_at=$13
		WHERE provider=$1 AND subscription_id=$2 AND state='pending'`,
		r.Provider, r.SubscriptionID, string(r.State), r.CaptureID, r.Currency, r.PaidCents, r.RefundCents, r.RefundID, r.PeriodStart, r.PeriodEnd, r.Attempts, r.LastError, r.UpdatedAt)
	if err != nil {
		return mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (s *PostgresStore) LatestCoverageRefund(ctx context.Context, subject domain.BillingSubject) (domain.BillingCoverageRefund, error) {
	r, err := scanCoverageRefund(s.db(ctx).QueryRow(ctx, `SELECT `+billingRefundColumns+` FROM billing_coverage_refunds
		WHERE subject_kind=$1 AND subject_id=$2 ORDER BY created_at DESC, subscription_id LIMIT 1`, string(subject.Kind), subject.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, domain.ErrNotFound
	}
	return r, err
}
