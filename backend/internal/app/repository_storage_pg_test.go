//go:build postgres

package app

import (
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A repository's settings show its storage: Free's 1 GiB and Basic's 10 GiB
// are the repository's own; a space's Pro, or the operator's plan on it, is
// shared by the space's repositories and counts the space's total, with what
// the repository holds beside it; an enterprise on Enterprise is named and
// limits nothing; a repository with no plan anywhere (a server that sells
// none) is measured only. Only the repository's owners see it.
func TestPGRepositoryStorageSaysWhoseLimitItIs(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	now := time.Now().UTC()
	owner, personal := billingStoreUser(t, f.ids, "repo-storage")
	free, err := f.ids.CreateRepository(ctx, owner, "free-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	basic, err := f.ids.CreateRepository(ctx, owner, "basic-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	pro, err := f.ids.CreateOrganization(ctx, owner, "Storage Pro", "storage-pro-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	proRepo, err := f.ids.CreateOrganizationRepository(ctx, owner, pro.ID, "pro-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	proOther, err := f.ids.CreateOrganizationRepository(ctx, owner, pro.ID, "pro-other-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	team, err := f.ids.CreateOrganization(ctx, owner, "Storage Team", "storage-team-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	teamRepo, err := f.ids.CreateOrganizationRepository(ctx, owner, team.ID, "team-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.ConfigureStoragePolicy(ctx, team.NamespaceID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 5 * domain.GiB}, "test-operator", "team contract"); err != nil {
		t.Fatal(err)
	}
	member, err := f.ids.CreateOrganization(ctx, owner, "Storage Group Member", "storage-member-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	memberRepo, err := f.ids.CreateOrganizationRepository(ctx, owner, member.ID, "member-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	enterprise, err := f.ids.CreateEnterprise(ctx, owner, "Storage Group", "storage-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ids.LinkEnterpriseOrganization(ctx, owner.ID, enterprise.ID, member.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: namespaceSubject(pro.NamespaceID), Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}, Quantity: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: basic.ID}, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{personal.ID, pro.NamespaceID, team.NamespaceID, member.NamespaceID} {
		subject := namespaceSubject(space)
		if _, err := f.st.ApplyBillingPolicies(ctx, &subject, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{free.ID, basic.ID, proRepo.ID, proOther.ID, teamRepo.ID, memberRepo.ID} {
		if _, err := f.st.ApplyRepositoryStoragePolicy(ctx, id, now); err != nil {
			t.Fatal(err)
		}
	}
	f.blob("what the free repository holds", f.bind(free.ID))
	f.blob("what one Pro repository holds", f.bind(proRepo.ID))
	f.blob("what the other Pro repository holds, which is longer", f.bind(proOther.ID))

	read := func(id string) domain.RepositoryStorage {
		t.Helper()
		storage, err := f.ids.RepositoryStorage(ctx, owner.ID, id)
		if err != nil {
			t.Fatal(id, err)
		}
		return storage
	}
	if got := read(free.ID); got.Scope != "repository" || got.Plan != "free" || got.LimitBytes != domain.GiB || got.CurrentBytes != f.repository(free.ID) ||
		got.RepositoryBytes != got.CurrentBytes || got.CurrentBytes == 0 || got.State != "active" {
		t.Fatalf("a Free repository: %+v", got)
	}
	if got := read(basic.ID); got.Scope != "repository" || got.Plan != "basic" || got.LimitBytes != 10*domain.GiB {
		t.Fatalf("a Basic repository: %+v", got)
	}
	got := read(proRepo.ID)
	if got.Scope != "space" || got.Plan != "pro" || got.LimitBytes == 0 || got.LimitBytes%(10*domain.GiB) != 0 || got.CurrentBytes != f.space(pro.NamespaceID) ||
		got.RepositoryBytes != f.repository(proRepo.ID) || got.RepositoryBytes == 0 || got.RepositoryBytes >= got.CurrentBytes {
		t.Fatalf("a repository of a space on Pro: %+v (space %d, repository %d)", got, f.space(pro.NamespaceID), f.repository(proRepo.ID))
	}
	if got := read(teamRepo.ID); got.Scope != "space" || got.Plan != "team" || got.LimitBytes != 5*domain.GiB {
		t.Fatalf("a repository of a space with the operator's plan: %+v", got)
	}
	if got := read(memberRepo.ID); got.Scope != "none" || got.Plan != "enterprise" || got.LimitBytes != 0 || got.State != "metering" {
		t.Fatalf("a repository of an organization of an enterprise on Enterprise: %+v", got)
	}
	// A server that sells no plan puts none: measured only.
	f.must(`SELECT cxt_billing_put_repository_policy($1,NULL,0)`, free.ID)
	if got := read(free.ID); got.Scope != "none" || got.Plan != "" || got.LimitBytes != 0 || got.CurrentBytes != f.repository(free.ID) {
		t.Fatalf("a repository with no plan: %+v", got)
	}

	// Only its owners: a maintainer of the repository, and an account that
	// is not in it, are refused.
	stranger, _ := billingStoreUser(t, f.ids, "repo-storage-stranger")
	if _, err := f.ids.RepositoryStorage(ctx, stranger.ID, basic.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an account outside the repository: %v", err)
	}
	if err := f.st.AddMember(ctx, domain.Membership{RepositoryID: basic.ID, UserID: stranger.ID, Role: domain.RoleMaintainer, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.RepositoryStorage(ctx, stranger.ID, basic.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a maintainer: %v", err)
	}
}
