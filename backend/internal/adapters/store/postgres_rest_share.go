//go:build postgres

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.RestShareStore = (*PostgresStore)(nil)

// RestShareRightsMissing names the rights on rest_shares this account lacks.
// Migration 0217 creates the table and runtime_rights/0217.sql grants them.
// Without them every read of a conversation would fail. write is false for
// the MCP server, which only reads it.
func (s *PostgresStore) RestShareRightsMissing(ctx context.Context, write bool) ([]string, error) {
	rights := []tableRight{{"rest_shares", "SELECT"}}
	if write {
		rights = everyTableRight("rest_shares")
	}
	return s.tableRightsMissing(ctx, "public.", rights)
}

func (s *PostgresStore) ListRestShares(ctx context.Context, repo domain.ContentHash) ([]domain.RestShare, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT account,since,ended_at FROM rest_shares WHERE repo_id=$1 ORDER BY account`, repo)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.RestShare, error) {
		share := domain.RestShare{RepoID: repo}
		var ended *time.Time
		if err := row.Scan(&share.Account, &share.Since, &ended); err != nil {
			return domain.RestShare{}, err
		}
		share.Since = share.Since.UTC()
		if ended != nil {
			utc := ended.UTC()
			share.EndedAt = &utc
		}
		if err := share.Validate(); err != nil {
			return domain.RestShare{}, fmt.Errorf("%w: invalid stored rest share", domain.ErrIntegrity)
		}
		return share, nil
	})
}

func (s *PostgresStore) PutRestShare(ctx context.Context, share domain.RestShare) error {
	if err := share.Validate(); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO rest_shares(repo_id,account,since) VALUES($1,$2,$3)
 ON CONFLICT (repo_id,account) DO UPDATE SET since=EXCLUDED.since, ended_at=NULL WHERE rest_shares.ended_at IS NOT NULL`,
		share.RepoID, share.Account, share.Since)
	return err
}

func (s *PostgresStore) DeleteRestShare(ctx context.Context, repo domain.ContentHash, account string) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM rest_shares WHERE repo_id=$1 AND account=$2`, repo, account)
	return err
}
