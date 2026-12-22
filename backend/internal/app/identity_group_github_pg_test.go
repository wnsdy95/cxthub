//go:build postgres

package app

import (
	"context"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// githubGroupFixture is an enterprise without an identity provider, whose
// organization is connected to GitHub, and accounts by name.
type githubGroupFixture struct {
	*groupAccessFixture
	github   *GitHubConnections
	accounts map[string]string
}

func newGitHubGroupFixture(t *testing.T, names ...string) *githubGroupFixture {
	t.Helper()
	f := &githubGroupFixture{groupAccessFixture: newGroupAccessFixture(t), accounts: map[string]string{}}
	f.github = NewGitHubConnections(f.s, &Service{meta: f.st, repositories: f.st}, f.st, &githubFake{})
	ctx := systemTestContext()
	if err := f.s.RevokeSCIMToken(ctx, f.team.owner.ID, f.enterprise.ID, f.token.ID); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		u := domain.User{ID: domain.NewID("u_"), Username: name + "-" + domain.NewID("")[:10], Name: name}
		u.Email = u.Username + "@example.test"
		if err := f.st.UpsertUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		f.people[name], f.accounts[name] = u, strconv.FormatInt(1+rand.Int64N(1<<52), 10)
	}
	return f
}

// verified links a person's GitHub account, as the App does, with or without
// their agreement to what its teams may give.
func (f *githubGroupFixture) verified(t *testing.T, name string, agreed bool) {
	t.Helper()
	id, _ := strconv.ParseInt(f.accounts[name], 10, 64)
	v := domain.GitHubIdentity{UserID: f.people[name].ID, ExternalID: id, Login: name}
	if agreed {
		now := time.Now().UTC()
		v.TeamAccessAt = &now
	}
	if err := f.st.PutGitHubIdentity(systemTestContext(), v); err != nil {
		t.Fatal(err)
	}
}

func (f *githubGroupFixture) provision(t *testing.T, name string) {
	t.Helper()
	u := f.people[name]
	in, err := f.s.CreateSCIMUser(systemTestContext(), f.token, scimUserIn(t, `{"userName":"`+u.Email+`","externalId":"`+u.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.verify(t, u.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	f.ids[name] = in.ID
}

// issueToken gives the enterprise an identity provider.
func (f *githubGroupFixture) issueToken(t *testing.T) {
	t.Helper()
	ctx := systemTestContext()
	created, err := f.s.CreateSCIMToken(ctx, f.team.owner.ID, f.enterprise.ID, "Later")
	if err != nil {
		t.Fatal(err)
	}
	if f.token, err = f.s.AuthenticateSCIM(ctx, f.enterprise.ID, created.Token); err != nil {
		t.Fatal(err)
	}
}

func (f *githubGroupFixture) exec(t *testing.T, statement string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(systemTestContext(), statement, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *githubGroupFixture) numbers(names ...string) []string {
	out := []string{}
	for _, n := range names {
		out = append(out, f.accounts[n])
	}
	return out
}

// left records that a person left an organization by themselves.
func (f *githubGroupFixture) left(t *testing.T, organization, name string) {
	t.Helper()
	if err := f.s.withIdentity(systemTestContext(), func(ctx context.Context) error {
		return f.st.RecordIdentityGroupLeaver(ctx, organization, f.people[name].ID, time.Now())
	}); err != nil {
		t.Fatal(err)
	}
}

// change runs what a read of GitHub, or an owner, does to a group.
func (f *githubGroupFixture) change(t *testing.T, g domain.IdentityGroup, cause domain.IdentityGroupCause, subjects []string, ends bool, before func(context.Context) error) domain.IdentityGroupChange {
	t.Helper()
	c := newGroupChange(g, cause, scimActor{audit: f.team.owner.ID, account: f.team.owner.ID})
	if err := f.s.withIdentity(systemTestContext(), func(ctx context.Context) error {
		if before != nil {
			if err := before(ctx); err != nil {
				return err
			}
		}
		queued, err := f.st.QueueIdentityGroupChange(ctx, c, subjects, ends)
		if err != nil {
			return err
		}
		_, err = f.s.startIdentityGroups(ctx, f.st, f.enterprise.ID, queued)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *githubGroupFixture) githubTeam(t *testing.T, name string, members ...string) domain.IdentityGroup {
	t.Helper()
	g := domain.IdentityGroup{ID: domain.NewID("idgrp_"), EnterpriseID: f.enterprise.ID, Source: domain.IdentityGroupGitHub, SourceID: domain.NewID(""), DisplayName: name}
	f.exec(t, `INSERT INTO identity_groups (id, source, organization_id, source_id, display_name, version, created_at, updated_at) VALUES ($1,'github',$2,$3,$4,1,now(),now())`, g.ID, f.team.organization.ID, g.SourceID, name)
	f.exec(t, `INSERT INTO identity_group_members (group_id, subject, added_at) SELECT $1, unnest($2::text[]), now()`, g.ID, f.numbers(members...))
	return g
}

func (f *githubGroupFixture) mapTeam(t *testing.T, g domain.IdentityGroup, team string) {
	t.Helper()
	m := domain.IdentityGroupMapping{ID: domain.NewID("idgmap_"), EnterpriseID: f.enterprise.ID, GroupID: g.ID, OrganizationID: f.team.organization.ID, TeamID: team, CreatedBy: f.team.owner.ID, CreatedAt: time.Now().UTC()}
	f.change(t, g, domain.IdentityGroupMappingCreated, nil, false, func(ctx context.Context) error { return f.st.CreateIdentityGroupMapping(ctx, m) })
}

func (f *githubGroupFixture) join(t *testing.T, g domain.IdentityGroup, name string) {
	t.Helper()
	f.exec(t, `INSERT INTO identity_group_members (group_id, subject, added_at) VALUES ($1,$2,now())`, g.ID, f.accounts[name])
	f.change(t, g, domain.IdentityGroupMembersChanged, f.numbers(name), false, nil)
}

func (f *githubGroupFixture) leave(t *testing.T, g domain.IdentityGroup, name string) domain.IdentityGroupChange {
	t.Helper()
	f.exec(t, `DELETE FROM identity_group_members WHERE group_id=$1 AND subject=$2`, g.ID, f.accounts[name])
	return f.change(t, g, domain.IdentityGroupMembersChanged, f.numbers(name), true, nil)
}

// A GitHub team gives access to the people whose verified account is in it
// and who agreed to that, and to nobody else; it ends with the team, the
// agreement's account or the last group that gives it.
func TestPGGitHubGroupGivesOnlyToPeopleWhoAgreed(t *testing.T) {
	f := newGitHubGroupFixture(t, "agreed", "asked", "left", "unknown", "other")
	ctx := systemTestContext()
	f.verified(t, "agreed", true)
	f.verified(t, "asked", false)
	f.verified(t, "left", true)
	f.verified(t, "other", true)
	f.left(t, f.team.organization.ID, "left")
	g := f.githubTeam(t, "Platform", "agreed", "asked", "left", "unknown")
	p, err := f.st.PreviewIdentityGroupMapping(ctx, domain.IdentityGroupMapping{EnterpriseID: f.enterprise.ID, GroupID: g.ID, OrganizationID: f.team.organization.ID})
	if err != nil || p.Joining != 1 || p.Members != 0 || p.Waiting != 3 {
		t.Fatalf("the preview %+v %v", p, err)
	}
	f.mapTeam(t, g, f.team.team.ID)
	f.want(t, "mapped", map[string]string{"agreed": "member/member", "asked": "-/-", "left": "-/-", "unknown": "-/-", "other": "-/-"})
	if _, member := f.s.EnterpriseRoleOf(ctx, f.enterprise.ID, f.people["agreed"].ID); member {
		t.Fatal("a GitHub team made somebody a member of the enterprise")
	}
	for name, want := range map[string]string{"agreed": "Platform", "asked": "", "left": ""} {
		if got, _, err := f.st.GroupManaging(ctx, f.team.organization.ID, f.team.team.ID, f.people[name].ID); err != nil || got != want {
			t.Fatalf("who manages %s: %q %v", name, got, err)
		}
	}

	// Agreeing gives it at once.
	if err := f.github.AllowTeamAccess(ctx, f.people["asked"].ID); err != nil {
		t.Fatal(err)
	}
	f.want(t, "agreed later", map[string]string{"asked": "member/member"})

	// Unlinking ends it at once, by the person themselves, and an owner's undo
	// does not bring somebody back whose account is not linked.
	if err := f.github.Unlink(ctx, f.people["asked"].ID); err != nil {
		t.Fatal(err)
	}
	f.want(t, "unlinked", map[string]string{"asked": "-/-", "agreed": "member/member"})
	c := f.lastChange(t, domain.IdentityGroupAccountUnlinked)
	if c.Ended != 1 || c.Source != domain.IdentityGroupGitHub || c.Actor != f.people["asked"].ID {
		t.Fatalf("the change %+v", c)
	}
	if out, err := f.s.RestoreIdentityGroupChange(ctx, f.team.owner.ID, f.enterprise.ID, c.ID); err != nil || out.Deactivated != 2 || out.Organizations+out.Teams != 0 {
		t.Fatalf("undoing it: %+v %v", out, err)
	}
	f.want(t, "after the undo", map[string]string{"asked": "-/-"})

	// Another team keeps what one no longer gives.
	second := f.githubTeam(t, "Second", "agreed", "other")
	f.mapTeam(t, second, "")
	f.leave(t, g, "agreed")
	f.want(t, "left one team", map[string]string{"agreed": "member/-", "other": "member/-"})
	f.exec(t, `DELETE FROM identity_group_members WHERE group_id=$1`, second.ID)
	gone := f.change(t, second, domain.IdentityGroupDeleted, f.numbers("agreed", "other"), true, nil)
	f.want(t, "the team is deleted", map[string]string{"agreed": "-/-", "other": "-/-"})

	// An undo restores who is no member of the enterprise, but not who left.
	f.left(t, f.team.organization.ID, "other")
	if out, err := f.s.RestoreIdentityGroupChange(ctx, f.team.owner.ID, f.enterprise.ID, gone.ID); err != nil || out.Organizations != 1 || out.Deactivated != 1 {
		t.Fatalf("undoing the deletion: %+v %v", out, err)
	}
	f.want(t, "restored", map[string]string{"agreed": "member/-", "other": "-/-"})
}

// While the enterprise has an identity provider, a GitHub team adds only whom
// it provisioned. What the team gave before stays until the provider speaks
// about the person.
func TestPGGitHubGroupFollowsTheIdentityProvider(t *testing.T) {
	f := newGitHubGroupFixture(t, "early", "stranger", "employee")
	ctx := systemTestContext()
	for _, name := range []string{"early", "stranger", "employee"} {
		f.verified(t, name, true)
	}
	g := f.githubTeam(t, "Platform", "early")
	f.mapTeam(t, g, f.team.team.ID)
	f.want(t, "before the provider", map[string]string{"early": "member/member"})

	f.issueToken(t)
	f.provision(t, "employee")
	f.join(t, g, "stranger")
	f.join(t, g, "employee")
	f.want(t, "with a provider", map[string]string{"early": "member/member", "stranger": "-/-", "employee": "member/member"})
	// A change that concerns them does not take it away either.
	f.change(t, g, domain.IdentityGroupMembersChanged, nil, true, nil)
	f.want(t, "after another read", map[string]string{"early": "member/member", "stranger": "-/-", "employee": "member/member"})

	// The provider names the person, and deactivates them.
	f.provision(t, "early")
	f.want(t, "provisioned", map[string]string{"early": "member/member"})
	deactivate := scimPatchOps(t, `[{"op":"replace","value":{"active":false}}]`)
	if _, err := f.s.PatchSCIMUser(ctx, f.token, f.ids["early"], "", deactivate); err != nil {
		t.Fatal(err)
	}
	f.want(t, "deactivated", map[string]string{"early": "-/-", "employee": "member/member"})
	f.change(t, g, domain.IdentityGroupMembersChanged, nil, false, nil)
	f.want(t, "deactivated, after another read", map[string]string{"early": "-/-"})
	if err := f.s.DeleteSCIMUser(ctx, f.token, f.ids["early"], ""); err != nil {
		t.Fatal(err)
	}
	f.change(t, g, domain.IdentityGroupMembersChanged, nil, false, nil)
	f.want(t, "deleted at the provider", map[string]string{"early": "-/-"})

	// Provisioned, a stranger gets what the team gives.
	f.provision(t, "stranger")
	f.want(t, "the stranger is provisioned", map[string]string{"stranger": "member/member"})

	// A group of the provider and a team of GitHub: the last one ends it.
	both := f.group(t, "Everyone", "employee")
	f.mapTo(t, both, f.team.team.ID)
	f.leave(t, g, "employee")
	f.want(t, "left the GitHub team", map[string]string{"employee": "member/member"})
	f.set(t, both)
	f.want(t, "left both", map[string]string{"employee": "-/-"})

	// Removed from the enterprise by an admin, nobody comes back by GitHub.
	if err := f.s.RemoveEnterpriseMember(ctx, f.team.owner.ID, f.enterprise.ID, f.people["stranger"].ID); err != nil {
		t.Fatal(err)
	}
	f.want(t, "removed by an admin", map[string]string{"stranger": "-/-"})
	if of, err := f.st.IdentityGroupEnterprisesOf(ctx, f.people["stranger"].ID); err != nil || !slices.Equal(of, []string{f.enterprise.ID}) {
		t.Fatalf("the enterprises of the account: %v %v", of, err)
	}
}

// An owner's undo is a decision about these people: a SCIM token that is older
// than the loss does not keep them out. Who left, unlinked GitHub or was
// deactivated stays out.
func TestPGUndoingTheLossOfGitHubTeamsWithAnIdentityProvider(t *testing.T) {
	for _, back := range []bool{false, true} {
		t.Run(map[bool]string{false: "still out of reach", true: "read again before"}[back], func(t *testing.T) {
			names := []string{"kept", "leaver", "unlinked", "inactive"}
			f := newGitHubGroupFixture(t, names...)
			ctx := systemTestContext()
			for _, name := range names {
				f.verified(t, name, true)
			}
			g := f.githubTeam(t, "Platform", names...)
			f.mapTeam(t, g, f.team.team.ID)
			f.issueToken(t)
			f.provision(t, "inactive")
			f.want(t, "before", map[string]string{"kept": "member/member", "leaver": "member/member", "unlinked": "member/member", "inactive": "member/member"})

			f.exec(t, `DELETE FROM identity_group_members WHERE group_id=$1`, g.ID)
			f.change(t, g, domain.IdentityGroupSourceLost, f.numbers(names...), true, nil)
			f.want(t, "lost", map[string]string{"kept": "-/-", "leaver": "-/-", "unlinked": "-/-", "inactive": "-/-"})
			c := f.lastChange(t, domain.IdentityGroupSourceLost)
			f.left(t, f.team.organization.ID, "leaver")
			if err := f.github.Unlink(ctx, f.people["unlinked"].ID); err != nil {
				t.Fatal(err)
			}
			if _, err := f.s.PatchSCIMUser(ctx, f.token, f.ids["inactive"], "", scimPatchOps(t, `[{"op":"replace","value":{"active":false}}]`)); err != nil {
				t.Fatal(err)
			}
			if back {
				f.join(t, g, "kept")
				f.want(t, "read again", map[string]string{"kept": "-/-"})
			}
			if out, err := f.s.RestoreIdentityGroupChange(ctx, f.team.owner.ID, f.enterprise.ID, c.ID); err != nil || out.Organizations != 1 || out.Teams != 1 || out.Deactivated != 6 {
				t.Fatalf("undone: %+v %v", out, err)
			}
			undone := map[string]string{"kept": "member/member", "leaver": "-/-", "unlinked": "-/-", "inactive": "-/-"}
			f.want(t, "undone", undone)
			// A team that holds them again manages them at once; otherwise they
			// stay until one does.
			if !back {
				f.change(t, g, domain.IdentityGroupMembersChanged, f.numbers(names...), true, nil)
				f.want(t, "undone, after another change", undone)
				f.join(t, g, "kept")
			}
			f.leave(t, g, "kept")
			f.want(t, "left the team", map[string]string{"kept": "-/-"})
		})
	}
}

// Who stays by a raised role after leaving a team is not somebody a group
// gave access to before the SCIM token.
func TestPGWhoStayedByARoleIsNotGivenMoreWithAnIdentityProvider(t *testing.T) {
	f := newGitHubGroupFixture(t, "raised")
	f.verified(t, "raised", true)
	g := f.githubTeam(t, "Platform", "raised")
	f.mapTeam(t, g, f.team.team.ID)
	f.exec(t, `UPDATE organization_memberships SET role='owner' WHERE organization_id=$1 AND user_id=$2`, f.team.organization.ID, f.people["raised"].ID)
	f.leave(t, g, "raised")
	f.want(t, "left the team", map[string]string{"raised": "owner/-"})
	f.issueToken(t)
	f.join(t, g, "raised")
	f.want(t, "in the team again", map[string]string{"raised": "owner/-"})
}

// deleteOrganization deletes the organization and answers the deletion's ID.
func (f *githubGroupFixture) deleteOrganization(t *testing.T) (id string) {
	t.Helper()
	ctx, org := systemTestContext(), f.team.organization
	if err := f.s.DeleteOrganization(ctx, f.team.owner.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT id FROM deletions WHERE subject_id=$1 AND state='waiting'`, org.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Who left an organization by themselves is not added again by its GitHub
// teams after it was deleted and restored; who had access has it again.
func TestPGGitHubGroupsOfARestoredOrganization(t *testing.T) {
	f := newGitHubGroupFixture(t, "stays", "left")
	ctx, org := systemTestContext(), f.team.organization
	f.verified(t, "stays", true)
	f.verified(t, "left", true)
	f.left(t, org.ID, "left")
	g := f.githubTeam(t, "Platform", "stays", "left")
	f.mapTeam(t, g, f.team.team.ID)
	want := map[string]string{"stays": "member/member", "left": "-/-"}
	f.want(t, "mapped", want)

	id := f.deleteOrganization(t)
	f.want(t, "deleted", map[string]string{"stays": "-/-", "left": "-/-"})
	if _, err := f.s.RestoreDeletion(ctx, f.team.owner.ID, id, nil, nil); err != nil {
		t.Fatal(err)
	}
	worker, _ := f.s.IdentityGroupWorker()
	if err := worker.Process(ctx); err != nil {
		t.Fatal(err)
	}
	f.want(t, "restored", want)
	f.change(t, g, domain.IdentityGroupMembersChanged, nil, false, nil)
	f.want(t, "after the next calculation", want)
	if err := f.s.withIdentity(ctx, func(ctx context.Context) error {
		for _, want := range []bool{true, false} {
			if known, err := f.st.ForgetIdentityGroupLeaver(ctx, org.ID, f.people["left"].ID); err != nil || known != want {
				t.Errorf("forgotten: %v %v, want %v", known, err, want)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.change(t, g, domain.IdentityGroupMembersChanged, nil, false, nil)
	f.want(t, "after they came back", map[string]string{"stays": "member/member", "left": "member/member"})
}

// An organization deleted for good takes its GitHub teams, what they changed
// who left it and how reading went with it. The enterprise keeps what its identity provider's
// groups and its other organizations' teams did.
func TestPGGitHubGroupsOfAnOrganizationDeletedForGood(t *testing.T) {
	f := newGitHubGroupFixture(t, "stays", "left")
	ctx, org := systemTestContext(), f.team.organization
	f.verified(t, "stays", true)
	f.verified(t, "left", true)
	provider := domain.IdentityGroup{ID: domain.NewID("idgrp_")}
	f.exec(t, `INSERT INTO identity_groups (id, source, enterprise_id, display_name, version, created_at, updated_at) VALUES ($1,'scim',$2,'Provider',1,now(),now())`, provider.ID, f.enterprise.ID)
	f.exec(t, `INSERT INTO identity_group_changes (id, enterprise_id, group_id, group_name, cause, actor, account, created_at, changed_at) VALUES ($1,$2,$3,'Provider','members','scim','a',now(),now())`,
		domain.NewID("idgchg_"), f.enterprise.ID, provider.ID)
	other, err := f.s.CreateOrganization(ctx, f.team.owner, "Other", "other-"+suffix())
	if err != nil {
		t.Fatal(err)
	}
	g := f.githubTeam(t, "Platform", "stays", "left")
	f.mapTeam(t, g, f.team.team.ID)
	f.leave(t, g, "left")
	f.exec(t, `INSERT INTO identity_group_sources (organization_id, account_id, read_at, next_read_at) VALUES ($1,1,now(),'infinity'), ($2,1,now(),'infinity')`, org.ID, other.ID)
	kept := domain.IdentityGroup{ID: domain.NewID("idgrp_")}
	f.exec(t, `INSERT INTO identity_groups (id, source, organization_id, source_id, display_name, version, created_at, updated_at) VALUES ($1,'github',$2,'7','Kept',1,now(),now())`, kept.ID, other.ID)
	for _, id := range []string{org.ID, other.ID} {
		f.left(t, id, "left")
	}
	counts := func() (got string) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT concat_ws(' ',
			(SELECT count(*) FROM identity_groups WHERE organization_id=$1), (SELECT count(*) FROM identity_group_members WHERE group_id=$3),
			(SELECT count(*) FROM identity_group_mappings WHERE group_id=$3), (SELECT least(count(*),1) FROM identity_group_changes WHERE group_id=$3),
			(SELECT least(count(*),1) FROM identity_group_ended WHERE organization_id=$1), (SELECT count(*) FROM identity_group_leavers WHERE organization_id=$1), (SELECT count(*) FROM identity_group_sources WHERE organization_id=$1),
			'|', (SELECT count(*) FROM identity_groups WHERE id IN ($4,$5)), (SELECT least(count(*),1) FROM identity_group_changes WHERE group_id=$4),
			(SELECT count(*) FROM identity_group_leavers WHERE organization_id=$2), (SELECT count(*) FROM identity_group_sources WHERE organization_id=$2))`, org.ID, other.ID, g.ID, provider.ID, kept.ID).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	id := f.deleteOrganization(t)
	if got := counts(); got != "1 1 1 1 1 1 1 | 2 1 1 1" {
		t.Fatalf("deleted, not for good: %s", got)
	}
	store, _ := f.s.spaceDeletionStore()
	if err := f.s.withIdentity(ctx, func(ctx context.Context) error {
		return store.FinalizeDeletion(ctx, id, domain.DeletionByOperator, f.team.owner.ID, time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE repositories SET purged_at=now() WHERE id IN (SELECT subject_id FROM deletion_subjects WHERE deletion_id=$1 AND kind='repository')`, id)
	for state := ""; state != "final"; {
		if done, err := f.st.FinishDeletion(ctx); err != nil || done == "" {
			t.Fatalf("not finished: %q %v", done, err)
		}
		if err := f.pool.QueryRow(ctx, `SELECT state FROM deletions WHERE id=$1`, id).Scan(&state); err != nil {
			t.Fatal(err)
		}
	}
	if got := counts(); got != "0 0 0 0 0 0 0 | 2 1 1 1" {
		t.Fatalf("deleted for good: %s", got)
	}
}
