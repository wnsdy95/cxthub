//go:build postgres

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

var _ outbound.EnterpriseAccessPolicies = (*PostgresStore)(nil)

func (s *PostgresStore) GetEnterpriseAccessPolicy(ctx context.Context, id string) (p domain.EnterpriseAccessPolicy, err error) {
	if domain.ValidateEnterpriseID(id) != nil {
		return p, domain.ErrValidation
	}
	err = s.db(ctx).QueryRow(ctx, `SELECT record FROM enterprise_access_policies WHERE enterprise_id=$1`, id).Scan(&p)
	if errors.Is(mapNoRows(err), domain.ErrNotFound) {
		return domain.DefaultEnterpriseAccessPolicy(id), nil
	}
	if err != nil {
		return p, err
	}
	if p.EnterpriseID != id || p.Validate() != nil {
		return p, domain.ErrIntegrity
	}
	return p, nil
}

func (s *PostgresStore) PutEnterpriseAccessPolicy(ctx context.Context, p domain.EnterpriseAccessPolicy) error {
	if err := s.requireIdentityTx(ctx); err != nil {
		return err
	}
	if err := p.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.db(ctx).Exec(ctx, `INSERT INTO enterprise_access_policies(enterprise_id,require_sso,record) VALUES($1,$2,$3)
		ON CONFLICT(enterprise_id) DO UPDATE SET require_sso=$2, record=$3`, p.EnterpriseID, p.RequireSSO, b)
	return mapPGConstraint(err)
}

func (s *PostgresStore) RepositoryAccessGovernance(ctx context.Context, repositoryID string) (outbound.RepositoryAccessGovernance, error) {
	var out outbound.RepositoryAccessGovernance
	if err := domain.ValidateRepositoryID(repositoryID); err != nil {
		return out, err
	}
	// Only a saved policy that enforces something is joined: the read of
	// every other repository ends at the partial index.
	var id string
	err := s.db(ctx).QueryRow(ctx, `SELECT e.id, e.slug, p.record
		FROM repositories r
		JOIN namespaces n ON n.id = r.owner_namespace_id AND n.kind = 'organization'
		JOIN enterprise_organizations eo ON eo.organization_id = n.organization_id
		JOIN enterprise_access_policies p ON p.enterprise_id = eo.enterprise_id AND p.require_sso
		JOIN enterprises e ON e.id = eo.enterprise_id AND e.deleted_at IS NULL
		WHERE r.id = $1`, repositoryID).Scan(&id, &out.EnterpriseSlug, &out.Policy)
	if err != nil {
		return out, mapNoRows(err)
	}
	if out.Policy.EnterpriseID != id || out.Policy.Validate() != nil {
		return out, domain.ErrIntegrity
	}
	return out, nil
}

func (s *PostgresStore) NoteEnterpriseAccessDenial(ctx context.Context, enterpriseID, userID, reason string, now time.Time, interval time.Duration) (bool, error) {
	if err := s.requireIdentityTx(ctx); err != nil {
		return false, err
	}
	if domain.ValidateEnterpriseID(enterpriseID) != nil || domain.ValidateExternalID(userID) != nil || reason != "sso" && reason != "mfa" {
		return false, domain.ErrValidation
	}
	var recorded time.Time
	err := s.db(ctx).QueryRow(ctx, `INSERT INTO enterprise_access_denials(enterprise_id,user_id,reason,recorded_at) VALUES($1,$2,$3,$4)
		ON CONFLICT(enterprise_id,user_id,reason) DO UPDATE SET recorded_at=EXCLUDED.recorded_at
		WHERE enterprise_access_denials.recorded_at <= EXCLUDED.recorded_at - make_interval(secs => $5)
		RETURNING recorded_at`, enterpriseID, userID, reason, now, interval.Seconds()).Scan(&recorded)
	if errors.Is(mapNoRows(err), domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, mapPGConstraint(err)
	}
	return true, nil
}
