package domain

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"strings"
)

// DocumentStorage names where the server may keep the stored bodies of
// conversation document chunks (CXT_DOCUMENT_STORAGE). PostgreSQL keeps every
// body in its row of blobs. S3 adds an object store: moved chunk bodies are
// read from it, and the mover keeps there the chunk bodies no recent session
// names.
type DocumentStorage string

const (
	// DocumentStoragePostgres keeps every body in PostgreSQL. It is the
	// default, also when the setting is unset or empty.
	DocumentStoragePostgres DocumentStorage = "postgres"
	// DocumentStorageS3 configures an S3 bucket for document bodies.
	DocumentStorageS3 DocumentStorage = "s3"
)

// ParseDocumentStorage reads a CXT_DOCUMENT_STORAGE value. Surrounding space
// is ignored; unset or empty is postgres. Anything else, including another
// letter case, is ErrValidation.
func ParseDocumentStorage(value string) (DocumentStorage, error) {
	switch storage := DocumentStorage(strings.TrimSpace(value)); storage {
	case "":
		return DocumentStoragePostgres, nil
	case DocumentStoragePostgres, DocumentStorageS3:
		return storage, nil
	}
	return "", ErrValidation
}

// MaxDocumentBodyBytes bounds one stored body a document body store takes or
// returns. It is the bound the PostgreSQL reader of a chunk body applies: a
// chunk body is a zstd frame of at most ChunkTarget canonical bytes, or a
// legacy body that may hold one whole event.
const MaxDocumentBodyBytes = 2 * MaxLegacyStreamEventBytes

// DocumentBodyRef names the stored body of one conversation document chunk
// and what a store keeps for it: the length and SHA-256 of the stored bytes.
// Hash is the chunk's content hash, the SHA-256 of its canonical bytes; the
// stored bytes are the encoding the server keeps (a zstd frame, or the
// canonical bytes themselves for an older body), so the two digests differ.
// A store never returns bytes that do not match the reference.
type DocumentBodyRef struct {
	Hash   ContentHash
	Bytes  int64
	SHA256 [sha256.Size]byte
}

// NewDocumentBodyRef describes stored as the body kept for hash.
func NewDocumentBodyRef(hash ContentHash, stored []byte) (DocumentBodyRef, error) {
	if err := ValidateContentHash(hash); err != nil {
		return DocumentBodyRef{}, err
	}
	if len(stored) == 0 || int64(len(stored)) > MaxDocumentBodyBytes {
		return DocumentBodyRef{}, fmt.Errorf("%w: a stored document body holds 1 to %d bytes", ErrValidation, MaxDocumentBodyBytes)
	}
	return DocumentBodyRef{Hash: hash, Bytes: int64(len(stored)), SHA256: sha256.Sum256(stored)}, nil
}

// Validate reports whether the reference can name a stored body.
func (ref DocumentBodyRef) Validate() error {
	if err := ValidateContentHash(ref.Hash); err != nil {
		return err
	}
	if ref.Bytes <= 0 || ref.Bytes > MaxDocumentBodyBytes {
		return fmt.Errorf("%w: a stored document body holds 1 to %d bytes", ErrValidation, MaxDocumentBodyBytes)
	}
	if ref.SHA256 == ([sha256.Size]byte{}) {
		return fmt.Errorf("%w: a stored document body reference needs its SHA-256", ErrValidation)
	}
	return nil
}

// Check reports ErrIntegrity unless stored is exactly the body the reference
// names.
func (ref DocumentBodyRef) Check(stored []byte) error {
	if int64(len(stored)) != ref.Bytes {
		return fmt.Errorf("%w: stored document body %s holds %d bytes, not %d", ErrIntegrity, ref.Hash, len(stored), ref.Bytes)
	}
	sum := sha256.Sum256(stored)
	if subtle.ConstantTimeCompare(sum[:], ref.SHA256[:]) != 1 {
		return fmt.Errorf("%w: stored document body %s does not match its SHA-256", ErrIntegrity, ref.Hash)
	}
	return nil
}

// Same reports whether two references name the same stored bytes.
func (ref DocumentBodyRef) Same(other DocumentBodyRef) bool {
	return ref.Hash == other.Hash && ref.Bytes == other.Bytes && ref.SHA256 == other.SHA256
}
