//go:build postgres

package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A public repository is free with no storage limit: billing puts no plan on
// it, with or without a Basic subscription. Making it private brings back
// its plan in the same transaction, and public again takes it away; the
// periodic billing pass agrees with what was put.
func TestPGPublicRepositoryHasNoStorageLimit(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	now := time.Now().UTC()
	f.ids.SetRepositoryStoragePolicy(storeRepositoryPolicy{f.st})
	owner, _ := billingStoreUser(t, f.ids, "public-free")
	policy := func(id string) (string, int64) {
		t.Helper()
		var plan string
		var included int64
		if err := f.db.QueryRow(ctx, `SELECT coalesce(plan,''), included_bytes FROM storage_repository_accounts WHERE repository_id=$1`, id).Scan(&plan, &included); err != nil {
			t.Fatal(err)
		}
		return plan, included
	}
	setVisibility := func(id string, v domain.Visibility) {
		t.Helper()
		if _, err := f.ids.UpdateRepositorySettings(ctx, owner.ID, id, RepositoryPatch{Visibility: &v}); err != nil {
			t.Fatal(err)
		}
	}
	open, err := f.ids.CreateRepository(ctx, owner, "open-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if plan, included := policy(open.ID); plan != domain.RepositoryStorageFree || included != domain.GiB {
		t.Fatalf("a new private repository: %s %d", plan, included)
	}
	setVisibility(open.ID, domain.VisibilityPublic)
	if plan, included := policy(open.ID); plan != "" || included != 0 {
		t.Fatalf("a public repository: %s %d", plan, included)
	}
	setVisibility(open.ID, domain.VisibilityPrivate)
	if plan, included := policy(open.ID); plan != domain.RepositoryStorageFree || included != domain.GiB {
		t.Fatalf("made private again: %s %d", plan, included)
	}
	setVisibility(open.ID, domain.VisibilityPublic)

	// A public repository with a Basic subscription has no limit either;
	// private, it has Basic's 10 GiB.
	paid, err := f.ids.CreateRepository(ctx, owner, "paid-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: paid.ID},
		CreatedBy: owner.ID, PlanID: "P-TEST", Tier: domain.BillingTierBasic, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingActive, ActivatedAt: &now}
	if _, err := f.st.SaveBillingSubscription(ctx, sub); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.ApplyRepositoryStoragePolicy(ctx, paid.ID, now); err != nil {
		t.Fatal(err)
	}
	if plan, _ := policy(paid.ID); plan != domain.RepositoryStorageBasic {
		t.Fatalf("a private repository on Basic: %s", plan)
	}
	setVisibility(paid.ID, domain.VisibilityPublic)
	if plan, included := policy(paid.ID); plan != "" || included != 0 {
		t.Fatalf("a public repository on Basic: %s %d", plan, included)
	}

	// The periodic pass changes nothing that was put, and corrects a
	// visibility changed without the hook.
	if _, err := f.st.ApplyBillingPolicies(ctx, nil, now); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{open.ID, paid.ID} {
		if plan, included := policy(id); plan != "" || included != 0 {
			t.Fatalf("after the billing pass: %s %d", plan, included)
		}
	}
	f.must(`UPDATE repositories SET visibility='private' WHERE id=$1`, open.ID)
	if _, err := f.st.ApplyBillingPolicies(ctx, nil, now); err != nil {
		t.Fatal(err)
	}
	if plan, _ := policy(open.ID); plan != domain.RepositoryStorageFree {
		t.Fatalf("the billing pass did not correct a private repository: %s", plan)
	}
}

// The GitHub visibility sync puts the new storage limit in the same
// transaction as the visibility it copies.
func TestPGGitHubVisibilitySyncPutsStorageLimit(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	f.ids.SetRepositoryStoragePolicy(storeRepositoryPolicy{f.st})
	public := true
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if public {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(gh.Close)
	t.Setenv("CXT_GH_API_BASE", gh.URL)
	owner, _ := billingStoreUser(t, f.ids, "gh-sync-free")
	repo, err := f.ids.CreateRepository(ctx, owner, "synced-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	f.bind(repo.ID)
	sync := true
	if _, err := f.ids.UpdateRepositorySettings(ctx, owner.ID, repo.ID, RepositoryPatch{GHVisibilitySync: &sync}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(f.st, f.st, f.st)
	svc.SetRepositoryStoragePolicy(storeRepositoryPolicy{f.st})
	plan := func() string {
		t.Helper()
		var plan string
		if err := f.db.QueryRow(ctx, `SELECT coalesce(plan,'') FROM storage_repository_accounts WHERE repository_id=$1`, repo.ID).Scan(&plan); err != nil {
			t.Fatal(err)
		}
		return plan
	}
	synced, err := svc.SyncRepositoryVisibility(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !synced.IsPublic() || plan() != "" {
		t.Fatalf("synced public: %s, plan %q", synced.Visibility, plan())
	}
	public = false
	if synced, err = svc.SyncRepositoryVisibility(ctx, repo.ID); err != nil {
		t.Fatal(err)
	}
	if synced.IsPublic() || plan() != domain.RepositoryStorageFree {
		t.Fatalf("synced private: %s, plan %q", synced.Visibility, plan())
	}
}

// Pro and Enterprise leave out a person whose only write access is to public
// repositories; Basic, for one repository, counts every writer of it.
func TestPGBillingPeopleLeaveOutPublicOnlyWriters(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	alice, aliceSpace := billingStoreUser(t, f.ids, "public-seats")
	bob, _ := billingStoreUser(t, f.ids, "public-seats-bob")
	people := func(subject domain.BillingSubject) int {
		t.Helper()
		n, err := f.st.BillingPeople(ctx, subject)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	public := domain.VisibilityPublic
	repo, err := f.ids.CreateRepository(ctx, alice, "open-seats-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.UpdateRepositorySettings(ctx, alice.ID, repo.ID, RepositoryPatch{Visibility: &public}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.AddMember(ctx, domain.Membership{RepositoryID: repo.ID, UserID: bob.ID, Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if n := people(namespaceSubject(aliceSpace.ID)); n != 1 {
		t.Fatalf("bob writes only to a public repository of alice's space: %d, want alice alone", n)
	}
	if n := people(domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: repo.ID}); n != 2 {
		t.Fatalf("the repository's own writers: %d", n)
	}
	private, err := f.ids.CreateRepository(ctx, alice, "closed-seats-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.AddMember(ctx, domain.Membership{RepositoryID: private.ID, UserID: bob.ID, Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if n := people(namespaceSubject(aliceSpace.ID)); n != 2 {
		t.Fatalf("bob writes to a private repository too: %d", n)
	}

	// An organization whose repositories are all public has no seat to pay
	// for, its owners included; one without repositories counts its owners.
	org, err := f.ids.CreateOrganization(ctx, alice, "Open Seats", "open-seats-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	orgPolicy, err := f.ids.GetOrganizationPolicy(ctx, alice.ID, org.ID)
	if err != nil {
		t.Fatal(err)
	}
	orgPolicy.AllowPublicRepositories = true
	if _, err := f.ids.UpdateOrganizationPolicy(ctx, alice.ID, orgPolicy); err != nil {
		t.Fatal(err)
	}
	if n := people(namespaceSubject(org.NamespaceID)); n != 1 {
		t.Fatalf("an organization without repositories: %d, want its owner", n)
	}
	orgRepo, err := f.ids.CreateOrganizationRepository(ctx, alice, org.ID, "open-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.UpdateRepositorySettings(ctx, alice.ID, orgRepo.ID, RepositoryPatch{Visibility: &public}); err != nil {
		t.Fatal(err)
	}
	if n := people(namespaceSubject(org.NamespaceID)); n != 0 {
		t.Fatalf("an organization with public repositories only: %d", n)
	}
	if _, err := f.ids.CreateOrganizationRepository(ctx, alice, org.ID, "closed-"+domain.NewID("")[:8]); err != nil {
		t.Fatal(err)
	}
	if n := people(namespaceSubject(org.NamespaceID)); n != 1 {
		t.Fatalf("an organization with a private repository: %d, want its owner", n)
	}
}
