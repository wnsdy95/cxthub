package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// DocumentBodyReader reads the stored bodies of conversation document chunks
// from one storage tier, by content hash. It decides nothing about who may
// read a body: the caller has found the repository's grant for it
// (repo_blobs) first, and the tier answers for any hash. It neither
// decompresses a body nor checks it against its content hash; the caller
// does, as it does for a body read from PostgreSQL today.
type DocumentBodyReader interface {
	// ReadDocumentBody returns the stored bytes ref names, checked against
	// ref (length and SHA-256). It answers domain.ErrNotFound when the tier
	// holds no body under the hash, domain.ErrIntegrity when the bytes it
	// holds are not the ones ref names, and domain.ErrDocumentResourceLimit,
	// before reading more than limit bytes, when the body is larger.
	ReadDocumentBody(ctx context.Context, ref domain.DocumentBodyRef, limit int64) ([]byte, error)
	// StatDocumentBody describes the body the tier holds under hash, or
	// answers domain.ErrNotFound.
	StatDocumentBody(ctx context.Context, hash domain.ContentHash) (domain.DocumentBodyRef, error)
}

// DocumentBodyStore is a tier the server writes bodies to on its own: the
// object store. PostgreSQL is written only through the document publication
// path, which keeps its locks, ownership grants and storage accounting, so it
// is a DocumentBodyReader alone.
type DocumentBodyStore interface {
	DocumentBodyReader
	// WriteDocumentBody stores the stored bytes of the body of hash, unless
	// the tier holds a body under the hash already, and returns the
	// reference of what the tier then holds. When that is another encoding of
	// the hash than stored, it returns that body's reference together with
	// an error that wraps domain.ErrConflict; the caller reads and checks it
	// before naming it anywhere. Writing the same bytes again succeeds.
	WriteDocumentBody(ctx context.Context, hash domain.ContentHash, stored []byte) (domain.DocumentBodyRef, error)
	// DeleteDocumentBody removes the body kept under hash. Removing a body
	// the tier does not hold succeeds. The caller decides, under the locks
	// the documentation names, that nothing names the body any more.
	DeleteDocumentBody(ctx context.Context, hash domain.ContentHash) error
}
