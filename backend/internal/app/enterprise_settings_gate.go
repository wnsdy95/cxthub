package app

import "context"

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
