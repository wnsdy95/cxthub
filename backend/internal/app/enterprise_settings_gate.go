package app

import (
	"context"
	"errors"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// SetEnterpriseSettingsPolicy makes changes to an enterprise's settings
// consult billing: domain claims, OIDC and SAML connections, SAML signing key
// rollovers, the CLI and MCP access approval policy, and owner recovery.
// Without a policy (billing not configured) nothing is refused. Sign-ins,
// access approvals and the removal of a setting never consult it.
func (s *IdentityService) SetEnterpriseSettingsPolicy(policy EnterpriseSettingsPolicy) {
	s.enterpriseSettings = policy
}

func (s *IdentityService) requireEnterpriseSettings(ctx context.Context, enterpriseID string) error {
	if s.enterpriseSettings == nil {
		return nil
	}
	return s.enterpriseSettings.RequireEnterpriseSettings(ctx, enterpriseID)
}

// enterpriseCredentialRefresh is the gate for refreshing the credentials of
// an identity provider the enterprise already has (its SAML certificate, its
// OIDC client secret), which stays open while the enterprise's plan has
// lapsed, so that sign-in keeps working: it answers the lapsed plan's
// refusal for the caller to apply when the change is more than that, and
// any other error of the gate as err.
func (s *IdentityService) enterpriseCredentialRefresh(ctx context.Context, enterpriseID string) (lapsed error, err error) {
	gate := s.requireEnterpriseSettings(ctx, enterpriseID)
	if errors.Is(gate, domain.ErrEnterpriseSubscriptionRequired) {
		return gate, nil
	}
	return nil, gate
}

// SetRepositoryStoragePolicy has a repository created or moved get its
// storage limit in the same transaction (billing on). Without one, as on a
// server without billing, repositories have no limit.
func (s *IdentityService) SetRepositoryStoragePolicy(policy RepositoryStoragePolicy) {
	s.repositoryStorage = policy
}

func (s *IdentityService) putRepositoryStoragePolicy(ctx context.Context, repositoryID string) error {
	if s.repositoryStorage == nil {
		return nil
	}
	return s.repositoryStorage.PutRepositoryStoragePolicy(ctx, repositoryID)
}

// endSpaceCoveredPlans ends an organization's own plan that its enterprise's
// Enterprise plan covers, before it leaves the enterprise.
func (s *IdentityService) endSpaceCoveredPlans(ctx context.Context, namespaceID string) error {
	if s.repositoryStorage == nil {
		return nil
	}
	return s.repositoryStorage.EndSpaceCoveredPlans(ctx, namespaceID)
}

func (s *IdentityService) putSpaceStoragePolicies(ctx context.Context, namespaceID string) error {
	if s.repositoryStorage == nil {
		return nil
	}
	return s.repositoryStorage.PutSpaceStoragePolicies(ctx, namespaceID)
}
