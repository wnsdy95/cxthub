package app

import (
	"context"
	"fmt"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// SetSeatPolicy makes the identity changes that can give a person write
// access count seats against the plan of the space's owner. It is set only
// where billing is configured; without it nothing is counted.
func (s *IdentityService) SetSeatPolicy(policy SeatPolicy) { s.seats = policy }

// guardSeats runs a change between a seat measurement of the space and its
// check, in the caller's transaction, so that a change that gives more people
// write access than the plan covers is rolled back with domain.ErrSeatLimit.
// Every caller is inside an identity or repository metadata transaction.
func (s *IdentityService) guardSeats(ctx context.Context, namespaceID string, change func() error) error {
	check, err := s.seatCheck(ctx, namespaceID)
	if err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	return check(ctx)
}

// seatCheck measures the seats of a space and answers the check to run after
// a change that spans several writes.
func (s *IdentityService) seatCheck(ctx context.Context, namespaceID string) (func(context.Context) error, error) {
	if s.seats == nil || namespaceID == "" {
		return func(context.Context) error { return nil }, nil
	}
	return s.seats.SeatGuard(ctx, namespaceID)
}

// admitInvitation refuses an invitation for write access when the plan of
// the space's owner has no seat left. Acceptance is where guardSeats binds.
func (s *IdentityService) admitInvitation(ctx context.Context, namespaceID, email string) error {
	if s.seats == nil || namespaceID == "" {
		return nil
	}
	return s.seats.AdmitInvitation(ctx, namespaceID, email)
}

func (s *IdentityService) organizationNamespace(ctx context.Context, organizationID string) (string, error) {
	if s.seats == nil || s.organization == nil {
		return "", nil
	}
	organization, err := s.organization.GetOrganization(ctx, organizationID)
	if err != nil {
		return "", err
	}
	return organization.NamespaceID, nil
}

// organizationGrantsWrite says whether an organization role gives write
// access to the organization's repositories: an owner always has it, and
// every member when the organization's default repository role is member or
// above.
func (s *IdentityService) organizationGrantsWrite(ctx context.Context, organizationID string, role domain.OrganizationRole) (bool, error) {
	if role == domain.OrganizationOwner {
		return true, nil
	}
	policy, err := s.effectiveOrganizationPolicy(ctx, organizationID)
	if err != nil {
		return false, err
	}
	return policy.DefaultRepositoryRole != "" && policy.DefaultRepositoryRole.AtLeast(domain.RoleMember), nil
}

// RequireStorageWritable refuses an upload to a repository whose space is
// read-only: it holds what its plan includes, or more after a plan was
// lowered. What the space holds stays readable. Growth past the plan within
// one upload is refused by the storage quota when the upload commits.
func (s *IdentityService) RequireStorageWritable(ctx context.Context, repo domain.ContentHash) error {
	state, ok := s.repositories.(outbound.StorageWriteState)
	if !ok {
		return nil
	}
	usage, found, err := state.StorageWriteState(ctx, repo)
	if err != nil || !found || usage.State != "read_only" {
		return err
	}
	plan := usage.Policy.Plan
	return fmt.Errorf("%w: this space holds %s and its %s plan includes %s; nothing is uploaded until it holds less or its owner's plan includes more (billing settings)",
		domain.ErrStorageLimit, formatBytes(usage.CurrentBytes), plan, formatBytes(storageCap(usage.Policy)))
}

func storageCap(p domain.StoragePolicy) int64 {
	if p.PayAsYouGo && p.MaxBytes != nil {
		return *p.MaxBytes
	}
	if p.MaxBytes != nil {
		return min(p.IncludedBytes, *p.MaxBytes)
	}
	return p.IncludedBytes
}

func formatBytes(n int64) string {
	switch {
	case n >= domain.TiB:
		return fmt.Sprintf("%.1f TiB", float64(n)/float64(domain.TiB))
	case n >= domain.GiB:
		return fmt.Sprintf("%.1f GiB", float64(n)/float64(domain.GiB))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	}
	return fmt.Sprintf("%d bytes", n)
}
