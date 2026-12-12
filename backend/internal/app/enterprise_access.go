package app

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// EnterpriseAccessPolicyInput is an owner's edit of the enforced identity
// policy. Revision is the policy revision the editor saw.
type EnterpriseAccessPolicyInput struct {
	Revision    string   `json:"revision"`
	RequireSSO  bool     `json:"require_sso"`
	RequireMFA  bool     `json:"require_mfa"`
	AcceptedAMR []string `json:"accepted_amr"`
	AcceptedACR []string `json:"accepted_acr"`
}

// EnterpriseAccessPolicyView is the policy with what the requester needs to
// change it safely: whether this exact credential passes it, the signed
// values the requester's own verified sign-in carries (to choose accepted MFA
// values from), and the recovery state that guards against lockout.
type EnterpriseAccessPolicyView struct {
	Available  bool                          `json:"available"`
	Policy     domain.EnterpriseAccessPolicy `json:"policy"`
	Credential CredentialAssessment          `json:"credential"`
	// CredentialMFA says whether this credential's evidence carries a value
	// the saved policy accepts as MFA.
	CredentialMFA bool     `json:"credential_mfa"`
	EvidenceAMR   []string `json:"evidence_amr,omitempty"`
	EvidenceACR   string   `json:"evidence_acr,omitempty"`
	// Owners only: the requester's own saved recovery code, the owners who
	// hold one, and the recovery evidence of this browser.
	RecoveryReady     bool       `json:"recovery_ready"`
	RecoverableOwners int        `json:"recoverable_owners"`
	RepairUntil       *time.Time `json:"repair_until,omitempty"`
}

func (s *IdentityService) accessPolicyStore() (outbound.EnterpriseAccessPolicies, error) {
	st, ok := s.repositories.(outbound.EnterpriseAccessPolicies)
	if !ok {
		return nil, domain.ErrFederationUnavailable
	}
	return st, nil
}

// WithoutAccessDenialAudit is for a process that records no Enterprise audit
// event (the MCP server): its refusals are still refused, not audited.
func (s *IdentityService) WithoutAccessDenialAudit() *IdentityService {
	s.accessDenialAuditOff = true
	return s
}

// RepositoryCredentialCheck is the check a delivery adapter carries in the
// request context with the request's credential.
func (s *IdentityService) RepositoryCredentialCheck() inbound.RepositoryCredentialCheck {
	return s.RequireRepositoryCredential
}

// RequireRepositoryCredential applies the access policy of the Enterprise
// whose organization owns the repository to the credential in the context.
// Callers run it only for an actor that already holds a role in the
// repository, so a refusal tells nothing to anyone else. A repository of a
// person, of an organization outside an Enterprise, or of an Enterprise
// without Require SSO passes after one read. Under Require SSO only a session
// or MCP access credential whose credential assessment is "verified" for the
// Enterprise passes (and, with Require MFA, whose evidence carries an
// accepted value); an upload token, a raw identity-provider token, and the
// credential of someone outside the Enterprise and its organizations never
// do. The policy stays enforced while the Enterprise plan has lapsed.
func (s *IdentityService) RequireRepositoryCredential(ctx context.Context, repositoryID, actor string) error {
	st, ok := s.repositories.(outbound.EnterpriseAccessPolicies)
	if !ok || repositoryID == "" {
		return nil
	}
	governance, err := st.RepositoryAccessGovernance(ctx, repositoryID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	policy := governance.Policy
	if !policy.RequireSSO {
		return nil
	}
	reason := "sso"
	if token, _ := inbound.RepositoryCredential(ctx); actor != "" && strings.HasPrefix(token, "sess_") {
		out, proof, err := s.evaluateEnterpriseCredential(ctx, actor, policy.EnterpriseID, token, false)
		switch {
		case err == nil && out.State == "verified":
			if policy.MFASatisfied(proof) {
				return nil
			}
			reason = "mfa"
		case err == nil, errors.Is(err, domain.ErrForbidden), errors.Is(err, domain.ErrUnauthorized):
		default:
			return err
		}
	}
	s.noteAccessDenial(policy.EnterpriseID, actor, reason, repositoryID)
	return &domain.EnterpriseCredentialError{EnterpriseSlug: governance.EnterpriseSlug, Reason: reason}
}

// noteAccessDenial audits a refusal at most once an interval per person,
// Enterprise and reason, across replicas, outside the refused request's
// transaction (which rolls back) and without delaying the refusal.
func (s *IdentityService) noteAccessDenial(ep, actor, reason, repositoryID string) {
	if s.accessDenialAuditOff || actor == "" {
		return
	}
	key := ep + "\x00" + actor + "\x00" + reason
	now := time.Now().UTC()
	if last, ok := s.accessDenials.Load(key); ok && now.Sub(last.(time.Time)) < time.Minute {
		return
	}
	s.accessDenials.Store(key, now)
	run := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := s.withIdentity(ctx, func(ctx context.Context) error {
			st, err := s.accessPolicyStore()
			if err != nil {
				return err
			}
			first, err := st.NoteEnterpriseAccessDenial(ctx, ep, actor, reason, now, domain.EnterpriseAccessDenialInterval)
			if err != nil || !first {
				return err
			}
			return s.enterpriseAudit(ctx, ep, actor, "enterprise.access_policy."+reason+"_denied", repositoryID)
		})
		if err != nil {
			log.Printf("enterprise %s: auditing an access policy refusal failed: %v", ep, err)
		}
	}
	if s.accessDenialRunner != nil {
		s.accessDenialRunner(run)
		return
	}
	go run()
}

// GetEnterpriseAccessPolicy is for the Enterprise's owners and admins.
func (s *IdentityService) GetEnterpriseAccessPolicy(ctx context.Context, actor, ep, token string) (EnterpriseAccessPolicyView, error) {
	st, err := s.accessPolicyStore()
	if errors.Is(err, domain.ErrFederationUnavailable) {
		if role, ok := s.EnterpriseRoleOf(ctx, ep, actor); !ok || !role.AtLeast(domain.EnterpriseAdmin) {
			return EnterpriseAccessPolicyView{}, domain.ErrForbidden
		}
		return EnterpriseAccessPolicyView{Policy: domain.DefaultEnterpriseAccessPolicy(ep), Credential: CredentialAssessment{State: "unverified"}}, nil
	}
	if err != nil {
		return EnterpriseAccessPolicyView{}, err
	}
	return identityResult(ctx, s, func(ctx context.Context) (EnterpriseAccessPolicyView, error) {
		role, ok := s.EnterpriseRoleOf(ctx, ep, actor)
		if !ok || !role.AtLeast(domain.EnterpriseAdmin) {
			return EnterpriseAccessPolicyView{}, domain.ErrForbidden
		}
		policy, err := st.GetEnterpriseAccessPolicy(ctx, ep)
		if err != nil {
			return EnterpriseAccessPolicyView{}, err
		}
		return s.accessPolicyView(ctx, policy, role, actor, token)
	})
}

func (s *IdentityService) accessPolicyView(ctx context.Context, policy domain.EnterpriseAccessPolicy, role domain.EnterpriseRole, actor, token string) (EnterpriseAccessPolicyView, error) {
	ep := policy.EnterpriseID
	view := EnterpriseAccessPolicyView{Available: true, Policy: policy, Credential: CredentialAssessment{State: "unverified"}}
	out, proof, err := s.evaluateEnterpriseCredential(ctx, actor, ep, token, false)
	switch {
	case err == nil:
		view.Credential = out
		if out.State == "verified" {
			view.CredentialMFA = policy.RequireMFA && policy.MFASatisfied(proof)
			view.EvidenceAMR = append([]string{}, proof.AMR...)
			view.EvidenceACR = proof.ACR
		}
	case errors.Is(err, domain.ErrForbidden), errors.Is(err, domain.ErrUnauthorized):
	default:
		return EnterpriseAccessPolicyView{}, err
	}
	if role != domain.EnterpriseOwner {
		return view, nil
	}
	rs, err := s.recoveryStore()
	if err != nil {
		return view, nil
	}
	owners, mine, err := s.recoverableOwners(ctx, rs, ep, actor)
	if err != nil {
		return EnterpriseAccessPolicyView{}, err
	}
	view.RecoverableOwners, view.RecoveryReady = owners, mine
	if until, err := s.ownerRepairUntil(ctx, rs, ep, actor, token); err != nil {
		return EnterpriseAccessPolicyView{}, err
	} else if !until.IsZero() {
		view.RepairUntil = &until
	}
	return view, nil
}

// recoverableOwners counts the Enterprise owners who hold a saved (confirmed)
// recovery code, and says whether the actor is one of them.
func (s *IdentityService) recoverableOwners(ctx context.Context, rs outbound.OwnerRecoveryStore, ep, actor string) (int, bool, error) {
	es, err := s.enterpriseStore()
	if err != nil {
		return 0, false, err
	}
	members, err := es.ListEnterpriseMembers(ctx, ep)
	if err != nil {
		return 0, false, err
	}
	count, mine := 0, false
	for _, m := range members {
		if m.Role != domain.EnterpriseOwner {
			continue
		}
		r, err := rs.GetOwnerRecovery(ctx, ep, m.UserID)
		if err != nil {
			return 0, false, err
		}
		if r.State == "ready" && r.ActiveHash != "" {
			count++
			mine = mine || m.UserID == actor
		}
	}
	return count, mine, nil
}

// ownerRepairUntil answers until when this browser holds recovery evidence
// (a redeemed owner recovery code) for the Enterprise, or zero. Only an
// explicit identity repair command may use it.
func (s *IdentityService) ownerRepairUntil(ctx context.Context, rs outbound.OwnerRecoveryStore, ep, actor, token string) (time.Time, error) {
	if role, ok := s.EnterpriseRoleOf(ctx, ep, actor); !ok || role != domain.EnterpriseOwner || !strings.HasPrefix(token, "sess_") {
		return time.Time{}, nil
	}
	sess, err := s.repositories.GetSession(ctx, domain.HashToken(token))
	if errors.Is(err, domain.ErrNotFound) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	now := time.Now().UTC()
	if sess.UserID != actor || sess.Kind != "web" || !now.Before(sess.ExpiresAt) {
		return time.Time{}, nil
	}
	r, err := rs.GetOwnerRecovery(ctx, ep, actor)
	if err != nil {
		return time.Time{}, err
	}
	lease, err := rs.GetOwnerRepairSession(ctx, ep, sess.Token)
	if errors.Is(err, domain.ErrNotFound) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	if lease.UserID != actor || r.State != "consumed" || lease.RecoveryRevision != r.Revision || !now.Before(lease.ExpiresAt) {
		return time.Time{}, nil
	}
	if sess.ExpiresAt.Before(lease.ExpiresAt) {
		return sess.ExpiresAt, nil
	}
	return lease.ExpiresAt, nil
}

func sameAccessPolicy(a, b domain.EnterpriseAccessPolicy) bool {
	return a.RequireSSO == b.RequireSSO && a.RequireMFA == b.RequireMFA && slices.Equal(a.AcceptedAMR, b.AcceptedAMR) && slices.Equal(a.AcceptedACR, b.AcceptedACR)
}

// UpdateEnterpriseAccessPolicy changes the enforced identity policy. Only an
// Enterprise owner may, and only with a credential that passes the policy
// being saved: turning Require SSO or Require MFA on, or changing the
// accepted MFA values, checks the owner's own current credential against the
// new policy, so that nobody saves a policy that locks themselves out. While
// Require SSO is saved on, an Enterprise owner must hold a saved recovery
// code. Turning Require SSO off is the one identity repair command that also
// accepts this browser's recovery evidence (a redeemed recovery code), for an
// identity-provider outage; that use is audited. A stricter policy needs the
// Enterprise plan; relaxing one never does.
func (s *IdentityService) UpdateEnterpriseAccessPolicy(ctx context.Context, actor, ep, token string, in EnterpriseAccessPolicyInput) (EnterpriseAccessPolicyView, error) {
	st, err := s.accessPolicyStore()
	if err != nil {
		return EnterpriseAccessPolicyView{}, err
	}
	rs, err := s.recoveryStore()
	if err != nil {
		return EnterpriseAccessPolicyView{}, err
	}
	return identityResult(ctx, s, func(ctx context.Context) (EnterpriseAccessPolicyView, error) {
		if role, ok := s.EnterpriseRoleOf(ctx, ep, actor); !ok || role != domain.EnterpriseOwner {
			return EnterpriseAccessPolicyView{}, domain.ErrForbidden
		}
		current, err := st.GetEnterpriseAccessPolicy(ctx, ep)
		if err != nil {
			return EnterpriseAccessPolicyView{}, err
		}
		if current.Revision != in.Revision {
			return EnterpriseAccessPolicyView{}, domain.ErrConflict
		}
		next := current
		next.RequireSSO = in.RequireSSO
		next.RequireMFA = in.RequireSSO && in.RequireMFA
		next.AcceptedAMR, next.AcceptedACR = []string{}, []string{}
		if next.RequireMFA {
			next.AcceptedAMR = domain.NormalizeAcceptedValues(in.AcceptedAMR)
			next.AcceptedACR = domain.NormalizeAcceptedValues(in.AcceptedACR)
		}
		if err := next.Validate(); err != nil {
			return EnterpriseAccessPolicyView{}, err
		}
		if sameAccessPolicy(next, current) {
			return s.accessPolicyView(ctx, current, domain.EnterpriseOwner, actor, token)
		}
		if next.Stricter(current) {
			if err := s.requireEnterpriseSettings(ctx, ep); err != nil {
				return EnterpriseAccessPolicyView{}, err
			}
		}
		// The owner's own credential must pass the policy being saved. A
		// policy without Require SSO still needs current verification, or
		// recovery evidence below.
		out, proof, err := s.evaluateEnterpriseCredential(ctx, actor, ep, token, true)
		if err != nil && !errors.Is(err, domain.ErrForbidden) && !errors.Is(err, domain.ErrUnauthorized) {
			return EnterpriseAccessPolicyView{}, err
		}
		verified := err == nil && out.State == "verified"
		recovery := false
		if !verified || !next.MFASatisfied(proof) {
			reason := "sso"
			if verified {
				reason = "mfa"
			}
			if next.RequireSSO {
				return EnterpriseAccessPolicyView{}, &domain.EnterpriseCredentialError{EnterpriseSlug: s.enterpriseSlug(ctx, ep), Reason: reason}
			}
			until, err := s.ownerRepairUntil(ctx, rs, ep, actor, token)
			if err != nil {
				return EnterpriseAccessPolicyView{}, err
			}
			if until.IsZero() {
				return EnterpriseAccessPolicyView{}, &domain.EnterpriseCredentialError{EnterpriseSlug: s.enterpriseSlug(ctx, ep), Reason: reason}
			}
			recovery = true
		}
		if next.RequireSSO {
			owners, _, err := s.recoverableOwners(ctx, rs, ep, actor)
			if err != nil {
				return EnterpriseAccessPolicyView{}, err
			}
			if owners == 0 {
				return EnterpriseAccessPolicyView{}, domain.ErrOwnerRecoveryRequired
			}
		}
		now := time.Now().UTC()
		next.Revision = domain.NewID("ap_")
		next.UpdatedBy = actor
		next.UpdatedAt = &now
		if err := st.PutEnterpriseAccessPolicy(ctx, next); err != nil {
			return EnterpriseAccessPolicyView{}, err
		}
		action := "enterprise.access_policy.updated"
		switch {
		case next.RequireSSO && !current.RequireSSO:
			action = "enterprise.access_policy.sso_enabled"
		case !next.RequireSSO && current.RequireSSO:
			action = "enterprise.access_policy.sso_disabled"
		}
		if err := s.enterpriseAudit(ctx, ep, actor, action, next.Revision); err != nil {
			return EnterpriseAccessPolicyView{}, err
		}
		if recovery {
			if err := s.enterpriseAudit(ctx, ep, actor, "enterprise.recovery.policy_repaired", next.Revision); err != nil {
				return EnterpriseAccessPolicyView{}, err
			}
		}
		return s.accessPolicyView(ctx, next, domain.EnterpriseOwner, actor, token)
	})
}

func (s *IdentityService) enterpriseSlug(ctx context.Context, ep string) string {
	if st, err := s.enterpriseStore(); err == nil {
		if e, err := st.GetEnterprise(ctx, ep); err == nil {
			return e.Slug
		}
	}
	return ep
}
