package app

import (
	"context"
	"strconv"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type auditOperationKey struct{}

func auditOperation(ctx context.Context, action string) context.Context {
	return context.WithValue(ctx, auditOperationKey{}, action)
}

type auditReasonKey struct{}

// auditReason gives a write the reason its audit entry records, such as what
// a setting changed from and to.
func auditReason(ctx context.Context, reason string) context.Context {
	return context.WithValue(ctx, auditReasonKey{}, reason)
}

// Only metadata is logged. Payloads, secret envelopes and webhook URLs are never copied.
func appendRepositoryAudit(ctx context.Context, repositories outbound.RepositoryStore, actor, id, action string) error {
	audit, _ := repositories.(outbound.OrganizationStore)
	for _, source := range []any{repositories, audit} {
		if source != nil && !rootAdapterPresent(source) {
			return domain.ErrValidation
		}
	}
	return appendRepositoryAuditFromSources(ctx, repositories, audit, actor, id, action, "")
}

// appendRepositoryAuditReason is appendRepositoryAudit with the reason the
// entry records, such as what a setting changed from and to.
func appendRepositoryAuditReason(ctx context.Context, repositories outbound.RepositoryStore, actor, id, action, reason string) error {
	audit, _ := repositories.(outbound.OrganizationStore)
	for _, source := range []any{repositories, audit} {
		if source != nil && !rootAdapterPresent(source) {
			return domain.ErrValidation
		}
	}
	return appendRepositoryAuditFromSources(ctx, repositories, audit, actor, id, action, reason)
}

// replacedReportRetentionAuditReason says what the retention period of
// replaced session reports changed from and to, in days, "none" for no time
// limit.
func replacedReportRetentionAuditReason(before, after int) string {
	days := func(value int) string {
		if value == 0 {
			return "none"
		}
		return strconv.Itoa(value)
	}
	return "retention days: " + days(before) + " -> " + days(after)
}
func (s *IdentityService) OrganizationAuditPage(ctx context.Context, actor, org, cursor string, limit int) (domain.OrganizationAuditPage, error) {
	if role, _ := s.OrganizationRoleOf(ctx, org, actor); !role.AtLeast(domain.OrganizationAdmin) {
		return domain.OrganizationAuditPage{}, domain.ErrForbidden
	}
	c, err := domain.DecodeAuditCursor(org, cursor)
	if err != nil {
		return domain.OrganizationAuditPage{}, err
	}
	if limit < 1 || limit > 500 {
		return domain.OrganizationAuditPage{}, domain.ErrValidation
	}
	reader, ok := s.organization.(outbound.OrganizationAuditReader)
	if !ok {
		return domain.OrganizationAuditPage{}, domain.ErrForbidden
	}
	events, err := reader.OrganizationAuditBefore(ctx, c, limit+1)
	if err != nil {
		return domain.OrganizationAuditPage{}, err
	}
	out := domain.OrganizationAuditPage{Events: events}
	if out.Events == nil {
		out.Events = []domain.OrganizationAuditEvent{}
	}
	if len(events) > limit {
		out.Events = events[:limit]
		out.NextCursor = domain.EncodeAuditCursor(events[limit-1])
	}
	return out, nil
}
