package domain

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// EnterpriseAccessPolicy is an Enterprise's enforced identity policy for the
// repositories of its organizations. RequireSSO makes every repository read
// and write need a credential whose credential assessment passes for the
// Enterprise. RequireMFA, only together with RequireSSO, also needs the
// verified evidence to carry one of the accepted signed values: an OIDC
// "amr" value or a SAML AuthnContextClassRef. Nothing else is read as MFA.
type EnterpriseAccessPolicy struct {
	EnterpriseID string     `json:"enterprise_id"`
	Revision     string     `json:"revision"`
	RequireSSO   bool       `json:"require_sso"`
	RequireMFA   bool       `json:"require_mfa"`
	AcceptedAMR  []string   `json:"accepted_amr"`
	AcceptedACR  []string   `json:"accepted_acr"`
	UpdatedBy    string     `json:"updated_by,omitempty"`
	UpdatedAt    *time.Time `json:"updated_at,omitempty"`
}

// EnterpriseAccessDefaultRevision names the policy of an Enterprise that never
// saved one: nothing enforced.
const EnterpriseAccessDefaultRevision = "access-default-v1"

// Limits of the accepted MFA evidence values an owner may list.
const (
	MaxAcceptedMFAValues = 16
	MaxAMRValueLength    = 64
	MaxACRValueLength    = 256
)

// EnterpriseAccessDenialInterval is how often one person's refusals for the
// same reason are written to the Enterprise audit log; refusals in between are
// not, so a client retrying in a loop cannot flood the log.
const EnterpriseAccessDenialInterval = time.Hour

func DefaultEnterpriseAccessPolicy(id string) EnterpriseAccessPolicy {
	return EnterpriseAccessPolicy{EnterpriseID: id, Revision: EnterpriseAccessDefaultRevision, AcceptedAMR: []string{}, AcceptedACR: []string{}}
}

// NormalizeAcceptedValues trims, drops empty values and duplicates and keeps
// the owner's order. Values are compared exactly afterwards: "MFA" is not "mfa".
func NormalizeAcceptedValues(values []string) []string {
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !slices.Contains(out, value) {
			out = append(out, value)
		}
	}
	return out
}

func validAcceptedValue(value string, limit int) bool {
	if value == "" || len(value) > limit {
		return false
	}
	for _, r := range value {
		if r <= 0x20 || r >= 0x7f {
			return false
		}
	}
	return true
}

func (p EnterpriseAccessPolicy) Validate() error {
	if ValidateEnterpriseID(p.EnterpriseID) != nil || ValidateExternalID(p.Revision) != nil {
		return ErrValidation
	}
	if p.RequireMFA && !p.RequireSSO {
		return ErrValidation
	}
	if len(p.AcceptedAMR) > MaxAcceptedMFAValues || len(p.AcceptedACR) > MaxAcceptedMFAValues {
		return ErrValidation
	}
	for _, v := range p.AcceptedAMR {
		if !validAcceptedValue(v, MaxAMRValueLength) {
			return ErrValidation
		}
	}
	for _, v := range p.AcceptedACR {
		if !validAcceptedValue(v, MaxACRValueLength) {
			return ErrValidation
		}
	}
	if p.RequireMFA && len(p.AcceptedAMR) == 0 && len(p.AcceptedACR) == 0 {
		return ErrValidation
	}
	if len(NormalizeAcceptedValues(p.AcceptedAMR)) != len(p.AcceptedAMR) || len(NormalizeAcceptedValues(p.AcceptedACR)) != len(p.AcceptedACR) {
		return ErrValidation
	}
	return nil
}

// MFASatisfied says whether verified evidence meets RequireMFA. OIDC evidence
// passes only with a signed "amr" value the owner accepted; SAML evidence only
// with an accepted AuthnContextClassRef. Without RequireMFA it always passes.
func (p EnterpriseAccessPolicy) MFASatisfied(proof FederationSession) bool {
	if !p.RequireMFA {
		return true
	}
	switch proof.Protocol {
	case "oidc":
		for _, value := range proof.AMR {
			if slices.Contains(p.AcceptedAMR, value) {
				return true
			}
		}
	case "saml":
		return proof.ACR != "" && slices.Contains(p.AcceptedACR, proof.ACR)
	}
	return false
}

// Stricter says whether p enforces something q does not: turning Require SSO
// or Require MFA on, or accepting fewer MFA values. Making a policy stricter
// is a settings change that needs the Enterprise plan; relaxing it never does.
func (p EnterpriseAccessPolicy) Stricter(q EnterpriseAccessPolicy) bool {
	if p.RequireSSO && !q.RequireSSO || p.RequireMFA && !q.RequireMFA {
		return true
	}
	if !p.RequireMFA {
		return false
	}
	for _, v := range q.AcceptedAMR {
		if !slices.Contains(p.AcceptedAMR, v) {
			return true
		}
	}
	for _, v := range q.AcceptedACR {
		if !slices.Contains(p.AcceptedACR, v) {
			return true
		}
	}
	return false
}

// EnterpriseCredentialError refuses a request whose credential does not pass
// an Enterprise access policy. Reason is "sso" (no current verification for
// the Enterprise) or "mfa" (verified, without an accepted MFA value). It names
// the Enterprise's address only: whoever is refused already holds a role in
// the repository.
type EnterpriseCredentialError struct {
	EnterpriseSlug string
	Reason         string
}

func (e *EnterpriseCredentialError) Unwrap() error { return ErrEnterpriseCredentialRequired }

// VerifyPath is the web page where the person verifies this browser and
// approves CLI and MCP credentials for the Enterprise.
func (e *EnterpriseCredentialError) VerifyPath() string {
	return "/enterprises/" + url.PathEscape(e.EnterpriseSlug) + "?tab=identity"
}

func (e *EnterpriseCredentialError) Error() string {
	if e.Reason == "mfa" {
		return fmt.Sprintf("the Enterprise %q requires multi-factor sign-in for this repository: verify again with a multi-factor sign-in at %s (approve CLI and MCP credentials there under \"CLI and MCP identity approvals\")", e.EnterpriseSlug, e.VerifyPath())
	}
	return fmt.Sprintf("the Enterprise %q requires single sign-on for this repository: verify with its identity provider at %s (approve CLI and MCP credentials there under \"CLI and MCP identity approvals\")", e.EnterpriseSlug, e.VerifyPath())
}

// Code is the stable error code clients branch on.
func (e *EnterpriseCredentialError) Code() string {
	if e.Reason == "mfa" {
		return "enterprise_mfa_required"
	}
	return "enterprise_sso_required"
}
