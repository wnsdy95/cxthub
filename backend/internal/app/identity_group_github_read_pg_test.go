//go:build postgres

package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// githubTeamsFake is a GitHub organization with teams. short makes the next
// reads of a team's members miss somebody, as a list of several pages can.
type githubTeamsFake struct {
	githubFake
	installation domain.GitHubInstallation
	teams        []domain.GitHubTeam
	in           map[int64][]int64
	short        int
	err          error
	reads        int
	during       func() // Runs once, while the teams are being read.
}

func (f *githubTeamsFake) Installation(context.Context, int64) (domain.GitHubInstallation, error) {
	if during := f.during; during != nil {
		f.during = nil
		during()
	}
	return f.installation, f.err
}
func (f *githubTeamsFake) Teams(context.Context, int64, string) ([]domain.GitHubTeam, error) {
	f.reads++
	return slices.Clone(f.teams), f.err
}
func (f *githubTeamsFake) TeamMembers(_ context.Context, _ int64, _, slug string) ([]int64, error) {
	for _, t := range f.teams {
		if t.Slug == slug {
			in := slices.Clone(f.in[t.ID])
			if f.short > 0 && len(in) > 0 {
				f.short--
				in = in[1:]
			}
			return in, f.err
		}
	}
	return nil, &domain.GitHubError{Status: 404, Err: domain.ErrNotFound}
}

type githubReadFixture struct {
	*githubGroupFixture
	remote *githubTeamsFake
	worker *GitHubGroupWorker
	at     time.Time
}

const (
	platformTeam int64 = 11
	secondTeam   int64 = 12
)

func newGitHubReadFixture(t *testing.T, names ...string) *githubReadFixture {
	t.Helper()
	f := &githubReadFixture{githubGroupFixture: newGitHubGroupFixture(t, names...), at: time.Now().UTC().Truncate(time.Microsecond)}
	f.remote = &githubTeamsFake{installation: domain.GitHubInstallation{ID: time.Now().UnixNano(), AccountID: time.Now().UnixNano(), Kind: "Organization", Login: "acme"},
		teams: []domain.GitHubTeam{{ID: platformTeam, Slug: "platform", Name: "Platform"}, {ID: secondTeam, Slug: "second", Name: "Second"}}, in: map[int64][]int64{}}
	f.github = NewGitHubConnections(f.s, &Service{meta: f.st, repositories: f.st}, f.st, f.remote)
	for _, name := range names {
		f.verified(t, name, true)
	}
	f.connect(t, func(c *domain.GitHubConnection) {
		*c = domain.GitHubConnection{NamespaceID: f.team.organization.NamespaceID, Installation: f.remote.installation, Enabled: true, Generation: 1, Status: "connected", CheckedAt: f.at}
	})
	worker, ok := f.github.GroupWorker()
	if !ok {
		t.Fatal("no worker")
	}
	worker.now = func() time.Time { return f.at }
	f.worker = worker
	t.Cleanup(func() {
		f.exec(t, `DELETE FROM notice_emails WHERE id LIKE 'github-team%'`)
	})
	// The database is shared: only this organization may be due.
	f.exec(t, `UPDATE identity_group_sources SET next_read_at='infinity', read_generation=(SELECT (c.body->>'generation')::bigint FROM github_connections c JOIN namespaces n ON n.id=c.id WHERE n.organization_id=identity_group_sources.organization_id)`)
	return f
}

func (f *githubReadFixture) connect(t *testing.T, change func(*domain.GitHubConnection)) {
	t.Helper()
	if err := f.st.WithinIdentity(systemTestContext(), func(ctx context.Context) error {
		c, err := f.st.GetGitHubConnection(ctx, f.team.organization.NamespaceID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		change(&c)
		return f.st.PutGitHubConnection(ctx, c)
	}); err != nil {
		t.Fatal(err)
	}
}

func (f *githubReadFixture) teamHas(team int64, names ...string) {
	f.remote.in[team] = nil
	for _, n := range f.numbers(names...) {
		id, _ := strconv.ParseInt(n, 10, 64)
		f.remote.in[team] = append(f.remote.in[team], id)
	}
}

func (f *githubReadFixture) read(t *testing.T, later time.Duration) {
	t.Helper()
	f.at = f.at.Add(later)
	if err := f.worker.Process(systemTestContext()); err != nil {
		t.Fatal(err)
	}
}

func (f *githubReadFixture) mapGitHub(t *testing.T, team int64, into string) domain.IdentityGroupMapping {
	t.Helper()
	m, err := f.github.MapGitHubTeam(systemTestContext(), f.team.owner.ID, f.enterprise.ID, f.team.organization.ID, team, into)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (f *githubReadFixture) view(t *testing.T) IdentityGroupsView {
	t.Helper()
	v, err := f.s.GetIdentityGroups(systemTestContext(), f.team.owner.ID, f.enterprise.ID)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (f *githubReadFixture) notices(t *testing.T, prefix string) []string {
	t.Helper()
	rows, err := f.pool.Query(systemTestContext(), `SELECT record->'message'->>'text' FROM notice_emails WHERE id LIKE $1||'%' ORDER BY id`, prefix)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		out = append(out, text)
	}
	return out
}

// joined is the e-mails that told these people that a team added them.
func (f *githubReadFixture) joined(t *testing.T, names ...string) []string {
	t.Helper()
	var out []string
	for _, name := range names {
		out = append(out, f.notices(t, "github-team-joined/%/"+domain.HashToken(f.team.organization.ID+"/"+f.people[name].ID))...)
	}
	return out
}

// sources is how many rows say how reading the organization's teams goes.
func (f *githubReadFixture) sources(t *testing.T) (n int) {
	t.Helper()
	if err := f.pool.QueryRow(systemTestContext(), `SELECT count(*) FROM identity_group_sources WHERE organization_id=$1`, f.team.organization.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPGGitHubTeamsAreMappedAndRead(t *testing.T) {
	f := newGitHubReadFixture(t, "first", "second", "third")
	ctx := systemTestContext()
	owner, ep, org, team := f.team.owner.ID, f.enterprise.ID, f.team.organization.ID, f.team.team.ID
	f.teamHas(platformTeam, "first", "second")
	f.remote.in[platformTeam] = append(f.remote.in[platformTeam], 5)

	if p, err := f.github.PreviewGitHubTeamMapping(ctx, owner, ep, org, platformTeam, team); err != nil || p.Joining != 2 || p.Waiting != 1 || p.Members != 0 {
		t.Fatalf("the preview: %+v %v", p, err)
	}
	if _, err := f.github.MapGitHubTeam(ctx, f.people["first"].ID, ep, org, platformTeam, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("somebody else mapped a team", err)
	}
	if _, err := f.github.MapGitHubTeam(ctx, owner, ep, org, 99, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("an unknown team", err)
	}
	m := f.mapGitHub(t, platformTeam, team)
	f.want(t, "mapped", map[string]string{"first": "member/member", "second": "member/member", "third": "-/-"})
	if _, err := f.github.MapGitHubTeam(ctx, owner, ep, org, platformTeam, team); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("mapped twice", err)
	}
	if v := f.view(t); len(v.Sources) != 1 || v.Sources[0].LostAt != nil || !slices.ContainsFunc(v.Groups, func(g IdentityGroupView) bool {
		return g.ID == m.GroupID && g.Source == domain.IdentityGroupGitHub && len(g.Mappings) == 1
	}) {
		t.Fatalf("the view: %+v", v)
	}

	// Nothing is read before it is due.
	reads := f.remote.reads
	f.read(t, time.Minute)
	if f.remote.reads != reads {
		t.Fatal("read too early")
	}
	// Someone joins, the team is renamed.
	f.teamHas(platformTeam, "first", "second", "third")
	f.remote.teams[0].Name = "Platform 2"
	f.read(t, domain.GitHubGroupRead)
	f.want(t, "joined", map[string]string{"third": "member/member"})
	if v := f.view(t); !slices.ContainsFunc(v.Groups, func(g IdentityGroupView) bool { return g.DisplayName == "Platform 2" }) {
		t.Fatalf("not renamed: %+v", v.Groups)
	}
	// One read that misses somebody ends nothing.
	f.remote.short = 1
	f.read(t, domain.GitHubGroupRead)
	f.want(t, "missed once", map[string]string{"first": "member/member", "second": "member/member", "third": "member/member"})
	// A webhook lets it be read at once.
	f.teamHas(platformTeam, "first", "third")
	f.connect(t, func(c *domain.GitHubConnection) { c.Generation++ })
	f.read(t, time.Second)
	f.want(t, "left", map[string]string{"first": "member/member", "second": "-/-", "third": "member/member"})

	// The owner cannot take somebody out by hand whom the team gives access.
	if err := f.s.OffboardOrganizationMember(ctx, owner, org, f.people["first"].ID, "revoke"); !errors.Is(err, domain.ErrManagedByGitHubTeam) || !errors.Is(err, domain.ErrManagedByGroup) {
		t.Fatal("removed by hand", err)
	}
	// The team is deleted on GitHub: it ends at once, and can be undone.
	f.remote.teams = f.remote.teams[1:]
	f.read(t, domain.GitHubGroupRead)
	f.want(t, "deleted", map[string]string{"first": "-/-", "third": "-/-"})
	c := f.lastChange(t, domain.IdentityGroupDeleted)
	if out, err := f.s.RestoreIdentityGroupChange(ctx, owner, ep, c.ID); err != nil || out.Organizations != 2 || out.Teams != 2 {
		t.Fatalf("undone: %+v %v", out, err)
	}
	if n := f.sources(t); n != 0 {
		t.Fatalf("the deleted team was the last one, and %d rows are left", n)
	}

	// Removing the last mapping of a team forgets the team.
	f.teamHas(secondTeam, "second")
	m = f.mapGitHub(t, secondTeam, "")
	f.want(t, "the second team", map[string]string{"second": "member/-"})
	if err := f.s.UnmapIdentityGroup(ctx, owner, ep, m.ID); err != nil {
		t.Fatal(err)
	}
	f.want(t, "unmapped", map[string]string{"second": "-/-"})
	if v := f.view(t); len(v.Sources) != 0 || slices.ContainsFunc(v.Groups, func(g IdentityGroupView) bool { return g.Source == domain.IdentityGroupGitHub }) {
		t.Fatalf("still there: %+v", v)
	}
	if n := f.sources(t); n != 0 {
		t.Fatalf("no team is mapped, and %d rows are left", n)
	}
}

// A read that ends after the last mapping was removed stores and tells
// nothing, however it ends.
func TestPGGitHubTeamsUnmappedDuringARead(t *testing.T) {
	for name, failure := range map[string]error{
		"read":      nil,
		"refused":   &domain.GitHubError{Status: 403, Err: domain.ErrForbidden},
		"no answer": &domain.GitHubError{Status: 502, Err: errors.New("bad gateway")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGitHubReadFixture(t, "first")
			f.teamHas(platformTeam, "first")
			m := f.mapGitHub(t, platformTeam, "")
			f.remote.err = failure
			f.remote.during = func() {
				if n := f.sources(t); n != 1 {
					t.Errorf("%d rows while it is read", n)
				}
				if err := f.s.UnmapIdentityGroup(systemTestContext(), f.team.owner.ID, f.enterprise.ID, m.ID); err != nil {
					t.Error(err)
				}
			}
			f.read(t, domain.GitHubGroupRead+time.Minute)
			if n := f.sources(t); f.remote.during != nil || n != 0 {
				t.Fatalf("%d rows after the read", n)
			}
			var told int
			if err := f.pool.QueryRow(systemTestContext(), `SELECT count(*) FROM enterprise_audit_events WHERE enterprise_id=$1 AND action='enterprise.group.source_lost'`, f.enterprise.ID).Scan(&told); err != nil || told != 0 {
				t.Fatalf("recorded as lost: %d %v", told, err)
			}
		})
	}
}

// Reading the teams of a restored organization starts afresh: neither an old
// read nor a loss from before the deletion ends anybody's access.
func TestPGGitHubTeamsOfARestoredOrganizationAreReadAfresh(t *testing.T) {
	for name, c := range map[string]struct {
		before  string // What the row said when the organization was deleted.
		failure error
		reason  string // Of the loss after the first read.
		ended   bool
	}{
		"an old read":  {`read_at=now()-interval '20 days'`, &domain.GitHubError{Status: 502, Err: errors.New("bad gateway")}, "", false},
		"an old loss":  {`lost_at=now()-interval '20 days', lost_reason='removed'`, &domain.GitHubError{Status: 404, Err: domain.ErrNotFound}, "removed", false},
		"ended before": {`lost_at=now()-interval '20 days', lost_reason='removed', ended_at=now()-interval '13 days'`, &domain.GitHubError{Status: 404, Err: domain.ErrNotFound}, "removed", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGitHubReadFixture(t, "first")
			ctx, org := systemTestContext(), f.team.organization.ID
			f.teamHas(platformTeam, "first")
			f.mapGitHub(t, platformTeam, "")
			f.exec(t, `UPDATE identity_group_sources SET `+c.before+` WHERE organization_id=$1`, org)
			id := f.deleteOrganization(t)
			if _, err := f.s.RestoreDeletion(ctx, f.team.owner.ID, id, nil, nil); err != nil {
				t.Fatal(err)
			}
			worker, _ := f.s.IdentityGroupWorker()
			if err := worker.Process(ctx); err != nil {
				t.Fatal(err)
			}
			f.remote.err = c.failure
			f.read(t, domain.GitHubGroupRead+time.Minute)
			v := f.view(t)
			if len(v.Sources) != 1 {
				t.Fatalf("the sources: %+v", v.Sources)
			}
			s := v.Sources[0]
			if s.LostReason != c.reason || (s.EndedAt != nil) != c.ended || (s.LostAt != nil && f.at.Sub(*s.LostAt) < time.Hour) != (c.reason != "" && !c.ended) {
				t.Fatalf("after the first read: %+v", s)
			}
			f.want(t, "after the first read", map[string]string{"first": "member/-"})
		})
	}
}

// Teams that cannot be read give what they gave for seven more days.
func TestPGGitHubTeamsOutOfReach(t *testing.T) {
	f := newGitHubReadFixture(t, "first", "second")
	ctx := systemTestContext()
	if err := f.s.ConfigureInvitationEmail(&deletionMailbox{}, "CXTHub <noreply@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	f.teamHas(platformTeam, "first", "second")
	f.mapGitHub(t, platformTeam, "")
	lost := func() domain.GitHubGroupSource {
		t.Helper()
		v := f.view(t)
		if len(v.Sources) != 1 {
			t.Fatalf("the sources: %+v", v.Sources)
		}
		return v.Sources[0]
	}

	// An outage changes nothing for a day.
	f.remote.err = &domain.GitHubError{Status: 502, Err: errors.New("bad gateway")}
	f.read(t, 23*time.Hour)
	if s := lost(); s.LostAt != nil {
		t.Fatalf("an outage counts as lost: %+v", s)
	}
	f.read(t, 2*time.Hour)
	if s := lost(); s.LostAt == nil || s.LostReason != "unreachable" {
		t.Fatalf("a day without an answer: %+v", s)
	}
	f.remote.err = nil
	f.read(t, domain.GitHubGroupRead)
	if s := lost(); s.LostAt != nil {
		t.Fatalf("not recovered: %+v", s)
	}

	for reason, break_ := range map[string]func(bool){
		"removed": func(on bool) {
			f.remote.err = nil
			if on {
				f.remote.err = &domain.GitHubError{Status: 404, Err: domain.ErrNotFound}
			}
		},
		"refused": func(on bool) {
			f.remote.err = nil
			if on {
				f.remote.err = &domain.GitHubError{Status: 403, Err: domain.ErrForbidden}
			}
		},
		"unreachable": func(on bool) {
			f.remote.err = nil
			if on {
				f.remote.err = &domain.GitHubError{Status: 502, Err: errors.New("bad gateway")}
			}
		},
		"suspended": func(on bool) { f.remote.installation.Suspended = on },
		"disconnected": func(on bool) {
			f.connect(t, func(c *domain.GitHubConnection) { c.Enabled = !on; c.Generation++ })
		},
	} {
		// Changes of one hour are one change; here a week passes in no time.
		f.exec(t, `UPDATE identity_group_changes SET created_at=created_at-interval '2 hours' WHERE enterprise_id=$1`, f.enterprise.ID)
		break_(true)
		f.read(t, domain.GitHubGroupRead)
		if reason == "unreachable" {
			f.read(t, domain.GitHubGroupUnreachable)
		}
		s := lost()
		if s.LostAt == nil || s.LostReason != reason || s.EndedAt != nil {
			t.Fatalf("%s: %+v", reason, s)
		}
		told := f.notices(t, "github-teams-lost/"+f.team.organization.ID+"/"+strconv.FormatInt(s.LostAt.Unix(), 10))
		if len(told) != 1 || !strings.Contains(told[0], "Access ends: "+emailTime(s.EndsAt())) || !strings.Contains(told[0], githubLossText[reason]) {
			t.Fatalf("%s: the e-mails %q", reason, told)
		}
		if !strings.Contains(told[0], githubComebackText(false)) {
			t.Fatalf("%s: how it comes back without an identity provider: %q", reason, told)
		}
		f.read(t, 6*24*time.Hour)
		f.want(t, reason+", six days", map[string]string{"first": "member/-", "second": "member/-"})
		f.read(t, 25*time.Hour)
		f.want(t, reason+", seven days", map[string]string{"first": "-/-", "second": "-/-"})
		c := f.lastChange(t, domain.IdentityGroupSourceLost)
		if c.Ended != 2 || lost().EndedAt == nil {
			t.Fatalf("%s: the change %+v", reason, c)
		}
		f.s.notifyGroupLoss(ctx, c)
		if told := f.notices(t, "identity-group-loss/"+c.ID+"/"); len(told) != 1 || !strings.Contains(told[0], "We could not read that team for seven days") || !strings.Contains(told[0], githubComebackText(false)) {
			t.Fatalf("%s: the e-mail about who lost access: %q", reason, told)
		}
		f.read(t, domain.GitHubGroupRead)
		if again := f.lastChange(t, domain.IdentityGroupSourceLost); again.ID != c.ID {
			t.Fatalf("%s: ended twice", reason)
		}
		if reason == "removed" {
			if out, err := f.s.RestoreIdentityGroupChange(ctx, f.team.owner.ID, f.enterprise.ID, c.ID); err != nil || out.Organizations != 2 {
				t.Fatalf("undone: %+v %v", out, err)
			}
			f.read(t, domain.GitHubGroupRead)
			f.want(t, "undone and still lost", map[string]string{"first": "member/-", "second": "member/-"})
		}
		break_(false)
		f.read(t, domain.GitHubGroupRead)
		f.want(t, reason+", back", map[string]string{"first": "member/-", "second": "member/-"})
		if s := lost(); s.LostAt != nil || s.EndedAt != nil {
			t.Fatalf("%s: still lost %+v", reason, s)
		}
	}

	// Connected to another GitHub organization, no old team counts as deleted.
	// With an identity provider, the e-mail says who comes back by themselves.
	f.issueToken(t)
	f.connect(t, func(c *domain.GitHubConnection) { c.Installation.AccountID++; c.Generation++ })
	f.read(t, time.Second)
	f.want(t, "another organization", map[string]string{"first": "member/-"})
	if s := lost(); s.LostReason != "disconnected" {
		t.Fatalf("another organization: %+v", s)
	} else if told := f.notices(t, "github-teams-lost/"+f.team.organization.ID+"/"+strconv.FormatInt(s.LostAt.Unix(), 10)); len(told) != 1 || !strings.Contains(told[0], githubComebackText(true)) {
		t.Fatalf("how it comes back with an identity provider: %q", told)
	}
	c := f.lastChange(t, domain.IdentityGroupSourceLost)
	c.ID = domain.NewID("idgchg_")
	f.s.auditSinkMail = auditSinkMailLimiter{} // The hour of the e-mails above is over.
	f.s.notifyGroupLoss(ctx, c)
	if told := f.notices(t, "identity-group-loss/"+c.ID+"/"); len(told) != 1 || !strings.Contains(told[0], githubComebackText(true)) {
		t.Fatalf("how it comes back with an identity provider, after the access ended: %q", told)
	}
	if _, err := f.github.MapGitHubTeam(ctx, f.team.owner.ID, f.enterprise.ID, f.team.organization.ID, secondTeam, ""); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("teams of two GitHub organizations", err)
	}
}

func TestPGLeavingAnOrganizationIsRemembered(t *testing.T) {
	f := newGitHubReadFixture(t, "one", "two", "byhand", "employee")
	ctx := systemTestContext()
	org := f.team.organization.ID
	if err := f.s.ConfigureInvitationEmail(&deletionMailbox{}, "CXTHub <noreply@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	f.teamHas(platformTeam, "one", "two")
	f.mapGitHub(t, platformTeam, f.team.team.ID)
	told := f.joined(t, "one", "two")
	if len(told) != 2 || !strings.Contains(told[0], "https://example.test/settings/organizations?leave="+org) {
		t.Fatalf("the e-mails to who joined: %q", told)
	}

	mail := f.s.invitationEmail
	f.s.invitationEmail = nil // The queue of invitations is shared with other tests.
	one, two := f.people["one"].ID, f.people["two"].ID
	if err := f.s.ReturnToOrganization(ctx, one, org); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("came back without leaving", err)
	}
	for _, id := range []string{one, two} {
		if err := f.s.LeaveOrganization(ctx, id, org); err != nil {
			t.Fatal(err)
		}
	}
	f.teamHas(platformTeam, "one", "two", "byhand")
	f.read(t, domain.GitHubGroupRead+time.Minute)
	f.want(t, "left, after a read", map[string]string{"one": "-/-", "two": "-/-", "byhand": "member/member"})
	if v := f.view(t); len(v.Leavers) != 2 || v.Leavers[0].User == nil || v.Leavers[0].User.Email != "" {
		t.Fatalf("who left: %+v", v.Leavers)
	}
	if left, err := f.s.LeftOrganizations(ctx, one); err != nil || len(left) != 1 || left[0].ID != org || left[0].Slug != f.team.organization.Slug {
		t.Fatalf("where they can come back: %+v %v", left, err)
	}
	if err := f.s.LeaveOrganization(ctx, one, org); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("left twice", err)
	}

	// Coming back, and accepting an invitation.
	if err := f.s.ReturnToOrganization(ctx, one, org); err != nil {
		t.Fatal(err)
	}
	f.want(t, "came back", map[string]string{"one": "member/member", "two": "-/-"})
	if left, err := f.s.LeftOrganizations(ctx, one); err != nil || len(left) != 0 {
		t.Fatalf("still listed as left: %+v %v", left, err)
	}
	f.s.invitationEmail = mail
	for range 3 {
		if err := f.s.LeaveOrganization(ctx, one, org); err != nil {
			t.Fatal(err)
		}
		if err := f.s.ReturnToOrganization(ctx, one, org); err != nil {
			t.Fatal(err)
		}
	}
	f.s.invitationEmail = nil
	f.want(t, "left and came back three times", map[string]string{"one": "member/member"})
	if told := f.joined(t, "one"); len(told) != 1 {
		t.Fatalf("%d e-mails in one day", len(told))
	}
	invite, err := f.s.CreateCollaborationInvitation(ctx, f.team.owner.ID, "organization", org, f.people["two"].Email, domain.OrganizationMember, 7)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ActOnCollaborationInvitation(ctx, two, invite.ID, "accept"); err != nil {
		t.Fatal(err)
	}
	f.want(t, "accepted", map[string]string{"two": "member/member"})
	if v := f.view(t); len(v.Leavers) != 0 {
		t.Fatalf("still listed: %+v", v.Leavers)
	}

	// The last owner stays, and a group of the provider is the company's.
	if err := f.s.LeaveOrganization(ctx, f.team.owner.ID, org); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("the last owner left", err)
	}
	f.issueToken(t)
	if v := f.view(t); v.UnprovisionedTotal != 3 || len(v.Unprovisioned) != 3 || !slices.Equal(v.Unprovisioned[0].OrganizationIDs, []string{org}) || v.Unprovisioned[0].User == nil {
		t.Fatalf("who the provider has not named: %+v", v.Unprovisioned)
	}
	f.provision(t, "employee")
	f.mapTo(t, f.group(t, "Everyone", "employee"), "")
	if err := f.s.LeaveOrganization(ctx, f.people["employee"].ID, org); !errors.Is(err, domain.ErrManagedByGroup) || errors.Is(err, domain.ErrManagedByGitHubTeam) {
		t.Fatal("left what the provider gives", err)
	}
	// An account that is deleted leaves no trace in the list.
	if err := f.s.LeaveOrganization(ctx, one, org); err != nil {
		t.Fatal(err)
	}
	var rule string
	if err := f.pool.QueryRow(ctx, `SELECT confdeltype::text FROM pg_constraint WHERE conrelid='identity_group_leavers'::regclass AND confrelid='users'::regclass`).Scan(&rule); err != nil || rule != "c" {
		t.Fatalf("the reference to the account: %q %v", rule, err)
	}
}
