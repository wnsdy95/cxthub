//go:build postgres

package app

import (
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The operator is told about a space without a paid plan whose Free
// repositories hold more than 10 GiB together: someone may be spreading what
// they store over many repositories, each within Free's 1 GiB. What they hold
// counts once (a document two of them share, once), a repository on Basic,
// which pays for its own 10 GiB, is left out, and so is one that holds
// nothing. A space on Pro, or with a plan the operator provisioned, is not
// told about, nor one whose count is not whole yet (not measured).
func TestPGOperatorAlertCountsTheFreeRepositoriesOfASpace(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	now := time.Now().UTC()
	type held struct {
		key   string
		bytes int64
	}
	var undo []func()
	t.Cleanup(func() {
		for _, step := range undo {
			step()
		}
	})
	// fill gives a repository what it holds, as the storage worker counts it:
	// in its own account and once in its space's.
	fill := func(space, repository string, objects ...held) {
		t.Helper()
		for _, o := range objects {
			f.must(`SELECT cxt_storage_repository_apply($1,$2,$3,'test',true)`, repository, o.key, o.bytes)
			f.must(`SELECT cxt_storage_apply($1,$2,$3,'test',true)`, space, o.key, o.bytes)
			undo = append(undo, func() {
				_ = f.exec(`SELECT cxt_storage_repository_apply($1,$2,0,'test',true)`, repository, o.key)
				_ = f.exec(`SELECT cxt_storage_apply($1,$2,0,'test',true)`, space, o.key)
			})
		}
	}
	repository := func(owner domain.User, name string) string {
		t.Helper()
		created, err := f.ids.CreateRepository(ctx, owner, name+"-"+domain.NewID("")[:8])
		if err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	policies := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			if _, err := f.st.ApplyRepositoryStoragePolicy(ctx, id, now); err != nil {
				t.Fatal(err)
			}
		}
	}
	basic := func(id string) {
		t.Helper()
		if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: id}, Actor: "test-operator"}, now); err != nil {
			t.Fatal(err)
		}
		policies(id)
	}

	// Two Free repositories, 6 GiB each: 12 GiB together. A third, empty one
	// holds nothing and is not counted among them.
	spread, spreadSpace := billingStoreUser(t, f.ids, "alert-spread")
	a, b, empty := repository(spread, "a"), repository(spread, "b"), repository(spread, "empty")
	policies(a, b, empty)
	fill(spreadSpace.ID, a, held{"blob:alert-a", 6 * domain.GiB})
	fill(spreadSpace.ID, b, held{"blob:alert-b", 6 * domain.GiB})

	// One Free repository with 3 GiB and one on Basic with 9 GiB: the space
	// holds 12 GiB, but its Free repository only 3.
	paying, payingSpace := billingStoreUser(t, f.ids, "alert-basic")
	free, paid := repository(paying, "free"), repository(paying, "paid")
	policies(free)
	basic(paid)
	fill(payingSpace.ID, free, held{"blob:alert-free", 3 * domain.GiB})
	fill(payingSpace.ID, paid, held{"blob:alert-paid", 9 * domain.GiB})

	// Two Free repositories that share one 11 GiB document, beside one on
	// Basic: 11 GiB together, counted once, not 22.
	sharing, sharingSpace := billingStoreUser(t, f.ids, "alert-shared")
	c, d, own := repository(sharing, "c"), repository(sharing, "d"), repository(sharing, "own")
	policies(c, d)
	basic(own)
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:alert-shared',$2,'test',true)`, c, 11*domain.GiB)
	fill(sharingSpace.ID, d, held{"blob:alert-shared", 11 * domain.GiB})
	undo = append(undo, func() { _ = f.exec(`SELECT cxt_storage_repository_apply($1,'blob:alert-shared',0,'test',true)`, c) })
	fill(sharingSpace.ID, own, held{"blob:alert-own", 2 * domain.GiB})

	// A public repository of 12 GiB: its space's account leaves it out
	// (0204), but fair use is watched here.
	public, publicSpace := billingStoreUser(t, f.ids, "alert-public")
	open := repository(public, "open")
	f.must(`UPDATE repositories SET visibility='public' WHERE id=$1`, open)
	policies(open)
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:alert-open',$2,'test',true)`, open, 12*domain.GiB)
	undo = append(undo, func() { _ = f.exec(`SELECT cxt_storage_repository_apply($1,'blob:alert-open',0,'test',true)`, open) })
	f.must(`INSERT INTO storage_accounts(namespace_id) VALUES ($1) ON CONFLICT DO NOTHING`, publicSpace.ID)

	// A space the storage worker has not measured yet, and one whose Free
	// repository it has not: their counts are not whole, so they wait.
	unmeasured, unmeasuredSpace := billingStoreUser(t, f.ids, "alert-unmeasured")
	u1, u2 := repository(unmeasured, "u1"), repository(unmeasured, "u2")
	policies(u1, u2)
	fill(unmeasuredSpace.ID, u1, held{"blob:alert-u1", 6 * domain.GiB})
	fill(unmeasuredSpace.ID, u2, held{"blob:alert-u2", 6 * domain.GiB})
	f.must(`UPDATE storage_accounts SET measured=false WHERE namespace_id=$1`, unmeasuredSpace.ID)
	partial, partialSpace := billingStoreUser(t, f.ids, "alert-partial")
	p1, p2 := repository(partial, "p1"), repository(partial, "p2")
	policies(p1, p2)
	fill(partialSpace.ID, p1, held{"blob:alert-p1", 6 * domain.GiB})
	fill(partialSpace.ID, p2, held{"blob:alert-p2", 6 * domain.GiB})
	f.must(`UPDATE storage_repository_accounts SET measured=false WHERE repository_id=$1`, p2)
	undo = append(undo, func() {
		_ = f.exec(`UPDATE storage_accounts SET measured=true WHERE namespace_id=$1`, unmeasuredSpace.ID)
		_ = f.exec(`UPDATE storage_repository_accounts SET measured=true WHERE repository_id=$1`, p2)
	})

	// A space with the operator's plan, and one on Pro, past 10 GiB.
	operator, err := f.ids.CreateOrganization(ctx, spread, "Alert Team", "alert-team-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	teamRepo, err := f.ids.CreateOrganizationRepository(ctx, spread, operator.ID, "team-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.ConfigureStoragePolicy(ctx, operator.NamespaceID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 50 * domain.GiB}, "test-operator", "team contract"); err != nil {
		t.Fatal(err)
	}
	fill(operator.NamespaceID, teamRepo.ID, held{"blob:alert-team", 12 * domain.GiB})
	pro, err := f.ids.CreateOrganization(ctx, spread, "Alert Pro", "alert-pro-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	proRepo, err := f.ids.CreateOrganizationRepository(ctx, spread, pro.ID, "pro-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: namespaceSubject(pro.NamespaceID), Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	fill(pro.NamespaceID, proRepo.ID, held{"blob:alert-pro", 12 * domain.GiB})

	alerts, err := f.st.BillingOperatorAlerts(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	type told struct {
		bytes        int64
		repositories int
	}
	seen := map[string]told{}
	for _, alert := range alerts {
		if alert.Subject.Kind == domain.BillingSubjectNamespace {
			seen[alert.Subject.ID] = told{alert.CurrentBytes, alert.Repositories}
			if alert.AlertBytes != domain.FreeSpaceAlertBytes {
				t.Fatalf("a space's alert threshold %d", alert.AlertBytes)
			}
		}
	}
	if got := seen[spreadSpace.ID]; got != (told{12 * domain.GiB, 2}) {
		t.Fatalf("two Free repositories of 6 GiB: %+v (alerts %+v)", got, alerts)
	}
	if got, ok := seen[payingSpace.ID]; ok {
		t.Fatalf("a space whose Free repository holds 3 GiB beside a Basic one was told about: %+v", got)
	}
	if got := seen[publicSpace.ID]; got != (told{12 * domain.GiB, 1}) {
		t.Fatalf("a public repository of 12 GiB: %+v", got)
	}
	if got := seen[sharingSpace.ID]; got != (told{11 * domain.GiB, 2}) {
		t.Fatalf("two Free repositories sharing an 11 GiB document beside a Basic one: %+v", got)
	}
	for name, space := range map[string]string{"the operator's plan": operator.NamespaceID, "Pro": pro.NamespaceID,
		"no measurement yet": unmeasuredSpace.ID, "a Free repository not measured yet": partialSpace.ID} {
		if got, ok := seen[space]; ok {
			t.Fatalf("a space with %s was told about: %+v", name, got)
		}
	}
}
