//go:build postgres

package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func scimGroupIn(t *testing.T, name string, members ...string) domain.SCIMGroupInput {
	t.Helper()
	in, err := domain.ParseSCIMGroup([]byte(`{"displayName":"` + name + `","members":[` + scimMemberValues(members) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func scimMemberValues(members []string) string {
	var values []string
	for _, member := range members {
		values = append(values, `{"value":"`+member+`"}`)
	}
	return strings.Join(values, ",")
}

func (f scimFixture) person(t *testing.T, subject string) string {
	t.Helper()
	u, err := f.s.CreateSCIMUser(systemTestContext(), f.token, scimUserIn(t, `{"userName":"`+subject+`@idp.example.test","externalId":"`+subject+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func (f scimFixture) db(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db, err := pgxpool.New(systemTestContext(), collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func wantSCIMError(t *testing.T, err error, status int, kind, detail string) {
	t.Helper()
	var e *domain.SCIMError
	if !errors.As(err, &e) || e.Status != status || e.Type != kind || !strings.Contains(e.Detail, detail) {
		t.Fatalf("want %d %s %q, got %v", status, kind, detail, err)
	}
}

// The provider's groups are kept as it sends them, found again by name,
// changed as Okta and Entra change them, and recorded; whoever is in one has
// the access they had without it.
func TestPGSCIMGroupsAreKeptAndGrantNothing(t *testing.T) {
	f := newSCIMFixture(t)
	s, ctx, ep := f.s, systemTestContext(), f.enterprise.ID
	a, b, c := f.person(t, "subject-a"), f.person(t, "subject-b"), f.person(t, "subject-c")
	// Person a has an account: a member of the enterprise, in no organization.
	person := f.team.outsider
	if _, err := f.verify(t, person.ID, "subject-a"); err != nil {
		t.Fatal(err)
	}
	created, err := s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "Engineering", b, a))
	if err != nil || created.Version != 1 || created.EnterpriseID != ep {
		t.Fatalf("%+v %v", created, err)
	}
	read := func(want ...string) domain.IdentityGroup {
		t.Helper()
		g, err := s.GetSCIMGroup(ctx, f.token, created.ID, true)
		slices.Sort(want)
		if err != nil || !slices.Equal(g.Members, want) {
			t.Fatalf("%+v %v, want members %v", g, err, want)
		}
		return g
	}
	read(a, b)
	if g, err := s.GetSCIMGroup(ctx, f.token, created.ID, false); err != nil || g.Members != nil || g.DisplayName != "Engineering" {
		t.Fatalf("without members: %+v %v", g, err)
	}
	if role, member := s.OrganizationRoleOf(ctx, f.team.organization.ID, person.ID); member {
		t.Fatalf("a group made the person %s of the organization", role)
	}

	patch := func(ops string) domain.IdentityGroup {
		t.Helper()
		parsed, err := domain.ParseSCIMGroupPatch([]byte(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":` + ops + `}`))
		if err != nil {
			t.Fatal(err)
		}
		g, err := s.PatchSCIMGroup(ctx, f.token, created.ID, "", parsed)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if g := patch(`[{"op":"remove","path":"members[value eq \"` + b + `\"]"},{"op":"add","path":"members","value":[{"value":"` + c + `"}]}]`); g.Version != 2 {
		t.Fatalf("%+v", g)
	}
	if g := read(a, c); g.Version != 2 {
		t.Fatalf("%+v", g)
	}
	// Repeating what is so changes nothing, the version included.
	if g := patch(`[{"op":"Add","path":"members","value":[{"value":"` + c + `"}]}]`); g.Version != 2 {
		t.Fatalf("a repeated add: %+v", g)
	}
	// Someone who is not provisioned here: nothing of the change is kept.
	stranger := "scimu_" + strings.Repeat("0", 32)
	ops, _ := domain.ParseSCIMGroupPatch([]byte(`{"schemas":["` + domain.SCIMSchemaPatchOp + `"],"Operations":[{"op":"remove","path":"members"},{"op":"add","path":"members","value":[{"value":"` + stranger + `"}]}]}`))
	_, err = s.PatchSCIMGroup(ctx, f.token, created.ID, "", ops)
	wantSCIMError(t, err, 400, "invalidValue", stranger)
	_, err = s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "Strangers", a, stranger))
	wantSCIMError(t, err, 400, "invalidValue", stranger)
	read(a, c)
	if _, err = s.PatchSCIMGroup(ctx, f.token, created.ID, `W/"1"`, ops); !errors.Is(err, domain.ErrSCIMPrecondition) {
		t.Fatalf("a stale ETag: %v", err)
	}

	// One name, one group, whatever its case; found by it.
	_, err = s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "ENGINEERING"))
	wantSCIMError(t, err, 409, "uniqueness", "displayName")
	second, err := s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "Design", a))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.ReplaceSCIMGroup(ctx, f.token, second.ID, "", domain.SCIMGroupInput{DisplayName: "engineering"})
	wantSCIMError(t, err, 409, "uniqueness", "displayName")
	found, total, err := s.ListSCIMGroups(ctx, f.token, domain.SCIMFilter{Attribute: "displayname", Value: "eNgineering"}, 1, 100, false)
	if err != nil || total != 1 || len(found) != 1 || found[0].ID != created.ID || found[0].Members != nil {
		t.Fatalf("by name: %+v %d %v", found, total, err)
	}
	page, total, err := s.ListSCIMGroups(ctx, f.token, domain.SCIMFilter{}, 2, 1, true)
	if err != nil || total != 2 || len(page) != 1 || page[0].ID != second.ID || !slices.Equal(page[0].Members, []string{a}) {
		t.Fatalf("the second page: %+v %d %v", page, total, err)
	}
	// A rename keeps the members it does not name.
	if g, err := s.ReplaceSCIMGroup(ctx, f.token, second.ID, "", domain.SCIMGroupInput{DisplayName: "Product"}); err != nil || g.DisplayName != "Product" || !slices.Equal(g.Members, []string{a}) {
		t.Fatalf("a rename: %+v %v", g, err)
	}

	// A deactivated identity stays in its groups, as the provider says; a
	// deleted one leaves them, and each group counts a change.
	if _, err := s.PatchSCIMUser(ctx, f.token, c, "", scimPatchOps(t, `[{"op":"replace","path":"active","value":false}]`)); err != nil {
		t.Fatal(err)
	}
	read(a, c)
	if err := s.DeleteSCIMUser(ctx, f.token, c, ""); err != nil {
		t.Fatal(err)
	}
	if g := read(a); g.Version != 3 {
		t.Fatalf("after a member was deleted: %+v", g)
	}

	// Deleting a group changes nobody's access.
	if err := s.DeleteSCIMGroup(ctx, f.token, created.ID, `W/"1"`); !errors.Is(err, domain.ErrSCIMPrecondition) {
		t.Fatalf("a stale delete: %v", err)
	}
	if err := s.DeleteSCIMGroup(ctx, f.token, created.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSCIMGroup(ctx, f.token, created.ID, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleting twice: %v", err)
	}
	if _, member := s.EnterpriseRoleOf(ctx, ep, person.ID); !member {
		t.Fatal("deleting a group took the person out of the enterprise")
	}
	actions := scimAuditActions(t, f)
	for action, want := range map[string]int{"enterprise.scim.group_created": 2, "enterprise.scim.group_updated": 1, "enterprise.scim.group_members_changed": 1, "enterprise.scim.group_deleted": 1} {
		if scimCount(actions, action) != want {
			t.Fatalf("%s: want %d in %v", action, want, actions)
		}
	}
}

// Another enterprise's token sees and changes nothing of these groups, and
// its people cannot be put in one; a revoked token changes nothing.
func TestPGSCIMGroupsStayInTheirEnterprise(t *testing.T) {
	f, other := newSCIMFixture(t), newSCIMFixture(t)
	s, ctx := f.s, systemTestContext()
	mine, theirs := f.person(t, "subject-a"), other.person(t, "subject-a")
	g, err := s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "Engineering", mine))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSCIMGroup(ctx, other.token, scimGroupIn(t, "Engineering", theirs)); err != nil {
		t.Fatalf("the same name in another enterprise: %v", err)
	}
	_, err = s.ReplaceSCIMGroup(ctx, f.token, g.ID, "", scimGroupIn(t, "Engineering", theirs))
	wantSCIMError(t, err, 400, "invalidValue", theirs)
	if _, err := s.GetSCIMGroup(ctx, other.token, g.ID, true); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another enterprise read the group: %v", err)
	}
	if _, err := s.ReplaceSCIMGroup(ctx, other.token, g.ID, "", scimGroupIn(t, "Taken")); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another enterprise changed the group: %v", err)
	}
	if err := s.DeleteSCIMGroup(ctx, other.token, g.ID, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another enterprise deleted the group: %v", err)
	}
	if err := s.RevokeSCIMToken(ctx, f.team.owner.ID, f.enterprise.ID, f.token.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSCIMGroup(ctx, f.token, g.ID, ""); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("a revoked token deleted the group: %v", err)
	}
}

// Requests at the same time lose no change: each adds its person, and one
// ETag admits one change only.
func TestPGSCIMGroupConcurrentChanges(t *testing.T) {
	f := newSCIMFixture(t)
	s, ctx := f.s, systemTestContext()
	const n = 12
	var people []string
	for i := 0; i < n; i++ {
		people = append(people, f.person(t, fmt.Sprintf("subject-%d", i)))
	}
	g, err := s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "Engineering"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(ifMatch string, member func(int) string) (ok int) {
		var wait sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wait.Add(1)
			go func() {
				defer wait.Done()
				ops := []domain.SCIMPatchOperation{{Op: "add", Path: "members", Value: []byte(`[` + scimMemberValues([]string{member(i)}) + `]`)}}
				_, errs[i] = s.PatchSCIMGroup(ctx, f.token, g.ID, ifMatch, ops)
			}()
		}
		wait.Wait()
		for _, err := range errs {
			if err == nil {
				ok++
			} else if ifMatch == "" || !errors.Is(err, domain.ErrSCIMPrecondition) {
				t.Fatal(err)
			}
		}
		return ok
	}
	if ok := run(`W/"1"`, func(i int) string { return people[i] }); ok != 1 {
		t.Fatalf("%d changes with one ETag", ok)
	}
	run("", func(i int) string { return people[i] })
	got, err := s.GetSCIMGroup(ctx, f.token, g.ID, true)
	slices.Sort(people)
	if err != nil || !slices.Equal(got.Members, people) || got.Version != n+1 {
		t.Fatalf("version %d, %d members, %v", got.Version, len(got.Members), err)
	}
}

// A full group is kept in one request, a page of groups ends before it holds
// more members than one answer may, and an enterprise holds no more groups
// than its limit.
func TestPGSCIMGroupLimits(t *testing.T) {
	f := newSCIMFixture(t)
	s, ctx, ep := f.s, systemTestContext(), f.enterprise.ID
	if _, err := f.db(t).Exec(ctx, `INSERT INTO enterprise_scim_users (id, enterprise_id, external_id, user_name, user_name_key, active, record, version, created_at, updated_at)
		SELECT 'scimu_'||md5($1||i), $1, 's'||i, 'u'||i, 'u'||i, true, '{}', 1, now(), now() FROM generate_series(1, $2::int) i`, ep, domain.SCIMMaxGroupMembers); err != nil {
		t.Fatal(err)
	}
	rows, err := f.db(t).Query(ctx, `SELECT id FROM enterprise_scim_users WHERE enterprise_id=$1`, ep)
	if err != nil {
		t.Fatal(err)
	}
	var everyone []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		everyone = append(everyone, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	pages := domain.SCIMMaxListedMembers / domain.SCIMMaxGroupMembers
	for i := range pages + 1 {
		if g, err := s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, fmt.Sprintf("Full %d", i), everyone...)); err != nil || len(g.Members) != domain.SCIMMaxGroupMembers {
			t.Fatal(len(g.Members), err)
		}
	}
	listed, total, err := s.ListSCIMGroups(ctx, f.token, domain.SCIMFilter{}, 1, 100, true)
	if err != nil || total != pages+1 || len(listed) != pages || len(listed[0].Members) != domain.SCIMMaxGroupMembers {
		t.Fatalf("%d groups of %d %v", len(listed), total, err)
	}
	if rest, _, err := s.ListSCIMGroups(ctx, f.token, domain.SCIMFilter{}, pages+1, 100, true); err != nil || len(rest) != 1 {
		t.Fatalf("the rest: %d %v", len(rest), err)
	}
	if names, _, err := s.ListSCIMGroups(ctx, f.token, domain.SCIMFilter{}, 1, 100, false); err != nil || len(names) != pages+1 {
		t.Fatalf("without members: %d %v", len(names), err)
	}
	if _, err := f.db(t).Exec(ctx, `INSERT INTO identity_groups (id, source, enterprise_id, display_name, version, created_at, updated_at)
		SELECT 'idgrp_'||md5($1||i), 'scim', $1, 'g'||i, 1, now(), now() FROM generate_series(1, $2::int) i`, ep, domain.SCIMMaxGroups-pages-1); err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "One more"))
	wantSCIMError(t, err, 403, "", "1000 groups")
}

// A deleted enterprise keeps its groups, with their members and what they
// were mapped to, in case it is restored. They give nobody anything: neither
// the SCIM address nor the worker acts on them.
func TestPGDeletedEnterpriseKeepsItsGroupsUnused(t *testing.T) {
	f := newSCIMFixture(t)
	s, ctx, ep := f.s, systemTestContext(), f.enterprise.ID
	g, err := s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "Engineering", f.person(t, "subject-a")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MapIdentityGroup(ctx, f.team.owner.ID, ep, g.ID, f.team.organization.ID, f.team.team.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteOrganization(ctx, f.team.owner.ID, f.team.organization.ID, f.team.organization.Slug); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEnterprise(ctx, f.team.owner.ID, ep, f.enterprise.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSCIMGroup(ctx, f.token, scimGroupIn(t, "Late")); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("a group of a request authenticated before the deletion: %v", err)
	}
	worker, ok := s.IdentityGroupWorker()
	if !ok {
		t.Fatal("no worker")
	}
	if err := worker.Process(ctx); err != nil {
		t.Fatal(err)
	}
	var kept string
	if err := f.db(t).QueryRow(ctx, `SELECT concat_ws(',', (SELECT count(*) FROM identity_groups WHERE enterprise_id=$1), (SELECT count(*) FROM identity_group_members WHERE group_id=$2),
		(SELECT count(*) FROM identity_group_mappings WHERE group_id=$2 AND team_id=$4), (SELECT count(*) FROM organization_memberships WHERE organization_id=$3))`,
		ep, g.ID, f.team.organization.ID, f.team.team.ID).Scan(&kept); err != nil || kept != "1,1,1,0" {
		t.Fatalf("groups, members, mappings and organization members kept: %s %v", kept, err)
	}
	if _, err := s.AuthenticateSCIM(ctx, ep, f.raw); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("the deleted enterprise's token: %v", err)
	}
}
