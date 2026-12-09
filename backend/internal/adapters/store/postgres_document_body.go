//go:build postgres

package store

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// postgresDocumentBodies is the PostgreSQL tier of the document bodies: the
// bytes column of blobs, read through the caller's transaction when there is
// one. It is the source a later background mover copies from and checks
// against. It writes nothing: a body enters PostgreSQL
// only through the publication path, under its locks and accounting.
type postgresDocumentBodies struct{ store *PostgresStore }

// DocumentBodies returns the PostgreSQL tier of the document bodies.
func (s *PostgresStore) DocumentBodies() outbound.DocumentBodyReader {
	return postgresDocumentBodies{store: s}
}

var _ outbound.DocumentBodyReader = postgresDocumentBodies{}

func (bodies postgresDocumentBodies) StatDocumentBody(ctx context.Context, hash domain.ContentHash) (domain.DocumentBodyRef, error) {
	if err := validateHash(hash); err != nil {
		return domain.DocumentBodyRef{}, err
	}
	var size int64
	var digest []byte
	if err := bodies.store.db(ctx).QueryRow(ctx, `SELECT octet_length(bytes),sha256(bytes) FROM blobs WHERE hash=$1`,
		string(hash)).Scan(&size, &digest); err != nil {
		return domain.DocumentBodyRef{}, mapNoRows(err)
	}
	if size == 0 {
		// The body was moved to the object store; PostgreSQL holds none.
		return domain.DocumentBodyRef{}, domain.ErrNotFound
	}
	ref := domain.DocumentBodyRef{Hash: hash, Bytes: size}
	if len(digest) != sha256.Size {
		return domain.DocumentBodyRef{}, domain.ErrIntegrity
	}
	copy(ref.SHA256[:], digest)
	if err := ref.Validate(); err != nil {
		return domain.DocumentBodyRef{}, fmt.Errorf("%w: stored body %s is out of bounds", domain.ErrIntegrity, hash)
	}
	return ref, nil
}

func (bodies postgresDocumentBodies) ReadDocumentBody(ctx context.Context, ref domain.DocumentBodyRef, limit int64) ([]byte, error) {
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("%w: a document body read needs a positive limit", domain.ErrValidation)
	}
	limit = min(limit, domain.MaxDocumentBodyBytes)
	if ref.Bytes > limit {
		return nil, domain.ErrDocumentResourceLimit
	}
	var size int64
	var raw []byte
	// The length is read from the value's header; the body only when it is
	// within the limit.
	if err := bodies.store.db(ctx).QueryRow(ctx, `SELECT octet_length(bytes),
 CASE WHEN octet_length(bytes)<=$2 THEN bytes END FROM blobs WHERE hash=$1`, string(ref.Hash), limit).Scan(&size, &raw); err != nil {
		return nil, mapNoRows(err)
	}
	if size > limit {
		return nil, domain.ErrDocumentResourceLimit
	}
	if size == 0 {
		return nil, domain.ErrNotFound
	}
	if err := ref.Check(raw); err != nil {
		return nil, err
	}
	return raw, ctx.Err()
}
