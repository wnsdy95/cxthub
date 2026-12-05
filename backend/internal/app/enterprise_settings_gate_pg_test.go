//go:build postgres

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// lapsedEnterprise refuses every settings change of one enterprise, as
// billing does for an enterprise without an Enterprise subscription.
type lapsedEnterprise struct {
	id    string
	calls int
}

func (l *lapsedEnterprise) RequireEnterpriseSettings(_ context.Context, id string) error {
	l.calls++
	if id == l.id {
		return domain.ErrEnterpriseSubscriptionRequired
	}
	return nil
}

// Without an Enterprise subscription an enterprise cannot create or change
// its settings, but what is in place keeps working: OIDC sign-in, the
// renewal of a domain it holds, and turning a connection off.
func TestPGEnterpriseSettingsNeedEnterpriseButSignInsKeepWorking(t *testing.T) {
	f := newFederationFixture(t)
	s := f.team.identity
	ctx := systemTestContext()
	owner := f.team.owner.ID
	lapsed := &lapsedEnterprise{id: f.enterprise.ID}
	s.SetEnterpriseSettingsPolicy(lapsed)

	changed := f.input
	changed.ClientID = "another-client"
	if _, err := s.ConfigureOIDC(ctx, owner, f.enterprise.ID, changed); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("an OIDC change without Enterprise: %v", err)
	}
	if _, err := s.RequestEnterpriseDomain(ctx, owner, f.enterprise.ID, domain.NewID("")+".example.test", ""); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("a new domain claim without Enterprise: %v", err)
	}
	// Replacing a credential of the identity provider it has is not refused
	// for the plan: the enterprise has no SAML connection, so the signing
	// key's rollover finds none (or SAML is not set up here).
	if _, err := s.ChangeSAMLSigning(ctx, owner, f.enterprise.ID, SAMLSigningInput{Revision: "any", Action: "prepare"}); errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) || err == nil {
		t.Fatalf("a new SAML signing key without Enterprise: %v", err)
	}

	// The sign-in configured before keeps working.
	state := f.start(t, f.session.Token, owner)
	if slug, err := s.CompleteOIDC(ctx, f.session.Token, state, "code"); err != nil || slug != f.enterprise.Slug {
		t.Fatalf("OIDC sign-in without Enterprise: %q %v", slug, err)
	}
	// The domain it holds is renewed: its sign-ins depend on it.
	held, err := s.ListEnterpriseDomains(ctx, owner, f.enterprise.ID)
	if err != nil || len(held) != 1 {
		t.Fatalf("held domains %v %v", held, err)
	}
	if _, err := s.RequestEnterpriseDomain(ctx, owner, f.enterprise.ID, held[0].Domain, held[0].Revision); err != nil {
		t.Fatalf("renewing a held domain without Enterprise: %v", err)
	}
	// The identity provider it has may have its client secret replaced: the
	// same issuer, client and method. Anything more is refused.
	view, err := s.GetOIDCView(ctx, owner, f.enterprise.ID, f.session.Token)
	if err != nil || view.Connection == nil {
		t.Fatal(view, err)
	}
	rotated := f.input
	rotated.Revision, rotated.ClientSecret = view.Connection.Revision, "a-rotated-secret"
	if _, err := s.ConfigureOIDC(ctx, owner, f.enterprise.ID, rotated); err != nil {
		t.Fatalf("a new client secret of the same identity provider without Enterprise: %v", err)
	}
	moved := f.input
	moved.Issuer = "https://elsewhere.example.test"
	if view, err = s.GetOIDCView(ctx, owner, f.enterprise.ID, f.session.Token); err != nil {
		t.Fatal(err)
	}
	moved.Revision = view.Connection.Revision
	if _, err := s.ConfigureOIDC(ctx, owner, f.enterprise.ID, moved); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("another identity provider without Enterprise: %v", err)
	}
	// Turning the connection off is never refused.
	view, err = s.GetOIDCView(ctx, owner, f.enterprise.ID, f.session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DisableOIDC(ctx, owner, f.enterprise.ID, view.Connection.Revision); err != nil {
		t.Fatalf("turning OIDC off without Enterprise: %v", err)
	}
	if lapsed.calls == 0 {
		t.Fatal("the policy was never consulted")
	}

	// With Enterprise the same change goes through.
	s.SetEnterpriseSettingsPolicy(&lapsedEnterprise{id: "another"})
	if _, err := s.RequestEnterpriseDomain(ctx, owner, f.enterprise.ID, domain.NewID("")+".example.test", ""); err != nil {
		t.Fatalf("a domain claim with Enterprise: %v", err)
	}
}
