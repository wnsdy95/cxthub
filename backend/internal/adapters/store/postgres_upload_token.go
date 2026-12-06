//go:build postgres

package store

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.UploadTokenStore = (*PostgresStore)(nil)

const uploadTokenColumns = `id,user_id,name,token_hash,hint,created_at,last_used_at,last_machine,revoked_at`

func scanUploadToken(row interface{ Scan(...any) error }) (domain.UploadToken, error) {
	var token domain.UploadToken
	if err := row.Scan(&token.ID, &token.UserID, &token.Name, &token.Hash, &token.Hint, &token.CreatedAt, &token.LastUsedAt, &token.LastMachine, &token.RevokedAt); err != nil {
		return domain.UploadToken{}, err
	}
	if domain.ValidateUploadToken(token) != nil {
		return domain.UploadToken{}, domain.ErrIntegrity
	}
	return token, nil
}

// CreateUploadToken counts the account's live tokens and inserts the new one
// under a transaction-scoped advisory lock on the account, so two creates at
// once cannot both see room for one more.
func (s *PostgresStore) CreateUploadToken(ctx context.Context, token domain.UploadToken, limit int) error {
	if err := domain.ValidateUploadToken(token); err != nil {
		return err
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackPG(tx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('cxt-upload-tokens:' || $1, 0))`, token.UserID); err != nil {
		return err
	}
	var live int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM upload_tokens WHERE user_id=$1 AND revoked_at IS NULL`, token.UserID).Scan(&live); err != nil {
		return err
	}
	if live >= limit {
		return domain.ErrUploadTokenLimit
	}
	if _, err := tx.Exec(ctx, `INSERT INTO upload_tokens(`+uploadTokenColumns+`) VALUES($1,$2,$3,$4,$5,$6,NULL,'',NULL)`,
		token.ID, token.UserID, token.Name, token.Hash, token.Hint, token.CreatedAt); err != nil {
		return mapPGConstraint(err)
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) ListUploadTokens(ctx context.Context, userID string) ([]domain.UploadToken, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT `+uploadTokenColumns+` FROM upload_tokens WHERE user_id=$1 AND revoked_at IS NULL ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.UploadToken{}
	for rows.Next() {
		token, err := scanUploadToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, token)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetUploadTokenByHash(ctx context.Context, hash string) (domain.UploadToken, error) {
	token, err := scanUploadToken(s.db(ctx).QueryRow(ctx, `SELECT `+uploadTokenColumns+` FROM upload_tokens WHERE token_hash=$1 AND revoked_at IS NULL`, hash))
	if err != nil {
		return domain.UploadToken{}, mapNoRows(err)
	}
	return token, nil
}

func (s *PostgresStore) RevokeUploadToken(ctx context.Context, userID, id string, at time.Time) error {
	tag, err := s.db(ctx).Exec(ctx, `UPDATE upload_tokens SET revoked_at=$3 WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL`, id, userID, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *PostgresStore) TouchUploadToken(ctx context.Context, id string, at, notBefore time.Time, machine string) error {
	machine = domain.UploadTokenMachine(machine)
	_, err := s.db(ctx).Exec(ctx, `UPDATE upload_tokens SET last_used_at=$2, last_machine=CASE WHEN $4='' THEN last_machine ELSE $4 END
 WHERE id=$1 AND revoked_at IS NULL AND (last_used_at IS NULL OR last_used_at < $3)`, id, at.UTC(), notBefore.UTC(), machine)
	return err
}
