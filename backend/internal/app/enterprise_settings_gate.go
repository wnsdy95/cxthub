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
