package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.RepositoryTransferStore = (*FSStore)(nil)

func (s *FSStore) repositoryTransfersDir() string {
	return filepath.Join(s.dataDir, "repository-transfers")
}

// PutRepositoryTransfer keeps the rules of the PostgreSQL table: one pending
// request per repository, and only a pending request changes.
func (s *FSStore) PutRepositoryTransfer(ctx context.Context, t domain.RepositoryTransfer) error {
	if err := domain.ValidateRepositoryTransfer(t); err != nil {
		return err
	}
	l := s.oauthLock()
	l.Lock()
	defer l.Unlock()
	stored, err := s.GetRepositoryTransfer(ctx, t.ID)
	switch {
	case err == nil:
		if stored.Status != domain.RepositoryTransferPending || stored.RepositoryID != t.RepositoryID {
			return fmt.Errorf("%w: the transfer request was already answered", domain.ErrConflict)
		}
		stored.Status, stored.ResolvedBy, stored.UpdatedAt = t.Status, t.ResolvedBy, t.UpdatedAt
		t = stored
	case errors.Is(err, domain.ErrNotFound):
		if t.Status == domain.RepositoryTransferPending {
			all, err := s.repositoryTransfers()
			if err != nil {
				return err
			}
			for _, other := range all {
				if other.RepositoryID == t.RepositoryID && other.Status == domain.RepositoryTransferPending {
					return fmt.Errorf("%w: unique storage constraint", domain.ErrConflict)
				}
			}
		}
	default:
		return err
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.repositoryTransfersDir(), t.ID+".json"), raw)
}

func (s *FSStore) GetRepositoryTransfer(_ context.Context, id string) (domain.RepositoryTransfer, error) {
	var t domain.RepositoryTransfer
	if err := domain.ValidateRepositoryTransferID(id); err != nil {
		return t, err
	}
	if err := readJSON(filepath.Join(s.repositoryTransfersDir(), id+".json"), &t); err != nil {
		return domain.RepositoryTransfer{}, err
	}
	if t.ID != id || domain.ValidateRepositoryTransfer(t) != nil {
		return domain.RepositoryTransfer{}, domain.ErrIntegrity
	}
	return t, nil
}

func (s *FSStore) repositoryTransfers() ([]domain.RepositoryTransfer, error) {
	out := []domain.RepositoryTransfer{}
	entries, err := os.ReadDir(s.repositoryTransfersDir())
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		t, err := s.GetRepositoryTransfer(context.Background(), strings.TrimSuffix(entry.Name(), ".json"))
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func (s *FSStore) ListRepositoryTransfers(_ context.Context, repositoryID string, namespaces []string, since time.Time) ([]domain.RepositoryTransfer, error) {
	all, err := s.repositoryTransfers()
	if err != nil {
		return nil, err
	}
	out := []domain.RepositoryTransfer{}
	for _, t := range all {
		match := t.RepositoryID == repositoryID
		if repositoryID == "" {
			match = slices.Contains(namespaces, t.SourceNamespaceID) || slices.Contains(namespaces, t.DestinationNamespaceID)
		}
		// A pending request past its expiry changed when it expired.
		changed := t.UpdatedAt
		if t.Status == domain.RepositoryTransferPending && t.ExpiresAt.After(changed) {
			changed = t.ExpiresAt
		}
		if match && !changed.Before(since) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}
