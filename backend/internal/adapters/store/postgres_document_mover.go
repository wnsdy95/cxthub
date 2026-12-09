//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The mover keeps the chunk bodies of cold sessions in the object store
// (migration 0197). A session is cold when its stored report was last
// updated at least the cold period ago. A body moves when every grant of it
// is a chunk grant, so manifests, memory and session reports never move.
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

const documentMoveSessionPage = 100

// documentMoveCandidates lists the bodies, among the given chunks, that can
// move: stored in PostgreSQL, not empty, named by at least one grant and only
// by chunk grants.
const documentMoveCandidates = `SELECT b.hash,octet_length(b.bytes) FROM blobs b
 WHERE b.hash=ANY($1::text[]) AND octet_length(b.bytes)>0
   AND NOT EXISTS (SELECT 1 FROM blob_remote_bodies m WHERE m.hash=b.hash)
   AND EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash=b.hash)
   AND NOT EXISTS (SELECT 1 FROM repo_blobs rb WHERE rb.hash=b.hash AND rb.kind<>'chunk')
 ORDER BY b.hash`

// MoveColdDocumentBodies runs one pass of the mover. Without an object store
// it refuses, so a server without CXT_DOCUMENT_STORAGE=s3 never moves a body;
// a dry run needs none.
func (s *PostgresStore) MoveColdDocumentBodies(ctx context.Context, options DocumentMoveOptions) (DocumentMoveReport, error) {
	report := DocumentMoveReport{DryRun: options.DryRun, Sessions: []DocumentMoveSession{}}
	if options.Limit <= 0 || options.ColdBefore.IsZero() || options.Sessions < 0 {
		return report, fmt.Errorf("%w: a move needs a positive limit and a cold time", domain.ErrValidation)
	}
	if options.RepoID != "" {
		if err := validateHash(options.RepoID); err != nil {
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
	seen := map[domain.ContentHash]bool{}
	type sessionKey struct {
		repo      domain.ContentHash
		provider  domain.ProviderKind
		sessionID string
	}
	var after sessionKey
	looked := 0
	for {
		rows, err := s.pool.Query(ctx, `SELECT repo_id,provider,session_id,updated_at FROM anchored_sessions
 WHERE (repo_id,provider,session_id)>($1,$2,$3) AND updated_at<=$4 AND ($6='' OR repo_id=$6)
 ORDER BY repo_id,provider,session_id LIMIT $5`, string(after.repo), string(after.provider), after.sessionID, options.ColdBefore, documentMoveSessionPage, string(options.RepoID))
		if err != nil {
			return report, err
		}
		sessions, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DocumentMoveSession, error) {
			var next DocumentMoveSession
			return next, row.Scan(&next.RepoID, &next.Provider, &next.SessionID, &next.UpdatedAt)
		})
		if err != nil {
			return report, err
		}
		for _, session := range sessions {
			after = sessionKey{repo: session.RepoID, provider: session.Provider, sessionID: session.SessionID}
			if options.Sessions > 0 && looked >= options.Sessions || report.Bodies >= options.Limit {
				report.More = true
				return report, nil
			}
			looked++
			if err := s.moveSessionBodies(ctx, bodies, &session, options, seen, &report); err != nil {
				return report, fmt.Errorf("repository %s session %s %s: %w", session.RepoID, session.Provider, session.SessionID, err)
			}
			if session.Bodies > 0 {
				report.Sessions = append(report.Sessions, session)
			}
		}
		if len(sessions) < documentMoveSessionPage {
			return report, nil
		}
	}
}

func (s *PostgresStore) moveSessionBodies(ctx context.Context, bodies interface {
	WriteDocumentBody(context.Context, domain.ContentHash, []byte) (domain.DocumentBodyRef, error)
}, session *DocumentMoveSession, options DocumentMoveOptions, seen map[domain.ContentHash]bool, report *DocumentMoveReport) error {
	docs, err := s.keptStorageDocs(ctx, fmt.Sprintf(keptStorageParts, "anchored_sessions"), session.RepoID, session.Provider, session.SessionID)
	if err != nil {
		return err
	}
	named, err := s.keptStorageChunks(ctx, docs)
	if err != nil {
		return err
	}
	chunks := make([]string, 0, len(named))
	for chunk := range named {
		if !seen[chunk] {
			chunks = append(chunks, string(chunk))
		}
	}
	if len(chunks) == 0 {
		return nil
	}
	sort.Strings(chunks)
	rows, err := s.pool.Query(ctx, documentMoveCandidates, chunks)
	if err != nil {
		return err
	}
	type candidate struct {
		hash domain.ContentHash
		size int64
	}
	candidates, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (candidate, error) {
		var next candidate
		return next, row.Scan(&next.hash, &next.size)
	})
	if err != nil {
		return err
	}
	for _, next := range candidates {
		if report.Bodies >= options.Limit {
			report.More = true
			return nil
		}
		seen[next.hash] = true
		session.Bodies++
		session.Bytes += next.size
		report.Bodies++
		report.Bytes += next.size
		if options.DryRun {
			continue
		}
		moved, size, err := s.moveDocumentBody(ctx, bodies, next.hash)
		if err != nil {
			return err
		}
		if !moved {
			session.Skipped++
			report.Skipped++
			continue
		}
		session.Moved++
		session.MovedBytes += size
		report.Moved++
		report.MovedBytes += size
	}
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
