//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.RootConversionStore = (*PostgresStore)(nil)

// RootConversionWork reads every stored report once, as the parts of its
// content: a few thousand small rows.
func (s *PostgresStore) RootConversionWork(ctx context.Context, afterRepo, afterRoot domain.ContentHash, limit int) ([]domain.RootConversionItem, error) {
	if limit < 1 || limit > 10000 {
		return nil, fmt.Errorf("%w: root conversion work limit", domain.ErrValidation)
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT s.repo_id, p->>'doc', count(*), min((p->>'events')::int), max((p->>'events')::int)
 FROM anchored_sessions s
 CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body#>'{content,parts}')='array' THEN s.body#>'{content,parts}' ELSE '[]'::jsonb END) p
 WHERE p->>'identity'=$1 AND (s.repo_id, p->>'doc') > ($2::text, $3::text)
 GROUP BY 1,2 ORDER BY 1,2 LIMIT $4`, string(domain.DocumentIdentityRootV1), string(afterRepo), string(afterRoot), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []domain.RootConversionItem
	for rows.Next() {
		var item domain.RootConversionItem
		if err := rows.Scan(&item.Repo, &item.Root, &item.Parts, &item.MinEvents, &item.MaxEvents); err != nil {
			return nil, err
		}
		if err := validateHashes(item.Repo, item.Root); err != nil {
			return nil, fmt.Errorf("%w: a stored report names %q", domain.ErrIntegrity, item.Root)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresStore) StoredRootManifest(ctx context.Context, repo, root domain.ContentHash) (domain.ConversationManifest, error) {
	raw, err := s.readOwnedDocObject(ctx, repo, "doc", root)
	if err != nil {
		return domain.ConversationManifest{}, err
	}
	manifest, isRoot, err := storedConversationManifest(ctx, raw)
	if err != nil {
		return domain.ConversationManifest{}, err
	}
	if !isRoot {
		return domain.ConversationManifest{}, fmt.Errorf("%w: %s is not a manifest-root document", domain.ErrValidation, root)
	}
	if hash, err := domain.ConversationManifestHash(manifest); err != nil || hash != root {
		return domain.ConversationManifest{}, fmt.Errorf("%w: the stored manifest of %s does not hash to it", domain.ErrIntegrity, root)
	}
	return manifest, nil
}

// ConvertedDocEvents goes through the check every reader of the format makes
// (legacyDocIndexReady), so a document it answers for is one they serve.
func (s *PostgresStore) ConvertedDocEvents(ctx context.Context, repo, doc domain.ContentHash) (int64, error) {
	if err := validateHashes(repo, doc); err != nil {
		return 0, err
	}
	ready, err := s.legacyDocIndexReady(ctx, repo, doc)
	if err != nil {
		return 0, err
	}
	if !ready {
		return 0, domain.ErrNotFound
	}
	var events int64
	if err := s.db(ctx).QueryRow(ctx, `SELECT event_count FROM doc_read_index_current WHERE hash=$1`, string(doc)).Scan(&events); err != nil {
		return 0, mapNoRows(err)
	}
	return events, nil
}

func (s *PostgresStore) AnchoredSessionsNaming(ctx context.Context, repo, doc domain.ContentHash, lock bool) ([]domain.AnchoredSessionName, error) {
	if err := validateHashes(repo, doc); err != nil {
		return nil, err
	}
	query := `SELECT provider, session_id FROM anchored_sessions
 WHERE repo_id=$1 AND body->'content'->'parts' @> jsonb_build_array(jsonb_build_object('doc',$2::text))
 ORDER BY provider, session_id`
	if lock {
		if _, ok := ctx.Value(repositoryTxKey{}).(*repositoryTx); !ok {
			return nil, fmt.Errorf("%w: reports are locked inside a repository transaction", domain.ErrValidation)
		}
		query += ` FOR UPDATE`
	}
	rows, err := s.db(ctx).Query(ctx, query, string(repo), string(doc))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []domain.AnchoredSessionName
	for rows.Next() {
		var name domain.AnchoredSessionName
		if err := rows.Scan(&name.Provider, &name.SessionID); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (s *PostgresStore) ReplaceAnchoredSessionBody(ctx context.Context, session domain.AnchoredSession, previous domain.ContentHash) error {
	if err := validateAnchoredSession(session); err != nil {
		return err
	}
	if err := validateHash(previous); err != nil {
		return err
	}
	body, err := json.Marshal(session.Body.Canonical())
	if err != nil {
		return err
	}
	tag, err := s.db(ctx).Exec(ctx, `UPDATE anchored_sessions SET body=$4, body_hash=$5, revision=$6
 WHERE repo_id=$1 AND provider=$2 AND session_id=$3 AND body_hash=$7`,
		session.RepoID, session.Provider, session.SessionID, body, session.BodyHash, session.Revision, previous)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: the %s session %q changed since it was read", domain.ErrConflict, session.Provider, session.SessionID)
	}
	return nil
}

func (s *PostgresStore) PendingRootDocJobs(ctx context.Context) (int64, error) {
	var pending int64
	err := s.db(ctx).QueryRow(ctx, `SELECT count(*) FROM doc_finalization_jobs
 WHERE state NOT IN ('completed','rejected') AND convert_from(payload,'UTF8')::jsonb->>'doc_identity'=$1`, string(domain.DocumentIdentityRootV1)).Scan(&pending)
	return pending, err
}

// RootConversionRightsMissing checks the rights of the writes the API makes
// already, which the conversion makes as well.
func (s *PostgresStore) RootConversionRightsMissing(ctx context.Context) ([]string, error) {
	var missing []string
	for _, right := range []struct{ table, privilege string }{
		{"anchored_sessions", "SELECT"}, {"anchored_sessions", "UPDATE"},
		{"repo_blobs", "SELECT"}, {"repo_blobs", "DELETE"}, {"blobs", "SELECT"}, {"blobs", "UPDATE"}, {"blobs", "DELETE"},
		{"doc_finalization_jobs", "INSERT"}, {"doc_finalization_jobs", "UPDATE"},
		{"doc_read_indexes_v3", "INSERT"}, {"doc_read_block_locations_v3", "INSERT"},
		{"doc_read_blocks_v3", "INSERT"}, {"doc_read_block_events_v3", "INSERT"}, {"doc_search_events_v2", "INSERT"},
	} {
		var held bool
		err := s.db(ctx).QueryRow(ctx, `SELECT has_table_privilege(current_user, $1, $2)`, right.table, right.privilege).Scan(&held)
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

func (s *PostgresStore) DatabaseBytes(ctx context.Context) (int64, error) {
	var size int64
	err := s.db(ctx).QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&size)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	return size, err
}
