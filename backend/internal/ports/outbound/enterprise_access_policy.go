package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// RepositoryAccessGovernance is the enforced policy of the Enterprise whose
// organization owns a repository, with the Enterprise's address for the
// verification link a refusal names.
type RepositoryAccessGovernance struct {
	Policy         domain.EnterpriseAccessPolicy
	EnterpriseSlug string
}

// EnterpriseAccessPolicies stores Enterprise access policies (PostgreSQL only).
type EnterpriseAccessPolicies interface {
	// GetEnterpriseAccessPolicy answers the default policy when none was saved.
	GetEnterpriseAccessPolicy(context.Context, string) (domain.EnterpriseAccessPolicy, error)
	// PutEnterpriseAccessPolicy requires the identity transaction.
	PutEnterpriseAccessPolicy(context.Context, domain.EnterpriseAccessPolicy) error
	// RepositoryAccessGovernance answers the saved policy of the Enterprise of
	// the organization that owns the repository, in one read, and
	// domain.ErrNotFound when no Enterprise policy governs the repository.
	RepositoryAccessGovernance(context.Context, string) (RepositoryAccessGovernance, error)
	// NoteEnterpriseAccessDenial records that a person was refused for a
	// reason and answers true when no refusal for the same reason was recorded
	// within the interval before now, which the caller then audits. It
	// requires the identity transaction.
	NoteEnterpriseAccessDenial(ctx context.Context, enterpriseID, userID, reason string, now time.Time, interval time.Duration) (bool, error)
}
