//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// What only kept replaced reports hold does not count toward storage (the
// owner's decision of 2026-12-06; migration 0195). storage_kept_blobs lists,
// per context repository, the documents and chunks the server holds only for
// kept reports, and the storage views and triggers leave them out.
//
// A session's kept documents are the documents its kept reports name that the
// repository holds and that no stored report of the repository names. Their
// chunks are left out too, except those a document the session's stored
// report names also names: a session's documents share their opening chunks
// as the conversation grows. Chunks are compared within the session only, as
// reading every document of a repository at each upload would cost too much;
// another session's documents share no chunk in practice.

var _ outbound.KeptStorageStore = (*PostgresStore)(nil)

// keptStorageParts expands the documents named by the reports of one table
// (anchored_sessions or anchored_session_replaced_reports) for one session.
const keptStorageParts = `SELECT DISTINCT rb.hash FROM %s t
 CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(t.body->'content'->'parts')='array' THEN t.body->'content'->'parts' ELSE '[]'::jsonb END) part
 JOIN repo_blobs rb ON rb.repo_id=t.repo_id AND rb.kind='doc' AND rb.hash=part->>'doc'
 WHERE t.repo_id=$1 AND t.provider=$2 AND t.session_id=$3`

// keptStorageOnly narrows the documents the session's kept reports name to
// those no stored report of the repository names.
const keptStorageOnly = `WITH mine AS (` + `%s` + `),
used AS (
  SELECT part->>'doc' AS doc FROM anchored_sessions s
  CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.body->'content'->'parts')='array' THEN s.body->'content'->'parts' ELSE '[]'::jsonb END) part
  WHERE s.repo_id=$1)
SELECT mine.hash FROM mine WHERE NOT EXISTS (SELECT 1 FROM used WHERE used.doc=mine.hash) ORDER BY mine.hash`

// SettleKeptStorage leaves out of storage what the session's kept reports
// alone hold and counts again what its stored report names. It runs in the
// caller's repository transaction; a session with no kept report in a
// repository with nothing left out costs two lookups.
func (s *PostgresStore) SettleKeptStorage(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) error {
	if err := validateHash(repo); err != nil {
		return err
	}
	if !domain.ValidAnchoredSessionKey(provider, sessionID) {
		return fmt.Errorf("%w: kept storage session key", domain.ErrValidation)
	}
	db := s.db(ctx)
	var kept, left bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM anchored_session_replaced_reports WHERE repo_id=$1 AND provider=$2 AND session_id=$3),
 EXISTS (SELECT 1 FROM storage_kept_blobs WHERE repo_id=$1)`, repo, provider, sessionID).Scan(&kept, &left); err != nil {
		return err
	}
	if !kept && !left {
		return nil
	}
	live, err := s.keptStorageDocs(ctx, fmt.Sprintf(keptStorageParts, "anchored_sessions"), repo, provider, sessionID)
	if err != nil {
		return err
	}
	liveChunks, err := s.keptStorageChunks(ctx, live)
	if err != nil {
		return err
	}
	if left {
		if _, err := db.Exec(ctx, `DELETE FROM storage_kept_blobs WHERE repo_id=$1
 AND ((kind='doc' AND hash=ANY($2::text[])) OR (kind='chunk' AND hash=ANY($3::text[])))`, repo, strs(live), keptStorageKeys(liveChunks)); err != nil {
			return storageWriteError(err)
		}
	}
	if !kept {
		return nil
	}
	only, err := s.keptStorageDocs(ctx, fmt.Sprintf(keptStorageOnly, fmt.Sprintf(keptStorageParts, "anchored_session_replaced_reports")), repo, provider, sessionID)
	if err != nil {
		return err
	}
	onlyChunks, err := s.keptStorageChunks(ctx, only)
	if err != nil {
		return err
	}
	for chunk := range liveChunks {
		delete(onlyChunks, chunk)
	}
	if len(only) > 0 || len(onlyChunks) > 0 {
		if _, err := db.Exec(ctx, `INSERT INTO storage_kept_blobs(repo_id,kind,hash)
 SELECT repo_id,kind,hash FROM repo_blobs WHERE repo_id=$1
  AND ((kind='doc' AND hash=ANY($2::text[])) OR (kind='chunk' AND hash=ANY($3::text[])))
 ORDER BY kind,hash ON CONFLICT DO NOTHING`, repo, strs(only), keptStorageKeys(onlyChunks)); err != nil {
			return storageWriteError(err)
		}
	}
	_, err = db.Exec(ctx, `UPDATE anchored_session_replaced_reports SET storage_settled=true
 WHERE repo_id=$1 AND provider=$2 AND session_id=$3 AND NOT storage_settled`, repo, provider, sessionID)
	return err
}

// SettleNextKeptStorage settles, each in its repository's transaction, at
// most limit sessions whose kept reports were kept before migration 0195 and
// never looked at. A session that fails does not stop the others. Those of a
// deleted repository, whose content nothing changes, are left out.
func (s *PostgresStore) SettleNextKeptStorage(ctx context.Context, limit int) (int, error) {
	if limit < 1 {
		return 0, nil
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT DISTINCT k.repo_id,k.provider,k.session_id FROM anchored_session_replaced_reports k
 WHERE NOT k.storage_settled
 AND NOT EXISTS (SELECT 1 FROM repos r JOIN repositories w ON w.id=r.repository_id WHERE r.id=k.repo_id AND w.deleted_at IS NOT NULL)
 ORDER BY repo_id,provider,session_id LIMIT $1`, limit)
	if err != nil {
		return 0, err
	}
	type session struct {
		repo      domain.ContentHash
		provider  domain.ProviderKind
		sessionID string
	}
	sessions, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (session, error) {
		var next session
		return next, row.Scan(&next.repo, &next.provider, &next.sessionID)
	})
	if err != nil {
		return 0, err
	}
	settled := 0
	var failures []error
	for _, next := range sessions {
		err := s.WithinRepository(ctx, next.repo, func(bound context.Context) error {
			return s.SettleKeptStorage(bound, next.repo, next.provider, next.sessionID)
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("repository %s session %s %s: %w", next.repo, next.provider, next.sessionID, err))
			continue
		}
		settled++
	}
	return settled, errors.Join(failures...)
}

func (s *PostgresStore) keptStorageDocs(ctx context.Context, query string, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) ([]domain.ContentHash, error) {
	rows, err := s.db(ctx).Query(ctx, query, repo, provider, sessionID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[domain.ContentHash])
}

// keptStorageChunks reads the chunks the documents name. A document whose
// stored form does not decode names none here: its chunks keep counting as
// they did, and reading it fails elsewhere.
func (s *PostgresStore) keptStorageChunks(ctx context.Context, docs []domain.ContentHash) (map[domain.ContentHash]struct{}, error) {
	chunks := map[domain.ContentHash]struct{}{}
	if len(docs) == 0 {
		return chunks, nil
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT hash,bytes FROM blobs WHERE hash=ANY($1::text[])`, strs(docs))
	if err != nil {
		return nil, err
	}
	type object struct {
		hash domain.ContentHash
		raw  []byte
	}
	objects, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (object, error) {
		var next object
		return next, row.Scan(&next.hash, &next.raw)
	})
	if err != nil {
		return nil, err
	}
	for _, next := range objects {
		named, err := docChunkDependencies(ctx, next.hash, next.raw)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		for _, chunk := range named {
			chunks[chunk] = struct{}{}
		}
	}
	return chunks, nil
}

func keptStorageKeys(set map[domain.ContentHash]struct{}) []string {
	out := make([]string, 0, len(set))
	for hash := range set {
		out = append(out, string(hash))
	}
	return out
}
