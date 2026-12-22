package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// GitHub teams that an owner mapped to the organization connected to GitHub.
// They are groups like a provider's (identity_group_access.go), but the
// server reads them: every five minutes, and at once after a webhook. Only a
// complete read changes anything, and nobody loses access by a single one.

func (s *IdentityService) githubGroupStore() (outbound.GitHubGroupStore, error) {
	st, ok := s.repositories.(outbound.GitHubGroupStore)
	if !ok || s.organization == nil {
		return nil, domain.ErrSCIMUnavailable
	}
	return st, nil
}

// githubTeamActor is who the logs name for what a GitHub team does.
func githubTeamActor(src domain.GitHubGroupSource) scimActor {
	return scimActor{audit: "github", account: src.MappedBy}
}

// GitHubGroupWorker reads the mapped GitHub teams.
type GitHubGroupWorker struct {
	github *GitHubConnections
	store  outbound.GitHubGroupStore
	now    func() time.Time
}

// GroupWorker answers false when the store holds no groups.
func (g *GitHubConnections) GroupWorker() (*GitHubGroupWorker, bool) {
	st, err := g.id.githubGroupStore()
	return &GitHubGroupWorker{github: g, store: st, now: func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }}, err == nil
}

// Run does a pass every twenty seconds until ctx ends.
func (w *GitHubGroupWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.Process(inbound.WithCorrelation(ctx, domain.NewID("cor_"))); err != nil && ctx.Err() == nil {
				log.Printf("GitHub teams: %v", err)
			}
		}
	}
}

// Process reads the organizations that are due, at most twenty.
func (w *GitHubGroupWorker) Process(ctx context.Context) error {
	var failures []error
	for range 20 {
		var src domain.GitHubGroupSource
		found := false
		if err := w.github.id.withIdentity(ctx, func(ctx context.Context) (err error) {
			src, found, err = w.store.ClaimGitHubGroupSource(ctx, w.now(), 2*time.Minute)
			return err
		}); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if !found {
			break
		}
		if err := w.read(ctx, src); err != nil {
			failures = append(failures, fmt.Errorf("organization %s: %w", src.OrganizationID, err))
		}
	}
	return errors.Join(failures...)
}

// githubTeamsRead is one complete read: the organization's teams by ID and,
// for the mapped ones among them, the accounts in them.
type githubTeamsRead struct {
	teams   map[string]domain.GitHubTeam
	members map[string][]string
}

func (w *GitHubGroupWorker) readTeams(ctx context.Context, c domain.GitHubConnection, groups []domain.IdentityGroup) (githubTeamsRead, error) {
	out := githubTeamsRead{teams: map[string]domain.GitHubTeam{}, members: map[string][]string{}}
	remote := w.github.remote
	inst, err := remote.Installation(ctx, c.Installation.ID)
	if err != nil {
		return out, err
	}
	if inst.ID != c.Installation.ID || inst.AccountID != c.Installation.AccountID || inst.Kind != "Organization" {
		return out, domain.ErrIntegrity
	}
	if inst.Suspended {
		return out, errGitHubSuspended
	}
	teams, err := remote.Teams(ctx, inst.ID, inst.Login)
	if err != nil {
		return out, err
	}
	for _, t := range teams {
		out.teams[strconv.FormatInt(t.ID, 10)] = t
	}
	for _, g := range groups {
		if t, ok := out.teams[g.SourceID]; ok {
			if out.members[g.SourceID], err = githubTeamAccounts(ctx, remote, inst, t); err != nil {
				if errors.Is(err, domain.ErrNotFound) {
					// Deleted or renamed since the list: the next read says.
					err = &domain.GitHubError{Reason: domain.GitHubFailureUnavailable, Status: 404, Err: errors.New("a team changed while it was read")}
				}
				return out, err
			}
		}
	}
	return out, nil
}

// githubTeamAccounts is the accounts in a team, sorted and each once: a page
// may repeat one when the team changes meanwhile.
func githubTeamAccounts(ctx context.Context, remote outbound.GitHubApp, inst domain.GitHubInstallation, t domain.GitHubTeam) ([]string, error) {
	ids, err := remote.TeamMembers(ctx, inst.ID, inst.Login, t.Slug)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strconv.FormatInt(id, 10)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

var errGitHubSuspended = fmt.Errorf("the GitHub App is suspended: %w", domain.ErrForbidden)

// githubLoss says whether a failed read means that the teams are out of
// reach, and why. A failure of the server's own credentials, or of GitHub, is
// none until it lasts.
func githubLoss(err error, src domain.GitHubGroupSource, now time.Time) string {
	reason, _ := domain.GitHubFailureOf(err)
	switch {
	case reason == domain.GitHubFailureAppAuth:
		return ""
	case errors.Is(err, errGitHubSuspended):
		return "suspended"
	case errors.Is(err, domain.ErrNotFound):
		return "removed"
	case errors.Is(err, domain.ErrForbidden):
		return "refused"
	case now.Sub(src.ReadAt) > domain.GitHubGroupUnreachable:
		return "unreachable"
	}
	return ""
}

func (w *GitHubGroupWorker) read(ctx context.Context, src domain.GitHubGroupSource) error {
	c, err := w.github.store.GetGitHubConnection(ctx, src.NamespaceID)
	// Connected to another GitHub organization, the old one's teams are as
	// much out of reach as without a connection.
	if errors.Is(err, domain.ErrNotFound) || err == nil && (!c.Enabled || c.Installation.AccountID != src.AccountID) {
		return w.lost(ctx, src, "disconnected")
	}
	if err != nil {
		return err
	}
	groups, err := w.store.ListGitHubGroups(ctx, src.OrganizationID, true)
	if err != nil {
		return err
	}
	first, err := w.readTeams(ctx, c, groups)
	second := first
	if err == nil && first.takes(groups) {
		// A list of several pages can miss somebody who is there while it
		// changes. Only who is missing twice loses access.
		second, err = w.readTeams(ctx, c, groups)
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if reason := githubLoss(err, src, w.now()); reason != "" {
			return w.lost(ctx, src, reason)
		}
		if src.LostAt != nil {
			// Lost before, and still not read: its time goes on.
			return w.lost(ctx, src, src.LostReason)
		}
		log.Printf("GitHub teams: organization %s: not read: %v; what the teams gave stays", src.OrganizationID, err)
		return w.github.id.withIdentity(ctx, func(ctx context.Context) error {
			src, mapped, err := w.current(ctx, src)
			if err != nil || !mapped {
				return err
			}
			return w.store.PutGitHubGroupSource(ctx, src, w.now().Add(domain.GitHubGroupRetry))
		})
	}
	more := false
	err = w.github.id.withIdentity(ctx, func(ctx context.Context) error {
		src, mapped, err := w.current(ctx, src)
		if err != nil || !mapped {
			return err
		}
		now := w.now()
		current, err := w.github.store.GetGitHubConnection(ctx, src.NamespaceID)
		if err != nil {
			return err
		}
		if !current.Enabled || current.Installation.ID != c.Installation.ID || current.Installation.AccountID != src.AccountID {
			return w.store.PutGitHubGroupSource(ctx, src, now)
		}
		stored, err := w.store.ListGitHubGroups(ctx, src.OrganizationID, true)
		if err != nil {
			return err
		}
		queued := 0
		for _, g := range stored {
			if !slices.ContainsFunc(groups, func(old domain.IdentityGroup) bool { return old.ID == g.ID && old.Version == g.Version }) {
				continue // Mapped or changed meanwhile: the next read's.
			}
			g.EnterpriseID = src.EnterpriseID
			some, err := w.apply(ctx, src, g, first, second, now)
			if err != nil {
				return err
			}
			queued += some
		}
		if src.LostAt != nil {
			if err := w.github.id.enterpriseAudit(ctx, src.EnterpriseID, "github", "enterprise.group.source_recovered", src.OrganizationID); err != nil {
				return err
			}
		}
		src.ReadAt, src.LostAt, src.LostReason, src.EndedAt = now, nil, "", nil
		if err := w.store.PutGitHubGroupSource(ctx, src, now.Add(domain.GitHubGroupRead)); err != nil {
			return err
		}
		more, err = w.github.id.startIdentityGroups(ctx, w.store, src.EnterpriseID, queued)
		return err
	})
	if err == nil && more {
		w.github.id.finishIdentityGroups(ctx, src.EnterpriseID)
	}
	return err
}

// current is what is stored of the organization now. A read takes a while:
// meanwhile the last team may have been unmapped, teams of another GitHub
// organization mapped, or the organization restored.
func (w *GitHubGroupWorker) current(ctx context.Context, src domain.GitHubGroupSource) (domain.GitHubGroupSource, bool, error) {
	sources, err := w.store.ListGitHubGroupSources(ctx, src.EnterpriseID)
	if err != nil {
		return src, false, err
	}
	at := slices.IndexFunc(sources, func(s domain.GitHubGroupSource) bool {
		return s.OrganizationID == src.OrganizationID && s.AccountID == src.AccountID
	})
	if at < 0 {
		return src, false, nil
	}
	return sources[at], true, nil
}

// takes says whether the read would take access from somebody.
func (r githubTeamsRead) takes(groups []domain.IdentityGroup) bool {
	for _, g := range groups {
		if _, ok := r.teams[g.SourceID]; !ok {
			return true
		}
		if _, removed := (domain.IdentityGroup{Members: r.members[g.SourceID]}).MembersChanged(g); len(removed) > 0 {
			return true
		}
	}
	return false
}

// apply stores what two reads say of a team, and queues who joined and left.
func (w *GitHubGroupWorker) apply(ctx context.Context, src domain.GitHubGroupSource, g domain.IdentityGroup, first, second githubTeamsRead, now time.Time) (int, error) {
	_, inFirst := first.teams[g.SourceID]
	team, inSecond := second.teams[g.SourceID]
	by := githubTeamActor(src)
	if !inFirst && !inSecond {
		queued, err := w.store.QueueIdentityGroupChange(ctx, newGroupChange(g, domain.IdentityGroupDeleted, by), nil, true)
		if err != nil {
			return 0, err
		}
		if err := w.store.DeleteGitHubGroup(ctx, g.ID); err != nil {
			return 0, err
		}
		return queued, w.github.id.enterpriseAudit(ctx, src.EnterpriseID, by.audit, "enterprise.group.github_team_deleted", g.ID+":"+g.SourceID)
	}
	if !inFirst || !inSecond {
		return 0, nil // The reads differ: the next one's.
	}
	next := g
	next.DisplayName = githubTeamName(team)
	next.Members = append(slices.Clone(first.members[g.SourceID]), second.members[g.SourceID]...)
	slices.Sort(next.Members)
	next.Members = slices.Compact(next.Members)
	added, removed := next.MembersChanged(g)
	if next.DisplayName == g.DisplayName && len(added)+len(removed) == 0 {
		return 0, nil
	}
	next.Version, next.UpdatedAt = g.Version+1, now
	if err := w.store.PutGitHubGroup(ctx, next, added, removed); err != nil {
		return 0, err
	}
	if len(added)+len(removed) == 0 {
		return 0, nil
	}
	if err := w.github.id.enterpriseAudit(ctx, src.EnterpriseID, by.audit, "enterprise.group.github_team_members_changed", fmt.Sprintf("%s:added=%d:removed=%d", g.ID, len(added), len(removed))); err != nil {
		return 0, err
	}
	change, queued := newGroupChange(next, domain.IdentityGroupMembersChanged, by), 0
	for _, people := range []struct {
		accounts []string
		ends     bool
	}{{removed, true}, {added, false}} {
		if len(people.accounts) == 0 {
			continue
		}
		some, err := w.store.QueueIdentityGroupChange(ctx, change, people.accounts, people.ends)
		if err != nil {
			return 0, err
		}
		queued += some
	}
	return queued, nil
}

// githubTeamName fits a team's name into a group's.
func githubTeamName(t domain.GitHubTeam) string {
	name := []rune(t.Name)
	if len(name) == 0 {
		return t.Slug
	}
	return string(name[:min(len(name), 256)])
}

// lost records that the teams cannot be read. What they gave stays for
// domain.GitHubGroupGrace. Then it ends, as one change for each team that an
// owner can undo; the mappings stay, and a later read gives it again.
func (w *GitHubGroupWorker) lost(ctx context.Context, src domain.GitHubGroupSource, reason string) error {
	more := false
	err := w.github.id.withIdentity(ctx, func(ctx context.Context) error {
		src, mapped, err := w.current(ctx, src)
		if err != nil || !mapped {
			return err
		}
		now, queued := w.now(), 0
		if src.LostAt == nil {
			src.LostAt = &now
			if err := w.github.id.enterpriseAudit(ctx, src.EnterpriseID, "github", "enterprise.group.source_lost", src.OrganizationID+":"+reason); err != nil {
				return err
			}
			src.LostReason = reason
			if err := w.github.id.tellGitHubTeamsLost(ctx, src); err != nil {
				return err
			}
		}
		src.LostReason = reason
		if src.EndedAt == nil && now.Sub(*src.LostAt) >= domain.GitHubGroupGrace {
			groups, err := w.store.ListGitHubGroups(ctx, src.OrganizationID, true)
			if err != nil {
				return err
			}
			for _, g := range groups {
				g.EnterpriseID = src.EnterpriseID
				some, err := w.store.QueueIdentityGroupChange(ctx, newGroupChange(g, domain.IdentityGroupSourceLost, githubTeamActor(src)), nil, true)
				if err != nil {
					return err
				}
				queued += some
				removed := g.Members
				g.Version, g.UpdatedAt = g.Version+1, now
				if err := w.store.PutGitHubGroup(ctx, g, nil, removed); err != nil {
					return err
				}
			}
			src.EndedAt = &now
			if err := w.github.id.enterpriseAudit(ctx, src.EnterpriseID, "github", "enterprise.group.source_ended", src.OrganizationID+":"+reason); err != nil {
				return err
			}
		}
		if err := w.store.PutGitHubGroupSource(ctx, src, now.Add(domain.GitHubGroupRead)); err != nil {
			return err
		}
		more, err = w.github.id.startIdentityGroups(ctx, w.store, src.EnterpriseID, queued)
		return err
	})
	if err == nil && more {
		w.github.id.finishIdentityGroups(ctx, src.EnterpriseID)
	}
	return err
}

// githubTeamForMapping reads one team of the GitHub organization that the
// CXTHub organization is connected to, for an owner of both sides.
func (g *GitHubConnections) githubTeamForMapping(ctx context.Context, actor, enterpriseID, organizationID string, githubTeam int64, teamID string) (domain.IdentityGroup, int64, error) {
	if _, err := g.id.authorizeGroupMapping(ctx, actor, enterpriseID, "", organizationID, teamID); err != nil {
		return domain.IdentityGroup{}, 0, err
	}
	o, err := g.id.organization.GetOrganization(ctx, organizationID)
	if err != nil {
		return domain.IdentityGroup{}, 0, err
	}
	c, err := g.store.GetGitHubConnection(ctx, o.NamespaceID)
	if err != nil {
		return domain.IdentityGroup{}, 0, err
	}
	if !c.Enabled || c.Installation.Kind != "Organization" {
		return domain.IdentityGroup{}, 0, fmt.Errorf("%w: the organization is not connected to GitHub", domain.ErrConflict)
	}
	teams, err := g.remote.Teams(ctx, c.Installation.ID, c.Installation.Login)
	if err != nil {
		return domain.IdentityGroup{}, 0, err
	}
	at := slices.IndexFunc(teams, func(t domain.GitHubTeam) bool { return t.ID == githubTeam })
	if githubTeam <= 0 || at < 0 {
		return domain.IdentityGroup{}, 0, domain.ErrNotFound
	}
	members, err := githubTeamAccounts(ctx, g.remote, c.Installation, teams[at])
	now := time.Now().UTC().Truncate(time.Microsecond)
	return domain.IdentityGroup{ID: domain.NewID("idgrp_"), EnterpriseID: enterpriseID, OrganizationID: organizationID, Source: domain.IdentityGroupGitHub,
		SourceID: strconv.FormatInt(githubTeam, 10), DisplayName: githubTeamName(teams[at]), Members: members, Version: 1, CreatedAt: now, UpdatedAt: now}, c.Installation.AccountID, err
}

// PreviewGitHubTeamMapping says how many people mapping a GitHub team would
// add. Waiting counts who is in the team and has no verified GitHub account
// here, or did not agree, or left, or is not provisioned.
func (g *GitHubConnections) PreviewGitHubTeamMapping(ctx context.Context, actor, enterpriseID, organizationID string, githubTeam int64, teamID string) (domain.IdentityGroupPreview, error) {
	st, err := g.id.githubGroupStore()
	if err != nil {
		return domain.IdentityGroupPreview{}, err
	}
	team, _, err := g.githubTeamForMapping(ctx, actor, enterpriseID, organizationID, githubTeam, teamID)
	if err != nil {
		return domain.IdentityGroupPreview{}, err
	}
	return st.PreviewGitHubTeam(ctx, enterpriseID, organizationID, team.Members)
}

// MapGitHubTeam maps a GitHub team to the organization that is connected to
// its GitHub organization, and to one of its teams if they choose.
func (g *GitHubConnections) MapGitHubTeam(ctx context.Context, actor, enterpriseID, organizationID string, githubTeam int64, teamID string) (domain.IdentityGroupMapping, error) {
	st, err := g.id.githubGroupStore()
	if err != nil {
		return domain.IdentityGroupMapping{}, err
	}
	read, account, err := g.githubTeamForMapping(ctx, actor, enterpriseID, organizationID, githubTeam, teamID)
	if err != nil {
		return domain.IdentityGroupMapping{}, err
	}
	m, err := identityResult(ctx, g.id, func(ctx context.Context) (domain.IdentityGroupMapping, error) {
		m, err := g.id.authorizeGroupMapping(ctx, actor, enterpriseID, "", organizationID, teamID)
		if err != nil {
			return m, err
		}
		held, err := st.ListGitHubGroups(ctx, organizationID, false)
		if err != nil {
			return m, err
		}
		sources, err := st.ListGitHubGroupSources(ctx, enterpriseID)
		if err != nil {
			return m, err
		}
		if slices.ContainsFunc(sources, func(src domain.GitHubGroupSource) bool {
			return src.OrganizationID == organizationID && src.AccountID != account
		}) {
			return m, fmt.Errorf("%w: teams of another GitHub organization are still mapped; remove those mappings first", domain.ErrConflict)
		}
		group := read
		if at := slices.IndexFunc(held, func(h domain.IdentityGroup) bool { return h.SourceID == read.SourceID }); at >= 0 {
			// Mapped before: its people are the last read's.
			group = held[at]
			group.EnterpriseID = enterpriseID
		} else if err := st.PutGitHubGroup(ctx, group, group.Members, nil); err != nil {
			return m, err
		}
		if len(held) == 0 {
			if err := st.StartGitHubGroupSource(ctx, domain.GitHubGroupSource{OrganizationID: organizationID, AccountID: account, ReadAt: read.CreatedAt}, read.CreatedAt.Add(domain.GitHubGroupRead)); err != nil {
				return m, err
			}
		}
		m.GroupID = group.ID
		return m, g.id.mapGroup(ctx, st, actor, group, m)
	})
	if err == nil {
		g.id.finishIdentityGroups(ctx, enterpriseID)
	}
	return m, err
}

// LeaveOrganization ends a person's own membership of an organization and its
// teams. Direct access to repositories stays. GitHub teams do not add them
// again until they accept an invitation or come back by themselves
// (ReturnToOrganization). What an identity provider's group gives is the
// company's to end.
func (s *IdentityService) LeaveOrganization(ctx context.Context, actor, organizationID string) error {
	return s.withIdentity(ctx, func(ctx context.Context) error {
		role, member := s.OrganizationRoleOf(ctx, organizationID, actor)
		if !member {
			return domain.ErrNotFound
		}
		if role == domain.OrganizationOwner {
			if last, err := s.lastOrganizationOwner(ctx, organizationID); err != nil {
				return err
			} else if last {
				return fmt.Errorf("%w: the organization needs another owner first", domain.ErrConflict)
			}
		}
		if st, err := s.groupAccessStore(); err == nil {
			group, source, err := st.GroupManaging(ctx, organizationID, "", actor)
			if err != nil {
				return err
			}
			if group != "" && source != domain.IdentityGroupGitHub {
				return fmt.Errorf("%w (%s)", domain.ErrManagedByGroup, group)
			}
		}
		if err := s.checkOrganizationDocumentIdentities(ctx, organizationID); err != nil {
			return err
		}
		now := time.Now().UTC()
		if st, err := s.githubGroupStore(); err == nil {
			if err := st.RecordIdentityGroupLeaver(ctx, organizationID, actor, now); err != nil {
				return err
			}
		}
		return s.organization.RemoveOrganizationMemberWithAudit(ctx, organizationID, actor, organizationAudit(ctx, organizationID, actor, "organization.member.removed", "user", actor, "left by themselves", now))
	})
}

// LeftOrganizations is where ReturnToOrganization would make the person a
// member again.
func (s *IdentityService) LeftOrganizations(ctx context.Context, actor string) ([]domain.LeftOrganization, error) {
	out := []domain.LeftOrganization{}
	st, err := s.githubGroupStore()
	if err != nil {
		return out, nil
	}
	left, err := st.ListLeftOrganizations(ctx, actor)
	if err != nil {
		return out, err
	}
	for _, v := range left {
		o, err := s.organization.GetOrganization(ctx, v.ID)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return out, err
		}
		v.Name, v.Slug, v.Logo = o.Name, o.Slug, o.Logo
		out = append(out, v)
	}
	return out, nil
}

// ReturnToOrganization lets GitHub teams add a person again who left the
// organization by themselves.
func (s *IdentityService) ReturnToOrganization(ctx context.Context, actor, organizationID string) error {
	return s.withIdentity(ctx, func(ctx context.Context) error {
		listed, err := s.forgetLeaver(ctx, organizationID, actor)
		if err == nil && !listed {
			return domain.ErrNotFound
		}
		return err
	})
}

// forgetLeaver takes a person off the list of who left, and gives what their
// GitHub teams give.
func (s *IdentityService) forgetLeaver(ctx context.Context, organizationID, user string) (bool, error) {
	st, err := s.githubGroupStore()
	if err != nil {
		return false, nil
	}
	listed, err := st.ForgetIdentityGroupLeaver(ctx, organizationID, user)
	if err != nil || !listed {
		return listed, err
	}
	return true, s.githubPersonGroupAccess(ctx, domain.IdentityGroupIdentity, user)
}
