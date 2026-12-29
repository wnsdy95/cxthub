package app

import (
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type enterpriseJoinTestStore interface {
	enterpriseTestStore
	outbound.EnterpriseJoinStore
}

func TestEnterpriseJoinsAssignmentsAndVisibility(t *testing.T) {
	runEnterpriseJoinContract(t, store.NewFSStore(t.TempDir()))
}

// runEnterpriseJoinContract checks the enterprise structure:
//
//   - An organization joins an enterprise only with both sides: one side's
//     owner asks, an owner of the other side accepts or declines, the side
//     that asked may cancel; an owner of both joins at once. A request is
//     open for seven days; an organization and an enterprise have one open
//     request between them, and the side asked is hidden from the asker
//     until it accepts.
//   - Only an owner or admin of the enterprise removes an organization.
//   - An organization without a public repository is shown only to its
//     members, and on the enterprise's pages to its owners and admins, who
//     see each organization's name, people and usage, and assign the
//     enterprise's members to its organizations, without seeing any
//     repository.
func runEnterpriseJoinContract(t *testing.T, st enterpriseJoinTestStore) {
	ctx := systemTestContext()
	f := makeTeamFixture(t, st)
	s := f.identity
	suffix := domain.NewID("")[:10]
	person := func(name string) domain.User {
		t.Helper()
		u := domain.User{ID: domain.NewID("u_"), Username: name + "-" + suffix, Email: name + suffix + "@example.test", Name: "Test"}
		if err := st.UpsertUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	head, colleague := person("head"), person("colleague")
	enterprise, err := s.CreateEnterprise(ctx, head, "Group", "group-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	in := func(org string) string {
		t.Helper()
		e, err := st.OrganizationEnterprise(ctx, org)
		if errors.Is(err, domain.ErrNotFound) {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}

	// The enterprise's owner asks the organization; nobody else on its side may.
	if _, err := s.RequestOrganizationJoin(ctx, f.owner.ID, enterprise.ID, f.organization.Slug); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a stranger to the enterprise asked: %v", err)
	}
	asked, err := s.RequestOrganizationJoin(ctx, head.ID, enterprise.ID, f.organization.Slug)
	if err != nil || asked.Status != domain.EnterpriseJoinPending || !asked.CanCancel || asked.CanAnswer || in(f.organization.ID) != "" {
		t.Fatalf("the enterprise asked: %+v %v", asked, err)
	}
	// Until it accepts, the organization asked is only the slug the
	// enterprise typed.
	if asked.OrganizationID != "" || asked.OrganizationName != "" || asked.OrganizationSlug != f.organization.Slug {
		t.Fatalf("the asker learned of the organization: %+v", asked)
	}
	// Another enterprise may ask too: asking tells nothing of other requests.
	rival, err := s.CreateEnterprise(ctx, colleague, "Rival", "rival-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	rivalAsked, err := s.RequestOrganizationJoin(ctx, colleague.ID, rival.ID, f.organization.Slug)
	if err != nil || rivalAsked.Status != domain.EnterpriseJoinPending {
		t.Fatalf("a second enterprise asked: %+v %v", rivalAsked, err)
	}
	if _, err := s.RequestEnterpriseJoin(ctx, f.owner.ID, f.organization.ID, enterprise.Slug); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second open request for the organization: %v", err)
	}
	// Only an owner of the organization answers; the one who asked cannot,
	// and anyone else finds nothing.
	if _, err := s.AcceptEnterpriseJoin(ctx, head.ID, asked.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the enterprise accepted its own request: %v", err)
	}
	for _, other := range []domain.User{f.member, f.outsider} {
		if _, err := s.AcceptEnterpriseJoin(ctx, other.ID, asked.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s answered: %v", other.Username, err)
		}
	}
	incoming, err := s.ListEnterpriseJoins(ctx, f.owner.ID)
	if err != nil || len(incoming.Incoming) != 2 || len(incoming.Sent) != 0 {
		t.Fatalf("the organization's list: %+v %v", incoming, err)
	}
	for _, r := range incoming.Incoming {
		// The side asked sees who asked.
		if !r.CanAnswer || r.EnterpriseName == "" {
			t.Fatalf("an incoming request %+v", r)
		}
	}
	sent, err := s.ListEnterpriseJoins(ctx, head.ID)
	if err != nil || len(sent.Sent) != 1 || len(sent.Incoming) != 0 {
		t.Fatalf("the enterprise's list: %+v %v", sent, err)
	}
	accepted, err := s.AcceptEnterpriseJoin(ctx, f.owner.ID, asked.ID)
	if err != nil || accepted.Status != domain.EnterpriseJoinAccepted || accepted.ResolvedBy != f.owner.ID || in(f.organization.ID) != enterprise.ID {
		t.Fatalf("accepted: %+v %v (in %q)", accepted, err, in(f.organization.ID))
	}
	if _, err := s.AcceptEnterpriseJoin(ctx, f.owner.ID, asked.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second answer: %v", err)
	}
	// The organization is in an enterprise now: the other one's request
	// cannot be accepted.
	if _, err := s.AcceptEnterpriseJoin(ctx, f.owner.ID, rivalAsked.ID); !errors.Is(err, domain.ErrConflict) || in(f.organization.ID) != enterprise.ID {
		t.Fatalf("a second enterprise's request accepted: %v", err)
	}
	if sent, err := s.ListEnterpriseJoins(ctx, head.ID); err != nil || len(sent.Sent) != 1 || sent.Sent[0].OrganizationName != f.organization.Name {
		t.Fatalf("an accepted request names the organization: %+v %v", sent, err)
	}

	// An owner of both sides joins at once; the organization's own side can ask too.
	other, err := s.CreateOrganization(ctx, head, "Other", "other-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := s.RequestOrganizationJoin(ctx, head.ID, enterprise.ID, other.Slug)
	if err != nil || direct.Status != domain.EnterpriseJoinAccepted || in(other.ID) != enterprise.ID {
		t.Fatalf("an owner of both: %+v %v", direct, err)
	}
	if err := s.UpdateOrganizationMember(ctx, head.ID, other.ID, colleague.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	third, err := s.CreateOrganization(ctx, f.owner, "Third", "third-"+suffix)
	if err != nil {
		t.Fatal(err)
	}
	fromOrg, err := s.RequestEnterpriseJoin(ctx, f.owner.ID, third.ID, enterprise.Slug)
	if err != nil || fromOrg.AskedBy != domain.EnterpriseJoinAskedByOrganization || fromOrg.Status != domain.EnterpriseJoinPending {
		t.Fatalf("the organization asked: %+v %v", fromOrg, err)
	}
	if declined, err := s.DeclineEnterpriseJoin(ctx, head.ID, fromOrg.ID); err != nil || declined.Status != domain.EnterpriseJoinDeclined || in(third.ID) != "" {
		t.Fatalf("the enterprise declined: %+v %v", declined, err)
	}
	again, err := s.RequestEnterpriseJoin(ctx, f.owner.ID, third.ID, enterprise.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelEnterpriseJoin(ctx, head.ID, again.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the answering side cancelled: %v", err)
	}
	if cancelled, err := s.CancelEnterpriseJoin(ctx, f.owner.ID, again.ID); err != nil || cancelled.Status != domain.EnterpriseJoinCancelled {
		t.Fatalf("the asking side cancelled: %+v %v", cancelled, err)
	}
	// A request past its seven days cannot be answered.
	created := time.Now().UTC().Add(-8 * 24 * time.Hour)
	stale := domain.EnterpriseJoinRequest{ID: domain.NewID("ej_"), EnterpriseID: enterprise.ID, OrganizationID: third.ID, AskedBy: domain.EnterpriseJoinAskedByEnterprise,
		Status: domain.EnterpriseJoinPending, CreatedBy: head.ID, CreatedAt: created, ExpiresAt: created.Add(domain.EnterpriseJoinLifetime), UpdatedAt: created}
	if err := st.PutEnterpriseJoinRequest(ctx, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcceptEnterpriseJoin(ctx, f.owner.ID, stale.ID); !errors.Is(err, domain.ErrConflict) || in(third.ID) != "" {
		t.Fatalf("an expired request: %v", err)
	}
	// It does not keep the pair from asking again: it is marked expired.
	if fresh, err := s.RequestEnterpriseJoin(ctx, f.owner.ID, third.ID, enterprise.Slug); err != nil || fresh.Status != domain.EnterpriseJoinPending {
		t.Fatalf("asking again after an expired request: %+v %v", fresh, err)
	}
	if marked, err := st.GetEnterpriseJoinRequest(ctx, stale.ID); err != nil || marked.Status != domain.EnterpriseJoinExpired {
		t.Fatalf("the expired request %+v %v", marked, err)
	}

	// The enterprise lists an organization only to its members; the
	// enterprise's owners and admins see all of them.
	names := func(user string) map[string]bool {
		t.Helper()
		orgs, err := s.ListEnterpriseOrganizations(ctx, user, enterprise.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, o := range orgs {
			out[o.ID] = true
		}
		return out
	}
	if got := names(f.member.ID); len(got) != 1 || !got[f.organization.ID] {
		t.Fatalf("a member of one organization sees %v", got)
	}
	if got := names(colleague.ID); len(got) != 1 || !got[other.ID] {
		t.Fatalf("a member of the other organization sees %v", got)
	}
	if got := names(head.ID); len(got) != 2 {
		t.Fatalf("the enterprise's owner sees %v", got)
	}
	for who, viewer := range map[string]string{"a member of another organization": colleague.ID, "the enterprise's owner": head.ID, "a visitor": ""} {
		if _, err := s.PublicOrganization(ctx, f.organization.Slug, viewer); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s opened the page of an organization without a public repository: %v", who, err)
		}
	}
	if _, err := s.PublicOrganization(ctx, f.organization.Slug, f.member.ID); err != nil {
		t.Fatalf("a member could not open its organization's page: %v", err)
	}

	// Usage: each organization's name, people and repositories, for the
	// enterprise's owners and admins only.
	if _, err := s.EnterpriseOrganizationUsage(ctx, f.owner.ID, enterprise.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an organization's owner read the enterprise's usage: %v", err)
	}
	usage, err := s.EnterpriseOrganizationUsage(ctx, head.ID, enterprise.ID)
	if err != nil || len(usage) != 2 {
		t.Fatalf("usage %+v %v", usage, err)
	}
	for _, u := range usage {
		if u.OrganizationID == f.organization.ID && (u.People != 2 || u.Repositories != 1 || u.Slug != f.organization.Slug) {
			t.Fatalf("the organization's usage %+v", u)
		}
	}

	// Assignment: the enterprise's owners and admins put the enterprise's
	// members in its organizations, and take ordinary members out.
	if err := s.AssignEnterpriseMember(ctx, head.ID, enterprise.ID, f.organization.ID, f.outsider.ID, true); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("someone outside the enterprise was assigned: %v", err)
	}
	for _, u := range []domain.User{f.outsider, f.owner} {
		if err := s.UpdateEnterpriseMember(ctx, head.ID, enterprise.ID, u.ID, domain.EnterpriseMember); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AssignEnterpriseMember(ctx, f.owner.ID, enterprise.ID, f.organization.ID, f.outsider.ID, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an enterprise member assigned: %v", err)
	}
	// The enterprise's owners and admins cannot assign themselves or each
	// other: that would let them read the organization.
	if err := s.AssignEnterpriseMember(ctx, head.ID, enterprise.ID, f.organization.ID, head.ID, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the enterprise's owner assigned themselves: %v", err)
	}
	if err := s.UpdateEnterpriseMember(ctx, head.ID, enterprise.ID, colleague.ID, domain.EnterpriseAdmin); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignEnterpriseMember(ctx, head.ID, enterprise.ID, f.organization.ID, colleague.ID, true); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an enterprise admin was assigned: %v", err)
	}
	if err := s.AssignEnterpriseMember(ctx, colleague.ID, enterprise.ID, f.organization.ID, head.ID, true); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an admin assigned the enterprise's owner: %v", err)
	}
	if err := s.AssignEnterpriseMember(ctx, head.ID, enterprise.ID, f.organization.ID, f.outsider.ID, true); err != nil {
		t.Fatal(err)
	}
	if role, ok := s.OrganizationRoleOf(ctx, f.organization.ID, f.outsider.ID); !ok || role != domain.OrganizationMember {
		t.Fatalf("the assigned person's role %q %v", role, ok)
	}
	if _, ok := s.RoleOf(ctx, f.repository.ID, head.ID); ok {
		t.Fatal("assigning gave the enterprise's owner a repository")
	}
	assignments, err := s.ListEnterpriseAssignments(ctx, head.ID, enterprise.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range assignments {
		if a.UserID == f.outsider.ID && len(a.Organizations) == 1 && a.Organizations[0].OrganizationID == f.organization.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("assignments %+v", assignments)
	}
	if err := s.AssignEnterpriseMember(ctx, head.ID, enterprise.ID, f.organization.ID, f.owner.ID, false); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the enterprise took an organization's owner out: %v", err)
	}
	if err := s.AssignEnterpriseMember(ctx, head.ID, enterprise.ID, f.organization.ID, f.outsider.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.OrganizationRoleOf(ctx, f.organization.ID, f.outsider.ID); ok {
		t.Fatal("the unassigned person is still a member")
	}

	// An owner of the enterprise joins any of its organizations themselves,
	// as a member or an owner, and it is recorded; an admin cannot.
	if err := s.JoinEnterpriseOrganization(ctx, colleague.ID, enterprise.ID, f.organization.ID, domain.OrganizationMember); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an enterprise admin joined an organization: %v", err)
	}
	if err := s.JoinEnterpriseOrganization(ctx, head.ID, enterprise.ID, third.ID, domain.OrganizationMember); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("joined an organization outside the enterprise: %v", err)
	}
	if err := s.JoinEnterpriseOrganization(ctx, head.ID, enterprise.ID, f.organization.ID, domain.OrganizationRole("admin")); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("joined as an admin: %v", err)
	}
	if err := s.JoinEnterpriseOrganization(ctx, head.ID, enterprise.ID, f.organization.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	if role, ok := s.OrganizationRoleOf(ctx, f.organization.ID, head.ID); !ok || role != domain.OrganizationMember {
		t.Fatalf("the owner joined as %q %v", role, ok)
	}
	if err := s.JoinEnterpriseOrganization(ctx, head.ID, enterprise.ID, f.organization.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	if role, _ := s.OrganizationRoleOf(ctx, f.organization.ID, head.ID); role != domain.OrganizationOwner {
		t.Fatalf("the owner's role after joining as an owner: %q", role)
	}
	if got := names(colleague.ID); !got[f.organization.ID] {
		t.Fatal("the enterprise's admin no longer sees the organizations")
	}

	// Leaving: an owner or admin of the enterprise removes an organization;
	// the organization's own owner cannot.
	if _, err := s.RemoveEnterpriseOrganization(ctx, f.owner.ID, enterprise.ID, f.organization.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the organization's owner removed it: %v", err)
	}
	if _, err := s.RemoveEnterpriseOrganization(ctx, colleague.ID, enterprise.ID, f.organization.ID); err != nil || in(f.organization.ID) != "" {
		t.Fatalf("an enterprise admin removed it: %v", err)
	}
	if _, err := s.RemoveEnterpriseOrganization(ctx, head.ID, enterprise.ID, f.organization.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("removing an organization twice: %v", err)
	}
}
