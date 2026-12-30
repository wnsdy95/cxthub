//go:build postgres

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.UserPreferencesStore = (*PostgresStore)(nil)

func (storage *PostgresStore) UpdateUserPreferences(ctx context.Context, userID string, patch domain.UserPreferencesPatch) (domain.User, error) {
	if err := domain.ValidateExternalID(userID); err != nil {
		return domain.User{}, err
	}
	if prior, ok := ctx.Value(repositoryTxKey{}).(*repositoryTx); ok {
		if prior.owner != storage || prior.readOnly || prior.repo != "" || prior.repository != "" || (!prior.identity && prior.profileUser != userID) {
			return domain.User{}, domain.ErrConflict
		}
		return storage.updateUserPreferences(ctx, userID, patch)
	}
	transaction, err := storage.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.User{}, err
	}
	defer rollbackPG(transaction)
	if _, err := transaction.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('cxt-identity-access',0))`); err != nil {
		return domain.User{}, err
	}
	bound := context.WithValue(ctx, repositoryTxKey{}, &repositoryTx{Tx: transaction, owner: storage, profileUser: userID})
	updated, err := storage.updateUserPreferences(bound, userID, patch)
	if err != nil {
		return domain.User{}, err
	}
	if err := mapPGConstraint(transaction.Commit(ctx)); err != nil {
		return domain.User{}, err
	}
	return updated, nil
}

func (storage *PostgresStore) updateUserPreferences(ctx context.Context, userID string, patch domain.UserPreferencesPatch) (domain.User, error) {
	var user domain.User
	err := storage.db(ctx).QueryRow(ctx, `SELECT `+pgUserColumns+` FROM users WHERE id=$1 FOR NO KEY UPDATE`, userID).
		Scan(pgUserFields(&user)...)
	if err != nil {
		return domain.User{}, mapNoRows(err)
	}
	if user.ID != userID {
		return domain.User{}, domain.ErrNotFound
	}
	if err := domain.ValidateUserRecord(user); err != nil {
		return domain.User{}, storedIdentityIntegrity(err)
	}
	updated, err := domain.ApplyUserPreferences(user, patch)
	if err != nil {
		return domain.User{}, err
	}
	result, err := storage.db(ctx).Exec(ctx, `UPDATE users SET nickname=$2, avatar=$3, locale=$4, show_token_activity=$5, show_computer_name=$6 WHERE id=$1`,
		userID, updated.Nickname, updated.Avatar, updated.Locale, updated.TokenActivityShown(), updated.ComputerNameShown())
	if err != nil {
		return domain.User{}, mapPGConstraint(err)
	}
	if result.RowsAffected() != 1 {
		return domain.User{}, domain.ErrNotFound
	}
	if patch.MarketingConsent != nil {
		if err := storage.SaveMarketingConsent(ctx, userID, *patch.MarketingConsent, time.Now().UTC()); err != nil {
			return domain.User{}, err
		}
	}
	return updated, nil
}
