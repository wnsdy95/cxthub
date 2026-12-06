package store

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func (s *FSStore) readIndexPath(repo, hash domain.ContentHash) string {
	return filepath.Join(s.repoDir(repo), "read-index-v2", hexOf(hash))
}

func (s *FSStore) putReadIndex(repo domain.ContentHash, doc domain.SessionDoc) error {
	verified, err := domain.VerifySessionDoc(doc)
	if err != nil {
		return err
	}
	return s.putVerifiedReadIndex(repo, verified)
}

func (s *FSStore) putVerifiedReadIndex(repo domain.ContentHash, doc domain.VerifiedSessionDoc) error {
	idx, err := doc.ReadIndex()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	// Search text and event offsets have different read paths. Keep the viewer
	// projection small even when a transcript contains a large seed prompt.
	if err = writeAtomic(s.readIndexPath(repo, doc.Hash())+".search", docCompress(raw)); err != nil {
		return err
	}
	bits := make([]byte, 32768)
	for i := range idx.Events {
		visitSearchTrigrams(strings.ToLower(idx.Events[i].Text), func(slot uint32) bool {
			bits[slot/8] |= 1 << (slot % 8)
			return true
		})
		idx.Events[i].Text = ""
	}
	if err = writeAtomic(s.readIndexPath(repo, doc.Hash())+".filter", bits); err != nil {
		return err
	}
	raw, err = json.Marshal(idx)
	if err != nil {
		return err
	}
	return writeAtomic(s.readIndexPath(repo, doc.Hash()), docCompress(raw))
}

func (s *FSStore) DocReadIndex(ctx context.Context, repo, hash domain.ContentHash) (domain.DocReadIndex, error) {
	var idx domain.DocReadIndex
	if err := validateHashes(repo, hash); err != nil {
		return idx, err
	}
	// Legacy projections cannot hide an unsnapshotted or mistagged root.
	if err := s.requireLegacyIndexedDoc(ctx, repo, hash); err != nil {
		return idx, err
	}
	raw, err := os.ReadFile(s.readIndexPath(repo, hash))
	if err == nil {
		raw, err = docDecompress(raw)
		if err == nil {
			err = json.Unmarshal(raw, &idx)
		}
		if err == nil && idx.Version == 1 && idx.Hash == hash {
			return idx, nil
		}
		return idx, domain.ErrIntegrity
	}
	if !os.IsNotExist(err) {
		return idx, err
	}
	if err = ctx.Err(); err != nil {
		return idx, err
	}
	if outbound.DocReadOnly(ctx) {
		return idx, domain.ErrAgentHistoryUnavailable
	}
	doc, err := s.GetDoc(ctx, repo, hash)
	if err != nil {
		return idx, err
	}
	// Normalize old v1 manifests to verified v2 so offsets remain portable.
	cb, err := domain.CanonicalBytes(doc.CIR)
	if err != nil {
		return idx, err
	}
	if len(doc.CIR.Events) > 0 {
		if _, _, err = s.putDocChunked(repo, hash, cb); err != nil {
			return idx, err
		}
	}
	if err = s.putReadIndex(repo, doc); err != nil {
		return idx, err
	}
	return s.DocReadIndex(ctx, repo, hash)
}

func (s *FSStore) SearchDocEvents(ctx context.Context, repo, hash domain.ContentHash, q string, after, limit int) ([]domain.DocEventIndex, error) {
	if err := validateHashes(repo, hash); err != nil {
		return nil, err
	}
	if err := s.requireLegacyIndexedDoc(ctx, repo, hash); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := s.readIndexPath(repo, hash)
	bits, err := os.ReadFile(path + ".filter")
	if os.IsNotExist(err) {
		if _, err = s.DocReadIndex(ctx, repo, hash); err != nil {
			return nil, err
		}
		bits, err = os.ReadFile(path + ".filter")
	}
	if err != nil {
		return nil, err
	}
	if len(bits) != 32768 {
		return nil, domain.ErrIntegrity
	}
	// Bloom filtering has no false negatives; exact matching still happens below.
	if !visitSearchTrigrams(q, func(slot uint32) bool { return bits[slot/8]&(1<<(slot%8)) != 0 }) {
		return []domain.DocEventIndex{}, nil
	}
	raw, err := os.ReadFile(path + ".search")
	if err != nil {
		return nil, err
	}
	raw, err = docDecompress(raw)
	if err != nil {
		return nil, err
	}
	var idx domain.DocReadIndex
	if err = json.Unmarshal(raw, &idx); err != nil {
		return nil, err
	}
	if idx.Hash != hash || idx.Version != 1 {
		return nil, domain.ErrIntegrity
	}
	out := []domain.DocEventIndex{}
	for _, e := range idx.Events {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e.Index > after && strings.Contains(strings.ToLower(e.Text), q) && e.Text != "" {
			out = append(out, e)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

// Byte trigrams also preserve literal Unicode substring matching. Queries shorter
// than three bytes bypass this accelerator and use the exact search projection.
func visitSearchTrigrams(s string, visit func(uint32) bool) bool {
	h := fnv.New32a()
	for i := 0; i+3 <= len(s); i++ {
		h.Reset()
		_, _ = h.Write([]byte(s[i : i+3]))
		if !visit(h.Sum32() % (32768 * 8)) {
			return false
		}
	}
	return true
}

// BackfillReadIndexes walks doc ownership, including pending and retained bodies.
// It is safe to interrupt; only complete projections are published atomically.
// A document it cannot index does not stop it: its error at the end names
// those documents.
func (s *FSStore) BackfillReadIndexes(ctx context.Context, progress func(int)) error {
	repos, err := os.ReadDir(filepath.Join(s.dataDir, "repos"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	n := 0
	var failures readIndexBackfillFailures
	for _, entry := range repos {
		repo, ok := hashFromObjectName(entry.Name())
		if !ok || !entry.IsDir() {
			continue
		}
		docs, err := os.ReadDir(filepath.Join(s.repoDir(repo), "objects", "docs"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, doc := range docs {
			hash, ok := hashFromObjectName(doc.Name())
			if !ok || doc.IsDir() {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, err := s.DocReadIndex(ctx, repo, hash); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				failures.add(repo, hash, err)
			}
			n++
			progress(n)
		}
	}
	return failures.err()
}
