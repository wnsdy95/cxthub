package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// What the groups of an enterprise's identity provider give access to. A
// change of a group or a mapping queues its people in its own transaction,
// which also gives and ends their access when they are few. More people
// follow in further short transactions (domain.IdentityGroupStep), those who
// lose access first, because each holds the lock on all identity changes.
// Until a person's turn, they have the access they had.

// identityGroupRequest is how long a request goes on with the queue before
// it leaves the rest to the worker.
const identityGroupRequest = 5 * time.Second

// identityGroupStepTime is how long one step should hold the lock at most.
const identityGroupStepTime = 600 * time.Millisecond

func (s *IdentityService) groupAccessStore() (outbound.IdentityGroupAccessStore, error) {
	st, ok := s.repositories.(outbound.IdentityGroupAccessStore)
	if !ok || s.organization == nil {
		return nil, domain.ErrSCIMUnavailable
	}
	return st, nil
}

func newGroupChange(g domain.IdentityGroup, cause domain.IdentityGroupCause, by scimActor) domain.IdentityGroupChange {
	if g.Source == "" {
		g.Source = domain.IdentityGroupSCIM
	}
	return domain.IdentityGroupChange{ID: domain.NewID("idgchg_"), Source: g.Source, EnterpriseID: g.EnterpriseID, GroupID: g.ID, GroupName: g.DisplayName, Cause: cause,
		Actor: by.audit, Account: by.account, CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}
}

// stepIdentityGroups works off one step of the enterprise's queue in the
// caller's identity transaction, with its audit events: one for each person
// and organization in the organization's log, naming the group, and one for
// the step in the enterprise's.
func (s *IdentityService) stepIdentityGroups(ctx context.Context, st outbound.IdentityGroupAccessStore, enterpriseID string, people int) (bool, error) {
	now := time.Now().UTC()
	step, err := st.StepIdentityGroups(ctx, enterpriseID, people, now)
	if err != nil {
		return false, err
	}
	changes := map[string]domain.IdentityGroupChange{}
	var order []string
	type total struct{ given, ended int }
	totals := map[string]*total{}
	note := func(a domain.IdentityGroupAccess) (domain.IdentityGroupChange, error) {
		if c, ok := changes[a.ChangeID]; ok {
			return c, nil
		}
		c, err := st.GetIdentityGroupChange(ctx, enterpriseID, a.ChangeID)
		if err != nil {
			return c, err
		}
		changes[c.ID], totals[c.ID] = c, &total{}
		order = append(order, c.ID)
		return c, nil
	}
	var events []domain.OrganizationAuditEvent
	for _, a := range step.Ended {
		c, err := note(a)
		if err != nil {
			return false, err
		}
		totals[c.ID].ended++
		events = append(events, groupAccessAudit(ctx, a, c, false, now))
	}
	for _, a := range step.Given {
		c, err := note(a)
		if err != nil {
			return false, err
		}
		totals[c.ID].given++
		events = append(events, groupAccessAudit(ctx, a, c, true, now))
	}
	if len(events) > 0 {
		if err := st.AppendOrganizationAudits(ctx, events); err != nil {
			return false, err
		}
	}
	for _, id := range order {
		target := fmt.Sprintf("%s:%s:given=%d:ended=%d", changes[id].GroupID, id, totals[id].given, totals[id].ended)
		if err := s.enterpriseAudit(ctx, enterpriseID, changes[id].Actor, "enterprise.group.access_changed", target); err != nil {
			return false, err
		}
	}
	return step.More, s.tellGitHubTeamJoined(ctx, step.Given)
}

// groupAccessAudit is the event of one membership: who, which organization
// or team, by which group, mapping and change.
func groupAccessAudit(ctx context.Context, a domain.IdentityGroupAccess, c domain.IdentityGroupChange, given bool, now time.Time) domain.OrganizationAuditEvent {
	verb, action := "ended", "removed"
	if given {
		verb, action = "given", "updated"
	}
	reason := fmt.Sprintf("%s by group %q (%s", verb, a.GroupName, a.GroupID)
	if a.MappingID != "" {
		reason += ", mapping " + a.MappingID
	}
	reason += ", change " + a.ChangeID + ", " + string(c.Cause) + ")"
	if c.Cause == domain.IdentityGroupAccountUnlinked && !given {
		// No group changed: the person did it.
		reason = "ended: the person unlinked their GitHub account (change " + a.ChangeID + ")"
	}
	if a.ByHand {
		reason += "; the team membership was given by hand and ended with the organization's"
	}
	if a.TeamID == "" {
		return organizationAudit(ctx, a.OrganizationID, c.Account, "organization.member."+action, "user", a.UserID, reason, now)
	}
	return organizationAudit(ctx, a.OrganizationID, c.Account, "team.member."+action, "team", a.TeamID, a.UserID+": "+reason, now)
}

// finishIdentityGroups goes on with the enterprise's queue after the
// change's own transaction, for a bounded time. What it leaves, or cannot
// do, the worker does within a minute: the change itself is stored.
func (s *IdentityService) finishIdentityGroups(ctx context.Context, enterpriseID string) {
	st, err := s.groupAccessStore()
	if err != nil {
		return
	}
	people := domain.IdentityGroupStep / 2
	for until := time.Now().Add(identityGroupRequest); time.Now().Before(until) && ctx.Err() == nil; {
		var took time.Duration
		more, err := identityResult(ctx, s, func(ctx context.Context) (bool, error) {
			started := time.Now()
			defer func() { took = time.Since(started) }()
			return s.stepIdentityGroups(ctx, st, enterpriseID, people)
		})
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("identity groups: enterprise %s: %v; the worker goes on with it", enterpriseID, err)
			}
			return
		}
		if !more {
			return
		}
		people = nextIdentityGroupStep(people, took)
	}
}

// nextIdentityGroupStep fits the next step to how long this one took: a
// person in many mapped groups costs more, and so does a busy database.
func nextIdentityGroupStep(people int, took time.Duration) int {
	switch {
	case took > identityGroupStepTime:
		return max(people/2, 5)
	case took < identityGroupStepTime/3:
		return min(people*2, domain.IdentityGroupStep)
	}
	return people
}

// changeGroupAccess queues what a change of a group means for its people
// and works off the first step. subjects nil means everyone in the group.
func (s *IdentityService) changeGroupAccess(ctx context.Context, c domain.IdentityGroupChange, subjects []string, ends bool) (bool, error) {
	st, err := s.groupAccessStore()
	if err != nil {
		return false, err
	}
	queued, err := st.QueueIdentityGroupChange(ctx, c, subjects, ends)
	if err != nil {
		return false, err
	}
	return s.startIdentityGroups(ctx, st, c.EnterpriseID, queued)
}

// startIdentityGroups gives and ends the access of the people a change
// queued in the change's own transaction, unless they are more than a step:
// storing such a change takes long enough. It says whether some wait.
func (s *IdentityService) startIdentityGroups(ctx context.Context, st outbound.IdentityGroupAccessStore, enterpriseID string, queued int) (bool, error) {
	if queued == 0 || queued > domain.IdentityGroupStep {
		return queued > 0, nil
	}
	return s.stepIdentityGroups(ctx, st, enterpriseID, domain.IdentityGroupStep)
}

// personGroupAccess gives an account the access of the groups its identity
// is in, when it is linked or activated or joins the enterprise, and ends it
// when an admin removes the account from the enterprise (ends).
func (s *IdentityService) personGroupAccess(ctx context.Context, enterpriseID string, by scimActor, user string, ends bool) error {
	st, err := s.groupAccessStore()
	if errors.Is(err, domain.ErrSCIMUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	queued, err := st.QueueIdentityGroupPerson(ctx, newGroupChange(domain.IdentityGroup{EnterpriseID: enterpriseID}, domain.IdentityGroupIdentity, by), user, ends)
	if err != nil {
		return err
	}
	_, err = s.startIdentityGroups(ctx, st, enterpriseID, queued)
	return err
}

// githubPersonGroupAccess brings what GitHub teams give an account up to
// date, in every enterprise, after its person linked or unlinked their GitHub
// account or agreed to it.
func (s *IdentityService) githubPersonGroupAccess(ctx context.Context, cause domain.IdentityGroupCause, user string) error {
	st, err := s.groupAccessStore()
	if errors.Is(err, domain.ErrSCIMUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	enterprises, err := st.IdentityGroupEnterprisesOf(ctx, user)
	if err != nil {
		return err
	}
	for _, id := range enterprises {
		c := newGroupChange(domain.IdentityGroup{EnterpriseID: id, Source: domain.IdentityGroupGitHub}, cause, scimActor{audit: user, account: user})
		queued, err := st.QueueIdentityGroupPerson(ctx, c, user, cause == domain.IdentityGroupAccountUnlinked)
		if err != nil {
			return err
		}
		if _, err = s.startIdentityGroups(ctx, st, id, queued); err != nil {
			return err
		}
	}
	return nil
}

// QueueRestoredOrganizationGroups brings the access by groups up to date
// after a deleted organization of the enterprise was restored with its
// memberships and records: the groups may have changed meanwhile. Reading its
// GitHub teams starts afresh. It runs in the restore's identity transaction,
// last; the worker does the rest.
func (s *IdentityService) QueueRestoredOrganizationGroups(ctx context.Context, actor, enterpriseID, organizationID string) error {
	st, err := s.groupAccessStore()
	if errors.Is(err, domain.ErrSCIMUnavailable) {
		return nil
	}
	if err != nil {
		return err
	}
	if github, err := s.githubGroupStore(); err == nil {
		if err := github.RestartGitHubGroupSource(ctx, organizationID, time.Now()); err != nil {
			return err
		}
	}
	change := newGroupChange(domain.IdentityGroup{EnterpriseID: enterpriseID}, domain.IdentityGroupOrganizationRestored, scimActor{audit: actor, account: actor})
	_, err = st.QueueIdentityGroupOrganization(ctx, change, organizationID)
	return err
}

// refuseManagedByGroup refuses to end by hand what a mapped group gives.
// teamID "" is the organization's own membership.
func (s *IdentityService) refuseManagedByGroup(ctx context.Context, organizationID, teamID, userID string) error {
	st, err := s.groupAccessStore()
	if err != nil {
		return nil
	}
	group, source, err := st.GroupManaging(ctx, organizationID, teamID, userID)
	if err != nil {
		return err
	}
	if group != "" && source == domain.IdentityGroupGitHub {
		return fmt.Errorf("%w (%s)", domain.ErrManagedByGitHubTeam, group)
	}
	if group != "" {
		return fmt.Errorf("%w (%s)", domain.ErrManagedByGroup, group)
	}
	return nil
}

// IdentityGroupView is a group as an enterprise's settings show it.
type IdentityGroupView struct {
	ID          string                        `json:"id"`
	DisplayName string                        `json:"display_name"`
	Source      domain.IdentityGroupSource    `json:"source"`
	UpdatedAt   time.Time                     `json:"updated_at"`
	Mappings    []domain.IdentityGroupMapping `json:"mappings"`
}

// IdentityGroupsView is the groups of an enterprise, the changes of the last
// 30 days that gave or ended access, and who stayed behind.
type IdentityGroupsView struct {
	Available bool                         `json:"available"`
	Groups    []IdentityGroupView          `json:"groups"`
	Changes   []domain.IdentityGroupChange `json:"changes"`
	Stays     []domain.IdentityGroupStay   `json:"stays"`
	// Sources is what is known of reading the mapped GitHub teams of each
	// organization.
	Sources []domain.GitHubGroupSource `json:"sources"`
	// Leavers left an organization by themselves.
	Leavers []domain.IdentityGroupLeaver `json:"leavers"`
	// Unprovisioned is who has access through GitHub teams although the
	// identity provider has not named them; UnprovisionedTotal counts them all.
	Unprovisioned      []domain.UnprovisionedPerson `json:"unprovisioned"`
	UnprovisionedTotal int                          `json:"unprovisioned_total"`
}

// GetIdentityGroups answers an enterprise's owners and admins.
func (s *IdentityService) GetIdentityGroups(ctx context.Context, actor, enterpriseID string) (IdentityGroupsView, error) {
	view := IdentityGroupsView{Groups: []IdentityGroupView{}, Changes: []domain.IdentityGroupChange{}, Stays: []domain.IdentityGroupStay{},
		Sources: []domain.GitHubGroupSource{}, Leavers: []domain.IdentityGroupLeaver{}, Unprovisioned: []domain.UnprovisionedPerson{}}
	if err := s.requireEnterpriseAdmin(ctx, actor, enterpriseID); err != nil {
		return view, err
	}
	st, err := s.groupAccessStore()
	if err != nil || s.scim == nil {
		return view, nil
	}
	view.Available = true
	github, err := s.githubGroupStore()
	if err != nil {
		return view, err
	}
	groups, _, err := st.ListIdentityGroups(ctx, enterpriseID, domain.IdentityGroupSCIM, domain.SCIMFilter{}, 0, domain.SCIMMaxGroups, false)
	if err != nil {
		return view, err
	}
	sources, err := github.ListGitHubGroupSources(ctx, enterpriseID)
	if err != nil {
		return view, err
	}
	view.Sources = append(view.Sources, sources...)
	for _, source := range sources {
		teams, err := github.ListGitHubGroups(ctx, source.OrganizationID, false)
		if err != nil {
			return view, err
		}
		groups = append(groups, teams...)
	}
	mappings, err := st.ListIdentityGroupMappings(ctx, enterpriseID)
	if err != nil {
		return view, err
	}
	of := map[string][]domain.IdentityGroupMapping{}
	for _, m := range mappings {
		of[m.GroupID] = append(of[m.GroupID], m)
	}
	for _, g := range groups {
		view.Groups = append(view.Groups, IdentityGroupView{ID: g.ID, DisplayName: g.DisplayName, Source: g.Source, UpdatedAt: g.UpdatedAt, Mappings: append([]domain.IdentityGroupMapping{}, of[g.ID]...)})
	}
	changes, err := st.ListIdentityGroupChanges(ctx, enterpriseID, domain.IdentityGroupChangesShown)
	if err != nil {
		return view, err
	}
	view.Changes = append(view.Changes, changes...)
	stays, err := st.ListIdentityGroupStays(ctx, enterpriseID, domain.IdentityGroupStaysShown)
	if err != nil {
		return view, err
	}
	person := func(id string) *domain.User {
		user, err := s.repositories.GetUser(ctx, id)
		if err != nil {
			return nil
		}
		user.Email = ""
		return &user
	}
	for _, stay := range stays {
		stay.User = person(stay.UserID)
		view.Stays = append(view.Stays, stay)
	}
	leavers, err := github.ListIdentityGroupLeavers(ctx, enterpriseID, domain.IdentityGroupStaysShown)
	if err != nil {
		return view, err
	}
	for _, leaver := range leavers {
		leaver.User = person(leaver.UserID)
		view.Leavers = append(view.Leavers, leaver)
	}
	people, total, err := github.ListUnprovisionedGitHubPeople(ctx, enterpriseID, domain.IdentityGroupStaysShown)
	if err != nil {
		return view, err
	}
	for _, p := range people {
		p.User = person(p.UserID)
		view.Unprovisioned = append(view.Unprovisioned, p)
	}
	view.UnprovisionedTotal = total
	return view, nil
}

// groupMappingFor checks who maps what: an owner of the enterprise who also
// owns the organization, an organization of that enterprise, a team of that
// organization and a group of the enterprise.
func (s *IdentityService) groupMappingFor(ctx context.Context, st outbound.IdentityGroupAccessStore, actor, enterpriseID, groupID, organizationID, teamID string) (domain.IdentityGroup, domain.IdentityGroupMapping, error) {
	m, err := s.authorizeGroupMapping(ctx, actor, enterpriseID, groupID, organizationID, teamID)
	if err != nil {
		return domain.IdentityGroup{}, m, err
	}
	g, err := st.GetIdentityGroup(ctx, enterpriseID, domain.IdentityGroupSCIM, groupID, false)
	return g, m, err
}

func (s *IdentityService) authorizeGroupMapping(ctx context.Context, actor, enterpriseID, groupID, organizationID, teamID string) (domain.IdentityGroupMapping, error) {
	m := domain.IdentityGroupMapping{ID: domain.NewID("idgmap_"), EnterpriseID: enterpriseID, GroupID: groupID, OrganizationID: organizationID, TeamID: teamID, CreatedBy: actor, CreatedAt: time.Now().UTC()}
	if !s.ownsEnterprise(ctx, actor, enterpriseID) || !s.ownsOrganization(ctx, actor, organizationID) {
		return m, domain.ErrForbidden
	}
	enterprises, err := s.enterpriseStore()
	if err != nil {
		return m, err
	}
	if in, err := enterprises.OrganizationEnterprise(ctx, organizationID); err != nil || in.ID != enterpriseID {
		return m, domain.ErrNotFound
	}
	if teamID != "" {
		if _, err := s.teamForActor(ctx, actor, organizationID, teamID, true); err != nil {
			return m, err
		}
	}
	return m, nil
}

// PreviewIdentityGroupMapping says how many people a mapping would add.
func (s *IdentityService) PreviewIdentityGroupMapping(ctx context.Context, actor, enterpriseID, groupID, organizationID, teamID string) (domain.IdentityGroupPreview, error) {
	st, err := s.groupAccessStore()
	if err != nil {
		return domain.IdentityGroupPreview{}, err
	}
	_, m, err := s.groupMappingFor(ctx, st, actor, enterpriseID, groupID, organizationID, teamID)
	if err != nil {
		return domain.IdentityGroupPreview{}, err
	}
	return st.PreviewIdentityGroupMapping(ctx, m)
}

// MapIdentityGroup maps a group, while the enterprise has the Enterprise
// subscription. Groups go on changing access after a lapse.
func (s *IdentityService) MapIdentityGroup(ctx context.Context, actor, enterpriseID, groupID, organizationID, teamID string) (domain.IdentityGroupMapping, error) {
	st, err := s.groupAccessStore()
	if err != nil {
		return domain.IdentityGroupMapping{}, err
	}
	m, err := identityResult(ctx, s, func(ctx context.Context) (domain.IdentityGroupMapping, error) {
		g, m, err := s.groupMappingFor(ctx, st, actor, enterpriseID, groupID, organizationID, teamID)
		if err != nil {
			return m, err
		}
		return m, s.mapGroup(ctx, st, actor, g, m)
	})
	if err == nil {
		s.finishIdentityGroups(ctx, enterpriseID)
	}
	return m, err
}

// mapGroup stores an authorized mapping of g and gives its people access, in
// the caller's identity transaction.
func (s *IdentityService) mapGroup(ctx context.Context, st outbound.IdentityGroupAccessStore, actor string, g domain.IdentityGroup, m domain.IdentityGroupMapping) error {
	if err := s.requireEnterpriseSettings(ctx, m.EnterpriseID); err != nil {
		return err
	}
	if err := s.checkOrganizationDocumentIdentities(ctx, m.OrganizationID); err != nil {
		return err
	}
	mappings, err := st.ListIdentityGroupMappings(ctx, m.EnterpriseID)
	if err != nil {
		return err
	}
	held := 0
	for _, other := range mappings {
		if other.GroupID != m.GroupID {
			continue
		}
		held++
		if other.OrganizationID == m.OrganizationID && other.TeamID == m.TeamID {
			return fmt.Errorf("%w: the group is mapped to this already", domain.ErrConflict)
		}
	}
	if held >= domain.IdentityGroupMappings {
		return fmt.Errorf("%w: a group is mapped to at most %d organizations and teams", domain.ErrConflict, domain.IdentityGroupMappings)
	}
	if err := st.CreateIdentityGroupMapping(ctx, m); err != nil {
		return err
	}
	if err := s.auditGroupMapping(ctx, actor, "created", m); err != nil {
		return err
	}
	c := newGroupChange(g, domain.IdentityGroupMappingCreated, scimActor{audit: actor, account: actor})
	c.MappingID = m.ID
	_, err = s.changeGroupAccess(ctx, c, nil, false)
	return err
}

func (s *IdentityService) auditGroupMapping(ctx context.Context, actor, what string, m domain.IdentityGroupMapping) error {
	target := m.ID + ":" + m.GroupID + ":" + m.OrganizationID
	if m.TeamID != "" {
		target += ":" + m.TeamID
	}
	if err := s.enterpriseAudit(ctx, m.EnterpriseID, actor, "enterprise.group.mapping_"+what, target); err != nil {
		return err
	}
	return s.organization.AppendOrganizationAudit(ctx, organizationAudit(ctx, m.OrganizationID, actor, "organization.group_mapping."+what, "organization", m.OrganizationID, target, time.Now().UTC()))
}

func (s *IdentityService) ownedGroupMapping(ctx context.Context, st outbound.IdentityGroupAccessStore, actor, enterpriseID, id string) (domain.IdentityGroupMapping, error) {
	if !s.ownsEnterprise(ctx, actor, enterpriseID) {
		return domain.IdentityGroupMapping{}, domain.ErrForbidden
	}
	mappings, err := st.ListIdentityGroupMappings(ctx, enterpriseID)
	if err != nil {
		return domain.IdentityGroupMapping{}, err
	}
	for _, m := range mappings {
		if m.ID == id {
			if !s.ownsOrganization(ctx, actor, m.OrganizationID) {
				return m, domain.ErrForbidden
			}
			return m, nil
		}
	}
	return domain.IdentityGroupMapping{}, domain.ErrNotFound
}

// PreviewIdentityGroupUnmapping says who would lose access.
func (s *IdentityService) PreviewIdentityGroupUnmapping(ctx context.Context, actor, enterpriseID, id string) (domain.IdentityGroupPreview, error) {
	st, err := s.groupAccessStore()
	if err != nil {
		return domain.IdentityGroupPreview{}, err
	}
	m, err := s.ownedGroupMapping(ctx, st, actor, enterpriseID, id)
	if err != nil {
		return domain.IdentityGroupPreview{}, err
	}
	return st.PreviewIdentityGroupUnmapping(ctx, m)
}

// mappedGroup is the group of a mapping, whichever source names it.
func (s *IdentityService) mappedGroup(ctx context.Context, st outbound.IdentityGroupAccessStore, m domain.IdentityGroupMapping) (domain.IdentityGroup, error) {
	g, err := st.GetIdentityGroup(ctx, m.EnterpriseID, domain.IdentityGroupSCIM, m.GroupID, false)
	if !errors.Is(err, domain.ErrNotFound) {
		return g, err
	}
	github, err := s.githubGroupStore()
	if err != nil {
		return g, err
	}
	teams, err := github.ListGitHubGroups(ctx, m.OrganizationID, false)
	if err != nil {
		return g, err
	}
	for _, t := range teams {
		if t.ID == m.GroupID {
			t.EnterpriseID = m.EnterpriseID
			return t, nil
		}
	}
	return g, domain.ErrNotFound
}

// forgetUnmappedGitHubTeam deletes a GitHub team that no mapping names any
// more: it is read for its mappings alone.
func (s *IdentityService) forgetUnmappedGitHubTeam(ctx context.Context, g domain.IdentityGroup) error {
	st, err := s.githubGroupStore()
	if err != nil {
		return err
	}
	mappings, err := st.ListIdentityGroupMappings(ctx, g.EnterpriseID)
	if err != nil {
		return err
	}
	for _, m := range mappings {
		if m.GroupID == g.ID {
			return nil
		}
	}
	return st.DeleteGitHubGroup(ctx, g.ID)
}

// UnmapIdentityGroup removes a mapping and the access only it gave.
func (s *IdentityService) UnmapIdentityGroup(ctx context.Context, actor, enterpriseID, id string) error {
	st, err := s.groupAccessStore()
	if err != nil {
		return err
	}
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		m, err := s.ownedGroupMapping(ctx, st, actor, enterpriseID, id)
		if err != nil {
			return err
		}
		g, err := s.mappedGroup(ctx, st, m)
		if err != nil {
			return err
		}
		c := newGroupChange(g, domain.IdentityGroupMappingRemoved, scimActor{audit: actor, account: actor})
		c.MappingID = m.ID
		queued, err := st.QueueIdentityGroupChange(ctx, c, nil, true)
		if err != nil {
			return err
		}
		if err := st.DeleteIdentityGroupMapping(ctx, enterpriseID, id); err != nil {
			return err
		}
		if err := s.auditGroupMapping(ctx, actor, "removed", m); err != nil {
			return err
		}
		if g.Source == domain.IdentityGroupGitHub {
			if err := s.forgetUnmappedGitHubTeam(ctx, g); err != nil {
				return err
			}
		}
		_, err = s.startIdentityGroups(ctx, st, enterpriseID, queued)
		return err
	})
	if err == nil {
		s.finishIdentityGroups(ctx, enterpriseID)
	}
	return err
}

// RestoreIdentityGroupChange gives back the memberships that a change ended
// in the last 30 days, in the organizations the owner owns. A later
// synchronization does not end them while no group gives them; a group that
// gives one again manages it again. Who the company deactivated or removed,
// who is a member already and whose team is gone are skipped and counted.
func (s *IdentityService) RestoreIdentityGroupChange(ctx context.Context, actor, enterpriseID, changeID string) (domain.IdentityGroupRestored, error) {
	var total domain.IdentityGroupRestored
	st, err := s.groupAccessStore()
	if err != nil {
		return total, err
	}
	if domain.ValidateIdentityGroupChangeID(changeID) != nil {
		return total, domain.ErrNotFound
	}
	memberships := domain.IdentityGroupStep / 2
	for until := time.Now().Add(identityGroupRequest); ; {
		var took time.Duration
		step, err := identityResult(ctx, s, func(ctx context.Context) (domain.IdentityGroupRestored, error) {
			started := time.Now()
			defer func() { took = time.Since(started) }()
			if !s.ownsEnterprise(ctx, actor, enterpriseID) {
				return domain.IdentityGroupRestored{}, domain.ErrForbidden
			}
			c, err := st.GetIdentityGroupChange(ctx, enterpriseID, changeID)
			if err != nil {
				return domain.IdentityGroupRestored{}, err
			}
			now := time.Now().UTC()
			if c.UndoneAt != nil || now.Sub(c.CreatedAt) > domain.IdentityGroupUndo {
				return domain.IdentityGroupRestored{}, fmt.Errorf("%w: the change was undone already, or is older than 30 days", domain.ErrConflict)
			}
			out, restored, err := st.RestoreIdentityGroupChange(ctx, c, actor, memberships, now)
			if err != nil {
				return out, err
			}
			events := make([]domain.OrganizationAuditEvent, 0, len(restored))
			for _, a := range restored {
				reason := fmt.Sprintf("restored by hand after group %q (%s, change %s)", a.GroupName, a.GroupID, a.ChangeID)
				if a.TeamID == "" {
					events = append(events, organizationAudit(ctx, a.OrganizationID, actor, "organization.member.updated", "user", a.UserID, reason, now))
				} else {
					events = append(events, organizationAudit(ctx, a.OrganizationID, actor, "team.member.updated", "team", a.TeamID, a.UserID+": "+reason, now))
				}
			}
			if len(events) > 0 {
				if err := st.AppendOrganizationAudits(ctx, events); err != nil {
					return out, err
				}
			}
			return out, s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.group.access_restored", fmt.Sprintf("%s:%s:organizations=%d:teams=%d", c.GroupID, c.ID, out.Organizations, out.Teams))
		})
		if err != nil {
			return total, err
		}
		total.Organizations, total.Teams, total.Already = total.Organizations+step.Organizations, total.Teams+step.Teams, total.Already+step.Already
		total.Deactivated, total.Gone = total.Deactivated+step.Deactivated, total.Gone+step.Gone
		total.NotOwned, total.More, total.Total, total.Left = step.NotOwned, step.More, step.Total, step.Left
		memberships = nextIdentityGroupStep(memberships, took)
		if !step.More || time.Now().After(until) || ctx.Err() != nil {
			return total, nil
		}
	}
}

// SettleIdentityGroupStay keeps a person who stayed behind, or ends the
// membership, for an owner of the enterprise and of the organization.
func (s *IdentityService) SettleIdentityGroupStay(ctx context.Context, actor, enterpriseID, organizationID, teamID, userID string, keep bool) error {
	st, err := s.groupAccessStore()
	if err != nil {
		return err
	}
	return s.withIdentity(ctx, func(ctx context.Context) error {
		if !s.ownsEnterprise(ctx, actor, enterpriseID) || !s.ownsOrganization(ctx, actor, organizationID) {
			return domain.ErrForbidden
		}
		if err := st.KeepIdentityGroupStay(ctx, enterpriseID, organizationID, teamID, userID); err != nil {
			return err
		}
		target := organizationID + ":" + userID
		if teamID != "" {
			target += ":" + teamID
		}
		if keep {
			return s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.group.stay_kept", target)
		}
		if teamID != "" {
			err = s.RemoveTeamMember(ctx, actor, organizationID, teamID, userID)
		} else {
			err = s.OffboardOrganizationMember(ctx, actor, organizationID, userID, "retain")
		}
		if err != nil {
			return err
		}
		return s.enterpriseAudit(ctx, enterpriseID, actor, "enterprise.group.stay_removed", target)
	})
}

// IdentityGroupWorker goes on with what a request left, tells owners about
// large losses and forgets changes after 30 days.
type IdentityGroupWorker struct {
	service *IdentityService
	store   outbound.IdentityGroupAccessStore
}

// IdentityGroupWorker answers false when the store holds no groups.
func (s *IdentityService) IdentityGroupWorker() (*IdentityGroupWorker, bool) {
	st, err := s.groupAccessStore()
	return &IdentityGroupWorker{service: s, store: st}, err == nil
}

// Process does one pass.
func (w *IdentityGroupWorker) Process(ctx context.Context) error {
	enterprises, err := w.store.PendingIdentityGroupEnterprises(ctx, 50)
	if err != nil {
		return err
	}
	for _, id := range enterprises {
		w.service.finishIdentityGroups(ctx, id)
	}
	for range 20 {
		c, found, err := w.store.ClaimIdentityGroupNotice(ctx, domain.IdentityGroupNotice, time.Now().UTC())
		if err != nil {
			return err
		}
		if !found {
			break
		}
		w.service.notifyGroupLoss(ctx, c)
	}
	_, err = w.store.PruneIdentityGroupChanges(ctx, time.Now().UTC().Add(-domain.IdentityGroupUndo))
	return err
}

// Run does a pass every ten seconds until ctx ends.
func (w *IdentityGroupWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.Process(inbound.WithCorrelation(ctx, domain.NewID("cor_"))); err != nil && ctx.Err() == nil {
				log.Printf("identity groups: %v", err)
			}
		}
	}
}

// notifyGroupLoss tells the enterprise's owners and admins that one change
// ended the access of many people. A failure is only logged.
func (s *IdentityService) notifyGroupLoss(ctx context.Context, c domain.IdentityGroupChange) {
	if s.invitationEmail == nil {
		return
	}
	enterprises, err := s.enterpriseStore()
	if err != nil {
		return
	}
	e, err := enterprises.GetEnterprise(ctx, c.EnterpriseID)
	if err != nil {
		log.Printf("identity groups: enterprise %s: the e-mail about change %s was not sent: %v", c.EnterpriseID, c.ID, err)
		return
	}
	recipients, err := s.auditSinkRecipients(ctx, c.EnterpriseID)
	if err != nil {
		log.Printf("identity groups: enterprise %s: the e-mail about change %s was not sent: %v", c.EnterpriseID, c.ID, err)
		return
	}
	provisioned := false
	if groupUnread(c) {
		if provisioned, err = s.provisioned(ctx, c.EnterpriseID); err != nil {
			log.Printf("identity groups: enterprise %s: the e-mail about change %s was not sent: %v", c.EnterpriseID, c.ID, err)
			return
		}
	}
	for _, to := range recipients {
		if !s.auditSinkMail.allow(to.ID, time.Now()) {
			continue
		}
		message, err := s.groupLossMessage(e, c, provisioned, to.Email)
		if err == nil {
			err = s.queueNotice(ctx, "identity-group-loss/"+c.ID+"/"+domain.HashToken(to.ID), message)
		}
		if err != nil {
			log.Printf("identity groups: enterprise %s: the e-mail about change %s to one owner or admin was not queued: %v", c.EnterpriseID, c.ID, err)
		}
	}
}

// groupUnread says whether the access ended because a GitHub team could not be
// read for GitHubGroupGrace, and not because somebody changed something.
func groupUnread(c domain.IdentityGroupChange) bool {
	return c.Source == domain.IdentityGroupGitHub && c.Cause == domain.IdentityGroupSourceLost
}

// groupLossMessage leads to the changes in the enterprise's settings, where one
// button undoes this one (CHANGES_ID in EnterpriseGroups.tsx). What
// ends after it is another change, so the e-mail says "at least". The one about
// a team that could not be read says that, and how the access comes back
// (provisioned as for githubComebackText).
func (s *IdentityService) groupLossMessage(e domain.Enterprise, c domain.IdentityGroupChange, provisioned bool, to string) (domain.EmailMessage, error) {
	template, group := "access-lost", "group"
	values := map[string]string{
		"count": strconv.Itoa(c.Ended), "enterprise": e.Name,
		"started": emailTime(c.CreatedAt), "change": c.ID, "slug": e.Slug,
	}
	if c.Source == domain.IdentityGroupGitHub {
		template, group = "access-lost-github", "team"
	}
	if groupUnread(c) {
		template, values["comeback"] = "access-lost-github-unreadable", githubComebackText(provisioned)
	}
	values[group] = c.GroupName
	return s.emailMessage(template, to, values)
}
