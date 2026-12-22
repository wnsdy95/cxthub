//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.EmailOutcomeStore = (*PostgresStore)(nil)
var _ outbound.NoticeEmailStore = (*PostgresStore)(nil)

// PutEmailOutcome keeps the newer event. Of two at the same time the one that
// says more than "delivered" stays.
func (s *PostgresStore) PutEmailOutcome(ctx context.Context, o domain.EmailOutcome) error {
	if err := domain.ValidateEmailOutcome(o); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO email_outcomes(provider_id,outcome,occurred_at,received_at) VALUES($1,$2,$3,clock_timestamp())
		ON CONFLICT(provider_id) DO UPDATE SET outcome=EXCLUDED.outcome, occurred_at=EXCLUDED.occurred_at, received_at=EXCLUDED.received_at
		WHERE EXCLUDED.occurred_at>email_outcomes.occurred_at OR (EXCLUDED.occurred_at=email_outcomes.occurred_at AND email_outcomes.outcome='delivered')`,
		o.ProviderID, string(o.Outcome), o.At.UTC())
	return mapPGConstraint(err)
}

func (s *PostgresStore) EmailOutcome(ctx context.Context, providerID string) (domain.EmailOutcomeKind, error) {
	var outcome domain.EmailOutcomeKind
	err := s.db(ctx).QueryRow(ctx, `SELECT outcome FROM email_outcomes WHERE provider_id=$1`, providerID).Scan(&outcome)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return outcome, err
}

func (s *PostgresStore) PruneEmails(ctx context.Context, outcomes, notices time.Time) error {
	if _, err := s.db(ctx).Exec(ctx, `DELETE FROM email_outcomes o WHERE received_at<$1 AND NOT EXISTS (SELECT 1 FROM deletion_emails e WHERE e.provider_id=o.provider_id)`, outcomes.UTC()); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM notice_emails WHERE state IN ('accepted','attention') AND next_attempt<$1`, notices.UTC())
	return err
}

func (s *PostgresStore) QueueNoticeEmail(ctx context.Context, e domain.NoticeEmail) error {
	if err := domain.ValidateNoticeEmail(e); err != nil {
		return err
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `INSERT INTO notice_emails(id,state,next_attempt,record) VALUES($1,$2,$3,$4) ON CONFLICT(id) DO NOTHING`, e.ID, e.State, e.NextAttempt, raw)
	return mapPGConstraint(err)
}

func (s *PostgresStore) ClaimNoticeEmail(ctx context.Context, claim outbound.EmailClaim) (domain.NoticeEmail, error) {
	var e domain.NoticeEmail
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var raw []byte
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT record,clock_timestamp() FROM notice_emails WHERE state IN ('queued','retrying','sending') AND next_attempt<=clock_timestamp()
			ORDER BY next_attempt,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&raw, &now); err != nil {
			return mapNoRows(err)
		}
		if json.Unmarshal(raw, &e) != nil || domain.ValidateNoticeEmail(e) != nil {
			return domain.ErrIntegrity
		}
		claim(&e.EmailDelivery, now)
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE notice_emails SET state=$2,next_attempt=$3,record=$4 WHERE id=$1`, e.ID, e.State, e.NextAttempt, raw)
		return err
	})
	return e, err
}

func (s *PostgresStore) FinishNoticeEmail(ctx context.Context, e domain.NoticeEmail, attempt int) error {
	if err := domain.ValidateNoticeEmail(e); err != nil {
		return err
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `UPDATE notice_emails SET state=$2,next_attempt=$3,record=$4 WHERE id=$1 AND state='sending' AND (record->>'attempts')::int=$5`,
		e.ID, e.State, e.NextAttempt, raw, attempt)
	return mapPGConstraint(err)
}

// EmailRightsMissing checks the rights the script of 0209 gives the API.
func (s *PostgresStore) EmailRightsMissing(ctx context.Context) ([]string, error) {
	var missing []string
	for _, table := range []string{"email_outcomes", "notice_emails"} {
		for _, privilege := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
			held, err := s.holdsTablePrivilege(ctx, table, privilege)
			if err != nil {
				return nil, err
			}
			if !held {
				missing = append(missing, privilege+" on "+table)
			}
		}
	}
	return missing, nil
}
