//go:build postgres

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// MissingStoredDocument says what a repository lacks of one conversation
// document: the document itself, or the chunks its manifest names that the
// repository does not hold.
type MissingStoredDocument struct {
	Doc    domain.ContentHash
	Whole  bool
	Chunks []domain.ContentHash
}

func (m *MissingStoredDocument) Error() string {
	if m.Whole {
		return fmt.Sprintf("document %s is not stored", m.Doc)
	}
	chunks := make([]string, len(m.Chunks))
	for index, chunk := range m.Chunks {
		chunks[index] = string(chunk)
	}
	return fmt.Sprintf("document %s lacks %d chunks: %s", m.Doc, len(m.Chunks), strings.Join(chunks, ", "))
}

func (m *MissingStoredDocument) Unwrap() error { return domain.ErrNotFound }

// StoredDocumentBytes returns the bytes a conversation document of the
// repository was uploaded as: the canonical bytes whose SHA-256 its hash is,
// reassembled from its chunk manifest when it is stored as one, by the same
// read every document read goes through. It reads through the caller's
// transaction when there is one, and writes nothing: a document stored whole
// in the earlier layout is not repacked. A document, or a chunk of it, that
// the repository does not hold is a *MissingStoredDocument listing all of
// them; bytes that are not the ones the hash names are ErrIntegrity.
func (s *PostgresStore) StoredDocumentBytes(ctx context.Context, repo, hash domain.ContentHash) ([]byte, error) {
	raw, err := s.readOwnedDocObject(ctx, repo, "doc", hash)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, &MissingStoredDocument{Doc: hash, Whole: true}
	}
	if err != nil {
		return nil, err
	}
	if err := rejectStoredRoot(ctx, raw); err != nil {
		return nil, fmt.Errorf("document %s: %w", hash, err)
	}
	data, err := docDecompress(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: document %s does not decompress", domain.ErrIntegrity, hash)
	}
	if manifest, chunked := domain.ParseDocChunkManifest(data); chunked {
		// Every chunk the manifest names is looked for first, so that what is
		// missing is listed whole rather than one chunk at a time.
		held, err := s.HasChunks(ctx, repo, manifest.Chunks)
		if err != nil {
			return nil, err
		}
		have := make(map[domain.ContentHash]struct{}, len(held))
		for _, chunk := range held {
			have[chunk] = struct{}{}
		}
		missing := &MissingStoredDocument{Doc: hash}
		seen := map[domain.ContentHash]struct{}{}
		for _, chunk := range manifest.Chunks {
			if _, ok := have[chunk]; ok {
				continue
			}
			if _, listed := seen[chunk]; !listed {
				seen[chunk] = struct{}{}
				missing.Chunks = append(missing.Chunks, chunk)
			}
		}
		if len(missing.Chunks) > 0 {
			return nil, missing
		}
	}
	body, chunked, err := s.readDocBytes(ctx, repo, hash)
	if err != nil {
		return nil, fmt.Errorf("document %s: %w", hash, err)
	}
	if !chunked {
		// A document stored whole may hold its bytes in another order than
		// the canonical one; they are the document only when they canonicalize
		// to its hash.
		if body, err = canonicalRawDocumentPG(body, hash); err != nil {
			return nil, fmt.Errorf("document %s: %w", hash, err)
		}
	}
	if got := domain.HashContent(body); got != hash {
		return nil, fmt.Errorf("%w: document %s reads as %s", domain.ErrIntegrity, hash, got)
	}
	return body, nil
}

// StoredUsername returns the username of an account, through the caller's
// transaction when there is one: "" for an account that has none, and
// ErrNotFound for one the database does not hold. It reads that column alone,
// so it reads the database of an earlier release, which GetUser may not.
func (s *PostgresStore) StoredUsername(ctx context.Context, id string) (string, error) {
	var username string
	err := s.db(ctx).QueryRow(ctx, `SELECT COALESCE(username,'') FROM users WHERE id=$1`, id).Scan(&username)
	return username, mapNoRows(err)
}

// TransactionReadOnly reports whether what the caller runs through the store
// runs read-only: in the caller's transaction when there is one.
func (s *PostgresStore) TransactionReadOnly(ctx context.Context) (bool, error) {
	var readOnly bool
	err := s.db(ctx).QueryRow(ctx, `SELECT current_setting('transaction_read_only')='on'`).Scan(&readOnly)
	return readOnly, err
}
