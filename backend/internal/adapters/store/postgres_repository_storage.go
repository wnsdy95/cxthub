//go:build postgres

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// RepositoryStorage answers what a repository's settings show of its
// storage, from its own account, its space's and its space's enterprise in
// one query: its own limit (Free, Basic) when it has a plan of its own; else
// its space's, shared by the space's repositories (Pro, or a plan the
// operator provisioned); else, for an organization of an enterprise on
// Enterprise, what the organization holds with no limit (one more query,
// only for a repository of an organization of an enterprise); else none. A
// public repository counts nothing in its space (migration 0204): without a
// plan of its own it has none, whatever its space's.
// The caller decides who may see a space's numbers.
func (s *PostgresStore) RepositoryStorage(ctx context.Context, repositoryID string) (domain.RepositoryStorage, error) {
	var own, space domain.StorageUsage
	var enterprise, namespace string
	var public bool
	err := s.db(ctx).QueryRow(ctx, `SELECT coalesce(w.owner_namespace_id,''), w.visibility='public', coalesce(ra.plan,''), coalesce(ra.included_bytes,0), coalesce(ra.grace_bytes,0), ra.grace_until, coalesce(ra.current_bytes,0), NOT coalesce(ra.measured,true),
		coalesce(sa.plan,''), coalesce(sa.included_bytes,0), coalesce(sa.payg,false), sa.max_bytes, coalesce(sa.grace_bytes,0), sa.grace_until, coalesce(sa.current_bytes,0), NOT coalesce(sa.measured,true),
		coalesce(eo.enterprise_id,'')
		FROM repositories w
		LEFT JOIN storage_repository_accounts ra ON ra.repository_id=w.id
		LEFT JOIN storage_accounts sa ON sa.namespace_id=w.owner_namespace_id
		LEFT JOIN namespaces n ON n.id=w.owner_namespace_id
		LEFT JOIN enterprise_organizations eo ON n.kind='organization' AND eo.organization_id=n.organization_id
		WHERE w.id=$1 AND w.deleted_at IS NULL`, repositoryID).Scan(&namespace, &public,
		&own.Policy.Plan, &own.Policy.IncludedBytes, &own.Policy.GraceBytes, &own.Policy.GraceUntil, &own.CurrentBytes, &own.Unmeasured,
		&space.Policy.Plan, &space.Policy.IncludedBytes, &space.Policy.PayAsYouGo, &space.Policy.MaxBytes, &space.Policy.GraceBytes, &space.Policy.GraceUntil, &space.CurrentBytes, &space.Unmeasured,
		&enterprise)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.RepositoryStorage{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.RepositoryStorage{}, err
	}
	out := domain.RepositoryStorage{RepositoryBytes: own.CurrentBytes, NamespaceID: namespace}
	switch {
	case own.Policy.Plan != "":
		out.Scope, out.BillingStorage = domain.RepositoryStorageOwn, billingStorageOf(own)
	case space.Policy.Plan != "" && !public:
		out.Scope, out.BillingStorage = domain.RepositoryStorageShared, billingStorageOf(space)
	default:
		out.Scope = domain.RepositoryStorageUnlimited
		out.BillingStorage = billingStorageOf(domain.StorageUsage{CurrentBytes: own.CurrentBytes})
		if enterprise != "" && !public {
			subs, err := s.ListBillingSubscriptions(ctx, domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise})
			if err != nil {
				return domain.RepositoryStorage{}, err
			}
			// Enterprise is counted for each space, with no limit: what the
			// organization holds.
			if domain.BestEntitlement(subs, time.Now().UTC()).Tier == domain.BillingTierEnterprise {
				out.Scope = domain.RepositoryStorageShared
				out.BillingStorage = billingStorageOf(domain.StorageUsage{CurrentBytes: space.CurrentBytes})
				out.Plan = string(domain.BillingTierEnterprise)
			}
		}
	}
	return out, nil
}
