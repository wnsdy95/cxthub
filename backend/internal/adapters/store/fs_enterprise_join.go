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

var _ outbound.EnterpriseJoinStore = (*FSStore)(nil)

func (s *FSStore) enterpriseJoinsDir() string {
	return filepath.Join(s.dataDir, "enterprise-join-requests")
}

// PutEnterpriseJoinRequest keeps the rules of the PostgreSQL table: one
// pending request between an organization and an enterprise, and only a
// pending request changes.
func (s *FSStore) PutEnterpriseJoinRequest(ctx context.Context, r domain.EnterpriseJoinRequest) error {
	if err := domain.ValidateEnterpriseJoinRequest(r); err != nil {
		return err
	}
	l := s.oauthLock()
	l.Lock()
	defer l.Unlock()
	stored, err := s.GetEnterpriseJoinRequest(ctx, r.ID)
	switch {
	case err == nil:
		if stored.Status != domain.EnterpriseJoinPending || stored.OrganizationID != r.OrganizationID || stored.EnterpriseID != r.EnterpriseID {
			return fmt.Errorf("%w: the join request was already answered", domain.ErrConflict)
		}
		stored.Status, stored.ResolvedBy, stored.UpdatedAt = r.Status, r.ResolvedBy, r.UpdatedAt
		r = stored
	case errors.Is(err, domain.ErrNotFound):
		if r.Status == domain.EnterpriseJoinPending {
			all, err := s.enterpriseJoins()
			if err != nil {
				return err
			}
			for _, other := range all {
				if other.OrganizationID == r.OrganizationID && other.EnterpriseID == r.EnterpriseID && other.Status == domain.EnterpriseJoinPending {
					return fmt.Errorf("%w: unique storage constraint", domain.ErrConflict)
				}
			}
		}
	default:
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.enterpriseJoinsDir(), r.ID+".json"), raw)
}

func (s *FSStore) GetEnterpriseJoinRequest(_ context.Context, id string) (domain.EnterpriseJoinRequest, error) {
	var r domain.EnterpriseJoinRequest
	if err := domain.ValidateEnterpriseJoinID(id); err != nil {
		return r, err
	}
	if err := readJSON(filepath.Join(s.enterpriseJoinsDir(), id+".json"), &r); err != nil {
		return domain.EnterpriseJoinRequest{}, err
	}
	if r.ID != id || domain.ValidateEnterpriseJoinRequest(r) != nil {
		return domain.EnterpriseJoinRequest{}, domain.ErrIntegrity
	}
	return r, nil
}

func (s *FSStore) enterpriseJoins() ([]domain.EnterpriseJoinRequest, error) {
	out := []domain.EnterpriseJoinRequest{}
	entries, err := os.ReadDir(s.enterpriseJoinsDir())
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
		r, err := s.GetEnterpriseJoinRequest(context.Background(), strings.TrimSuffix(entry.Name(), ".json"))
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *FSStore) ListEnterpriseJoinRequests(_ context.Context, enterprises, organizations []string, since time.Time) ([]domain.EnterpriseJoinRequest, error) {
	all, err := s.enterpriseJoins()
	if err != nil {
		return nil, err
	}
	out := []domain.EnterpriseJoinRequest{}
	for _, r := range all {
		changed := r.UpdatedAt
		if r.Status == domain.EnterpriseJoinPending && r.ExpiresAt.After(changed) {
			changed = r.ExpiresAt
		}
		if (slices.Contains(enterprises, r.EnterpriseID) || slices.Contains(organizations, r.OrganizationID)) && !changed.Before(since) {
			out = append(out, r)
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
