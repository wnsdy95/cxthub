package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// EnterpriseIPPolicyStore keeps enterprise IP allowlists. Changes run in the
// identity transaction; the reads run on every repository request, also in
// the read-only MCP server.
type EnterpriseIPPolicyStore interface {
	// GetEnterpriseIPPolicy answers the enterprise's list, or
	// domain.ErrNotFound when it never had one.
	GetEnterpriseIPPolicy(ctx context.Context, enterpriseID string) (domain.EnterpriseIPPolicy, error)
	// PutEnterpriseIPPolicy inserts or replaces the list.
	PutEnterpriseIPPolicy(ctx context.Context, policy domain.EnterpriseIPPolicy) error
	// RepositoryIPPolicy answers the list of the enterprise whose
	// organization owns the repository, or domain.ErrNotFound when the
	// repository belongs to no enterprise that is not deleted, or the
	// enterprise has no list.
	RepositoryIPPolicy(ctx context.Context, repositoryID string) (domain.EnterpriseIPPolicy, error)
	// MarkEnterpriseIPDenial notes that the list refused actor at address at
	// the given time, and reports whether the refusal is to be recorded in
	// the audit log: no refusal of the same actor and address was recorded
	// within window.
	MarkEnterpriseIPDenial(ctx context.Context, enterpriseID, actor, address string, at time.Time, window time.Duration) (bool, error)
	// EnterpriseIPPolicyRightsMissing names the rights on the tables of
	// migration 0199 this database account needs and lacks: writes when
	// write is true, reads otherwise.
	EnterpriseIPPolicyRightsMissing(ctx context.Context, write bool) ([]string, error)
}
