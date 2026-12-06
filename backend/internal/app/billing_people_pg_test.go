//go:build postgres

package app

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Pro is bought for each writer of a space: a personal space's user, who
// always counts, and everyone with write access to the space's repositories
// (a creator, a direct member at member or above; in an organization also
// its owners). A viewer is no writer, and a person is counted once in each
// space they write in.
func TestPGBillingCountsTheWritersOfASpace(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	alice, aliceSpace := billingStoreUser(t, ids, "alice")
	bob, _ := billingStoreUser(t, ids, "bob")
	carol, _ := billingStoreUser(t, ids, "carol")
	people := func(subject domain.BillingSubject) int {
		t.Helper()
		n, err := st.BillingPeople(ctx, subject)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := people(namespaceSubject(aliceSpace.ID)); n != 1 {
		t.Fatalf("a personal space without repositories: %d writers, want its user", n)
	}
	add := func(repository string, user domain.User, role domain.MemberRole) {
		t.Helper()
		if err := st.AddMember(ctx, domain.Membership{RepositoryID: repository, UserID: user.ID, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := ids.CreateRepository(ctx, alice, "seats-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	second, err := ids.CreateRepository(ctx, alice, "seats-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	add(first.ID, bob, domain.RoleMaintainer)
	add(second.ID, bob, domain.RoleMember)
	add(first.ID, carol, domain.RoleViewer)
	if n := people(namespaceSubject(aliceSpace.ID)); n != 2 {
		t.Fatalf("alice and bob write in alice's space: %d", n)
	}

	org, err := ids.CreateOrganization(ctx, alice, "Seats Org", "seats-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	repo, err := ids.CreateOrganizationRepository(ctx, alice, org.ID, "org-seats-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	add(repo.ID, carol, domain.RoleMember)
	if n := people(namespaceSubject(org.NamespaceID)); n != 2 {
		t.Fatalf("the organization's owner and carol write in it: %d", n)
	}
	// What the organization adds is not counted in alice's own space.
	if n := people(namespaceSubject(aliceSpace.ID)); n != 2 {
		t.Fatalf("alice's space after the organization: %d", n)
	}
	// Basic counts the writers of one repository: the user of its personal
	// space, its creator and direct writers; a viewer is none.
	repository := func(id string) domain.BillingSubject {
		return domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: id}
	}
	if n := people(repository(first.ID)); n != 2 {
		t.Fatalf("alice and bob write to the first repository: %d", n)
	}
	add(second.ID, carol, domain.RoleViewer)
	if n := people(repository(second.ID)); n != 2 {
		t.Fatalf("alice and bob write to the second repository, carol only reads: %d", n)
	}
	if n := people(repository(repo.ID)); n != 2 {
		t.Fatalf("the organization's owner and carol write to its repository: %d", n)
	}
	if _, err := st.BillingPeople(ctx, domain.BillingSubject{Kind: "team", ID: repo.ID}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a team counted as a subject: %v", err)
	}
}

// Basic is bought for each writer of one repository of an organization: the
// organization's owners, its members when the default repository role
// writes, the repository's own writers, and the members of a team granted
// write access to it. Writers of another repository of the organization do
// not count.
func TestPGBillingCountsTheWritersOfARepository(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	f := makeTeamFixture(t, st)
	s := f.identity
	subject := domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: f.repository.ID}
	people := func(subject domain.BillingSubject) int {
		t.Helper()
		n, err := st.BillingPeople(ctx, subject)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := people(subject); n != 1 {
		t.Fatalf("the organization's owner alone writes: %d", n)
	}
	other, err := s.CreateOrganizationRepository(ctx, f.owner, f.organization.ID, "Web")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: other.ID, UserID: f.outsider.ID, Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: f.repository.ID, UserID: f.outsider.ID, Role: domain.RoleViewer, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTeamMember(ctx, f.owner.ID, f.organization.ID, f.team.ID, f.member.ID, domain.TeamMember); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTeamRepository(ctx, f.owner.ID, f.organization.ID, f.team.ID, other.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	if n := people(subject); n != 1 {
		t.Fatalf("another repository's writers count: %d", n)
	}
	if n := people(domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: other.ID}); n != 3 {
		t.Fatalf("the other repository: its owner, the outsider and the team's member: %d", n)
	}
	if err := s.SetTeamRepository(ctx, f.owner.ID, f.organization.ID, f.team.ID, f.repository.ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	if n := people(subject); n != 2 {
		t.Fatalf("a team granted write access: %d", n)
	}
	if err := s.SetTeamRepository(ctx, f.owner.ID, f.organization.ID, f.team.ID, f.repository.ID, domain.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if n := people(subject); n != 1 {
		t.Fatalf("a team granted read access: %d", n)
	}
	policy, err := s.GetOrganizationPolicy(ctx, f.owner.ID, f.organization.ID)
	if err != nil {
		t.Fatal(err)
	}
	policy.DefaultRepositoryRole = domain.RoleMember
	if _, err := s.UpdateOrganizationPolicy(ctx, f.owner.ID, policy); err != nil {
		t.Fatal(err)
	}
	if n := people(subject); n != 2 {
		t.Fatalf("the organization's members write by default: %d", n)
	}
}

// The table refuses a second open request for a repository and a second
// answer to one request, however they arrive.
func TestPGRepositoryTransferStoreRefusesASecondAnswer(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	f := makeTeamFixture(t, st)
	dest, err := f.identity.CreateOrganization(ctx, f.owner, "Other", "other-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	request, err := f.identity.RequestRepositoryTransfer(ctx, f.owner.ID, f.repository.ID, f.repository.OwnerNamespaceID, f.repository.Slug, dest.Slug)
	if err != nil {
		t.Fatal(err)
	}
	second := request.RepositoryTransfer
	second.ID = domain.NewID("rt_")
	if err := st.PutRepositoryTransfer(ctx, second); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second open request was stored: %v", err)
	}
	declined := request.RepositoryTransfer
	declined.Status, declined.ResolvedBy, declined.UpdatedAt = domain.RepositoryTransferDeclined, f.owner.ID, time.Now().UTC()
	if err := st.PutRepositoryTransfer(ctx, declined); err != nil {
		t.Fatal(err)
	}
	accepted := declined
	accepted.Status = domain.RepositoryTransferAccepted
	if err := st.PutRepositoryTransfer(ctx, accepted); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an answered request was answered again: %v", err)
	}
	if stored, err := st.GetRepositoryTransfer(ctx, request.ID); err != nil || stored.Status != domain.RepositoryTransferDeclined {
		t.Fatalf("stored: %+v %v", stored, err)
	}
	db, err := pgxpool.New(ctx, collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(ctx, `UPDATE repository_transfers SET status='accepted', resolved_by='' WHERE id=$1`, request.ID); err == nil {
		t.Fatal("an accepted request without who accepted it was stored")
	}
}
