package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// IdentityGroupStore keeps the groups an enterprise's identity provider
// names and who is in them. Writes require the identity transaction. There
// is no FS emulation.
type IdentityGroupStore interface {
	IdentityTransactions
	// ListIdentityGroups answers a page of the enterprise's groups of one
	// source in the order they were created, and how many match in all. With
	// members, the page ends before it holds more than
	// domain.SCIMMaxListedMembers of them.
	ListIdentityGroups(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, filter domain.SCIMFilter, offset, limit int, members bool) ([]domain.IdentityGroup, int, error)
	GetIdentityGroup(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, id string, members bool) (domain.IdentityGroup, error)
	// PutIdentityGroup inserts a group (Version 1) or replaces the one stored
	// at Version-1; another stored version is a conflict. added and removed
	// are how its members change; g.Members is not read.
	PutIdentityGroup(ctx context.Context, g domain.IdentityGroup, added, removed []string) error
	DeleteIdentityGroup(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, id string) error
	// RemoveIdentityGroupSubject takes a subject out of every group of the
	// source it is in, and counts a change of each.
	RemoveIdentityGroupSubject(ctx context.Context, enterpriseID string, source domain.IdentityGroupSource, subject string, at time.Time) error
	// UnknownSCIMUsers answers the first of ids that are not provisioned
	// identities of the enterprise, at most limit.
	UnknownSCIMUsers(ctx context.Context, enterpriseID string, ids []string, limit int) ([]string, error)
}
