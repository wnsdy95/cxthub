package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// SCIM Groups of an enterprise. The identity provider says which groups it
// has and which provisioned identities are in them. A group gives access only
// where an owner mapped it (identity_group_access.go). Every change commits
// with its audit event in the identity transaction.

func (s *IdentityService) scimGroupStore() (outbound.EnterpriseSCIMStore, outbound.IdentityGroupStore, error) {
	st, err := s.scimStore()
	if err != nil {
		return nil, nil, err
	}
	groups, ok := s.repositories.(outbound.IdentityGroupStore)
	if !ok {
		return nil, nil, domain.ErrSCIMUnavailable
	}
	return st, groups, nil
}

// ListSCIMGroups answers a page of the enterprise's groups: startIndex is
// 1-based, count at most SCIMMaxResults. With members, a page may end
// earlier (SCIMMaxListedMembers).
func (s *IdentityService) ListSCIMGroups(ctx context.Context, token domain.SCIMToken, filter domain.SCIMFilter, startIndex, count int, members bool) ([]domain.IdentityGroup, int, error) {
	_, groups, err := s.scimGroupStore()
	if err != nil {
		return nil, 0, err
	}
	return groups.ListIdentityGroups(ctx, token.EnterpriseID, domain.IdentityGroupSCIM, filter, max(startIndex, 1)-1, min(max(count, 0), domain.SCIMMaxResults), members)
}

func (s *IdentityService) GetSCIMGroup(ctx context.Context, token domain.SCIMToken, id string, members bool) (domain.IdentityGroup, error) {
	_, groups, err := s.scimGroupStore()
	if err != nil {
		return domain.IdentityGroup{}, err
	}
	return groups.GetIdentityGroup(ctx, token.EnterpriseID, domain.IdentityGroupSCIM, id, members)
}

// CreateSCIMGroup records a group and its members.
func (s *IdentityService) CreateSCIMGroup(ctx context.Context, token domain.SCIMToken, in domain.SCIMGroupInput) (domain.IdentityGroup, error) {
	st, groups, err := s.scimGroupStore()
	if err != nil {
		return domain.IdentityGroup{}, err
	}
	return identityResult(ctx, s, func(ctx context.Context) (domain.IdentityGroup, error) {
		if err := s.scimToken(ctx, st, token); err != nil {
			return domain.IdentityGroup{}, err
		}
		_, total, err := groups.ListIdentityGroups(ctx, token.EnterpriseID, domain.IdentityGroupSCIM, domain.SCIMFilter{}, 0, 0, false)
		if err != nil {
			return domain.IdentityGroup{}, err
		}
		if total >= domain.SCIMMaxGroups {
			return domain.IdentityGroup{}, &domain.SCIMError{Status: 403, Detail: fmt.Sprintf("an enterprise holds at most %d groups; delete one first", domain.SCIMMaxGroups)}
		}
		now := time.Now().UTC()
		next := in.Apply(domain.IdentityGroup{ID: domain.NewID("idgrp_"), EnterpriseID: token.EnterpriseID, Source: domain.IdentityGroupSCIM, Members: []string{}, Version: 1, CreatedAt: now, UpdatedAt: now})
		if err := putSCIMGroup(ctx, groups, next, next.Members, nil); err != nil {
			return domain.IdentityGroup{}, err
		}
		return next, s.enterpriseAudit(ctx, token.EnterpriseID, token.Actor(), "enterprise.scim.group_created", next.ID)
	})
}

// ReplaceSCIMGroup replaces a group's attributes (PUT). The ones the
// provider left out stay as they are, members included.
func (s *IdentityService) ReplaceSCIMGroup(ctx context.Context, token domain.SCIMToken, id, ifMatch string, in domain.SCIMGroupInput) (domain.IdentityGroup, error) {
	return s.changeSCIMGroup(ctx, token, id, ifMatch, func(old domain.IdentityGroup) (domain.IdentityGroup, error) {
		return in.Apply(old), nil
	})
}

// PatchSCIMGroup applies a PATCH, all of it or nothing.
func (s *IdentityService) PatchSCIMGroup(ctx context.Context, token domain.SCIMToken, id, ifMatch string, ops []domain.SCIMPatchOperation) (domain.IdentityGroup, error) {
	return s.changeSCIMGroup(ctx, token, id, ifMatch, func(old domain.IdentityGroup) (domain.IdentityGroup, error) {
		return domain.ApplySCIMGroupPatch(old, ops)
	})
}

func (s *IdentityService) changeSCIMGroup(ctx context.Context, token domain.SCIMToken, id, ifMatch string, change func(domain.IdentityGroup) (domain.IdentityGroup, error)) (domain.IdentityGroup, error) {
	st, groups, err := s.scimGroupStore()
	if err != nil {
		return domain.IdentityGroup{}, err
	}
	more := false
	out, err := identityResult(ctx, s, func(ctx context.Context) (domain.IdentityGroup, error) {
		if err := s.scimToken(ctx, st, token); err != nil {
			return domain.IdentityGroup{}, err
		}
		old, err := groups.GetIdentityGroup(ctx, token.EnterpriseID, domain.IdentityGroupSCIM, id, true)
		if err != nil {
			return domain.IdentityGroup{}, err
		}
		if !old.MatchesETag(ifMatch) {
			return domain.IdentityGroup{}, domain.ErrSCIMPrecondition
		}
		next, err := change(old)
		if err != nil {
			return domain.IdentityGroup{}, err
		}
		added, removed := next.MembersChanged(old)
		renamed := next.DisplayName != old.DisplayName || next.SourceID != old.SourceID
		members := len(added)+len(removed) > 0
		if !renamed && !members {
			return old, nil
		}
		next.Version, next.UpdatedAt = old.Version+1, time.Now().UTC()
		if err := putSCIMGroup(ctx, groups, next, added, removed); err != nil {
			return domain.IdentityGroup{}, err
		}
		if renamed {
			if err := s.enterpriseAudit(ctx, token.EnterpriseID, token.Actor(), "enterprise.scim.group_updated", next.ID); err != nil {
				return domain.IdentityGroup{}, err
			}
		}
		if members {
			target := next.ID + ":added=" + strconv.Itoa(len(added)) + ":removed=" + strconv.Itoa(len(removed))
			if err := s.enterpriseAudit(ctx, token.EnterpriseID, token.Actor(), "enterprise.scim.group_members_changed", target); err != nil {
				return domain.IdentityGroup{}, err
			}
			if more, err = s.changedSCIMGroupMembers(ctx, token, next, added, removed); err != nil {
				return domain.IdentityGroup{}, err
			}
		}
		return next, nil
	})
	if err == nil && more {
		s.finishIdentityGroups(ctx, token.EnterpriseID)
	}
	return out, err
}

// changedSCIMGroupMembers gives and ends the access of who joined and left a
// mapped group, and says whether some still wait.
func (s *IdentityService) changedSCIMGroupMembers(ctx context.Context, token domain.SCIMToken, g domain.IdentityGroup, added, removed []string) (bool, error) {
	st, err := s.groupAccessStore()
	if err != nil {
		return false, err
	}
	c, queued := newGroupChange(g, domain.IdentityGroupMembersChanged, scimActorOf(token)), 0
	for _, people := range []struct {
		subjects []string
		ends     bool
	}{{removed, true}, {added, false}} {
		if len(people.subjects) == 0 {
			continue
		}
		some, err := st.QueueIdentityGroupChange(ctx, c, people.subjects, people.ends)
		if err != nil {
			return false, err
		}
		queued += some
	}
	return s.startIdentityGroups(ctx, st, token.EnterpriseID, queued)
}

// putSCIMGroup stores a group whose new members are all provisioned
// identities of its enterprise; otherwise it changes nothing.
func putSCIMGroup(ctx context.Context, groups outbound.IdentityGroupStore, g domain.IdentityGroup, added, removed []string) error {
	if err := g.Validate(); err != nil {
		return err
	}
	if len(added) > 0 {
		unknown, err := groups.UnknownSCIMUsers(ctx, g.EnterpriseID, added, 5)
		if err != nil {
			return err
		}
		if len(unknown) > 0 {
			return &domain.SCIMError{Status: 400, Type: "invalidValue", Detail: "not a User of this SCIM service: " + strings.Join(unknown, ", ") + "; provision the people before the group"}
		}
	}
	err := groups.PutIdentityGroup(ctx, g, added, removed)
	if errors.Is(err, domain.ErrConflict) && strings.Contains(err.Error(), "unique") {
		return &domain.SCIMError{Status: 409, Type: "uniqueness", Detail: "another group of this enterprise has this displayName or externalId"}
	}
	return err
}

// DeleteSCIMGroup deletes a group with its mappings, and ends the access
// that only it gave.
func (s *IdentityService) DeleteSCIMGroup(ctx context.Context, token domain.SCIMToken, id, ifMatch string) error {
	st, groups, err := s.scimGroupStore()
	if err != nil {
		return err
	}
	access, err := s.groupAccessStore()
	if err != nil {
		return err
	}
	more := false
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.scimToken(ctx, st, token); err != nil {
			return err
		}
		old, err := groups.GetIdentityGroup(ctx, token.EnterpriseID, domain.IdentityGroupSCIM, id, false)
		if err != nil {
			return err
		}
		if !old.MatchesETag(ifMatch) {
			return domain.ErrSCIMPrecondition
		}
		queued, err := access.QueueIdentityGroupChange(ctx, newGroupChange(old, domain.IdentityGroupDeleted, scimActorOf(token)), nil, true)
		if err != nil {
			return err
		}
		if err := groups.DeleteIdentityGroup(ctx, token.EnterpriseID, domain.IdentityGroupSCIM, id); err != nil {
			return err
		}
		if err := s.enterpriseAudit(ctx, token.EnterpriseID, token.Actor(), "enterprise.scim.group_deleted", id); err != nil {
			return err
		}
		more, err = s.startIdentityGroups(ctx, access, token.EnterpriseID, queued)
		return err
	})
	if err == nil && more {
		s.finishIdentityGroups(ctx, token.EnterpriseID)
	}
	return err
}
