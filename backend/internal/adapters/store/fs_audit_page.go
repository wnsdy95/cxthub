package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func (s *FSStore) OrganizationAuditBefore(ctx context.Context, c domain.AuditCursor, limit int) ([]domain.OrganizationAuditEvent, error) {
	if domain.ValidateOrganizationID(c.OrganizationID) != nil || limit < 1 || limit > 501 {
		return nil, domain.ErrValidation
	}
	dir := filepath.Join(s.organizationAuditDir(), c.OrganizationID)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []domain.OrganizationAuditEvent{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []domain.OrganizationAuditEvent{}
	for i := len(entries) - 1; i >= 0 && len(out) < limit; i-- {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		entry := entries[i]
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		var e domain.OrganizationAuditEvent
		if err = readJSON(filepath.Join(dir, entry.Name()), &e); err != nil {
			return nil, err
		}
		if domain.ValidateOrganizationAuditEvent(e) != nil || e.OrganizationID != c.OrganizationID {
			return nil, domain.ErrIntegrity
		}
		if !c.Before.IsZero() && (e.CreatedAt.After(c.Before) || (e.CreatedAt.Equal(c.Before) && e.ID >= c.ID)) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func (s *FSStore) EnterpriseAuditBefore(ctx context.Context, c domain.EnterpriseAuditCursor, limit int) ([]domain.EnterpriseAuditEvent, error) {
	if domain.ValidateEnterpriseID(c.EnterpriseID) != nil || limit < 1 || limit > 501 {
		return nil, domain.ErrValidation
	}
	a, err := s.readEnterpriseAccount(c.EnterpriseID)
	if err != nil {
		return nil, err
	}
	events := slices.Clone(a.Audit)
	slices.SortFunc(events, func(x, y domain.EnterpriseAuditEvent) int {
		if order := y.CreatedAt.Compare(x.CreatedAt); order != 0 {
			return order
		}
		return strings.Compare(y.ID, x.ID)
	})
	out := []domain.EnterpriseAuditEvent{}
	for _, e := range events {
		if len(out) == limit {
			break
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if domain.ValidateAuditID(e.ID) != nil || e.EnterpriseID != c.EnterpriseID {
			return nil, domain.ErrIntegrity
		}
		if c.Includes(e) {
			out = append(out, e)
		}
	}
	return out, nil
}
