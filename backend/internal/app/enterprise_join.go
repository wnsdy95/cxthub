package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// enterpriseJoinHistory is how far back the lists of join requests reach.
const enterpriseJoinHistory = 30 * 24 * time.Hour

// EnterpriseJoinView is a join request with what the caller may do with it.
type EnterpriseJoinView struct {
	domain.EnterpriseJoinRequest
	CanAnswer bool `json:"can_answer"`
	CanCancel bool `json:"can_cancel"`
}

// EnterpriseJoins are the join requests of the enterprises and organizations
// the caller owns: those another side sent to them, and those they sent.
type EnterpriseJoins struct {
	Incoming []EnterpriseJoinView `json:"incoming"`
	Sent     []EnterpriseJoinView `json:"sent"`
}

func (s *IdentityService) enterpriseJoinStore() (outbound.EnterpriseJoinStore, error) {
	st, ok := s.repositories.(outbound.EnterpriseJoinStore)
	if !ok || s.organization == nil {
		return nil, domain.ErrForbidden
	}
	return st, nil
}

func (s *IdentityService) ownsEnterprise(ctx context.Context, user, enterpriseID string) bool {
	role, ok := s.EnterpriseRoleOf(ctx, enterpriseID, user)
	return ok && role == domain.EnterpriseOwner
}

func (s *IdentityService) ownsOrganization(ctx context.Context, user, organizationID string) bool {
	role, ok := s.OrganizationRoleOf(ctx, organizationID, user)
	return ok && role == domain.OrganizationOwner
}

// speaksForJoinSide says whether user is an owner of one side of a request.
func (s *IdentityService) speaksForJoinSide(ctx context.Context, user string, r domain.EnterpriseJoinRequest, side string) bool {
	if side == domain.EnterpriseJoinAskedByEnterprise {
		return s.ownsEnterprise(ctx, user, r.EnterpriseID)
	}
	return s.ownsOrganization(ctx, user, r.OrganizationID)
}

func (s *IdentityService) enterpriseJoinView(ctx context.Context, actor string, r domain.EnterpriseJoinRequest, now time.Time) EnterpriseJoinView {
	v := EnterpriseJoinView{EnterpriseJoinRequest: r}
	v.Status = r.StatusAt(now)
	if r.Open(now) {
		v.CanAnswer = s.speaksForJoinSide(ctx, actor, r, r.Answerer())
		v.CanCancel = s.speaksForJoinSide(ctx, actor, r, r.AskedBy)
	}
	// An organization's own reads are for its members, and an enterprise's for
	// its people. The side that asked shows itself to the side it asks; the
	// side asked stays hidden from the asker, who keeps only the slug it
	// typed, until it accepts.
	if v.Status != domain.EnterpriseJoinAccepted {
		switch r.Answerer() {
		case domain.EnterpriseJoinAskedByOrganization:
			if _, member := s.OrganizationRoleOf(ctx, r.OrganizationID, actor); !member {
				v.OrganizationID, v.OrganizationName = "", ""
			}
		default:
			if !s.canReadEnterprise(ctx, r.EnterpriseID, actor) {
				v.EnterpriseID, v.EnterpriseName = "", ""
			}
		}
	}
	return v
}

// RequestOrganizationJoin is an owner of an enterprise asking an organization
// (by its slug) to join it.
func (s *IdentityService) RequestOrganizationJoin(ctx context.Context, actor, enterpriseID, organizationSlug string) (EnterpriseJoinView, error) {
	return identityResult(ctx, s, func(ctx context.Context) (EnterpriseJoinView, error) {
		if !s.ownsEnterprise(ctx, actor, enterpriseID) {
			return EnterpriseJoinView{}, domain.ErrForbidden
		}
		est, err := s.enterpriseStore()
		if err != nil {
			return EnterpriseJoinView{}, err
		}
		enterprise, err := est.GetEnterprise(ctx, enterpriseID)
		if err != nil {
			return EnterpriseJoinView{}, err
		}
		org, err := s.organization.GetOrganizationBySlug(ctx, organizationSlug)
		if err != nil {
			return EnterpriseJoinView{}, err
		}
		return s.requestEnterpriseJoin(ctx, actor, enterprise, org, domain.EnterpriseJoinAskedByEnterprise)
	})
}

// RequestEnterpriseJoin is an owner of an organization asking an enterprise
// (by its slug) to take the organization in.
func (s *IdentityService) RequestEnterpriseJoin(ctx context.Context, actor, organizationID, enterpriseSlug string) (EnterpriseJoinView, error) {
	return identityResult(ctx, s, func(ctx context.Context) (EnterpriseJoinView, error) {
		if !s.ownsOrganization(ctx, actor, organizationID) {
			return EnterpriseJoinView{}, domain.ErrForbidden
		}
		est, err := s.enterpriseStore()
		if err != nil {
			return EnterpriseJoinView{}, err
		}
		enterprise, err := est.GetEnterpriseBySlug(ctx, enterpriseSlug)
		if err != nil {
			return EnterpriseJoinView{}, err
		}
		org, err := s.organization.GetOrganization(ctx, organizationID)
		if err != nil {
			return EnterpriseJoinView{}, err
		}
		return s.requestEnterpriseJoin(ctx, actor, enterprise, org, domain.EnterpriseJoinAskedByOrganization)
	})
}

func (s *IdentityService) requestEnterpriseJoin(ctx context.Context, actor string, enterprise domain.Enterprise, org domain.Organization, side string) (EnterpriseJoinView, error) {
	st, err := s.enterpriseJoinStore()
	if err != nil {
		return EnterpriseJoinView{}, err
	}
	est, err := s.enterpriseStore()
	if err != nil {
		return EnterpriseJoinView{}, err
	}
	// Each side knows whether the organization is already in this
	// enterprise. Whether it is in another one, and whether the enterprise's
	// policy admits it, is checked when the other side accepts: a refusal
	// here would tell the side that asked about the other.
	if prior, err := est.OrganizationEnterprise(ctx, org.ID); err == nil && prior.ID == enterprise.ID {
		return EnterpriseJoinView{}, fmt.Errorf("%w: the organization is already in this enterprise", domain.ErrConflict)
	} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return EnterpriseJoinView{}, err
	}
	now := time.Now().UTC()
	// A request past its expiry no longer holds the pair; it changed when it
	// expired, which is what the lists count from.
	earlier, err := st.ListEnterpriseJoinRequests(ctx, nil, []string{org.ID}, time.Time{})
	if err != nil {
		return EnterpriseJoinView{}, err
	}
	for _, e := range earlier {
		if e.EnterpriseID != enterprise.ID || e.Status != domain.EnterpriseJoinPending {
			continue
		}
		if e.Open(now) {
			return EnterpriseJoinView{}, fmt.Errorf("%w: the organization and the enterprise already have an open join request", domain.ErrConflict)
		}
		e.Status, e.UpdatedAt = domain.EnterpriseJoinExpired, e.ExpiresAt
		if err := st.PutEnterpriseJoinRequest(ctx, e); err != nil {
			return EnterpriseJoinView{}, err
		}
	}
	r := domain.EnterpriseJoinRequest{
		ID: domain.NewID("ej_"), EnterpriseID: enterprise.ID, EnterpriseSlug: enterprise.Slug, EnterpriseName: enterprise.Name,
		OrganizationID: org.ID, OrganizationSlug: org.Slug, OrganizationName: org.Name,
		AskedBy: side, Status: domain.EnterpriseJoinPending, CreatedBy: actor,
		CreatedAt: now, ExpiresAt: now.Add(domain.EnterpriseJoinLifetime), UpdatedAt: now,
	}
	// An owner of both sides consents for both: the organization joins at once.
	if s.speaksForJoinSide(ctx, actor, r, r.Answerer()) {
		if err := s.joinOrganization(ctx, actor, enterprise, org); err != nil {
			return EnterpriseJoinView{}, err
		}
		r.Status, r.ResolvedBy = domain.EnterpriseJoinAccepted, actor
	}
	if err := st.PutEnterpriseJoinRequest(ctx, r); err != nil {
		return EnterpriseJoinView{}, err
	}
	if r.Status == domain.EnterpriseJoinPending {
		if err := s.enterpriseJoinAudit(ctx, r, actor, "join.requested", now); err != nil {
			return EnterpriseJoinView{}, err
		}
	}
	return s.enterpriseJoinView(ctx, actor, r, now), nil
}

// joinAdmits says whether an organization may join an enterprise now: it is
// in no enterprise, and the enterprise's policy admits it.
func (s *IdentityService) joinAdmits(ctx context.Context, enterprise domain.Enterprise, org domain.Organization) error {
	est, err := s.enterpriseStore()
	if err != nil {
		return err
	}
	prior, err := est.OrganizationEnterprise(ctx, org.ID)
	switch {
	case err == nil && prior.ID == enterprise.ID:
		return fmt.Errorf("%w: the organization is already in this enterprise", domain.ErrConflict)
	case err == nil:
		return fmt.Errorf("%w: the organization is in another enterprise", domain.ErrConflict)
	case !errors.Is(err, domain.ErrNotFound):
		return err
	}
	return s.checkEnterpriseOrganizationPolicy(ctx, org, enterprise.Policy)
}

// joinOrganization puts an organization in an enterprise and has the
// storage limits of its space and repositories follow at once.
func (s *IdentityService) joinOrganization(ctx context.Context, actor string, enterprise domain.Enterprise, org domain.Organization) error {
	if err := s.joinAdmits(ctx, enterprise, org); err != nil {
		return err
	}
	if err := s.checkOrganizationDocumentIdentities(ctx, org.ID); err != nil {
		return err
	}
	est, _ := s.enterpriseStore()
	if err := est.SetOrganizationEnterprise(ctx, org.ID, enterprise.ID); err != nil {
		return err
	}
	if err := s.enterpriseAudit(ctx, enterprise.ID, actor, "enterprise.organization.added", org.ID); err != nil {
		return err
	}
	return s.putSpaceStoragePolicies(ctx, org.NamespaceID)
}

func (s *IdentityService) enterpriseJoinAudit(ctx context.Context, r domain.EnterpriseJoinRequest, actor, action string, now time.Time) error {
	if err := s.enterpriseAudit(ctx, r.EnterpriseID, actor, "enterprise.organization."+action, r.OrganizationID); err != nil {
		return err
	}
	return s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, r.OrganizationID, actor, "organization.enterprise."+action, "enterprise", r.EnterpriseID, r.EnterpriseSlug, now))
}

// answerEnterpriseJoin changes a pending request that side's owner may
// change.
func (s *IdentityService) answerEnterpriseJoin(ctx context.Context, actor, id string, cancel bool, change func(domain.EnterpriseJoinRequest, time.Time) (domain.EnterpriseJoinRequest, error)) (EnterpriseJoinView, error) {
	return identityResult(ctx, s, func(ctx context.Context) (EnterpriseJoinView, error) {
		st, err := s.enterpriseJoinStore()
		if err != nil {
			return EnterpriseJoinView{}, err
		}
		r, err := st.GetEnterpriseJoinRequest(ctx, id)
		if err != nil {
			return EnterpriseJoinView{}, err
		}
		answerer, asker := s.speaksForJoinSide(ctx, actor, r, r.Answerer()), s.speaksForJoinSide(ctx, actor, r, r.AskedBy)
		if !answerer && !asker {
			// Neither side's owner learns nothing more than a missing request.
			return EnterpriseJoinView{}, domain.ErrNotFound
		}
		if cancel && !asker || !cancel && !answerer {
			return EnterpriseJoinView{}, domain.ErrForbidden
		}
		now := time.Now().UTC()
		if !r.Open(now) {
			return EnterpriseJoinView{}, fmt.Errorf("%w: the join request is %s", domain.ErrConflict, r.StatusAt(now))
		}
		next, err := change(r, now)
		if err != nil {
			return EnterpriseJoinView{}, err
		}
		next.ResolvedBy, next.UpdatedAt = actor, now
		if err := st.PutEnterpriseJoinRequest(ctx, next); err != nil {
			return EnterpriseJoinView{}, err
		}
		if err := s.enterpriseJoinAudit(ctx, next, actor, "join."+next.Status, now); err != nil {
			return EnterpriseJoinView{}, err
		}
		return s.enterpriseJoinView(ctx, actor, next, now), nil
	})
}

// AcceptEnterpriseJoin joins the organization to the enterprise, checking
// again what the request checked.
func (s *IdentityService) AcceptEnterpriseJoin(ctx context.Context, actor, id string) (EnterpriseJoinView, error) {
	return s.answerEnterpriseJoin(ctx, actor, id, false, func(r domain.EnterpriseJoinRequest, now time.Time) (domain.EnterpriseJoinRequest, error) {
		est, err := s.enterpriseStore()
		if err != nil {
			return r, err
		}
		enterprise, err := est.GetEnterprise(ctx, r.EnterpriseID)
		if err != nil {
			return r, err
		}
		org, err := s.organization.GetOrganization(ctx, r.OrganizationID)
		if err != nil {
			return r, err
		}
		if err := s.joinOrganization(ctx, actor, enterprise, org); err != nil {
			return r, err
		}
		r.Status = domain.EnterpriseJoinAccepted
		return r, nil
	})
}

func (s *IdentityService) DeclineEnterpriseJoin(ctx context.Context, actor, id string) (EnterpriseJoinView, error) {
	return s.answerEnterpriseJoin(ctx, actor, id, false, func(r domain.EnterpriseJoinRequest, _ time.Time) (domain.EnterpriseJoinRequest, error) {
		r.Status = domain.EnterpriseJoinDeclined
		return r, nil
	})
}

func (s *IdentityService) CancelEnterpriseJoin(ctx context.Context, actor, id string) (EnterpriseJoinView, error) {
	return s.answerEnterpriseJoin(ctx, actor, id, true, func(r domain.EnterpriseJoinRequest, _ time.Time) (domain.EnterpriseJoinRequest, error) {
		r.Status = domain.EnterpriseJoinCancelled
		return r, nil
	})
}

// ListEnterpriseJoins lists the join requests of the enterprises and
// organizations the caller owns, from the last 30 days.
func (s *IdentityService) ListEnterpriseJoins(ctx context.Context, actor string) (EnterpriseJoins, error) {
	out := EnterpriseJoins{Incoming: []EnterpriseJoinView{}, Sent: []EnterpriseJoinView{}}
	st, err := s.enterpriseJoinStore()
	if err != nil {
		return out, err
	}
	var enterprises, organizations []string
	if est, err := s.enterpriseStore(); err == nil {
		owned, err := est.ListEnterprisesForUser(ctx, actor)
		if err != nil {
			return out, err
		}
		for _, e := range owned {
			if s.ownsEnterprise(ctx, actor, e.ID) {
				enterprises = append(enterprises, e.ID)
			}
		}
	}
	orgs, err := s.organization.ListOrganizationsForUser(ctx, actor)
	if err != nil {
		return out, err
	}
	for _, o := range orgs {
		if s.ownsOrganization(ctx, actor, o.ID) {
			organizations = append(organizations, o.ID)
		}
	}
	if len(enterprises) == 0 && len(organizations) == 0 {
		return out, nil
	}
	now := time.Now().UTC()
	list, err := st.ListEnterpriseJoinRequests(ctx, enterprises, organizations, now.Add(-enterpriseJoinHistory))
	if err != nil {
		return out, err
	}
	for _, r := range list {
		v := s.enterpriseJoinView(ctx, actor, r, now)
		if s.speaksForJoinSide(ctx, actor, r, r.AskedBy) {
			out.Sent = append(out.Sent, v)
		} else {
			out.Incoming = append(out.Incoming, v)
		}
	}
	return out, nil
}

// RemoveEnterpriseOrganization takes an organization out of an enterprise:
// an owner or admin of the enterprise does it alone. The organization keeps
// its people and repositories and, without a plan of its own, has Free. The
// answer is how many of its people a group of the enterprise had brought to
// it or to one of its teams: they stay too, from now on as if added by hand.
func (s *IdentityService) RemoveEnterpriseOrganization(ctx context.Context, actor, enterpriseID, organizationID string) (int, error) {
	return identityResult(ctx, s, func(ctx context.Context) (int, error) {
		kept := 0
		if role, ok := s.EnterpriseRoleOf(ctx, enterpriseID, actor); !ok || !role.AtLeast(domain.EnterpriseAdmin) {
			return 0, domain.ErrForbidden
		}
		est, err := s.enterpriseStore()
		if err != nil {
			return 0, err
		}
		prior, err := est.OrganizationEnterprise(ctx, organizationID)
		if err != nil {
			return 0, err
		}
		if prior.ID != enterpriseID {
			return 0, domain.ErrNotFound
		}
		org, err := s.organization.GetOrganization(ctx, organizationID)
		if err != nil {
			return 0, err
		}
		if err := s.checkOrganizationDocumentIdentities(ctx, organizationID); err != nil {
			return 0, err
		}
		// An own plan the enterprise's plan covers ends here, if it has
		// not yet: a removed organization is on Free at once.
		if err := s.endSpaceCoveredPlans(ctx, org.NamespaceID); err != nil {
			return 0, err
		}
		if st, err := s.groupAccessStore(); err == nil {
			if kept, err = st.DropIdentityGroupMappingsOf(ctx, organizationID); err != nil {
				return 0, err
			}
		}
		if err := est.SetOrganizationEnterprise(ctx, organizationID, ""); err != nil {
			return 0, err
		}
		target := organizationID
		if kept > 0 {
			target += fmt.Sprintf(":group_people_kept=%d", kept)
		}
		if err := s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.organization.removed", target); err != nil {
			return 0, err
		}
		return kept, s.putSpaceStoragePolicies(ctx, org.NamespaceID)
	})
}

// requireEnterpriseAdmin is the check of what the owners and admins of an
// enterprise see of its organizations.
func (s *IdentityService) requireEnterpriseAdmin(ctx context.Context, actor, enterpriseID string) error {
	if role, ok := s.EnterpriseRoleOf(ctx, enterpriseID, actor); !ok || !role.AtLeast(domain.EnterpriseAdmin) {
		return domain.ErrForbidden
	}
	return nil
}

// EnterpriseOrganizationUsage is, for the owners and admins of an
// enterprise, each organization's name, people, repositories and stored
// bytes: never its repositories' or sessions' content.
func (s *IdentityService) EnterpriseOrganizationUsage(ctx context.Context, actor, enterpriseID string) ([]domain.EnterpriseOrganizationUsage, error) {
	if err := s.requireEnterpriseAdmin(ctx, actor, enterpriseID); err != nil {
		return nil, err
	}
	est, err := s.enterpriseStore()
	if err != nil {
		return nil, err
	}
	orgs, err := est.ListEnterpriseOrganizations(ctx, enterpriseID)
	if err != nil {
		return nil, err
	}
	bytes := map[string]int64{}
	if reader, ok := s.repositories.(outbound.NamespaceStorageReader); ok {
		var namespaces []string
		for _, o := range orgs {
			namespaces = append(namespaces, o.NamespaceID)
		}
		if bytes, err = reader.NamespaceStorageBytes(ctx, namespaces); err != nil {
			return nil, err
		}
	}
	out := []domain.EnterpriseOrganizationUsage{}
	for _, o := range orgs {
		members, err := s.organization.ListOrganizationMembers(ctx, o.ID)
		if err != nil {
			return nil, err
		}
		repositories, err := s.organization.ListRepositoriesForNamespace(ctx, o.NamespaceID)
		if err != nil {
			return nil, err
		}
		out = append(out, domain.EnterpriseOrganizationUsage{OrganizationID: o.ID, NamespaceID: o.NamespaceID, Slug: o.Slug, Name: o.Name,
			People: len(members), Repositories: len(repositories), CurrentBytes: bytes[o.NamespaceID]})
	}
	return out, nil
}

// ListEnterpriseAssignments is, for the owners and admins of an enterprise,
// each of its members with the organizations of the enterprise they belong
// to.
func (s *IdentityService) ListEnterpriseAssignments(ctx context.Context, actor, enterpriseID string) ([]domain.EnterpriseAssignment, error) {
	if err := s.requireEnterpriseAdmin(ctx, actor, enterpriseID); err != nil {
		return nil, err
	}
	est, err := s.enterpriseStore()
	if err != nil {
		return nil, err
	}
	members, err := est.ListEnterpriseMembers(ctx, enterpriseID)
	if err != nil {
		return nil, err
	}
	orgs, err := est.ListEnterpriseOrganizations(ctx, enterpriseID)
	if err != nil {
		return nil, err
	}
	out := []domain.EnterpriseAssignment{}
	for _, m := range members {
		a := domain.EnterpriseAssignment{UserID: m.UserID, Organizations: []domain.EnterpriseAssignedOrganization{}}
		for _, o := range orgs {
			if role, ok := s.OrganizationRoleOf(ctx, o.ID, m.UserID); ok {
				a.Organizations = append(a.Organizations, domain.EnterpriseAssignedOrganization{OrganizationID: o.ID, Role: role})
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// AssignEnterpriseMember is an owner or admin of an enterprise putting one
// of its members in one of its organizations as a member, or taking them
// out. It reads nothing of the organization's content, and so assigns only
// the enterprise's ordinary members: not the caller, nor any other owner or
// admin of the enterprise, whom an organization lets in itself. An
// organization's owners and admins stay the organization's own to change.
func (s *IdentityService) AssignEnterpriseMember(ctx context.Context, actor, enterpriseID, organizationID, target string, assign bool) error {
	return s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.requireEnterpriseAdmin(ctx, actor, enterpriseID); err != nil {
			return err
		}
		est, err := s.enterpriseStore()
		if err != nil {
			return err
		}
		in, err := est.OrganizationEnterprise(ctx, organizationID)
		if err != nil || in.ID != enterpriseID {
			return domain.ErrNotFound
		}
		targetRole, ok := s.EnterpriseRoleOf(ctx, enterpriseID, target)
		if !ok {
			return fmt.Errorf("%w: only a member of the enterprise is assigned to its organizations", domain.ErrValidation)
		}
		// Assigning reads nothing of an organization, so the enterprise's own
		// owners and admins cannot assign themselves or each other: an owner
		// joins explicitly (JoinEnterpriseOrganization), and an organization
		// lets an admin in itself.
		if assign && target == actor {
			return fmt.Errorf("%w: an enterprise administrator does not assign themselves", domain.ErrForbidden)
		}
		if assign && targetRole.AtLeast(domain.EnterpriseAdmin) {
			return fmt.Errorf("%w: the enterprise's owners and admins join an organization only when it adds them", domain.ErrConflict)
		}
		role, member := s.OrganizationRoleOf(ctx, organizationID, target)
		if err := s.checkOrganizationDocumentIdentities(ctx, organizationID); err != nil {
			return err
		}
		now := time.Now().UTC()
		switch {
		case assign && member:
			return nil
		case assign:
			membership := domain.OrganizationMembership{OrganizationID: organizationID, UserID: target, Role: domain.OrganizationMember, CreatedAt: now}
			audit := organizationAudit(ctx, organizationID, actor, "organization.member.updated", "user", target, "assigned by enterprise "+enterpriseID, now)
			if err := s.organization.AddOrganizationMemberWithAudit(ctx, membership, audit); err != nil {
				return err
			}
			return s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.member.assigned", organizationID+":"+target)
		case !member:
			return nil
		case role != domain.OrganizationMember:
			return fmt.Errorf("%w: the organization's owners and admins are changed by the organization", domain.ErrConflict)
		default:
			if err := s.refuseManagedByGroup(ctx, organizationID, "", target); err != nil {
				return err
			}
			audit := organizationAudit(ctx, organizationID, actor, "organization.member.removed", "user", target, "unassigned by enterprise "+enterpriseID, now)
			if err := s.organization.RemoveOrganizationMemberWithAudit(ctx, organizationID, target, audit); err != nil {
				return err
			}
			return s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.member.unassigned", organizationID+":"+target)
		}
	})
}

// JoinEnterpriseOrganization is an owner of an enterprise making themselves an
// owner or a member of one of its organizations, as GitHub's enterprise
// owners do. Until then an enterprise's owners see each organization's name,
// people and storage only; joining is explicit, and it is written to the
// organization's member list and to both audit logs. The enterprise's admins
// do not join this way: an organization adds them itself. Joining again
// changes the caller's own role, but never leaves an organization without an
// owner.
func (s *IdentityService) JoinEnterpriseOrganization(ctx context.Context, actor, enterpriseID, organizationID string, role domain.OrganizationRole) error {
	return s.withIdentity(ctx, func(ctx context.Context) error {
		if role != domain.OrganizationOwner && role != domain.OrganizationMember {
			return domain.ErrValidation
		}
		if !s.ownsEnterprise(ctx, actor, enterpriseID) {
			return domain.ErrForbidden
		}
		est, err := s.enterpriseStore()
		if err != nil {
			return err
		}
		in, err := est.OrganizationEnterprise(ctx, organizationID)
		if err != nil || in.ID != enterpriseID {
			return domain.ErrNotFound
		}
		current, member := s.OrganizationRoleOf(ctx, organizationID, actor)
		if member && current == role {
			return nil
		}
		if member && current == domain.OrganizationOwner {
			members, err := s.organization.ListOrganizationMembers(ctx, organizationID)
			if err != nil {
				return err
			}
			owners := 0
			for _, m := range members {
				if m.Role == domain.OrganizationOwner {
					owners++
				}
			}
			if owners <= 1 {
				return fmt.Errorf("%w: the organization would be left without an owner", domain.ErrConflict)
			}
		}
		if err := s.checkOrganizationDocumentIdentities(ctx, organizationID); err != nil {
			return err
		}
		now := time.Now().UTC()
		membership := domain.OrganizationMembership{OrganizationID: organizationID, UserID: actor, Role: role, CreatedAt: now}
		audit := organizationAudit(ctx, organizationID, actor, "organization.member.updated", "user", actor, "joined as an owner of enterprise "+enterpriseID, now)
		if err := s.organization.AddOrganizationMemberWithAudit(ctx, membership, audit); err != nil {
			return err
		}
		return s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.organization.joined_as_"+string(role), organizationID)
	})
}
