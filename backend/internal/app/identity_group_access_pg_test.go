//go:build postgres

package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// groupAccessFixture is an enterprise with an organization and a team, and
// linked people by name.
type groupAccessFixture struct {
	scimFixture
	people map[string]domain.User
	ids    map[string]string
	pool   *pgxpool.Pool
}

func newGroupAccessFixture(t *testing.T, names ...string) *groupAccessFixture {
	t.Helper()
	f := &groupAccessFixture{scimFixture: newSCIMFixture(t), people: map[string]domain.User{}, ids: map[string]string{}}
	f.pool = f.db(t)
	ctx := systemTestContext()
	for _, name := range names {
		u := domain.User{ID: domain.NewID("u_"), Username: name + "-" + domain.NewID("")[:10], Name: name}
		u.Email = u.Username + "@example.test"
		if err := f.st.UpsertUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		in, err := f.s.CreateSCIMUser(ctx, f.token, scimUserIn(t, `{"userName":"`+u.Email+`","externalId":"`+u.ID+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.verify(t, u.ID, u.ID); err != nil {
			t.Fatal(err)
		}
		f.people[name], f.ids[name] = u, in.ID
	}
	return f
}

func (f *groupAccessFixture) subjects(names ...string) []string {
	var out []string
	for _, n := range names {
		out = append(out, f.ids[n])
	}
	return out
}

func (f *groupAccessFixture) group(t *testing.T, name string, members ...string) domain.IdentityGroup {
	t.Helper()
	g, err := f.s.CreateSCIMGroup(systemTestContext(), f.token, scimGroupIn(t, name, f.subjects(members...)...))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func (f *groupAccessFixture) set(t *testing.T, g domain.IdentityGroup, members ...string) {
	t.Helper()
	if _, err := f.s.ReplaceSCIMGroup(systemTestContext(), f.token, g.ID, "", scimGroupIn(t, g.DisplayName, f.subjects(members...)...)); err != nil {
		t.Fatal(err)
	}
}

func (f *groupAccessFixture) mapTo(t *testing.T, g domain.IdentityGroup, team string) domain.IdentityGroupMapping {
	t.Helper()
	m, err := f.s.MapIdentityGroup(systemTestContext(), f.team.owner.ID, f.enterprise.ID, g.ID, f.team.organization.ID, team)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// access answers "organization role/team role" of a person, "-" for none.
func (f *groupAccessFixture) access(t *testing.T, name string) string {
	t.Helper()
	var out string
	if err := f.pool.QueryRow(systemTestContext(), `SELECT coalesce((SELECT role FROM organization_memberships WHERE organization_id=$1 AND user_id=$3),'-')||'/'||coalesce((SELECT role FROM team_memberships WHERE team_id=$2 AND user_id=$3),'-')`,
		f.team.organization.ID, f.team.team.ID, f.people[name].ID).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *groupAccessFixture) want(t *testing.T, when string, want map[string]string) {
	t.Helper()
	for name, w := range want {
		if got := f.access(t, name); got != w {
			t.Errorf("%s: %s has %s, want %s", when, name, got, w)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
}

func (f *groupAccessFixture) view(t *testing.T) IdentityGroupsView {
	t.Helper()
	v, err := f.s.GetIdentityGroups(systemTestContext(), f.team.owner.ID, f.enterprise.ID)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (f *groupAccessFixture) lastChange(t *testing.T, cause domain.IdentityGroupCause) domain.IdentityGroupChange {
	t.Helper()
	for _, c := range f.view(t).Changes {
		if c.Cause == cause {
			return c
		}
	}
	t.Fatalf("no change %s in %+v", cause, f.view(t).Changes)
	return domain.IdentityGroupChange{}
}

// A membership a group gave ends with the last mapped group that gives it;
// one that somebody gave by hand is never touched.
func TestPGGroupAccessEndsWithItsLastSource(t *testing.T) {
	f := newGroupAccessFixture(t, "both", "one", "hand")
	ctx := systemTestContext()
	if err := f.s.UpdateOrganizationMember(ctx, f.team.owner.ID, f.team.organization.ID, f.people["hand"].ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	first, second := f.group(t, "First", "both", "one", "hand"), f.group(t, "Second", "both")
	f.want(t, "before a mapping", map[string]string{"both": "-/-", "one": "-/-", "hand": "member/-"})
	p, err := f.s.PreviewIdentityGroupMapping(ctx, f.team.owner.ID, f.enterprise.ID, first.ID, f.team.organization.ID, "")
	if err != nil || p.Joining != 2 || p.Members != 1 {
		t.Fatalf("the preview %+v %v", p, err)
	}
	m := f.mapTo(t, first, f.team.team.ID)
	f.mapTo(t, second, "")
	f.want(t, "mapped", map[string]string{"both": "member/member", "one": "member/member", "hand": "member/member"})
	if err := f.s.OffboardOrganizationMember(ctx, f.team.owner.ID, f.team.organization.ID, f.people["one"].ID, "retain"); !errors.Is(err, domain.ErrManagedByGroup) {
		t.Fatalf("a removal by hand of what a group gives: %v", err)
	}
	if err := f.s.RemoveTeamMember(ctx, f.team.owner.ID, f.team.organization.ID, f.team.team.ID, f.people["one"].ID); !errors.Is(err, domain.ErrManagedByGroup) {
		t.Fatalf("a removal by hand from the team: %v", err)
	}
	if p, err = f.s.PreviewIdentityGroupUnmapping(ctx, f.team.owner.ID, f.enterprise.ID, m.ID); err != nil || p.Losing != 1 || p.LosingTeam != 2 {
		t.Fatalf("the removal's preview %+v %v", p, err)
	}
	f.set(t, first)
	f.want(t, "the first group is empty", map[string]string{"both": "member/-", "one": "-/-", "hand": "member/-"})
	f.set(t, second)
	f.want(t, "the second group is empty", map[string]string{"both": "-/-", "hand": "member/-"})

	// The organization's log answers why someone lost access.
	var reason string
	if err := f.pool.QueryRow(ctx, `SELECT reason FROM organization_audit_events WHERE organization_id=$1 AND action='organization.member.removed' AND target_id=$2`, f.team.organization.ID, f.people["one"].ID).Scan(&reason); err != nil ||
		!strings.Contains(reason, `ended by group "First" (`+first.ID) {
		t.Fatalf("the audit log: %q %v", reason, err)
	}
	// A deleted group and a removed mapping end their access too.
	f.set(t, first, "one")
	if err := f.s.UnmapIdentityGroup(ctx, f.team.owner.ID, f.enterprise.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	f.want(t, "unmapped", map[string]string{"one": "-/-"})
	f.set(t, second, "one")
	f.want(t, "in the second", map[string]string{"one": "member/-"})
	if err := f.s.DeleteSCIMGroup(ctx, f.token, second.ID, ""); err != nil {
		t.Fatal(err)
	}
	f.want(t, "deleted", map[string]string{"one": "-/-"})
}

// Only an owner of both sides maps a group, to a team of that organization.
func TestPGGroupMappingNeedsBothOwners(t *testing.T) {
	f := newGroupAccessFixture(t, "admin")
	ctx, admin := systemTestContext(), f.people["admin"].ID
	g := f.group(t, "Everyone")
	try := func(actor, org, team string) error {
		_, err := f.s.MapIdentityGroup(ctx, actor, f.enterprise.ID, g.ID, org, team)
		return err
	}
	if err := f.s.UpdateOrganizationMember(ctx, f.team.owner.ID, f.team.organization.ID, admin, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	if err := try(admin, f.team.organization.ID, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an owner of the organization only: %v", err)
	}
	if err := f.s.UpdateEnterpriseMember(ctx, f.team.owner.ID, f.enterprise.ID, admin, domain.EnterpriseOwner); err != nil {
		t.Fatal(err)
	}
	if err := f.s.UpdateOrganizationMember(ctx, f.team.owner.ID, f.team.organization.ID, admin, domain.OrganizationAdmin); err != nil {
		t.Fatal(err)
	}
	if err := try(admin, f.team.organization.ID, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an owner of the enterprise only: %v", err)
	}
	other := newSCIMFixture(t)
	if err := try(f.team.owner.ID, f.team.organization.ID, other.team.team.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another organization's team: %v", err)
	}
	f.mapTo(t, g, "")
	if err := try(f.team.owner.ID, f.team.organization.ID, ""); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the same mapping twice: %v", err)
	}
}

// A deactivated identity gets nothing from any group, and everything back
// when it is active again. A person linked later gets it with the link.
func TestPGGroupAccessNeedsAnActiveIdentity(t *testing.T) {
	f := newGroupAccessFixture(t, "leaver")
	ctx := systemTestContext()
	g := f.group(t, "Everyone", "leaver")
	f.mapTo(t, g, f.team.team.ID)
	f.want(t, "active", map[string]string{"leaver": "member/member"})
	active := func(state string) {
		if _, err := f.s.PatchSCIMUser(ctx, f.token, f.ids["leaver"], "", scimPatchOps(t, `[{"op":"replace","path":"active","value":`+state+`}]`)); err != nil {
			t.Fatal(err)
		}
	}
	active("false")
	f.want(t, "deactivated", map[string]string{"leaver": "-/-"})
	f.set(t, g)
	f.set(t, g, "leaver")
	f.want(t, "added to the group again", map[string]string{"leaver": "-/-"})
	active("true")
	f.want(t, "active again", map[string]string{"leaver": "member/member"})

	later := domain.User{ID: domain.NewID("u_"), Username: "later-" + domain.NewID("")[:10], Name: "Later"}
	later.Email = later.Username + "@example.test"
	if err := f.st.UpsertUser(ctx, later); err != nil {
		t.Fatal(err)
	}
	in, err := f.s.CreateSCIMUser(ctx, f.token, scimUserIn(t, `{"userName":"`+later.Email+`","externalId":"`+later.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	f.people["later"], f.ids["later"] = later, in.ID
	f.set(t, g, "leaver", "later")
	f.want(t, "not linked", map[string]string{"later": "-/-"})
	if _, err := f.verify(t, later.ID, later.ID); err != nil {
		t.Fatal(err)
	}
	f.want(t, "linked", map[string]string{"later": "member/member"})
}

// Safeguard A: a group emptied by mistake comes back in one step, teams
// given by hand included, also after the provider's next synchronization,
// and stays when the group is emptied again.
func TestPGGroupUndoRestoresWhatAChangeEnded(t *testing.T) {
	f := newGroupAccessFixture(t, "a", "b", "c", "gone")
	ctx, org, owner := systemTestContext(), f.team.organization.ID, f.team.owner.ID
	g := f.group(t, "Everyone", "a", "b", "c", "gone")
	f.mapTo(t, g, "")
	for _, name := range []string{"a", "b"} {
		if err := f.s.UpdateTeamMember(ctx, owner, org, f.team.team.ID, f.people[name].ID, domain.TeamMember); err != nil {
			t.Fatal(err)
		}
	}
	// One request for each person, as Entra sends them, is one change.
	for _, left := range [][]string{{"b", "c", "gone"}, {"c", "gone"}, {}} {
		f.set(t, g, left...)
	}
	f.want(t, "emptied", map[string]string{"a": "-/-", "b": "-/-", "c": "-/-", "gone": "-/-"})
	c := f.lastChange(t, domain.IdentityGroupMembersChanged)
	if c.Ended != 4 {
		t.Fatalf("the change %+v", c)
	}
	if err := f.s.DeleteSCIMUser(ctx, f.token, f.ids["gone"], ""); err != nil {
		t.Fatal(err)
	}
	f.set(t, g, "b") // The provider synchronizes b before the owner acts.
	if _, err := f.s.RestoreIdentityGroupChange(ctx, f.people["a"].ID, f.enterprise.ID, c.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an undo by a member: %v", err)
	}
	out, err := f.s.RestoreIdentityGroupChange(ctx, owner, f.enterprise.ID, c.ID)
	if err != nil || out != (domain.IdentityGroupRestored{Organizations: 2, Teams: 2, Already: 1, Deactivated: 1, Total: 6}) {
		t.Fatalf("the undo %+v %v", out, err)
	}
	if got := f.lastChange(t, domain.IdentityGroupMembersChanged); got.UndoStartedAt == nil || got.UndoneAt == nil || got.UndoTotal != 6 || got.UndoLeft != 0 {
		t.Fatalf("the change after its undo %+v", got)
	}
	f.want(t, "restored", map[string]string{"a": "member/member", "b": "member/member", "c": "member/-", "gone": "-/-"})
	if _, err := f.s.RestoreIdentityGroupChange(ctx, owner, f.enterprise.ID, c.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the undo twice: %v", err)
	}
	// While no group gives it, nothing ends what was restored, and nobody
	// of them stayed behind.
	f.set(t, g, "b")
	f.set(t, g)
	f.want(t, "synchronized while empty", map[string]string{"a": "member/member", "b": "-/-", "c": "member/-"})
	if stays := f.view(t).Stays; len(stays) != 0 {
		t.Fatalf("who stayed: %+v", stays)
	}
	// Filled again, the group manages them again; a role changed by hand
	// after the undo stays by hand.
	if err := f.s.ChangeOrganizationMemberRole(ctx, owner, org, f.people["a"].ID, domain.OrganizationAdmin); err != nil {
		t.Fatal(err)
	}
	f.set(t, g, "a", "b", "c")
	f.set(t, g, "b")
	f.want(t, "two taken out", map[string]string{"a": "admin/member", "b": "member/-", "c": "-/-"})
	if stays := f.view(t).Stays; len(stays) != 1 || stays[0].UserID != f.people["a"].ID {
		t.Fatalf("who stayed after that: %+v", stays)
	}
}

// Whom an admin removed from the enterprise by hand gets nothing from its
// groups, although the provider still lists them, until they are back.
func TestPGGroupGivesNothingWithoutEnterpriseMembership(t *testing.T) {
	f := newGroupAccessFixture(t, "inside", "later")
	ctx, owner, ep := systemTestContext(), f.team.owner.ID, f.enterprise.ID
	g := f.group(t, "Everyone", "inside")
	f.mapTo(t, g, f.team.team.ID)
	for _, name := range []string{"inside", "later"} {
		if err := f.s.RemoveEnterpriseMember(ctx, owner, ep, f.people[name].ID); err != nil {
			t.Fatal(name, err)
		}
	}
	f.want(t, "removed", map[string]string{"inside": "-/-", "later": "-/-"})
	c := f.lastChange(t, domain.IdentityGroupIdentity)
	if out, err := f.s.RestoreIdentityGroupChange(ctx, owner, ep, c.ID); err != nil || out.Deactivated != 2 {
		t.Fatalf("an undo of the removal: %+v %v", out, err)
	}
	f.set(t, g, "inside", "later")
	f.want(t, "added to the group", map[string]string{"inside": "-/-", "later": "-/-"})
	if p, err := f.s.PreviewIdentityGroupMapping(ctx, owner, ep, f.group(t, "Preview", "inside", "later").ID, f.team.organization.ID, ""); err != nil || p.Waiting != 2 || p.Joining != 0 {
		t.Fatalf("the preview: %+v %v", p, err)
	}
	if err := f.s.UpdateEnterpriseMember(ctx, owner, ep, f.people["later"].ID, domain.EnterpriseMember); err != nil {
		t.Fatal(err)
	}
	f.want(t, "back in the enterprise", map[string]string{"inside": "-/-", "later": "member/member"})
}

// After a deleted organization is restored with its records, the groups as
// they are now decide, also when a record's group is gone.
func TestPGGroupRestoredOrganizationIsBroughtUpToDate(t *testing.T) {
	f := newGroupAccessFixture(t, "stays", "left", "joined", "orphan", "hand")
	ctx, owner, org := systemTestContext(), f.team.owner.ID, f.team.organization.ID
	g := f.group(t, "Everyone", "stays", "left")
	f.mapTo(t, g, "")
	if err := f.s.UpdateOrganizationMember(ctx, owner, org, f.people["hand"].ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	// As a restore leaves it: memberships and records of then, groups of now.
	for _, sql := range []string{
		`INSERT INTO organization_memberships (organization_id, user_id, role, created_at) VALUES ($1, $2, 'member', now())`,
		`INSERT INTO identity_group_grants (enterprise_id, organization_id, user_id, given_at) SELECT enterprise_id, $1, $2, now() FROM enterprise_organizations WHERE organization_id=$1`,
	} {
		if _, err := f.pool.Exec(ctx, sql, org, f.people["orphan"].ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE identity_group_members SET subject=$3 WHERE group_id=$1 AND subject=$2`, g.ID, f.ids["left"], f.ids["joined"]); err != nil {
		t.Fatal(err)
	}
	if err := f.s.withIdentity(ctx, func(ctx context.Context) error {
		return f.s.QueueRestoredOrganizationGroups(ctx, owner, f.enterprise.ID, org)
	}); err != nil {
		t.Fatal(err)
	}
	worker, _ := f.s.IdentityGroupWorker()
	if err := worker.Process(ctx); err != nil {
		t.Fatal(err)
	}
	f.want(t, "brought up to date", map[string]string{"stays": "member/-", "left": "-/-", "joined": "member/-", "orphan": "-/-", "hand": "member/-"})
}

// Safeguard B: whose role was raised by hand stays, and is listed until an
// owner keeps or removes them.
func TestPGGroupListsWhoStayedBehind(t *testing.T) {
	f := newGroupAccessFixture(t, "raised", "kept", "back")
	ctx, org, owner := systemTestContext(), f.team.organization.ID, f.team.owner.ID
	g := f.group(t, "Everyone", "raised", "kept", "back")
	f.mapTo(t, g, "")
	for name := range f.people {
		if err := f.s.ChangeOrganizationMemberRole(ctx, owner, org, f.people[name].ID, domain.OrganizationAdmin); err != nil {
			t.Fatal(err)
		}
	}
	if stays := f.view(t).Stays; len(stays) != 0 {
		t.Fatalf("still in the group: %+v", stays)
	}
	f.set(t, g)
	f.want(t, "left", map[string]string{"raised": "admin/-", "kept": "admin/-", "back": "admin/-"})
	stays := f.view(t).Stays
	if len(stays) != 3 || stays[0].GroupName != "Everyone" || stays[0].Role != "admin" || stays[0].User == nil || stays[0].User.Email != "" {
		t.Fatalf("who stayed: %+v", stays)
	}
	settle := func(name string, keep bool) {
		if err := f.s.SettleIdentityGroupStay(ctx, owner, f.enterprise.ID, org, "", f.people[name].ID, keep); err != nil {
			t.Fatal(name, err)
		}
	}
	settle("kept", true)
	settle("raised", false)
	f.set(t, g, "back")
	f.want(t, "settled", map[string]string{"raised": "-/-", "kept": "admin/-", "back": "admin/-"})
	if stays := f.view(t).Stays; len(stays) != 0 {
		t.Fatalf("after settling: %+v", stays)
	}
}

// Changes of groups, mappings and roles at the same time leave exactly what
// the groups say at the end.
func TestPGGroupAccessConcurrentChanges(t *testing.T) {
	f := newGroupAccessFixture(t, "a", "b", "c")
	ctx := systemTestContext()
	first, second := f.group(t, "First"), f.group(t, "Second")
	f.mapTo(t, first, f.team.team.ID)
	f.mapTo(t, second, "")
	var wg sync.WaitGroup
	failed := make(chan error, 100)
	for i, g := range []domain.IdentityGroup{first, second} {
		wg.Go(func() {
			for n := range 12 {
				body := `{"displayName":"` + g.DisplayName + `","members":[` + scimMemberValues(f.subjects([]string{"a", "b", "c"}[(n+i)%3])) + `]}`
				in, err := domain.ParseSCIMGroup([]byte(body))
				if err == nil {
					_, err = f.s.ReplaceSCIMGroup(ctx, f.token, g.ID, "", in)
				}
				if err != nil {
					failed <- err
				}
			}
		})
	}
	wg.Wait()
	close(failed)
	for err := range failed {
		t.Error(err)
	}
	// The last ones: First has c (11%3=2), Second has a (12%3=0).
	f.want(t, "at the end", map[string]string{"a": "member/-", "b": "-/-", "c": "member/member"})
}

// A change larger than one step is finished by further transactions, those
// who lose access first, and by the worker when the request stops.
func TestPGGroupAccessWorksInSteps(t *testing.T) {
	f := newGroupAccessFixture(t)
	ctx, db := systemTestContext(), f.pool
	const people = domain.IdentityGroupStep*2 + 7
	seedGroupPeople(t, f, people)
	g := f.group(t, "Large")
	f.mapTo(t, g, f.team.team.ID)
	if _, err := db.Exec(ctx, `INSERT INTO identity_group_members (group_id, subject, added_at) SELECT $1, id, now() FROM enterprise_scim_users WHERE enterprise_id=$2`, g.ID, f.enterprise.ID); err != nil {
		t.Fatal(err)
	}
	c := newGroupChange(g, domain.IdentityGroupMembersChanged, scimActorOf(f.token))
	members := func() (n int) {
		if err := db.QueryRow(ctx, `SELECT count(*) FROM identity_group_grants WHERE enterprise_id=$1 AND team_id IS NOT NULL`, f.enterprise.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := f.s.withIdentity(ctx, func(ctx context.Context) error {
		more, err := f.s.changeGroupAccess(ctx, c, nil, false)
		if err == nil && !more {
			err = errors.New("nobody waits")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := members(); n != 0 {
		t.Fatalf("with the change itself: %d", n)
	}
	st, err := f.s.groupAccessStore()
	if err != nil {
		t.Fatal(err)
	}
	if more, err := identityResult(ctx, f.s, func(ctx context.Context) (bool, error) {
		return f.s.stepIdentityGroups(ctx, st, f.enterprise.ID, domain.IdentityGroupStep)
	}); err != nil || !more {
		t.Fatalf("one step: %v %v", more, err)
	}
	if n := members(); n != domain.IdentityGroupStep {
		t.Fatalf("after one step: %d", n)
	}
	if _, err := f.s.RestoreIdentityGroupChange(ctx, f.team.owner.ID, f.enterprise.ID, f.lastChange(t, domain.IdentityGroupMembersChanged).ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an undo while the change takes effect: %v", err)
	}
	worker, ok := f.s.IdentityGroupWorker()
	if !ok {
		t.Fatal("no worker")
	}
	if err := worker.Process(ctx); err != nil {
		t.Fatal(err)
	}
	if n := members(); n != people {
		t.Fatalf("after the worker: %d", n)
	}
	if got := f.lastChange(t, domain.IdentityGroupMembersChanged); got.Given != people {
		t.Fatalf("the change %+v", got)
	}
}

// seedGroupPeople writes n accounts with an active, linked identity.
func seedGroupPeople(t *testing.T, f *groupAccessFixture, n int) {
	t.Helper()
	ctx := systemTestContext()
	run := domain.NewID("")[:12]
	for _, sql := range []string{
		`INSERT INTO users SELECT (jsonb_populate_record(u, jsonb_build_object('id','u_'||md5($1||i),'username','seed-'||$1||'-'||i,'email','seed-'||$1||'-'||i||'@example.test'))).* FROM users u, generate_series(1,$2::int) i WHERE u.id=$3`,
		`INSERT INTO enterprise_memberships(enterprise_id,user_id,role,created_at) SELECT $3,'u_'||md5($1||i),'member',now() FROM generate_series(1,$2::int) i`,
		`INSERT INTO enterprise_scim_users(id,enterprise_id,external_id,user_name,user_name_key,active,record,version,linked_user_id,linked_at,created_at,updated_at)
			SELECT 'scimu_'||md5($1||i),$3,'seed-'||$1||i,'seed-'||$1||i,'seed-'||$1||i,true,'{}'::jsonb,1,'u_'||md5($1||i),now(),now(),now() FROM generate_series(1,$2::int) i`,
	} {
		third := f.enterprise.ID
		if strings.HasPrefix(sql, "INSERT INTO users") {
			third = f.team.owner.ID
		}
		if _, err := f.pool.Exec(ctx, sql, run, n, third); err != nil {
			t.Fatal(sql, err)
		}
	}
}

// A team or an organization that goes leaves nobody without what the
// others give, and an organization that leaves the enterprise keeps its
// people.
func TestPGGroupMappingsFollowTeamsAndOrganizations(t *testing.T) {
	f := newGroupAccessFixture(t, "a")
	ctx, org, owner := systemTestContext(), f.team.organization.ID, f.team.owner.ID
	g := f.group(t, "Everyone", "a")
	f.mapTo(t, g, f.team.team.ID)
	if err := f.s.DeleteTeam(ctx, owner, org, f.team.team.ID); err != nil {
		t.Fatal(err)
	}
	f.want(t, "without the team", map[string]string{"a": "member/-"})
	if m := f.view(t).Groups[0].Mappings; len(m) != 1 || m[0].TeamID != "" {
		t.Fatalf("the mapping %+v", m)
	}
	f.set(t, g)
	f.set(t, g, "a")
	if kept, err := f.s.RemoveEnterpriseOrganization(ctx, owner, f.enterprise.ID, org); err != nil || kept != 1 {
		t.Fatalf("people of groups who stay: %d %v", kept, err)
	}
	var target string
	if err := f.pool.QueryRow(ctx, `SELECT target_id FROM enterprise_audit_events WHERE enterprise_id=$1 AND action='enterprise.organization.removed'`, f.enterprise.ID).Scan(&target); err != nil || target != org+":group_people_kept=1" {
		t.Fatalf("the audit log: %q %v", target, err)
	}
	if out, err := f.s.RestoreIdentityGroupChange(ctx, owner, f.enterprise.ID, f.lastChange(t, domain.IdentityGroupMembersChanged).ID); err != nil || out != (domain.IdentityGroupRestored{}) {
		t.Fatalf("an undo after the organization left: %+v %v", out, err)
	}
	f.set(t, g)
	f.want(t, "outside the enterprise", map[string]string{"a": "member/-"})
	if m := f.view(t).Groups[0].Mappings; len(m) != 0 {
		t.Fatalf("the mapping %+v", m)
	}
}

// The size of a step follows how long the last one held the lock.
func TestPGGroupStepsFitTheirTime(t *testing.T) {
	for _, c := range []struct {
		people int
		took   time.Duration
		want   int
	}{{100, time.Second, 50}, {5, time.Minute, 5}, {50, 300 * time.Millisecond, 50}, {50, 10 * time.Millisecond, 100}, {100, 0, 100}} {
		if got := nextIdentityGroupStep(c.people, c.took); got != c.want {
			t.Errorf("after %d in %s: %d, want %d", c.people, c.took, got, c.want)
		}
	}
}

// After the plan lapses nobody maps a group, but what is mapped goes on:
// people get and lose access, and a mapping can be removed.
func TestPGGroupMappingsGoOnAfterALapse(t *testing.T) {
	f := newGroupAccessFixture(t, "a", "b")
	ctx := systemTestContext()
	g := f.group(t, "Everyone", "a")
	m := f.mapTo(t, g, "")
	f.s.SetEnterpriseSettingsPolicy(&lapsedEnterprise{id: f.enterprise.ID})
	if _, err := f.s.MapIdentityGroup(ctx, f.team.owner.ID, f.enterprise.ID, g.ID, f.team.organization.ID, f.team.team.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("a mapping after the lapse: %v", err)
	}
	f.set(t, g, "b")
	f.want(t, "after the lapse", map[string]string{"a": "-/-", "b": "member/-"})
	if err := f.s.UnmapIdentityGroup(ctx, f.team.owner.ID, f.enterprise.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	f.want(t, "unmapped", map[string]string{"b": "-/-"})
}

type groupLossMail struct{ sent []domain.EmailMessage }

func (m *groupLossMail) Send(_ context.Context, _ string, message domain.EmailMessage) (string, error) {
	m.sent = append(m.sent, message)
	return "sent", nil
}

// The owners hear once of a change that ended the access of 20 people, also
// when the provider sent one request for each person, and not of a smaller.
func TestPGGroupLossOfManyIsTold(t *testing.T) {
	f := newGroupAccessFixture(t)
	ctx, mail := systemTestContext(), &groupLossMail{}
	if err := f.s.ConfigureInvitationEmail(mail, "CXTHub <noreply@example.test>", "https://hub.example.test"); err != nil {
		t.Fatal(err)
	}
	seedGroupPeople(t, f, domain.IdentityGroupNotice)
	rows, err := f.pool.Query(ctx, `SELECT id FROM enterprise_scim_users WHERE enterprise_id=$1`, f.enterprise.ID)
	if err != nil {
		t.Fatal(err)
	}
	people, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	g, err := f.s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "Sales", people...))
	if err != nil {
		t.Fatal(err)
	}
	f.mapTo(t, g, "")
	link := "https://hub.example.test/enterprises/" + f.enterprise.Slug + "?tab=settings#group-changes"
	worker, _ := f.s.IdentityGroupWorker()
	notices, _ := f.s.NoticeEmailWorker()
	told := func() (n int) {
		if err := worker.Process(ctx); err != nil {
			t.Fatal(err)
		}
		for sent := true; sent; {
			if sent, err = notices.Send(ctx); err != nil {
				t.Fatal(err)
			}
		}
		for _, m := range mail.sent {
			if strings.Contains(m.Text, f.enterprise.Name) && strings.Contains(m.Text, `At least 20 people lost access`) && strings.Contains(m.Text, "\nGroup: Sales\n") && strings.Contains(m.Text, link) && strings.Contains(m.HTML, `href="`+link+`"`) {
				n++
			}
		}
		return n
	}
	for left := len(people) - 1; left >= 0; left-- {
		if n := told(); n != 0 {
			t.Fatalf("told with %d left: %d", left+1, n)
		}
		if _, err := f.s.ReplaceSCIMGroup(ctx, f.token, g.ID, "", scimGroupIn(t, "Sales", people[:left]...)); err != nil {
			t.Fatal(err)
		}
	}
	if n := told(); n != 0 {
		t.Fatal("told while more may follow")
	}
	if _, err := f.pool.Exec(ctx, `UPDATE identity_group_changes SET changed_at=changed_at-$2::interval WHERE enterprise_id=$1`, f.enterprise.ID, domain.IdentityGroupQuiet); err != nil {
		t.Fatal(err)
	}
	if first, second := told(), told(); first != 1 || second != 1 {
		t.Fatalf("told %d times, then %d: %+v", first, second, mail.sent)
	}
	// What follows the e-mail is another change, so it is told on its own.
	before := f.lastChange(t, domain.IdentityGroupMembersChanged)
	f.set(t, g)
	if _, err := f.s.ReplaceSCIMGroup(ctx, f.token, g.ID, "", scimGroupIn(t, "Sales", people...)); err != nil {
		t.Fatal(err)
	}
	if after := f.lastChange(t, domain.IdentityGroupMembersChanged); after.ID == before.ID {
		t.Fatalf("the told change went on: %+v", after)
	}
}

// A group's mapping to an organization that was deleted gives nothing and is
// not listed; the group goes on giving its other organization.
func TestPGGroupMappingOfADeletedOrganizationGivesNothing(t *testing.T) {
	f := newGroupAccessFixture(t, "a", "b")
	ctx, owner := systemTestContext(), f.team.owner
	g := f.group(t, "Everyone", "a")
	f.mapTo(t, g, "")
	other, err := f.s.CreateOrganization(ctx, owner, "Other", "other-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.LinkEnterpriseOrganization(ctx, owner.ID, f.enterprise.ID, other.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.MapIdentityGroup(ctx, owner.ID, f.enterprise.ID, g.ID, other.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DeleteOrganization(ctx, owner.ID, other.ID, other.Slug); err != nil {
		t.Fatal(err)
	}
	f.set(t, g, "b")
	f.want(t, "after the other organization's deletion", map[string]string{"a": "-/-", "b": "member/-"})
	var members int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM organization_memberships WHERE organization_id=$1`, other.ID).Scan(&members); err != nil || members != 0 {
		t.Fatalf("members of the deleted organization: %d %v", members, err)
	}
	if m := f.view(t).Groups[0].Mappings; len(m) != 1 || m[0].OrganizationID != f.team.organization.ID {
		t.Fatalf("the mappings listed: %+v", m)
	}
}

// How far an undo came is stored: after a reload, or for another owner, the
// settings show it, and what the group ends meanwhile is another change.
func TestPGGroupUndoKeepsItsProgress(t *testing.T) {
	f := newGroupAccessFixture(t, "a", "b", "c")
	ctx, owner := systemTestContext(), f.team.owner.ID
	g := f.group(t, "Everyone", "a", "b", "c")
	f.mapTo(t, g, f.team.team.ID)
	if name := f.view(t).Groups[0].Mappings[0].TeamName; name != f.team.team.Name {
		t.Fatalf("the mapped team's name: %q", name)
	}
	f.set(t, g, "c")
	c := f.lastChange(t, domain.IdentityGroupMembersChanged)
	st, err := f.s.groupAccessStore()
	if err != nil {
		t.Fatal(err)
	}
	undo := func(limit int) (out domain.IdentityGroupRestored) {
		t.Helper()
		if err := f.s.withIdentity(ctx, func(ctx context.Context) error {
			now, err := st.GetIdentityGroupChange(ctx, f.enterprise.ID, c.ID)
			if err == nil {
				out, _, err = st.RestoreIdentityGroupChange(ctx, now, owner, limit, time.Now().UTC())
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := undo(2); out.Total != 4 || out.Left != 2 || !out.More {
		t.Fatalf("the first step %+v", out)
	}
	if got := f.lastChange(t, domain.IdentityGroupMembersChanged); got.UndoStartedAt == nil || got.UndoneAt != nil || got.UndoTotal != 4 || got.UndoLeft != 2 {
		t.Fatalf("the change after one step %+v", got)
	}
	f.set(t, g)
	if later := f.lastChange(t, domain.IdentityGroupMembersChanged); later.ID == c.ID || later.Ended != 1 {
		t.Fatalf("the later loss %+v", later)
	}
	if out, err := f.s.RestoreIdentityGroupChange(ctx, owner, f.enterprise.ID, c.ID); err != nil || out.Total != 4 || out.Left != 0 || out.More {
		t.Fatalf("the rest %+v %v", out, err)
	}
	f.want(t, "restored", map[string]string{"a": "member/member", "b": "member/member", "c": "-/-"})
}
