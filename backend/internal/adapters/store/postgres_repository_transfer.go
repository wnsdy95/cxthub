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

var _ outbound.RepositoryTransferStore = (*PostgresStore)(nil)

// PutRepositoryTransfer inserts a request or changes a pending one. The
// update applies only while the stored request is pending, so two answers to
// one request cannot both succeed: the second changes no row and is refused.
// A second pending request for a repository breaks
// repository_transfers_one_pending.
func (s *PostgresStore) PutRepositoryTransfer(ctx context.Context, t domain.RepositoryTransfer) error {
	if err := domain.ValidateRepositoryTransfer(t); err != nil {
		return err
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `INSERT INTO repository_transfers(id,repository_id,source_namespace_id,repository_slug,destination_namespace_id,status,created_by,resolved_by,created_at,expires_at,updated_at,record)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT(id) DO UPDATE SET status=EXCLUDED.status, resolved_by=EXCLUDED.resolved_by, updated_at=EXCLUDED.updated_at, record=EXCLUDED.record
		WHERE repository_transfers.status='pending' AND repository_transfers.repository_id=EXCLUDED.repository_id`,
		t.ID, t.RepositoryID, t.SourceNamespaceID, t.RepositorySlug, t.DestinationNamespaceID, t.Status, t.CreatedBy, t.ResolvedBy, t.CreatedAt, t.ExpiresAt, t.UpdatedAt, raw)
	if err != nil {
		return mapPGConstraint(err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: the transfer request was already answered", domain.ErrConflict)
	}
	return nil
}

func (s *PostgresStore) GetRepositoryTransfer(ctx context.Context, id string) (domain.RepositoryTransfer, error) {
	if err := domain.ValidateRepositoryTransferID(id); err != nil {
		return domain.RepositoryTransfer{}, err
	}
	var raw []byte
	if err := s.db(ctx).QueryRow(ctx, `SELECT record FROM repository_transfers WHERE id=$1`, id).Scan(&raw); err != nil {
		return domain.RepositoryTransfer{}, mapNoRows(err)
	}
	var t domain.RepositoryTransfer
	if json.Unmarshal(raw, &t) != nil || t.ID != id || domain.ValidateRepositoryTransfer(t) != nil {
		return domain.RepositoryTransfer{}, domain.ErrIntegrity
	}
	return t, nil
}

// ListRepositoryTransfers counts a pending request past its expiry as
// changed when it expired, whether or not it has been marked expired yet.
func (s *PostgresStore) ListRepositoryTransfers(ctx context.Context, repositoryID string, namespaces []string, since time.Time) ([]domain.RepositoryTransfer, error) {
	if namespaces == nil {
		namespaces = []string{}
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT record FROM repository_transfers
		WHERE (($1<>'' AND repository_id=$1) OR ($1='' AND (source_namespace_id=ANY($2) OR destination_namespace_id=ANY($2))))
		AND (updated_at>=$3 OR (status='pending' AND expires_at>=$3))
		ORDER BY created_at DESC, id DESC`, repositoryID, namespaces, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RepositoryTransfer{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var t domain.RepositoryTransfer
		if json.Unmarshal(raw, &t) != nil || domain.ValidateRepositoryTransfer(t) != nil {
			return nil, domain.ErrIntegrity
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
