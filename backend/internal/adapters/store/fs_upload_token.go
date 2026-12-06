package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.UploadTokenStore = (*FSStore)(nil)

// The file store keeps every upload token in one file, under one lock per
// data directory: a development store holds few.
var fsUploadTokenLocks sync.Map

func (s *FSStore) uploadTokenLock() *sync.Mutex {
	lock, _ := fsUploadTokenLocks.LoadOrStore(s.dataDir, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

func (s *FSStore) uploadTokensPath() string {
	return filepath.Join(s.dataDir, "upload-tokens.json")
}

// fsUploadToken is a token as the file holds it: with its hash, which the
// domain type never serializes.
type fsUploadToken struct {
	domain.UploadToken
	StoredHash string `json:"hash"`
}

func (s *FSStore) loadUploadTokens() ([]domain.UploadToken, error) {
	raw, err := os.ReadFile(s.uploadTokensPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var stored []fsUploadToken
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, domain.ErrIntegrity
	}
	out := make([]domain.UploadToken, 0, len(stored))
	for _, entry := range stored {
		token := entry.UploadToken
		token.Hash = entry.StoredHash
		if domain.ValidateUploadToken(token) != nil {
			return nil, domain.ErrIntegrity
		}
		out = append(out, token)
	}
	return out, nil
}

func (s *FSStore) saveUploadTokens(tokens []domain.UploadToken) error {
	stored := make([]fsUploadToken, 0, len(tokens))
	for _, token := range tokens {
		stored = append(stored, fsUploadToken{UploadToken: token, StoredHash: token.Hash})
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return writeAtomic(s.uploadTokensPath(), raw)
}

func (s *FSStore) CreateUploadToken(_ context.Context, token domain.UploadToken, limit int) error {
	if err := domain.ValidateUploadToken(token); err != nil {
		return err
	}
	lock := s.uploadTokenLock()
	lock.Lock()
	defer lock.Unlock()
	tokens, err := s.loadUploadTokens()
	if err != nil {
		return err
	}
	live := 0
	for _, existing := range tokens {
		if existing.ID == token.ID || existing.Hash == token.Hash {
			return domain.ErrConflict
		}
		if existing.UserID == token.UserID && existing.Live() {
			live++
		}
	}
	if live >= limit {
		return domain.ErrUploadTokenLimit
	}
	return s.saveUploadTokens(append(tokens, token))
}

func (s *FSStore) ListUploadTokens(_ context.Context, userID string) ([]domain.UploadToken, error) {
	lock := s.uploadTokenLock()
	lock.Lock()
	defer lock.Unlock()
	tokens, err := s.loadUploadTokens()
	if err != nil {
		return nil, err
	}
	out := []domain.UploadToken{}
	for _, token := range tokens {
		if token.UserID == userID && token.Live() {
			out = append(out, token)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (s *FSStore) GetUploadTokenByHash(_ context.Context, hash string) (domain.UploadToken, error) {
	lock := s.uploadTokenLock()
	lock.Lock()
	defer lock.Unlock()
	tokens, err := s.loadUploadTokens()
	if err != nil {
		return domain.UploadToken{}, err
	}
	for _, token := range tokens {
		if token.Hash == hash && token.Live() {
			return token, nil
		}
	}
	return domain.UploadToken{}, domain.ErrNotFound
}

func (s *FSStore) RevokeUploadToken(_ context.Context, userID, id string, at time.Time) error {
	lock := s.uploadTokenLock()
	lock.Lock()
	defer lock.Unlock()
	tokens, err := s.loadUploadTokens()
	if err != nil {
		return err
	}
	for i, token := range tokens {
		if token.ID == id && token.UserID == userID && token.Live() {
			at := at.UTC()
			tokens[i].RevokedAt = &at
			return s.saveUploadTokens(tokens)
		}
	}
	return domain.ErrNotFound
}

func (s *FSStore) TouchUploadToken(_ context.Context, id string, at, notBefore time.Time, machine string) error {
	lock := s.uploadTokenLock()
	lock.Lock()
	defer lock.Unlock()
	tokens, err := s.loadUploadTokens()
	if err != nil {
		return err
	}
	for i, token := range tokens {
		if token.ID != id || !token.Live() {
			continue
		}
		if token.LastUsedAt != nil && !token.LastUsedAt.Before(notBefore) {
			return nil
		}
		at := at.UTC()
		tokens[i].LastUsedAt = &at
		if machine = domain.UploadTokenMachine(machine); machine != "" {
			tokens[i].LastMachine = machine
		}
		return s.saveUploadTokens(tokens)
	}
	return nil
}
