//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// Reuse only rows from the canonical-event projection namespace. Key-share
// locks keep concurrent last-owner deletion from removing a reused search row
// before this transaction publishes its event locations. No text crosses the
// database connection for an unchanged inherited event.
func retainSearchEventsPG(ctx context.Context, tx pgx.Tx, hashes []domain.ContentHash) (map[domain.ContentHash]bool, error) {
	rows, err := tx.Query(ctx, `SELECT hash FROM doc_search_events_v2 WHERE hash=ANY($1::text[]) ORDER BY hash FOR KEY SHARE`, hashes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := make(map[domain.ContentHash]bool)
	for rows.Next() {
		var hash domain.ContentHash
		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}
		known[hash] = true
	}
	return known, rows.Err()
}

func (s *PostgresStore) DocReadIndex(ctx context.Context, repo, hash domain.ContentHash) (domain.DocReadIndex, error) {
	var idx domain.DocReadIndex
	if err := validateHashes(repo, hash); err != nil {
		return idx, err
	}
	ready, err := s.legacyDocIndexReady(ctx, repo, hash)
	if err != nil {
		return idx, err
	}
	if !ready {
		if outbound.DocReadOnly(ctx) {
			return idx, domain.ErrAgentHistoryUnavailable
		}
		doc, err := s.GetDoc(ctx, repo, hash)
		if err != nil {
			return idx, err
		}
		if tx, ok := ctx.Value(repositoryTxKey{}).(*repositoryTx); ok && tx.readOnly {
			// A pinned reader must not publish a lazy index or repack the archive.
			// Rebuild the verified projection in memory; maintenance can persist it.
			return domain.BuildDocReadIndex(doc)
		}
		// PutDoc validates/repackages legacy manifests and publishes the index in
		// the same document transaction. Concurrent readers serialize on the blob.
		if _, err = s.PutDoc(ctx, repo, doc); err != nil {
			return idx, err
		}
	}
	var env []byte
	if err := s.db(ctx).QueryRow(ctx, `SELECT version,envelope FROM doc_read_index_current WHERE hash=$1`, string(hash)).Scan(&idx.Version, &env); err != nil {
		return idx, mapNoRows(err)
	}
	idx.Hash = hash
	if idx.Version != 1 {
		return idx, domain.ErrIntegrity
	}
	if err := json.Unmarshal(env, &idx.Envelope); err != nil {
		return idx, err
	}
	rows, err := s.db(ctx).Query(ctx, `SELECT ordinal,byte_offset,byte_length,event_hash,seq,role FROM doc_read_event_locations_current WHERE doc_hash=$1 ORDER BY ordinal`, string(hash))
	if err != nil {
		return idx, err
	}
	defer rows.Close()
	idx.Events = []domain.DocEventIndex{}
	for rows.Next() {
		var e domain.DocEventIndex
		if err = rows.Scan(&e.Index, &e.Offset, &e.Length, &e.Hash, &e.Seq, &e.Role); err != nil {
			return idx, err
		}
		idx.Events = append(idx.Events, e)
	}
	return idx, rows.Err()
}

func (s *PostgresStore) SearchDocEvents(ctx context.Context, repo, hash domain.ContentHash, q string, after, limit int) ([]domain.DocEventIndex, error) {
	if err := validateHashes(repo, hash); err != nil {
		return nil, err
	}
	ready, err := s.legacyDocIndexReady(ctx, repo, hash)
	if err != nil {
		return nil, err
	}
	if !ready {
		idx, err := s.DocReadIndex(ctx, repo, hash)
		if err != nil {
			return nil, err
		}
		if tx, ok := ctx.Value(repositoryTxKey{}).(*repositoryTx); ok && tx.readOnly {
			// DocReadIndex intentionally did not persist rows. Query its verified
			// in-memory text instead of incorrectly reporting an empty SQL result.
			out := []domain.DocEventIndex{}
			for i, e := range idx.Events {
				if i%1024 == 0 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				if len(out) >= limit {
					break
				}
				if e.Index > after && e.Text != "" && strings.Contains(strings.ToLower(e.Text), q) {
					out = append(out, e)
				}
			}
			return out, nil
		}
	}
	pattern := likePattern(q)
	rows, err := s.db(ctx).Query(ctx, `SELECT e.ordinal,e.event_hash,e.seq,e.role,t.search_text FROM doc_read_event_locations_current e
	JOIN doc_search_events_v2 t ON t.hash=e.event_hash
	JOIN repo_blobs rb ON rb.hash=e.doc_hash AND rb.kind='doc' AND rb.repo_id=$1
	WHERE e.doc_hash=$2 AND e.ordinal>$3 AND t.search_lower LIKE $4 ESCAPE '\' ORDER BY e.ordinal LIMIT $5`, string(repo), string(hash), after, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.DocEventIndex{}
	for rows.Next() {
		var e domain.DocEventIndex
		if err = rows.Scan(&e.Index, &e.Hash, &e.Seq, &e.Role, &e.Text); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// likePattern is the LIKE pattern, with \ as its escape, of a text that holds q.
func likePattern(q string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
}

// BackfillReadIndexes indexes every held document that has no read index
// (cxtd index). A document it cannot index does not stop it: its error at the
// end names those documents, and running it again tries only the documents
// still without an index.
func (s *PostgresStore) BackfillReadIndexes(ctx context.Context, progress func(int)) error {
	// Close the ownership query before writing; do not occupy a connection while
	// reconstructing a large legacy body. The hash order makes runs resumable.
	rows, err := s.db(ctx).Query(ctx, `SELECT DISTINCT ON (rb.hash) rb.repo_id,rb.hash FROM repo_blobs rb LEFT JOIN doc_read_index_current i ON i.hash=rb.hash WHERE rb.kind='doc' AND i.hash IS NULL ORDER BY rb.hash,rb.repo_id`)
	if err != nil {
		return err
	}
	type pair struct{ repo, hash domain.ContentHash }
	var missing []pair
	for rows.Next() {
		var p pair
		if err = rows.Scan(&p.repo, &p.hash); err != nil {
			rows.Close()
			return err
		}
		missing = append(missing, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	index := func(p pair) error {
		if _, err := s.DocReadIndex(ctx, p.repo, p.hash); err != nil {
			if !errors.Is(err, domain.ErrUnsupportedDocumentIdentity) {
				return err
			}
			// Classification comes from the owned stored descriptor, never an
			// absent or mislabeled snapshot. Check the whole current root before
			// counting it as handled; do not create a legacy index or repair it.
			proof, err := s.VerifyStoredDoc(ctx, p.repo, p.hash)
			if err != nil {
				return err
			}
			if proof.DocumentRef() != (domain.DocumentRef{Hash: p.hash, Identity: domain.DocumentIdentityRootV1}) {
				return domain.ErrUnsupportedDocumentIdentity
			}
		}
		return nil
	}
	var failures readIndexBackfillFailures
	for i, p := range missing {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := index(p); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures.add(p.repo, p.hash, err)
		}
		progress(i + 1)
	}
	return failures.err()
}

// matchingDocTimeout bounds the text match of one search. The match is over
// the search text of every indexed event; a query that matches very much of it
// would otherwise hold a database CPU for as long as it runs.
const matchingDocTimeout = "1s"

// MatchingDocHashes evaluates the trigram query once for the whole repository.
// Unindexed legacy documents remain candidates until the backfill completes.
//
// A query shorter than domain.AnchoredSearchTextMin matches no document: no
// trigram index serves it, and it would scan every event's text. The match
// runs under a statement timeout in its own savepoint (or transaction), and a
// match that runs past it answers domain.ErrSearchTooBroad.
func (s *PostgresStore) MatchingDocHashes(ctx context.Context, repo domain.ContentHash, q string) (map[domain.ContentHash]bool, error) {
	if err := validateHash(repo); err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(q) < domain.AnchoredSearchTextMin {
		return map[domain.ContentHash]bool{}, nil
	}
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return nil, err
	}
	// Read only: the savepoint, and the timeout set in it, end with it.
	defer rollbackPG(tx)
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '`+matchingDocTimeout+`'`); err != nil {
		return nil, err
	}
	pattern := likePattern(q)
	rows, err := tx.Query(ctx, `WITH matching AS MATERIALIZED (SELECT hash FROM doc_search_events_v2 WHERE search_lower LIKE $2 ESCAPE '\')
	SELECT DISTINCT e.doc_hash FROM matching m JOIN doc_read_event_locations_current e ON e.event_hash=m.hash JOIN repo_blobs rb ON rb.hash=e.doc_hash AND rb.kind='doc' AND rb.repo_id=$1
	UNION SELECT rb.hash FROM repo_blobs rb LEFT JOIN doc_read_index_current i ON i.hash=rb.hash WHERE rb.repo_id=$1 AND rb.kind='doc' AND i.hash IS NULL`, string(repo), pattern)
	if err != nil {
		return nil, searchTimeout(err)
	}
	defer rows.Close()
	out := map[domain.ContentHash]bool{}
	for rows.Next() {
		var h domain.ContentHash
		if err = rows.Scan(&h); err != nil {
			return nil, searchTimeout(err)
		}
		out[h] = true
	}
	return out, searchTimeout(rows.Err())
}

// searchTimeout answers domain.ErrSearchTooBroad for a statement the timeout
// cancelled (SQLSTATE 57014).
func searchTimeout(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "57014" {
		return domain.ErrSearchTooBroad
	}
	return err
}
