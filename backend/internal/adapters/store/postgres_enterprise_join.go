//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.EnterpriseJoinStore = (*PostgresStore)(nil)
var _ outbound.NamespaceStorageReader = (*PostgresStore)(nil)
var _ outbound.StorageSizeReader = (*PostgresStore)(nil)

// RepositoryStorageBytes answers what a repository's own storage account
// counts: everything it holds.
func (s *PostgresStore) RepositoryStorageBytes(ctx context.Context, repositoryID string) (int64, error) {
	var bytes int64
	err := s.db(ctx).QueryRow(ctx, `SELECT coalesce((SELECT current_bytes FROM storage_repository_accounts WHERE repository_id=$1),0)`, repositoryID).Scan(&bytes)
	return bytes, err
}

// NamespaceStorageLimit answers what a space holds and the cap of its policy:
// what it includes, at most its maximum; 0 for measurement only, for a policy
// that meters its excess, or under a trial, whose limit makes room for what
// comes to the space.
func (s *PostgresStore) NamespaceStorageLimit(ctx context.Context, namespaceID string) (int64, int64, error) {
	var current, limit int64
	err := s.db(ctx).QueryRow(ctx, `SELECT coalesce(a.current_bytes,0),
		CASE WHEN a.plan IS NULL OR a.payg OR a.plan='pro' AND `+billingSpaceInTrial+` THEN 0 ELSE least(a.included_bytes, coalesce(a.max_bytes, a.included_bytes)) END
		FROM namespaces n LEFT JOIN storage_accounts a ON a.namespace_id=n.id WHERE n.id=$1`, namespaceID).Scan(&current, &limit)
	return current, limit, mapNoRows(err)
}

// PutEnterpriseJoinRequest inserts a request or changes a pending one. The
// update applies only while the stored request is pending, so two answers to
// one request cannot both succeed. A second pending request between an
// organization and an enterprise breaks enterprise_join_requests_one_pending.
func (s *PostgresStore) PutEnterpriseJoinRequest(ctx context.Context, r domain.EnterpriseJoinRequest) error {
	if err := domain.ValidateEnterpriseJoinRequest(r); err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO enterprise_join_requests(id,enterprise_id,organization_id,asked_by,status,created_by,resolved_by,created_at,expires_at,updated_at,record)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT(id) DO UPDATE SET status=EXCLUDED.status, resolved_by=EXCLUDED.resolved_by, updated_at=EXCLUDED.updated_at, record=EXCLUDED.record
		WHERE enterprise_join_requests.status='pending' AND enterprise_join_requests.organization_id=EXCLUDED.organization_id
		AND enterprise_join_requests.enterprise_id=EXCLUDED.enterprise_id`,
		r.ID, r.EnterpriseID, r.OrganizationID, r.AskedBy, r.Status, r.CreatedBy, r.ResolvedBy, r.CreatedAt, r.ExpiresAt, r.UpdatedAt, raw)
	if err != nil {
		return mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: the join request was already answered", domain.ErrConflict)
	}
	return nil
}

func (s *PostgresStore) GetEnterpriseJoinRequest(ctx context.Context, id string) (domain.EnterpriseJoinRequest, error) {
	if err := domain.ValidateEnterpriseJoinID(id); err != nil {
		return domain.EnterpriseJoinRequest{}, err
	}
	var raw []byte
	if err := s.db(ctx).QueryRow(ctx, `SELECT record FROM enterprise_join_requests WHERE id=$1`, id).Scan(&raw); err != nil {
		return domain.EnterpriseJoinRequest{}, mapNoRows(err)
	}
	var r domain.EnterpriseJoinRequest
	if json.Unmarshal(raw, &r) != nil || r.ID != id || domain.ValidateEnterpriseJoinRequest(r) != nil {
		return domain.EnterpriseJoinRequest{}, domain.ErrIntegrity
	}
	return r, nil
}

func (s *PostgresStore) ListEnterpriseJoinRequests(ctx context.Context, enterprises, organizations []string, since time.Time) ([]domain.EnterpriseJoinRequest, error) {
	if enterprises == nil {
		enterprises = []string{}
	}
	if organizations == nil {
		organizations = []string{}
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT record FROM enterprise_join_requests
		WHERE (enterprise_id=ANY($1) OR organization_id=ANY($2))
		AND (updated_at>=$3 OR (status='pending' AND expires_at>=$3))
		ORDER BY created_at DESC, id DESC`, enterprises, organizations, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.EnterpriseJoinRequest{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r domain.EnterpriseJoinRequest
		if json.Unmarshal(raw, &r) != nil || domain.ValidateEnterpriseJoinRequest(r) != nil {
			return nil, domain.ErrIntegrity
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// NamespaceStorageBytes answers what each space's storage account counts.
func (s *PostgresStore) NamespaceStorageBytes(ctx context.Context, namespaces []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(namespaces) == 0 {
		return out, nil
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT namespace_id, current_bytes FROM storage_accounts WHERE namespace_id=ANY($1)`, namespaces)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ns string
		var bytes int64
		if err := rows.Scan(&ns, &bytes); err != nil {
			return nil, err
		}
		out[ns] = bytes
	}
	return out, rows.Err()
}
