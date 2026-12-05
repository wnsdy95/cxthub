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
	if _, err := st.BillingPeople(ctx, domain.BillingSubject{Kind: "repository", ID: repo.ID}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a repository counted as a subject: %v", err)
	}
}

// Basic is sold no more: a repository is no subject of its own. An account
// that owns a repository of a space it does not manage sees nothing of it on
// the billing page and manages no plan of that space; the owner of the space
// sees their personal space, then the organization.
func TestPGBillingListsSpacesAndEnterprisesOnly(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	creator, creatorSpace := billingStoreUser(t, ids, "creator")
	owner, ownerSpace := billingStoreUser(t, ids, "elsewhere")
	org, err := ids.CreateOrganization(ctx, creator, "Elsewhere Org", "elsewhere-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	repo, err := ids.CreateOrganizationRepository(ctx, creator, org.ID, "shared-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: repo.ID, UserID: owner.ID, Role: domain.RoleOwner, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	managed, err := st.BillingManagedSubjects(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(managed) != 1 || managed[0].Subject != namespaceSubject(ownerSpace.ID) || managed[0].Kind != "user" {
		t.Fatalf("a repository owner elsewhere manages %+v", managed)
	}
	if ok, err := st.BillingCanManage(ctx, owner.ID, namespaceSubject(org.NamespaceID)); err != nil || ok {
		t.Fatalf("a repository owner manages the organization's plan: %v %v", ok, err)
	}
	mine, err := st.BillingManagedSubjects(ctx, creator.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 2 || mine[0].Subject != namespaceSubject(creatorSpace.ID) || mine[1].Subject != namespaceSubject(org.NamespaceID) || mine[1].Kind != "organization" {
		t.Fatalf("the creator manages %+v", mine)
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
