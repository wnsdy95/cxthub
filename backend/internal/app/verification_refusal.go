package app

import (
	"errors"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// VerificationReason is why an identity verification was refused: a fixed
// word, which the server's log names. It never holds what a provider sent.
type VerificationReason string

const (
	// VerificationOldCompanySignIn: the sign-in the provider reports is older
	// than the request. A provider that keeps its session despite ForceAuthn or
	// max_age=0 does this.
	VerificationOldCompanySignIn VerificationReason = "old_company_sign_in"
	// VerificationNoSignInTime: the provider does not say when the person signed in.
	VerificationNoSignInTime VerificationReason = "no_sign_in_time"
	// VerificationOldLogin: a first link needs a recent login to CXTHub.
	VerificationOldLogin VerificationReason = "old_login"
	// VerificationProviderRefused: the provider sent the browser back with an error.
	VerificationProviderRefused VerificationReason = "provider_refused"
	// VerificationMalformed: the request is not one a provider or this server makes.
	VerificationMalformed VerificationReason = "malformed"
	// VerificationUnknownAttempt: never started, used, or started in another browser.
	VerificationUnknownAttempt VerificationReason = "unknown_attempt"
	// VerificationInvalidProof: the provider's answer does not verify.
	VerificationInvalidProof VerificationReason = "invalid_proof"
	// VerificationNotAllowed: the person has no place in the enterprise.
	VerificationNotAllowed VerificationReason = "not_allowed"
	// VerificationChanged: the connection, its domain or the account's link is
	// not what the attempt began with, or the attempt took too long.
	VerificationChanged VerificationReason = "changed"
	// VerificationUnavailable: this server cannot verify anybody now.
	VerificationUnavailable VerificationReason = "unavailable"
	// VerificationInternal: the server failed.
	VerificationInternal VerificationReason = "internal"
)

// VerificationRefusal is the error of a refused verification. EnterpriseID is
// the one of the attempt, and empty when the request leads to none: until then
// it is only what the request says.
type VerificationRefusal struct {
	EnterpriseID string
	Reason       VerificationReason
	err          error
}

func (r *VerificationRefusal) Error() string { return r.err.Error() }
func (r *VerificationRefusal) Unwrap() error { return r.err }

// verificationStep is where a verification is: the enterprise it is for, and
// what a plain "unauthorized" means there.
type verificationStep struct {
	enterprise string
	reason     VerificationReason
}

func (v verificationStep) refused(err error) error {
	if err == nil {
		return nil
	}
	reason := VerificationInternal
	switch {
	case errors.Is(err, outbound.ErrStaleAuthentication):
		reason = VerificationOldCompanySignIn
	case errors.Is(err, outbound.ErrNoAuthenticationTime):
		reason = VerificationNoSignInTime
	case errors.Is(err, domain.ErrRecentIdentityLogin):
		reason = VerificationOldLogin
	case errors.Is(err, domain.ErrForbidden):
		reason = VerificationNotAllowed
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrVerifiedDomainRequired):
		reason = VerificationChanged
	case errors.Is(err, domain.ErrFederationUnavailable):
		reason = VerificationUnavailable
	case errors.Is(err, domain.ErrUnauthorized), errors.Is(err, domain.ErrValidation):
		reason = v.reason
	}
	return &VerificationRefusal{EnterpriseID: v.enterprise, Reason: reason, err: err}
}

// unverified is the error of a proof the provider's adapter refused. It stays
// "unauthorized", whatever the cause.
func unverified(err error) error {
	return errors.Join(domain.ErrUnauthorized, err)
}
