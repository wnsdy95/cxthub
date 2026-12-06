package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type OrganizationAuditReader interface {
	OrganizationAuditBefore(context.Context, domain.AuditCursor, int) ([]domain.OrganizationAuditEvent, error)
}

// EnterpriseAuditReader reads one page of an enterprise's audit log, newest
// first, after the cursor.
type EnterpriseAuditReader interface {
	EnterpriseAuditBefore(context.Context, domain.EnterpriseAuditCursor, int) ([]domain.EnterpriseAuditEvent, error)
}
