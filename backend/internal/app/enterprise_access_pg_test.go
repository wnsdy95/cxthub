//go:build postgres

package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// accessFixture is a verified OIDC owner whose organization, with its
// repository, belongs to the Enterprise, with refusals audited synchronously.
type accessFixture struct {
	federationFixture
	cli  domain.Session
	mcp  domain.OAuthTokenPair
	view CredentialAssurancesView
}

func newAccessFixture(t *testing.T) accessFixture {
	t.Helper()
	f, cli, mcp, v := verifiedAssuranceFixture(t)
	s := f.team.identity
	s.accessDenialRunner = func(run func()) { run() }
	if err := s.LinkEnterpriseOrganization(systemTestContext(), f.team.owner.ID, f.enterprise.ID, f.team.organization.ID, true); err != nil {
		t.Fatal(err)
	}
	return accessFixture{f, cli, mcp, v}
}

// credentialContext is what a delivery adapter builds for a request.
func (f accessFixture) credentialContext(actor, token string) context.Context {
	ctx := inbound.WithRepositoryActor(context.Background(), actor)
	return inbound.WithRepositoryCredential(ctx, token, f.team.identity.RepositoryCredentialCheck())
}

func (f accessFixture) gate(token string) error {
	actor := f.team.owner.ID
	return inbound.CheckRepositoryCredential(f.credentialContext(actor, token), f.team.repository.ID, actor)
}

func (f accessFixture) policy(t *testing.T) EnterpriseAccessPolicyView {
	t.Helper()
	v, err := f.team.identity.GetEnterpriseAccessPolicy(systemTestContext(), f.team.owner.ID, f.enterprise.ID, f.session.Token)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (f accessFixture) saveRecoveryCode(t *testing.T) string {
	t.Helper()
	s, ctx, ep, actor := f.team.identity, systemTestContext(), f.enterprise.ID, f.team.owner.ID
	current, err := s.GetOwnerRecovery(ctx, actor, ep, f.session.Token)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := s.PrepareOwnerRecovery(ctx, actor, ep, f.session.Token, current.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmOwnerRecovery(ctx, actor, ep, f.session.Token, prepared.Revision, prepared.Code); err != nil {
		t.Fatal(err)
	}
	return prepared.Code
}

func (f accessFixture) update(token string, in EnterpriseAccessPolicyInput) (EnterpriseAccessPolicyView, error) {
	return f.team.identity.UpdateEnterpriseAccessPolicy(systemTestContext(), f.team.owner.ID, f.enterprise.ID, token, in)
}

func (f accessFixture) enable(t *testing.T) EnterpriseAccessPolicyView {
	t.Helper()
	v, err := f.update(f.session.Token, EnterpriseAccessPolicyInput{Revision: f.policy(t).Policy.Revision, RequireSSO: true})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func credentialRefusal(t *testing.T, err error, reason string) {
	t.Helper()
	var refused *domain.EnterpriseCredentialError
	if !errors.As(err, &refused) || refused.Reason != reason || !errors.Is(err, domain.ErrEnterpriseCredentialRequired) {
		t.Fatalf("want a %s refusal, got %v", reason, err)
	}
}

func auditActions(t *testing.T, f accessFixture) map[string]int {
	t.Helper()
	events, err := f.team.identity.ListEnterpriseAudit(systemTestContext(), f.team.owner.ID, f.enterprise.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, e := range events {
		out[e.Action]++
	}
	return out
}

// Require SSO turns the credential assessment into authorization for the
// repositories of the Enterprise's organizations: browser, CLI and MCP
// credentials pass only once verified or approved, an upload token or a raw
// token never does, and what passes is decided per exact credential.
func TestPGRequireSSOGatesEveryCredentialKind(t *testing.T) {
	f := newAccessFixture(t)
	s, ctx, ep, actor := f.team.identity, systemTestContext(), f.enterprise.ID, f.team.owner.ID
	if err := f.gate(f.cli.Token); err != nil {
		t.Fatal("no policy yet, but refused", err)
	}
	if v := f.policy(t); !v.Available || v.Policy.RequireSSO || v.Credential.State != "verified" || v.RecoveryReady {
		t.Fatalf("initial view %+v", v)
	}
	f.saveRecoveryCode(t)
	f.enable(t)
	if err := f.gate(f.session.Token); err != nil {
		t.Fatal("verified browser refused", err)
	}
	credentialRefusal(t, f.gate(f.cli.Token), "sso")
	credentialRefusal(t, f.gate(f.mcp.AccessToken), "sso")
	credentialRefusal(t, f.gate(""), "sso")
	credentialRefusal(t, f.gate("idp-raw-token"), "sso")
	other, err := s.issueSession(ctx, actor, "sess_", "web", "other browser", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	credentialRefusal(t, f.gate(other.Token), "sso")
	for _, kind := range []string{"cli", "mcp"} {
		if err := s.ApproveCredential(ctx, actor, ep, f.session.Token, assuranceTarget(t, f.view, kind).ID, *f.view.BrowserProof); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.gate(f.cli.Token); err != nil {
		t.Fatal("approved CLI refused", err)
	}
	if err := f.gate(f.mcp.AccessToken); err != nil {
		t.Fatal("approved MCP refused", err)
	}
	// Another person's credential never passes for the owner, and someone
	// outside the Enterprise cannot pass at all.
	member, err := s.issueSession(ctx, f.team.outsider.ID, "sess_", "web", "outsider", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	credentialRefusal(t, inbound.CheckRepositoryCredential(f.credentialContext(actor, member.Token), f.team.repository.ID, actor), "sso")
	credentialRefusal(t, inbound.CheckRepositoryCredential(f.credentialContext(f.team.outsider.ID, member.Token), f.team.repository.ID, f.team.outsider.ID), "sso")
	// A personal repository is not the Enterprise's.
	personal, err := s.CreateRepository(ctx, f.team.owner, "personal-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if err := inbound.CheckRepositoryCredential(f.credentialContext(actor, f.cli.Token), personal.ID, actor); err != nil {
		t.Fatal("personal repository refused", err)
	}
	var refused *domain.EnterpriseCredentialError
	if err := f.gate(other.Token); !errors.As(err, &refused) || refused.EnterpriseSlug != f.enterprise.Slug || refused.VerifyPath() != "/enterprises/"+f.enterprise.Slug+"?tab=identity" {
		t.Fatal("refusal does not name the verification page", err)
	}
}

// A transactional repository write applies the policy inside its own
// transaction, even when a caller skipped the delivery gate.
func TestPGRequireSSOGatesTransactionalWrites(t *testing.T) {
	f := newAccessFixture(t)
	st, actor := f.st, f.team.owner.ID
	repo := domain.HashContent([]byte("access-" + domain.NewID("")))
	if _, err := st.PutRepo(systemTestContext(), domain.Repo{ID: repo, RepositoryID: f.team.repository.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	service := NewService(st, st, st)
	bundle := wave56AssetBundle("codex")
	f.saveRecoveryCode(t)
	f.enable(t)
	if err := service.PutSettings(f.credentialContext(actor, f.cli.Token), repo, bundle); !errors.Is(err, domain.ErrEnterpriseCredentialRequired) {
		t.Fatal("unapproved CLI wrote settings", err)
	}
	if err := service.PutSettings(f.credentialContext(actor, f.session.Token), repo, bundle); err != nil {
		t.Fatal("verified browser could not write", err)
	}
}

// Activation cannot lock the activating owner out: their own credential must
// pass the new policy, and an owner must hold a saved recovery code.
// Require MFA accepts only the listed signed values, compared exactly.
func TestPGRequireSSOActivationGuards(t *testing.T) {
	f := newAccessFixture(t)
	s, ctx, actor := f.team.identity, systemTestContext(), f.team.owner.ID
	revision := f.policy(t).Policy.Revision
	if _, err := f.update(f.session.Token, EnterpriseAccessPolicyInput{Revision: revision, RequireSSO: true}); !errors.Is(err, domain.ErrOwnerRecoveryRequired) {
		t.Fatal("activated without any recovery code", err)
	}
	f.saveRecoveryCode(t)
	other, err := s.issueSession(ctx, actor, "sess_", "web", "unverified", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.update(other.Token, EnterpriseAccessPolicyInput{Revision: revision, RequireSSO: true}); !errors.Is(err, domain.ErrEnterpriseCredentialRequired) {
		t.Fatal("an unverified credential activated the policy", err)
	}
	if _, err := s.UpdateEnterpriseAccessPolicy(ctx, f.team.member.ID, f.enterprise.ID, f.session.Token, EnterpriseAccessPolicyInput{Revision: revision, RequireSSO: true}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("a non-owner changed the policy", err)
	}
	for _, bad := range []EnterpriseAccessPolicyInput{
		{Revision: revision, RequireSSO: true, RequireMFA: true},
		{Revision: revision, RequireSSO: true, RequireMFA: true, AcceptedAMR: []string{"has space"}},
	} {
		if _, err := f.update(f.session.Token, bad); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("invalid policy %+v saved: %v", bad, err)
		}
	}
	// The fixture's provider signs amr ["mfa"].
	if _, err := f.update(f.session.Token, EnterpriseAccessPolicyInput{Revision: revision, RequireSSO: true, RequireMFA: true, AcceptedAMR: []string{"hwk", "MFA"}}); !errors.Is(err, domain.ErrEnterpriseCredentialRequired) {
		t.Fatal("activated MFA the owner's own sign-in does not carry", err)
	}
	v, err := f.update(f.session.Token, EnterpriseAccessPolicyInput{Revision: revision, RequireSSO: true, RequireMFA: true, AcceptedAMR: []string{" mfa ", "hwk", "mfa"}})
	if err != nil || !v.Policy.RequireMFA || len(v.Policy.AcceptedAMR) != 2 || !v.CredentialMFA || v.Policy.Revision == revision {
		t.Fatal("MFA activation", v, err)
	}
	if _, err := f.update(f.session.Token, EnterpriseAccessPolicyInput{Revision: revision, RequireSSO: false}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("a stale editor changed the policy", err)
	}
	if err := f.gate(f.session.Token); err != nil {
		t.Fatal("MFA evidence refused", err)
	}
	// Narrowing the accepted values to one the evidence lacks is refused for
	// the editor, so they cannot lock themselves out.
	if _, err := f.update(f.session.Token, EnterpriseAccessPolicyInput{Revision: v.Policy.Revision, RequireSSO: true, RequireMFA: true, AcceptedAMR: []string{"hwk"}}); !errors.Is(err, domain.ErrEnterpriseCredentialRequired) {
		t.Fatal("narrowed MFA past the editor's own evidence", err)
	}
	actions := auditActions(t, f)
	if actions["enterprise.access_policy.sso_enabled"] != 1 {
		t.Fatal("activation not audited", actions)
	}
	off, err := f.update(f.session.Token, EnterpriseAccessPolicyInput{Revision: v.Policy.Revision})
	if err != nil || off.Policy.RequireSSO || off.Policy.RequireMFA || len(off.Policy.AcceptedAMR) != 0 {
		t.Fatal("turning off", off, err)
	}
	if auditActions(t, f)["enterprise.access_policy.sso_disabled"] != 1 {
		t.Fatal("deactivation not audited")
	}
	if err := f.gate(f.cli.Token); err != nil {
		t.Fatal("refused after the policy was turned off", err)
	}
}

// A change of the connection or the assurance policy invalidates the evidence
// the gate accepted; refusals are audited at most once an interval per person
// and reason.
func TestPGRequireSSOEvidenceRevisionsAndDenialAudit(t *testing.T) {
	for _, change := range []string{"connection", "assurance"} {
		t.Run(change, func(t *testing.T) {
			f := newAccessFixture(t)
			s, ctx, ep, actor := f.team.identity, systemTestContext(), f.enterprise.ID, f.team.owner.ID
			f.saveRecoveryCode(t)
			f.enable(t)
			if err := f.gate(f.session.Token); err != nil {
				t.Fatal(err)
			}
			var err error
			if change == "connection" {
				_, err = s.ConfigureOIDC(ctx, actor, ep, f.input)
			} else {
				err = s.ConfigureAssurancePolicy(ctx, actor, ep, f.session.Token, AssurancePolicyInput{f.view.Policy.Revision, 2})
			}
			if err != nil {
				t.Fatal(err)
			}
			credentialRefusal(t, f.gate(f.session.Token), "sso")
			credentialRefusal(t, f.gate(f.session.Token), "sso")
			if n := auditActions(t, f)["enterprise.access_policy.sso_denied"]; n != 1 {
				t.Fatal("refusals audited", n)
			}
			// Another replica remembers nothing in memory; the database
			// throttle still records one refusal an interval.
			peer := NewIdentityService(nil, f.st)
			peer.accessDenialRunner = func(run func()) { run() }
			credentialRefusal(t, inbound.CheckRepositoryCredential(inbound.WithRepositoryCredential(inbound.WithRepositoryActor(context.Background(), actor), f.session.Token, peer.RepositoryCredentialCheck()), f.team.repository.ID, actor), "sso")
			if n := auditActions(t, f)["enterprise.access_policy.sso_denied"]; n != 1 {
				t.Fatal("refusals audited across replicas", n)
			}
		})
	}
}

// Recovery evidence repairs only: it turns Require SSO off during an
// identity-provider outage, audited, and never passes the repository gate
// or activates a policy.
func TestPGRequireSSORecoveryRepairsOnly(t *testing.T) {
	f := newAccessFixture(t)
	s, ctx, ep, actor := f.team.identity, systemTestContext(), f.enterprise.ID, f.team.owner.ID
	code := f.saveRecoveryCode(t)
	current, err := s.GetOwnerRecovery(ctx, actor, ep, f.session.Token)
	if err != nil || !current.Ready {
		t.Fatal(current, err)
	}
	on := f.enable(t)
	// The identity provider becomes unusable: the connection changes and the
	// owner cannot verify again. A fresh browser redeems the saved code.
	if _, err := s.ConfigureOIDC(ctx, actor, ep, f.input); err != nil {
		t.Fatal(err)
	}
	browser, err := s.issueSession(ctx, actor, "sess_", "web", "repair", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.update(browser.Token, EnterpriseAccessPolicyInput{Revision: on.Policy.Revision}); !errors.Is(err, domain.ErrEnterpriseCredentialRequired) {
		t.Fatal("turned off without verification or recovery", err)
	}
	if _, err := s.RedeemOwnerRecovery(ctx, actor, ep, browser.Token, "cxt-recovery-wrong-code-0000000000000000000000000000000"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("wrong code redeemed", err)
	}
	if _, err := s.RedeemOwnerRecovery(ctx, actor, ep, browser.Token, code); err != nil {
		t.Fatal(err)
	}
	repair, err := s.GetEnterpriseAccessPolicy(ctx, actor, ep, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	if v := repair; v.RepairUntil == nil || v.Credential.State == "verified" {
		t.Fatalf("repair view %+v", v)
	}
	credentialRefusal(t, f.gate(browser.Token), "sso")
	if _, err := f.update(browser.Token, EnterpriseAccessPolicyInput{Revision: on.Policy.Revision, RequireSSO: true, RequireMFA: true, AcceptedAMR: []string{"mfa"}}); !errors.Is(err, domain.ErrEnterpriseCredentialRequired) {
		t.Fatal("recovery evidence tightened the policy", err)
	}
	off, err := f.update(browser.Token, EnterpriseAccessPolicyInput{Revision: on.Policy.Revision})
	if err != nil || off.Policy.RequireSSO {
		t.Fatal("recovery could not turn the policy off", off, err)
	}
	actions := auditActions(t, f)
	if actions["enterprise.recovery.policy_repaired"] != 1 || actions["enterprise.access_policy.sso_disabled"] != 1 {
		t.Fatal("repair not audited", actions)
	}
}

// A lapsed Enterprise plan keeps the policy enforced and SSO sign-in working;
// it refuses only a stricter policy. Turning the policy off stays possible.
func TestPGRequireSSOStaysEnforcedWhenThePlanLapses(t *testing.T) {
	f := newAccessFixture(t)
	s, ctx, ep, actor := f.team.identity, systemTestContext(), f.enterprise.ID, f.team.owner.ID
	f.saveRecoveryCode(t)
	on := f.enable(t)
	s.SetEnterpriseSettingsPolicy(&lapsedEnterprise{id: ep})
	credentialRefusal(t, f.gate(f.cli.Token), "sso")
	if _, err := f.update(f.session.Token, EnterpriseAccessPolicyInput{Revision: on.Policy.Revision, RequireSSO: true, RequireMFA: true, AcceptedAMR: []string{"mfa"}}); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatal("tightened without the plan", err)
	}
	// SSO sign-in keeps working for a new browser, which then passes.
	browser, err := s.issueSession(ctx, actor, "sess_", "web", "after lapse", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CompleteOIDC(ctx, browser.Token, f.start(t, browser.Token, actor), "code"); err != nil {
		t.Fatal("SSO sign-in refused after the plan lapsed", err)
	}
	if err := f.gate(browser.Token); err != nil {
		t.Fatal("verified browser refused after the plan lapsed", err)
	}
	if _, err := f.update(browser.Token, EnterpriseAccessPolicyInput{Revision: on.Policy.Revision}); err != nil {
		t.Fatal("could not turn the policy off after the plan lapsed", err)
	}
}
