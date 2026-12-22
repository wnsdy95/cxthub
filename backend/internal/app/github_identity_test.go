package app

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestGitHubUnlinkContract(t *testing.T) {
	g, _, f, remote := githubFixture(t)
	runGitHubUnlinkContract(t, g, f, remote)
}

// runGitHubUnlinkContract verifies accounts, records who agreed to what teams
// may give, and unlinks one. It leaves no connection behind.
func runGitHubUnlinkContract(t *testing.T, g *GitHubConnections, f teamFixture, remote *githubFake) {
	t.Helper()
	ctx := context.Background()
	ns := f.organization.NamespaceID
	operator := remote.proof.Identity
	person := domain.GitHubIdentity{ExternalID: operator.ExternalID + 1, Login: "member"}
	verify := func(actor, namespace string, installation int64, as domain.GitHubIdentity, agreed bool) error {
		t.Helper()
		start, err := g.Start(ctx, actor, namespace, installation, agreed)
		if err != nil {
			return err
		}
		remote.proof.Identity = as
		u, _ := url.Parse(start.URL)
		_, err = g.Complete(ctx, actor, u.Query().Get("state"), "code")
		remote.proof.Identity = operator
		return err
	}
	view := func(actor string) GitHubOverview {
		t.Helper()
		out, err := g.Overview(ctx, actor)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Without an account there is nothing to agree to and nothing to unlink.
	if err := g.AllowTeamAccess(ctx, f.member.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("agreed without an account", err)
	}
	if err := g.Unlink(ctx, f.member.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("unlinked nothing", err)
	}
	// Connecting an organization verifies the account but agrees to nothing.
	if err := verify(f.owner.ID, ns, remote.proof.Installation.ID, operator, true); !errors.Is(err, domain.ErrValidation) {
		t.Fatal("agreed while connecting an organization", err)
	}
	if err := verify(f.owner.ID, ns, remote.proof.Installation.ID, operator, false); err != nil {
		t.Fatal(err)
	}
	if v := view(f.owner.ID); v.Identity == nil || v.Identity.TeamAccessAt != nil {
		t.Fatalf("connecting an organization: %+v", v.Identity)
	}
	// Nor does an older page, which said something else.
	if err := verify(f.member.ID, "", 0, person, false); err != nil {
		t.Fatal(err)
	}
	if v := view(f.member.ID); v.Identity == nil || v.Identity.TeamAccessAt != nil {
		t.Fatalf("verified on an older page: %+v", v.Identity)
	}
	if err := g.AllowTeamAccess(ctx, f.member.ID); err != nil {
		t.Fatal(err)
	}
	agreed := view(f.member.ID).Identity.TeamAccessAt
	if agreed == nil {
		t.Fatal("the agreement was not recorded")
	}
	// Agreed once, it stays when the account is verified again.
	if err := verify(f.member.ID, "", 0, person, false); err != nil {
		t.Fatal(err)
	}
	if at := view(f.member.ID).Identity.TeamAccessAt; at == nil || !at.Equal(*agreed) {
		t.Fatal("verifying again changed the agreement", at)
	}

	// A synchronized team gives access to its repository.
	if err := githubWorkerOf(g).reconcile(ctx, ns); err != nil {
		t.Fatal(err)
	}
	if err := f.identity.SetTeamRepository(ctx, f.owner.ID, f.organization.ID, f.team.ID, f.repository.ID, domain.RolePuller); err != nil {
		t.Fatal(err)
	}
	c, err := g.store.GetGitHubConnection(ctx, ns)
	if err != nil {
		t.Fatal(err)
	}
	remote.members = []int64{person.ExternalID, operator.ExternalID}
	if err = g.Edit(ctx, f.owner.ID, ns, c.Generation, "map-team", domain.GitHubBinding{}, domain.GitHubTeamMapping{TeamID: f.team.ID, ExternalID: 99, SyncMembers: true}); err != nil {
		t.Fatal(err)
	}
	if err = f.identity.UpdateTeamMember(ctx, f.owner.ID, f.organization.ID, f.team.ID, f.owner.ID, domain.TeamMaintainer); err != nil {
		t.Fatal(err)
	}
	if err = githubWorkerOf(g).reconcile(ctx, ns); err != nil {
		t.Fatal(err)
	}
	if teams := view(f.member.ID).IdentityTeams; len(teams) != 1 || teams[0] != (domain.GitHubGivenTeam{OrganizationID: f.organization.ID, OrganizationName: f.organization.Name, TeamID: f.team.ID, TeamName: f.team.Name}) {
		t.Fatalf("teams the account gives: %+v", teams)
	}
	// A team given by hand is not among what unlinking ends.
	if teams := view(f.owner.ID).IdentityTeams; len(teams) != 0 {
		t.Fatalf("a team given by hand: %+v", teams)
	}
	if _, ok := f.identity.RoleOf(ctx, f.repository.ID, f.member.ID); !ok {
		t.Fatal("no access through the team")
	}

	// While it is linked, no other CXTHub account can verify it, and that is
	// told apart from a connection that changed meanwhile.
	err = verify(f.outsider.ID, "", 0, person, true)
	if reason, _ := domain.GitHubFailureOf(err); reason != domain.GitHubFailureTaken || !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a GitHub account another account verified: %v", err)
	}
	// Signed in on GitHub to another account than the verified one, also when
	// that one is somebody else's, the verified one stays.
	for _, as := range []domain.GitHubIdentity{{ExternalID: person.ExternalID + 1, Login: "second"}, operator} {
		err = verify(f.member.ID, "", 0, as, true)
		if reason, _ := domain.GitHubFailureOf(err); reason != domain.GitHubFailureAnotherAccount || !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("back from GitHub as %s: %v", as.Login, err)
		}
	}
	if v := view(f.member.ID); v.Identity == nil || v.Identity.ExternalID != person.ExternalID || v.Identity.TeamAccessAt == nil {
		t.Fatalf("the verified account changed: %+v", v.Identity)
	}
	if view(f.outsider.ID).Identity != nil || view(f.member.ID).Identity == nil {
		t.Fatal("the GitHub account moved")
	}

	// Unlinking ends it at once, for this person only, and is audited.
	if err = g.Unlink(ctx, f.member.ID); err != nil {
		t.Fatal(err)
	}
	if v := view(f.member.ID); v.Identity != nil || len(v.IdentityTeams) != 0 {
		t.Fatalf("still linked: %+v", v)
	}
	if _, ok := f.identity.RoleOf(ctx, f.repository.ID, f.member.ID); ok {
		t.Fatal("access stayed")
	}
	if _, ok := f.identity.OrganizationRoleOf(ctx, f.organization.ID, f.member.ID); !ok {
		t.Fatal("the organization's own membership ended")
	}
	if v := view(f.owner.ID); v.Identity == nil {
		t.Fatal("another person's account was unlinked")
	}
	events, err := f.identity.ListOrganizationAudit(ctx, f.owner.ID, f.organization.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range events {
		if e.Action == "team.member.removed" && e.TargetID == f.team.ID && e.ActorID == f.member.ID {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("%d audit events, not 1", found)
	}
	// The next synchronization does not bring it back.
	c, _ = g.store.GetGitHubConnection(ctx, ns)
	if err = g.Edit(ctx, f.owner.ID, ns, c.Generation, "refresh", domain.GitHubBinding{}, domain.GitHubTeamMapping{}); err != nil {
		t.Fatal(err)
	}
	if err = githubWorkerOf(g).reconcile(ctx, ns); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.identity.RoleOf(ctx, f.repository.ID, f.member.ID); ok {
		t.Fatal("synchronization gave the access back")
	}

	// Unlinked, the GitHub account can go to another CXTHub account, and this
	// person can verify another one; the agreement starts anew.
	if err = verify(f.outsider.ID, "", 0, person, true); err != nil {
		t.Fatal(err)
	}
	if v := view(f.outsider.ID); v.Identity == nil || v.Identity.TeamAccessAt == nil {
		t.Fatalf("agreed while verifying: %+v", v.Identity)
	}
	if err = verify(f.member.ID, "", 0, domain.GitHubIdentity{ExternalID: person.ExternalID + 1, Login: "second"}, false); err != nil {
		t.Fatal(err)
	}
	if v := view(f.member.ID); v.Identity == nil || v.Identity.TeamAccessAt != nil {
		t.Fatalf("an agreement outlived its account: %+v", v.Identity)
	}

	// Back to where the caller began.
	for _, user := range []string{f.member.ID, f.outsider.ID} {
		if err = g.Unlink(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	remote.members = nil
	if err = f.identity.RemoveTeamMember(ctx, f.owner.ID, f.organization.ID, f.team.ID, f.owner.ID); err != nil {
		t.Fatal(err)
	}
}
