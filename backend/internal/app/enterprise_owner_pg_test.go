//go:build postgres

package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/federation"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// ownerCheckIdentityProvider answers both sign-in protocols, and calls
// between while an owner's command waits for it: after the command's first
// look at who asks and before its change is stored.
type ownerCheckIdentityProvider struct {
	between func()
}

func (p *ownerCheckIdentityProvider) pause() {
	if p.between != nil {
		p.between()
	}
}
func (p *ownerCheckIdentityProvider) Authorize(context.Context, outbound.OIDCSettings, string, string, string) (string, error) {
	p.pause()
	return "https://idp.example.test/authorize", nil
}
func (p *ownerCheckIdentityProvider) Exchange(context.Context, outbound.OIDCSettings, string, string, string, time.Time) (outbound.FederationProof, error) {
	return outbound.FederationProof{}, domain.ErrFederationUnavailable
}

type ownerCheckSAML struct {
	outbound.SAMLProvider
	provider *ownerCheckIdentityProvider
}

func (p ownerCheckSAML) Keys(ctx context.Context) (string, string, error) {
	p.provider.pause()
	return federation.NewSAML().Keys(ctx)
}
func (p ownerCheckSAML) ValidateMetadata(context.Context, outbound.SAMLSettings) (string, error) {
	return "https://idp.example.test/saml", nil
}
func (p ownerCheckSAML) Validate(context.Context, outbound.SAMLSettings) (string, error) {
	return "https://idp.example.test/saml", nil
}

// Every command that only an enterprise's owner may give refuses everyone
// else with the same error, whatever else is right about the request.
func TestPGEnterpriseOwnerCommandsRefuseEveryoneElse(t *testing.T) {
	f := newFederationFixture(t)
	ctx := systemTestContext()
	s, ep := f.team.identity, f.enterprise.ID
	provider := &ownerCheckIdentityProvider{}
	s.WithOIDC(provider, f.vault, "https://cxthub.example.test").WithSAML(ownerCheckSAML{provider: provider}, f.vault, "https://cxthub.example.test")
	metadata := SAMLConnectionInput{Domain: f.input.Domain, Metadata: "<metadata/>"}
	view, err := s.ConfigureSAML(ctx, f.team.owner.ID, ep, metadata)
	if err != nil {
		t.Fatal(err)
	}
	metadata.Revision = view.Connection.Revision
	access, err := f.st.GetEnterpriseAccessPolicy(ctx, ep)
	if err != nil {
		t.Fatal(err)
	}
	commands := map[string]func(actor, token string) error{
		"ConfigureOIDC": func(actor, _ string) error { _, err := s.ConfigureOIDC(ctx, actor, ep, f.input); return err },
		"DisableOIDC":   func(actor, _ string) error { return s.DisableOIDC(ctx, actor, ep, f.input.Revision) },
		"ConfigureSAML": func(actor, _ string) error { _, err := s.ConfigureSAML(ctx, actor, ep, metadata); return err },
		"DisableSAML":   func(actor, _ string) error { return s.DisableSAML(ctx, actor, ep, metadata.Revision) },
		"ChangeSAMLSigning": func(actor, _ string) error {
			_, err := s.ChangeSAMLSigning(ctx, actor, ep, SAMLSigningInput{Revision: metadata.Revision, Action: "prepare"})
			return err
		},
		"UpdateEnterpriseAccessPolicy": func(actor, token string) error {
			_, err := s.UpdateEnterpriseAccessPolicy(ctx, actor, ep, token, EnterpriseAccessPolicyInput{Revision: access.Revision})
			return err
		},
		"ConfigureAssurancePolicy": func(actor, token string) error {
			return s.ConfigureAssurancePolicy(ctx, actor, ep, token, AssurancePolicyInput{MaxAgeHours: 24})
		},
		"GetOwnerRecovery":    func(actor, token string) error { _, err := s.GetOwnerRecovery(ctx, actor, ep, token); return err },
		"RevokeOwnerRecovery": func(actor, token string) error { return s.RevokeOwnerRecovery(ctx, actor, ep, token, "any") },
		"RedeemOwnerRecovery": func(actor, token string) error {
			_, err := s.RedeemOwnerRecovery(ctx, actor, ep, token, "any")
			return err
		},
	}
	for _, asking := range []struct {
		user string
		role domain.EnterpriseRole
	}{{f.team.outsider.ID, ""}, {f.team.member.ID, domain.EnterpriseMember}, {f.team.member.ID, domain.EnterpriseAdmin}} {
		user, role := asking.user, asking.role
		if role != "" {
			if err := s.UpdateEnterpriseMember(ctx, f.team.owner.ID, ep, user, role); err != nil {
				t.Fatal(err)
			}
		}
		session, err := s.issueSession(ctx, user, "sess_", "web", "owner check", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		for name, command := range commands {
			if err := command(user, session.Token); !errors.Is(err, domain.ErrForbidden) {
				t.Errorf("%s by role %q = %v, want %v", name, role, err, domain.ErrForbidden)
			}
		}
	}
}

// A command that waits for the identity provider looks again at who asks
// before it stores anything.
func TestPGEnterpriseOwnerCommandsLookAgainAfterTheProvider(t *testing.T) {
	for _, name := range []string{"ConfigureOIDC", "ConfigureSAML", "ChangeSAMLSigning"} {
		t.Run(name, func(t *testing.T) {
			f := newFederationFixture(t)
			ctx := systemTestContext()
			s, ep, owner := f.team.identity, f.enterprise.ID, f.team.owner.ID
			provider := &ownerCheckIdentityProvider{}
			s.WithOIDC(provider, f.vault, "https://cxthub.example.test").WithSAML(ownerCheckSAML{provider: provider}, f.vault, "https://cxthub.example.test")
			if err := s.UpdateEnterpriseMember(ctx, owner, ep, f.team.outsider.ID, domain.EnterpriseOwner); err != nil {
				t.Fatal(err)
			}
			metadata := SAMLConnectionInput{Domain: f.input.Domain, Metadata: "<metadata/>"}
			run := func() error { _, err := s.ConfigureOIDC(ctx, owner, ep, f.input); return err }
			switch name {
			case "ConfigureSAML": // The first connection makes its keys.
				run = func() error { _, err := s.ConfigureSAML(ctx, owner, ep, metadata); return err }
			case "ChangeSAMLSigning":
				view, err := s.ConfigureSAML(ctx, owner, ep, metadata)
				if err != nil {
					t.Fatal(err)
				}
				run = func() error {
					_, err := s.ChangeSAMLSigning(ctx, owner, ep, SAMLSigningInput{Revision: view.Connection.Revision, Action: "prepare"})
					return err
				}
			}
			removed := false
			provider.between = func() {
				if err := s.RemoveEnterpriseMember(ctx, f.team.outsider.ID, ep, owner); err != nil {
					t.Fatal(err)
				}
				removed = true
			}
			if err := run(); !removed || !errors.Is(err, domain.ErrForbidden) {
				t.Fatalf("removed while waiting: %v, error = %v, want %v", removed, err, domain.ErrForbidden)
			}
		})
	}
}
