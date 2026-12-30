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

var _ outbound.MarketingConsentStore = (*PostgresStore)(nil)

// lockAccount keeps an account from being deleted until the transaction ends,
// and refuses one that was: what its owner said goes with it, so a request that
// was on its way must not bring any back.
func (s *PostgresStore) lockAccount(ctx context.Context, account string) error {
	var user domain.User
	if err := s.db(ctx).QueryRow(ctx, `SELECT email, coalesce(username,'') FROM users WHERE id=$1 FOR NO KEY UPDATE`, account).Scan(&user.Email, &user.Username); err != nil {
		return mapNoRows(err)
	}
	if user.AccountRemoved() {
		return fmt.Errorf("%w: this account was deleted", domain.ErrUnauthorized)
	}
	return nil
}

func (s *PostgresStore) SaveMarketingConsent(ctx context.Context, account string, consented bool, now time.Time) error {
	if err := s.lockAccount(ctx, account); err != nil {
		return err
	}
	// The latest time counts, so a change is later than the one before it,
	// whichever server's clock it comes from.
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO marketing_consents (account_id, changed_at, consented, wording)
		SELECT $1, greatest($2::timestamptz, last.changed_at + interval '1 microsecond'), $3::boolean, $4::text
		  FROM (SELECT 1) one LEFT JOIN (SELECT changed_at, consented, wording FROM marketing_consents WHERE account_id=$1 ORDER BY changed_at DESC LIMIT 1) last ON true
		 WHERE (last.consented, last.wording) IS DISTINCT FROM ($3::boolean, $4::text)`, account, now, consented, domain.MarketingWording)
	return mapPGConstraint(err)
}

func (s *PostgresStore) MarketingConsent(ctx context.Context, account string) (domain.MarketingConsent, error) {
	var consent domain.MarketingConsent
	err := s.db(ctx).QueryRow(ctx, `SELECT consented, changed_at FROM marketing_consents WHERE account_id=$1 ORDER BY changed_at DESC LIMIT 1`, account).Scan(&consent.Consented, &consent.At)
	consent.At = consent.At.UTC()
	return consent, mapNoRows(err)
}

// ListMarketingMail answers the accounts that may be sent advertising by
// e-mail, by address, for the operator (cxt-admin billing-trials --mail-list):
// those whose last word is yes. Two accounts may have one address, and then
// the last word of either counts for it. Every address is a verified one: only
// a sign-in stores it, and refuses one the person did not verify.
func (s *PostgresStore) ListMarketingMail(ctx context.Context) ([]domain.MarketingMailRow, error) {
	rows, _ := s.db(ctx).Query(ctx, `SELECT id, email, name FROM (
			SELECT DISTINCT ON (lower(u.email)) u.id, u.email, u.name, c.consented
			  FROM marketing_consents c JOIN users u ON u.id=c.account_id
			 WHERE u.email<>'' ORDER BY lower(u.email), c.changed_at DESC) last
		WHERE consented ORDER BY email`)
	accounts := []string{}
	mail, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.MarketingMailRow, error) {
		var account string
		var m domain.MarketingMailRow
		err := row.Scan(&account, &m.Email, &m.Name)
		accounts = append(accounts, account)
		return m, err
	})
	if err != nil {
		return nil, err
	}
	for i, account := range accounts {
		answers, err := s.BillingTrialAnswers(ctx, account)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		mail[i].Answers = &answers
	}
	return mail, nil
}
