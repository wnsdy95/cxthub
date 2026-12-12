//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The mover keeps in the object store (migration 0197) every chunk body that
// no recent session names. A session is recent while its stored report was
// updated after the cold time, and the chunks its current report names stay
// in PostgreSQL. Every other body that only chunk grants name can move: the
// chunks of cold sessions, and those of documents no stored report names any
// more (the tails of earlier captures, documents kept for replaced reports).
// Manifests, memory and session reports never move.
//
// A pass walks the bodies in hash order from the caller's cursor, a page per
// statement, and decodes no manifest of a cold session: it reads the recent
// sessions' manifests once into DocumentRecentChunks (which a caller can keep
// across passes, reading then only the sessions updated since) and moves the
// bodies it comes to that the record does not hold. A pass that ends at its
// limit answers where the next one resumes.
//
// One body moves in one transaction, under the body's advisory lock (the
// lock every writer of the body and the orphan chunk cleanup take) and its
// row lock, both taken without waiting: a body in use is skipped and tried
// on a later pass. The body is written to the object store first (a write
// never replaces an object and carries its SHA-256), then the transaction
// lists it in blob_remote_bodies and empties its bytes. A transaction that
// does not commit leaves an object no row names, which the next pass writes
// again (the same bytes are accepted) and cxt-admin document-orphans
// reports.
//
// A chunk that an upload in progress stored before its report exists is not
// recent yet, and can move; it is read back from the object store like any
// moved body.

const (
	documentRecentSessionPage = 100
	documentMoveScanPage      = 1000
	// documentRecentOverlap reads again the sessions updated shortly before
	// the last refresh: updated_at is the start of a transaction that may
	// have committed after it.
	documentRecentOverlap = 10 * time.Minute
)

// documentRecentSessions lists a page of the sessions updated after a time,
// with the documents their current report names (as keptStorageParts does
// for one session).
const documentRecentSessions = `SELECT t.repo_id,t.provider,t.session_id,t.updated_at,
 ARRAY(SELECT DISTINCT rb.hash FROM jsonb_array_elements(CASE WHEN jsonb_typeof(t.body->'content'->'parts')='array' THEN t.body->'content'->'parts' ELSE '[]'::jsonb END) part
   JOIN repo_blobs rb ON rb.repo_id=t.repo_id AND rb.kind='doc' AND rb.hash=part->>'doc')
 FROM anchored_sessions t
 WHERE t.updated_at>$1 AND (t.repo_id,t.provider,t.session_id)>($2,$3,$4)
 ORDER BY t.repo_id,t.provider,t.session_id LIMIT $5`

// documentMoveScan reads a page of bodies after a hash and answers, for each,
// its stored length when it can move (stored in PostgreSQL, not empty, held
// as a chunk, by the given repository when one is given, and named by no
// other kind of grant) and -1 otherwise.
const documentMoveScan = `SELECT p.hash,CASE WHEN octet_length(p.bytes)>0
   AND NOT EXISTS (SELECT 1 FROM blob_remote_bodies m WHERE m.hash=p.hash)
   AND EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash=p.hash AND rb.kind='chunk' AND ($3='' OR rb.repo_id=$3))
   AND NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash=p.hash AND rb.kind<>'chunk')
 THEN octet_length(p.bytes) ELSE -1 END
 FROM (SELECT hash,bytes FROM blobs WHERE hash>$1 ORDER BY hash LIMIT $2) p ORDER BY p.hash`

// MoveColdDocumentBodies runs one pass of the mover. Without an object store
// it refuses, so a server without CXT_DOCUMENT_STORAGE=s3 never moves a body;
// a dry run needs none.
func (s *PostgresStore) MoveColdDocumentBodies(ctx context.Context, options DocumentMoveOptions) (DocumentMoveReport, error) {
	report := DocumentMoveReport{DryRun: options.DryRun}
	if options.Limit <= 0 || options.ColdBefore.IsZero() {
		return report, fmt.Errorf("%w: a move needs a positive limit and a cold time", domain.ErrValidation)
	}
	for _, hash := range []domain.ContentHash{options.RepoID, options.After} {
		if hash == "" {
			continue
		}
		if err := validateHash(hash); err != nil {
			return report, err
		}
	}
	if s.InTransaction(ctx) {
		return report, fmt.Errorf("%w: the mover runs outside a repository transaction", domain.ErrConflict)
	}
	bodies := s.remoteStore()
	if bodies == nil && !options.DryRun {
		return report, errRemoteBodyUnavailable
	}
	recent := options.Recent
	if recent == nil {
		recent = NewDocumentRecentChunks()
	}
	if err := s.refreshRecentChunks(ctx, recent, options.ColdBefore); err != nil {
		return report, fmt.Errorf("recent sessions: %w", err)
	}
	report.RecentSessions, report.RecentChunks = len(recent.sessions), len(recent.chunks)
	last := options.After
	for {
		rows, err := s.pool.Query(ctx, documentMoveScan, string(last), documentMoveScanPage, string(options.RepoID))
		if err != nil {
			return report, err
		}
		type scanned struct {
			hash domain.ContentHash
			size int64
		}
		page, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (scanned, error) {
			var next scanned
			return next, row.Scan(&next.hash, &next.size)
		})
		if err != nil {
			return report, err
		}
		for _, next := range page {
			if next.size > 0 {
				if _, named := recent.chunks[next.hash]; named {
					report.Kept++
				} else {
					if report.Bodies >= options.Limit {
						report.More, report.Next = true, last
						return report, nil
					}
					report.Bodies++
					report.Bytes += next.size
					if !options.DryRun {
						moved, size, err := s.moveDocumentBody(ctx, bodies, next.hash)
						if err != nil {
							return report, fmt.Errorf("body %s: %w", next.hash, err)
						}
						if moved {
							report.Moved++
							report.MovedBytes += size
						} else {
							report.Skipped++
						}
					}
				}
			}
			last = next.hash
		}
		if len(page) < documentMoveScanPage {
			return report, nil
		}
	}
}

// refreshRecentChunks adds to recent the chunks that the current reports of
// the sessions updated after coldBefore name, or, once it is filled, of those
// updated since its last refresh. A session read at the same updated_at
// before is not read again, nor a document read before.
func (s *PostgresStore) refreshRecentChunks(ctx context.Context, recent *DocumentRecentChunks, coldBefore time.Time) error {
	var started time.Time
	if err := s.pool.QueryRow(ctx, `SELECT now()`).Scan(&started); err != nil {
		return err
	}
	since := coldBefore
	if recent.filled {
		since = recent.refreshed.Add(-documentRecentOverlap)
	}
	var after documentRecentSession
	for {
		rows, err := s.pool.Query(ctx, documentRecentSessions, since, string(after.repo), string(after.provider), after.sessionID, documentRecentSessionPage)
		if err != nil {
			return err
		}
		type session struct {
			key     documentRecentSession
			updated time.Time
			docs    []string
		}
		page, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (session, error) {
			var next session
			return next, row.Scan(&next.key.repo, &next.key.provider, &next.key.sessionID, &next.updated, &next.docs)
		})
		if err != nil {
			return err
		}
		unread := map[domain.ContentHash]struct{}{}
		for _, next := range page {
			after = next.key
			if read, found := recent.sessions[next.key]; found && read.Equal(next.updated) {
				continue
			}
			for _, doc := range next.docs {
				if _, read := recent.docs[domain.ContentHash(doc)]; !read {
					unread[domain.ContentHash(doc)] = struct{}{}
				}
			}
		}
		named, err := s.keptStorageChunks(ctx, contentHashKeys(unread))
		if err != nil {
			return err
		}
		// What was read is recorded only once it was read, so a pass that
		// fails reads it again.
		for chunk := range named {
			recent.chunks[chunk] = struct{}{}
		}
		for doc := range unread {
			recent.docs[doc] = struct{}{}
		}
		for _, next := range page {
			recent.sessions[next.key] = next.updated
		}
		if len(page) < documentRecentSessionPage {
			break
		}
	}
	recent.filled, recent.refreshed = true, started
	return nil
}

// moveDocumentBody moves one body, or answers moved=false for a body that is
// in use, changed, or conflicts with another object under its key.
func (s *PostgresStore) moveDocumentBody(ctx context.Context, bodies interface {
	WriteDocumentBody(context.Context, domain.ContentHash, []byte) (domain.DocumentBodyRef, error)
}, hash domain.ContentHash) (moved bool, size int64, err error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return false, 0, err
	}
	defer rollbackPG(tx)
	// The triggers count the body again in each account that holds it, and
	// wait for that account's row; a writer holding one is not waited for
	// long.
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='2s'`); err != nil {
		return false, 0, err
	}
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1,$2)`, rawRepresentationLockSpace, rawRepresentationLockKey(hash)).Scan(&locked); err != nil || !locked {
		return false, 0, err
	}
	var stored []byte
	err = tx.QueryRow(ctx, `SELECT b.bytes FROM blobs b WHERE b.hash=$1
   AND NOT EXISTS (SELECT 1 FROM blob_remote_bodies m WHERE m.hash=b.hash)
 FOR UPDATE SKIP LOCKED`, string(hash)).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	// The grants are read under the body's row lock: a new grant key-share
	// locks the body, so none is added until commit.
	var chunkOnly bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM repo_blobs WHERE hash=$1)
 AND NOT EXISTS (SELECT 1 FROM repo_blobs WHERE hash=$1 AND kind<>'chunk')`, string(hash)).Scan(&chunkOnly); err != nil {
		return false, 0, err
	}
	if !chunkOnly || len(stored) == 0 {
		return false, 0, nil
	}
	// Only the chunk the hash names is moved; anything else is a fault of
	// the row, and stays where it is for the integrity checks to report.
	if checkStoredChunk(hash, stored) != nil {
		return false, 0, nil
	}
	want, err := domain.NewDocumentBodyRef(hash, stored)
	if err != nil {
		return false, 0, err
	}
	ref, err := bodies.WriteDocumentBody(ctx, hash, stored)
	if errors.Is(err, domain.ErrConflict) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	if !ref.Same(want) {
		return false, 0, fmt.Errorf("%w: the object store holds another body under %s", domain.ErrIntegrity, hash)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO blob_remote_bodies(hash,layout,stored_bytes,stored_sha256) VALUES($1,$2,$3,$4)`,
		string(hash), remoteBodyLayout, ref.Bytes, ref.SHA256[:]); err != nil {
		return false, 0, busy(err)
	}
	// A deletion queued for an earlier move of the same hash is void now.
	if _, err := tx.Exec(ctx, `DELETE FROM blob_remote_deletions WHERE hash=$1`, string(hash)); err != nil {
		return false, 0, busy(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE blobs SET bytes='' WHERE hash=$1`, string(hash)); err != nil {
		return false, 0, busy(err)
	}
	if err := tx.Commit(ctx); err != nil {
		if lockTimedOut(err) {
			return false, 0, nil
		}
		return false, 0, storageWriteError(err)
	}
	return true, ref.Bytes, nil
}

// busy turns a lock wait the pass gave up on into a skipped body.
func busy(err error) error {
	if lockTimedOut(err) {
		return nil
	}
	return err
}

func lockTimedOut(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "55P03" || pgErr.Code == "40P01")
}

// DeleteQueuedDocumentBodies deletes at most limit objects whose rows left
// blob_remote_bodies, each under the body's advisory lock. A failed deletion
// is tried again later, with a growing delay.
func (s *PostgresStore) DeleteQueuedDocumentBodies(ctx context.Context, limit int) (DocumentDeletionReport, error) {
	var report DocumentDeletionReport
	if limit <= 0 {
		return report, fmt.Errorf("%w: a deletion pass needs a positive limit", domain.ErrValidation)
	}
	bodies := s.remoteStore()
	if bodies == nil {
		return report, errRemoteBodyUnavailable
	}
	rows, err := s.pool.Query(ctx, `SELECT hash FROM blob_remote_deletions WHERE next_attempt_at<=now() ORDER BY next_attempt_at,hash LIMIT $1`, limit)
	if err != nil {
		return report, err
	}
	due, err := pgx.CollectRows(rows, pgx.RowTo[domain.ContentHash])
	if err != nil {
		return report, err
	}
	for _, hash := range due {
		outcome, err := s.deleteQueuedDocumentBody(ctx, bodies, hash)
		if err != nil {
			return report, err
		}
		switch outcome {
		case "deleted":
			report.Deleted++
		case "kept":
			report.Kept++
		case "failed":
			report.Failed++
		default:
			report.Skipped++
		}
	}
	return report, nil
}

func (s *PostgresStore) deleteQueuedDocumentBody(ctx context.Context, bodies interface {
	DeleteDocumentBody(context.Context, domain.ContentHash) error
}, hash domain.ContentHash) (string, error) {
	if err := validateHash(hash); err != nil {
		// A row no body can have is dropped: no object has its key.
		_, err := s.pool.Exec(ctx, `DELETE FROM blob_remote_deletions WHERE hash=$1`, string(hash))
		return "skipped", err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return "", err
	}
	defer rollbackPG(tx)
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1,$2)`, rawRepresentationLockSpace, rawRepresentationLockKey(hash)).Scan(&locked); err != nil || !locked {
		return "skipped", err
	}
	var attempts int
	err = tx.QueryRow(ctx, `SELECT attempts FROM blob_remote_deletions WHERE hash=$1 FOR UPDATE SKIP LOCKED`, string(hash)).Scan(&attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return "skipped", nil
	}
	if err != nil {
		return "", err
	}
	var named bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM blob_remote_bodies WHERE hash=$1)`, string(hash)).Scan(&named); err != nil {
		return "", err
	}
	outcome := "kept"
	if !named {
		outcome = "deleted"
		if deleteErr := bodies.DeleteDocumentBody(ctx, hash); deleteErr != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			message := deleteErr.Error()
			if len(message) > 500 {
				message = message[:500]
			}
			delay := time.Minute << min(attempts, 10)
			if _, err := tx.Exec(ctx, `UPDATE blob_remote_deletions SET attempts=attempts+1,next_attempt_at=now()+$2::interval,last_error=$3 WHERE hash=$1`,
				string(hash), fmt.Sprintf("%d seconds", int(delay/time.Second)), strings.ToValidUTF8(message, "?")); err != nil {
				return "", err
			}
			return "failed", storageWriteError(tx.Commit(ctx))
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM blob_remote_deletions WHERE hash=$1`, string(hash)); err != nil {
		return "", err
	}
	return outcome, storageWriteError(tx.Commit(ctx))
}

// ListRemoteBodies lists at most limit rows of blob_remote_bodies in hash
// order after the given hash. It only reads.
func (s *PostgresStore) ListRemoteBodies(ctx context.Context, after domain.ContentHash, limit int) ([]RemoteBodyRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT hash,stored_bytes FROM blob_remote_bodies WHERE hash>$1 ORDER BY hash LIMIT $2`, string(after), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RemoteBodyRow, error) {
		var next RemoteBodyRow
		return next, row.Scan(&next.Hash, &next.StoredBytes)
	})
}

// QueuedRemoteDeletions reports which of the hashes wait in
// blob_remote_deletions. It only reads.
func (s *PostgresStore) QueuedRemoteDeletions(ctx context.Context, hashes []domain.ContentHash) (map[domain.ContentHash]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT hash FROM blob_remote_deletions WHERE hash=ANY($1::text[])`, strs(hashes))
	if err != nil {
		return nil, err
	}
	queued, err := pgx.CollectRows(rows, pgx.RowTo[domain.ContentHash])
	if err != nil {
		return nil, err
	}
	out := make(map[domain.ContentHash]bool, len(queued))
	for _, hash := range queued {
		out[hash] = true
	}
	return out, nil
}

func contentHashKeys(set map[domain.ContentHash]struct{}) []domain.ContentHash {
	out := make([]domain.ContentHash, 0, len(set))
	for hash := range set {
		out = append(out, hash)
	}
	return out
}
