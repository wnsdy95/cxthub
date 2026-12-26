package app

import (
	"errors"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func TestVerificationRefusalNamesTheReason(t *testing.T) {
	at := verificationStep{enterprise: "ent_x", reason: VerificationInvalidProof}
	if err := at.refused(nil); err != nil {
		t.Fatal(err)
	}
	broken := errors.New("connection reset")
	for _, tc := range []struct {
		err  error
		want VerificationReason
	}{
		{unverified(outbound.ErrStaleAuthentication), VerificationOldCompanySignIn},
		{unverified(outbound.ErrNoAuthenticationTime), VerificationNoSignInTime},
		{unverified(errors.New("signature")), VerificationInvalidProof},
		{domain.ErrUnauthorized, VerificationInvalidProof},
		{domain.ErrValidation, VerificationInvalidProof},
		{domain.ErrRecentIdentityLogin, VerificationOldLogin},
		{domain.ErrForbidden, VerificationNotAllowed},
		{domain.ErrConflict, VerificationChanged},
		{domain.ErrNotFound, VerificationChanged},
		{domain.ErrVerifiedDomainRequired, VerificationChanged},
		{domain.ErrFederationUnavailable, VerificationUnavailable},
		{broken, VerificationInternal},
	} {
		var refusal *VerificationRefusal
		if err := at.refused(tc.err); !errors.As(err, &refusal) || refusal.Reason != tc.want || refusal.EnterpriseID != "ent_x" || !errors.Is(err, tc.err) {
			t.Errorf("%v: %+v, want %s", tc.err, refusal, tc.want)
		}
	}
	if !errors.Is(unverified(outbound.ErrStaleAuthentication), domain.ErrUnauthorized) {
		t.Error("a refused proof is no longer unauthorized")
	}
}
