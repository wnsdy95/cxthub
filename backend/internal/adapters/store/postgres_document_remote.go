//go:build postgres

package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// A conversation chunk body can be kept in the object store of
// CXT_DOCUMENT_STORAGE=s3 instead of in its blobs row (migration 0197). The
// blobs row stays, with its grants, locks and ownership checks; its bytes are
// empty and blob_remote_bodies names the length and SHA-256 of the stored
// bytes the object holds. No stored body is ever empty otherwise (a body is a
// zstd frame or a non-empty legacy document), so a read site resolves an
// empty body here and nowhere else, and with every body in PostgreSQL it
// costs nothing.

// remoteBodyLayout is the key layout of every moved body (objectstore's
// "<prefix>/v1/chunk/<2 hex digits>/<64 hex digits>").
const remoteBodyLayout = "v1/chunk"

// errRemoteBodyUnavailable is the answer for a moved body when the process
// has no object store configured: the server was started without
// CXT_DOCUMENT_STORAGE=s3 after bodies were moved.
var errRemoteBodyUnavailable = errors.New("document body is kept in the object store, which needs CXT_DOCUMENT_STORAGE=s3")

type remoteBodies struct{ store outbound.DocumentBodyStore }

// UseDocumentBodyStore makes the store read moved chunk bodies from bodies,
// and lets the mover and the deletion worker write and delete there. It is
// set once, before the store serves; nil leaves every body in PostgreSQL.
func (s *PostgresStore) UseDocumentBodyStore(bodies outbound.DocumentBodyStore) {
	if bodies == nil {
		s.remote.Store(nil)
		return
	}
	s.remote.Store(&remoteBodies{store: bodies})
}

func (s *PostgresStore) remoteStore() outbound.DocumentBodyStore {
	if bodies := s.remote.Load(); bodies != nil {
		return bodies.store
	}
	return nil
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// remoteBodyRef reads the reference blob_remote_bodies keeps of hash, or
// answers found=false.
func remoteBodyRef(ctx context.Context, db rowQuerier, hash domain.ContentHash) (domain.DocumentBodyRef, bool, error) {
	var size int64
	var digest []byte
	if err := db.QueryRow(ctx, `SELECT stored_bytes,stored_sha256 FROM blob_remote_bodies WHERE hash=$1`, string(hash)).Scan(&size, &digest); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.DocumentBodyRef{}, false, nil
		}
		return domain.DocumentBodyRef{}, false, err
	}
	ref := domain.DocumentBodyRef{Hash: hash, Bytes: size}
	if len(digest) != sha256.Size {
		return domain.DocumentBodyRef{}, true, fmt.Errorf("%w: moved document body %s has no SHA-256", domain.ErrIntegrity, hash)
	}
	copy(ref.SHA256[:], digest)
	if err := ref.Validate(); err != nil {
		return domain.DocumentBodyRef{}, true, fmt.Errorf("%w: moved document body %s is out of bounds", domain.ErrIntegrity, hash)
	}
	return ref, true, nil
}

// storedBody returns raw, the stored bytes a read site found in the blobs row
// of hash, unless it is empty and the body was moved: then it reads the body
// from the object store, at most limit bytes. The object store checks its own
// SHA-256 and the length and SHA-256 kept in blob_remote_bodies; this checks
// the content hash as well, so a moved body is never returned unless it is
// exactly the chunk. An empty body that was not moved is returned as it is,
// for the read site to refuse.
func (s *PostgresStore) storedBody(ctx context.Context, db rowQuerier, hash domain.ContentHash, raw []byte, limit int64) ([]byte, error) {
	if len(raw) > 0 {
		return raw, nil
	}
	ref, found, err := remoteBodyRef(ctx, db, hash)
	if err != nil || !found {
		return raw, err
	}
	bodies := s.remoteStore()
	if bodies == nil {
		return nil, errRemoteBodyUnavailable
	}
	stored, err := bodies.ReadDocumentBody(ctx, ref, limit)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, fmt.Errorf("%w: moved document body %s is missing from the object store", domain.ErrIntegrity, hash)
		}
		return nil, err
	}
	if err := checkStoredChunk(hash, stored); err != nil {
		return nil, err
	}
	return stored, nil
}

// checkStoredChunk reports ErrIntegrity unless stored decodes to the chunk
// whose content hash is hash.
func checkStoredChunk(hash domain.ContentHash, stored []byte) error {
	canonical, err := docDecompress(stored)
	if err != nil || domain.HashContent(canonical) != hash {
		return fmt.Errorf("%w: moved document body %s does not match its content hash", domain.ErrIntegrity, hash)
	}
	return nil
}

// movedBodyAccepted reports whether the blobs row of hash, whose stored bytes
// a writer found to be raw, is a moved body. The writer has checked that the
// body it brings hashes to hash, and a moved body is that chunk (the mover
// checked it before moving it), so the writer accepts it by hash without
// reading the object store.
func movedBodyAccepted(ctx context.Context, db rowQuerier, hash domain.ContentHash, raw []byte) (bool, error) {
	if len(raw) > 0 {
		return false, nil
	}
	_, found, err := remoteBodyRef(ctx, db, hash)
	return found, err
}

// storedSizeSQL is the stored size of the blobs row b as storage counts it:
// a moved body counts the bytes the object holds.
const storedSizeSQL = `COALESCE((SELECT m.stored_bytes FROM blob_remote_bodies m WHERE m.hash=b.hash),octet_length(b.bytes))`
