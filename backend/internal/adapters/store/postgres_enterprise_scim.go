//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.EnterpriseSCIMStore = (*PostgresStore)(nil)

const scimTokenColumns = `id, enterprise_id, token_hash, name, created_by, created_at, last_used_at, revoked_at, coalesce(revoked_by, '')`

func scanSCIMToken(row pgx.Row) (domain.SCIMToken, error) {
	var t domain.SCIMToken
	err := row.Scan(&t.ID, &t.EnterpriseID, &t.Hash, &t.Name, &t.CreatedBy, &t.CreatedAt, &t.LastUsedAt, &t.RevokedAt, &t.RevokedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, domain.ErrNotFound
	}
	return t, err
}

func (s *PostgresStore) CreateSCIMToken(ctx context.Context, t domain.SCIMToken) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	if domain.ValidateSCIMTokenID(t.ID) != nil || domain.ValidateEnterpriseID(t.EnterpriseID) != nil || t.Hash == "" || t.Name == "" || t.CreatedBy == "" || t.CreatedAt.IsZero() {
		return domain.ErrValidation
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO enterprise_scim_tokens (id, enterprise_id, token_hash, name, created_by, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		t.ID, t.EnterpriseID, t.Hash, t.Name, t.CreatedBy, t.CreatedAt)
	return mapPGConstraint(err)
}

func (s *PostgresStore) ListSCIMTokens(ctx context.Context, enterpriseID string) ([]domain.SCIMToken, error) {
	if domain.ValidateEnterpriseID(enterpriseID) != nil {
		return nil, domain.ErrValidation
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT `+scimTokenColumns+` FROM enterprise_scim_tokens WHERE enterprise_id=$1 ORDER BY created_at, id`, enterpriseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SCIMToken
	for rows.Next() {
		t, err := scanSCIMToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PostgresStore) SCIMTokenByHash(ctx context.Context, hash string) (domain.SCIMToken, error) {
	return scanSCIMToken(s.db(ctx).QueryRow(ctx, `SELECT `+scimTokenColumns+` FROM enterprise_scim_tokens WHERE token_hash=$1`, hash))
}

func (s *PostgresStore) RevokeSCIMToken(ctx context.Context, enterpriseID, id, by string, at time.Time) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE enterprise_scim_tokens SET revoked_at=$3, revoked_by=$4 WHERE enterprise_id=$1 AND id=$2 AND revoked_at IS NULL`, enterpriseID, id, at, by)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *PostgresStore) TouchSCIMToken(ctx context.Context, id string, at time.Time) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE enterprise_scim_tokens SET last_used_at=$2
		WHERE id=$1 AND revoked_at IS NULL AND (last_used_at IS NULL OR last_used_at < $2::timestamptz - interval '1 minute')`, id, at)
	return err
}

const scimUserColumns = `id, enterprise_id, external_id, user_name, active, record, version, coalesce(linked_user_id, ''), linked_at, deprovisioned_at, created_at, updated_at`

func scanSCIMUser(row pgx.Row) (domain.SCIMUser, error) {
	var u domain.SCIMUser
	var record []byte
	err := row.Scan(&u.ID, &u.EnterpriseID, &u.ExternalID, &u.UserName, &u.Active, &record, &u.Version, &u.LinkedUserID, &u.LinkedAt, &u.DeprovisionedAt, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, domain.ErrNotFound
	}
	if err != nil {
		return u, err
	}
	if err := json.Unmarshal(record, &u.Profile); err != nil {
		return u, domain.ErrIntegrity
	}
	return u, nil
}

func (s *PostgresStore) ListSCIMUsers(ctx context.Context, enterpriseID string, filter domain.SCIMFilter, offset, limit int) ([]domain.SCIMUser, int, error) {
	if domain.ValidateEnterpriseID(enterpriseID) != nil || offset < 0 || limit < 0 || limit > 1000 {
		return nil, 0, domain.ErrValidation
	}
	where, args := `enterprise_id=$1`, []any{enterpriseID}
	switch filter.Attribute {
	case "":
	case "username":
		where, args = where+` AND user_name_key=lower($2)`, append(args, filter.Value)
	case "externalid":
		where, args = where+` AND external_id=$2`, append(args, filter.Value)
	case "id":
		where, args = where+` AND id=$2`, append(args, filter.Value)
	default:
		return nil, 0, domain.ErrValidation
	}
	var total int
	if err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM enterprise_scim_users WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	out := []domain.SCIMUser{}
	if limit == 0 {
		return out, total, nil
	}
	n := len(args)
	rows, err := s.db(ctx).Query(ctx, `SELECT `+scimUserColumns+` FROM enterprise_scim_users WHERE `+where+` ORDER BY created_at, id OFFSET $`+strconv.Itoa(n+1)+` LIMIT $`+strconv.Itoa(n+2), append(args, offset, limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		u, err := scanSCIMUser(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, u)
	}
	return out, total, rows.Err()
}

func (s *PostgresStore) GetSCIMUser(ctx context.Context, enterpriseID, id string) (domain.SCIMUser, error) {
	if domain.ValidateSCIMUserID(id) != nil {
		return domain.SCIMUser{}, domain.ErrNotFound
	}
	return scanSCIMUser(s.db(ctx).QueryRow(ctx, `SELECT `+scimUserColumns+` FROM enterprise_scim_users WHERE enterprise_id=$1 AND id=$2`, enterpriseID, id))
}

func (s *PostgresStore) SCIMUserByExternalID(ctx context.Context, enterpriseID, externalID string) (domain.SCIMUser, error) {
	return scanSCIMUser(s.db(ctx).QueryRow(ctx, `SELECT `+scimUserColumns+` FROM enterprise_scim_users WHERE enterprise_id=$1 AND external_id=$2`, enterpriseID, externalID))
}

func (s *PostgresStore) SCIMUserByLinkedUser(ctx context.Context, enterpriseID, userID string) (domain.SCIMUser, error) {
	return scanSCIMUser(s.db(ctx).QueryRow(ctx, `SELECT `+scimUserColumns+` FROM enterprise_scim_users WHERE enterprise_id=$1 AND linked_user_id=$2`, enterpriseID, userID))
}

func (s *PostgresStore) HasPendingSCIMUsers(ctx context.Context, enterpriseID string) (bool, error) {
	var pending bool
	err := s.db(ctx).QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM enterprise_scim_users WHERE enterprise_id=$1 AND active AND linked_user_id IS NULL)`, enterpriseID).Scan(&pending)
	return pending, err
}

func (s *PostgresStore) PutSCIMUser(ctx context.Context, u domain.SCIMUser) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	if domain.ValidateSCIMUserID(u.ID) != nil || domain.ValidateEnterpriseID(u.EnterpriseID) != nil || u.Version < 1 || u.CreatedAt.IsZero() || u.UpdatedAt.IsZero() ||
		(u.LinkedUserID == "") != (u.LinkedAt == nil) {
		return domain.ErrValidation
	}
	if err := u.Validate(); err != nil {
		return err
	}
	record, err := json.Marshal(u.Profile)
	if err != nil {
		return err
	}
	var linked any
	if u.LinkedUserID != "" {
		linked = u.LinkedUserID
	}
	if u.Version == 1 {
		_, err = s.db(ctx).Exec(ctx, `INSERT INTO enterprise_scim_users (id, enterprise_id, external_id, user_name, user_name_key, active, record, version, linked_user_id, linked_at, deprovisioned_at, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 1, $8, $9, $10, $11, $12)`,
			u.ID, u.EnterpriseID, u.ExternalID, u.UserName, u.UserNameKey(), u.Active, record, linked, u.LinkedAt, u.DeprovisionedAt, u.CreatedAt, u.UpdatedAt)
		return mapPGConstraint(err)
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE enterprise_scim_users SET external_id=$3, user_name=$4, user_name_key=$5, active=$6, record=$7, version=$8,
			linked_user_id=$9, linked_at=$10, deprovisioned_at=$11, updated_at=$12
		WHERE enterprise_id=$1 AND id=$2 AND version=$8-1`,
		u.EnterpriseID, u.ID, u.ExternalID, u.UserName, u.UserNameKey(), u.Active, record, u.Version, linked, u.LinkedAt, u.DeprovisionedAt, u.UpdatedAt)
	if err != nil {
		return mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (s *PostgresStore) DeleteSCIMUser(ctx context.Context, enterpriseID, id string) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM enterprise_scim_users WHERE enterprise_id=$1 AND id=$2`, enterpriseID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *PostgresStore) FederationIdentitiesBySubject(ctx context.Context, enterpriseID, subject string) ([]domain.FederationIdentity, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT record FROM enterprise_federation_identities WHERE enterprise_id=$1 AND subject=$2 ORDER BY protocol`, enterpriseID, subject)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.FederationIdentity
	for rows.Next() {
		var d domain.FederationIdentity
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		if d.EnterpriseID != enterpriseID || d.Subject != subject {
			return nil, domain.ErrIntegrity
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SCIMRightsMissing checks the rights that SCIM provisioning and every OIDC
// or SAML verification (which reads the provisioned identities) need.
func (s *PostgresStore) SCIMRightsMissing(ctx context.Context) ([]string, error) {
	var missing []string
	for _, right := range []struct{ table, privilege string }{
		{"enterprise_scim_tokens", "SELECT"}, {"enterprise_scim_tokens", "INSERT"}, {"enterprise_scim_tokens", "UPDATE"},
		{"enterprise_scim_users", "SELECT"}, {"enterprise_scim_users", "INSERT"}, {"enterprise_scim_users", "UPDATE"}, {"enterprise_scim_users", "DELETE"},
	} {
		held, err := s.holdsTablePrivilege(ctx, right.table, right.privilege)
		if err != nil {
			return nil, err
		}
		if !held {
			missing = append(missing, right.privilege+" on "+right.table)
		}
	}
	return missing, nil
}

// holdsTablePrivilege says whether the store's account holds a privilege on a
// table; on a table that does not exist it holds none.
func (s *PostgresStore) holdsTablePrivilege(ctx context.Context, table, privilege string) (bool, error) {
	var held bool
	err := s.db(ctx).QueryRow(ctx, `SELECT has_table_privilege(current_user, $1, $2)`, "public."+table, privilege).Scan(&held)
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) && pgErr.SQLState() == "42P01" {
		return false, nil
	}
	return held, err
}
