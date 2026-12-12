//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.EnterpriseIPPolicyStore = (*PostgresStore)(nil)

func scanEnterpriseIPPolicy(row pgx.Row) (domain.EnterpriseIPPolicy, error) {
	var p domain.EnterpriseIPPolicy
	var entries []byte
	err := row.Scan(&p.EnterpriseID, &p.Revision, &p.Enabled, &entries, &p.UpdatedBy, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.EnterpriseIPPolicy{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.EnterpriseIPPolicy{}, err
	}
	if err := json.Unmarshal(entries, &p.Entries); err != nil {
		return domain.EnterpriseIPPolicy{}, fmt.Errorf("%w: stored IP allowlist: %v", domain.ErrIntegrity, err)
	}
	if p.Entries == nil {
		p.Entries = []domain.IPAllowlistEntry{}
	}
	return p, nil
}

func (s *PostgresStore) GetEnterpriseIPPolicy(ctx context.Context, enterpriseID string) (domain.EnterpriseIPPolicy, error) {
	if domain.ValidateEnterpriseID(enterpriseID) != nil {
		return domain.EnterpriseIPPolicy{}, domain.ErrValidation
	}
	return scanEnterpriseIPPolicy(s.db(ctx).QueryRow(ctx, `SELECT enterprise_id, revision, enabled, entries, updated_by, updated_at
		FROM enterprise_ip_policies WHERE enterprise_id=$1`, enterpriseID))
}

func (s *PostgresStore) PutEnterpriseIPPolicy(ctx context.Context, p domain.EnterpriseIPPolicy) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	if err := domain.ValidateEnterpriseIPPolicy(p); err != nil {
		return err
	}
	entries := p.Entries
	if entries == nil {
		entries = []domain.IPAllowlistEntry{}
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `INSERT INTO enterprise_ip_policies (enterprise_id, revision, enabled, entries, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (enterprise_id) DO UPDATE SET revision=excluded.revision, enabled=excluded.enabled, entries=excluded.entries,
			updated_by=excluded.updated_by, updated_at=excluded.updated_at`,
		p.EnterpriseID, p.Revision, p.Enabled, raw, p.UpdatedBy, p.UpdatedAt.UTC())
	return mapPGConstraint(err)
}

func (s *PostgresStore) RepositoryIPPolicy(ctx context.Context, repositoryID string) (domain.EnterpriseIPPolicy, error) {
	if repositoryID == "" {
		return domain.EnterpriseIPPolicy{}, domain.ErrNotFound
	}
	return scanEnterpriseIPPolicy(s.db(ctx).QueryRow(ctx, `SELECT p.enterprise_id, p.revision, p.enabled, p.entries, p.updated_by, p.updated_at
		FROM repositories w
		JOIN namespaces n ON n.id=w.owner_namespace_id AND n.kind='organization'
		JOIN enterprise_organizations eo ON eo.organization_id=n.organization_id
		JOIN enterprises e ON e.id=eo.enterprise_id AND e.deleted_at IS NULL
		JOIN enterprise_ip_policies p ON p.enterprise_id=e.id
		WHERE w.id=$1`, repositoryID))
}

func (s *PostgresStore) MarkEnterpriseIPDenial(ctx context.Context, enterpriseID, actor, address string, at time.Time, window time.Duration) (bool, error) {
	if domain.ValidateEnterpriseID(enterpriseID) != nil || actor == "" || len(actor) > 256 || address == "" || len(address) > 64 || window <= 0 {
		return false, domain.ErrValidation
	}
	at = at.UTC()
	var marked int
	err := s.db(ctx).QueryRow(ctx, `WITH expired AS (
			DELETE FROM enterprise_ip_denials WHERE enterprise_id=$1 AND recorded_at < $4::timestamptz - interval '1 day'
		), mark AS (
			INSERT INTO enterprise_ip_denials (enterprise_id, actor_id, address, recorded_at) VALUES ($1, $2, $3, $4::timestamptz)
			ON CONFLICT (enterprise_id, actor_id, address) DO UPDATE SET recorded_at=excluded.recorded_at
			WHERE enterprise_ip_denials.recorded_at <= excluded.recorded_at - $5::bigint * interval '1 microsecond'
			RETURNING 1
		)
		SELECT count(*) FROM mark`, enterpriseID, actor, address, at, window.Microseconds()).Scan(&marked)
	return marked == 1, err
}

func (s *PostgresStore) EnterpriseIPPolicyRightsMissing(ctx context.Context, write bool) ([]string, error) {
	rights := []struct{ table, privilege string }{{"enterprise_ip_policies", "SELECT"}}
	if write {
		rights = append(rights, struct{ table, privilege string }{"enterprise_ip_policies", "INSERT"}, struct{ table, privilege string }{"enterprise_ip_policies", "UPDATE"},
			struct{ table, privilege string }{"enterprise_ip_denials", "SELECT"}, struct{ table, privilege string }{"enterprise_ip_denials", "INSERT"},
			struct{ table, privilege string }{"enterprise_ip_denials", "UPDATE"}, struct{ table, privilege string }{"enterprise_ip_denials", "DELETE"})
	}
	var missing []string
	for _, right := range rights {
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
