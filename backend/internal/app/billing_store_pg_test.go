//go:build postgres

package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func billingStoreUser(t *testing.T, ids *IdentityService, name string) (domain.User, domain.Namespace) {
	t.Helper()
	ctx := systemTestContext()
	u, _, err := ids.Login(ctx, "dev:"+domain.NewID(name+"-")+"@example.test", name)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := ids.ensurePersonalNamespace(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	return u, ns
}

func namespaceSubject(id string) domain.BillingSubject {
	return domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: id}
}

// Billing puts its plans on spaces without an operator's plan, changes a
// space only when its plan changes, and never touches team or enterprise.
// Only Pro caps a space; a space without it is measured only, and a Free
// plan an earlier release put on a space is taken off.
func TestPGBillingPoliciesLeaveOperatorPlans(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	_, operatedSpace := billingStoreUser(t, ids, "operated")
	if err := st.ConfigureStoragePolicy(ctx, operatedSpace.ID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "enterprise", IncludedBytes: 50 * domain.GiB, PayAsYouGo: true}, "test-operator", "enterprise contract"); err != nil {
		t.Fatal(err)
	}
	operated := namespaceSubject(operatedSpace.ID)
	if changed, err := st.ApplyBillingPolicies(ctx, &operated, time.Now()); err != nil || changed != 0 {
		t.Fatalf("billing changed an operator's plan: %d %v", changed, err)
	}
	usage, err := st.ReadStorageUsage(ctx, operatedSpace.ID, time.Now().Add(-time.Hour), time.Now())
	if err != nil || usage.Policy.Plan != "enterprise" {
		t.Fatalf("operator's plan %+v %v", usage.Policy, err)
	}

	// A space with the Free plan of 0173 (1 GiB) is measured only now.
	_, freeSpace := billingStoreUser(t, ids, "free")
	if err := st.ConfigureStoragePolicy(ctx, freeSpace.ID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "free", IncludedBytes: domain.GiB}, "test-operator", "the 0173 Free plan"); err != nil {
		t.Fatal(err)
	}
	free := namespaceSubject(freeSpace.ID)
	if changed, err := st.ApplyBillingPolicies(ctx, &free, time.Now()); err != nil || changed != 1 {
		t.Fatalf("first billing pass: %d %v", changed, err)
	}
	if changed, err := st.ApplyBillingPolicies(ctx, &free, time.Now()); err != nil || changed != 0 {
		t.Fatalf("a second pass changed an unchanged space: %d %v", changed, err)
	}
	usage, err = st.ReadStorageUsage(ctx, freeSpace.ID, time.Now().Add(-time.Hour), time.Now())
	if err != nil || usage.Policy.Plan != "" || usage.Policy.IncludedBytes != 0 || usage.State != "metering" {
		t.Fatalf("free space %+v %s %v", usage.Policy, usage.State, err)
	}
	billed := 0
	for _, e := range usage.Entries {
		if e.Reason == "policy.billing" {
			billed++
		}
	}
	if billed != 1 {
		t.Fatalf("ledger records %d billing changes, want 1", billed)
	}
	// A new space without a plan stays measured only: nothing to change.
	_, fresh := billingStoreUser(t, ids, "fresh")
	freshSubject := namespaceSubject(fresh.ID)
	if changed, err := st.ApplyBillingPolicies(ctx, &freshSubject, time.Now()); err != nil || changed != 0 {
		t.Fatalf("a new space was changed: %d %v", changed, err)
	}
}

// An organization's space may be given a plan; team stays an organization's
// plan.
func TestPGStoragePolicyOnOrganizationSpaces(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	owner, personal := billingStoreUser(t, ids, "org-policy")
	org, err := ids.CreateOrganization(ctx, owner, "Policy Org", "policy-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ConfigureStoragePolicy(ctx, org.NamespaceID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 5 * domain.GiB}, "test-operator", "team contract"); err != nil {
		t.Fatalf("team on an organization: %v", err)
	}
	if err := st.ConfigureStoragePolicy(ctx, personal.ID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 5 * domain.GiB}, "test-operator", "team on a person"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("team on a personal space: %v", err)
	}
	if err := st.ConfigureStoragePolicy(ctx, personal.ID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "pro", IncludedBytes: 100 * domain.GiB}, "test-operator", "pro by hand"); err != nil {
		t.Fatalf("pro on a personal space: %v", err)
	}
}

// A subscription keeps the space it was made for, its buyer, its activation
// and its paid period; a space has one active subscription; a provider event
// is processed once.
func TestPGBillingSubscriptionsAndEvents(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	alice, aliceSpace := billingStoreUser(t, ids, "sub-alice")
	_, bobSpace := billingStoreUser(t, ids, "sub-bob")
	now := time.Now().UTC().Truncate(time.Microsecond)
	end := now.Add(30 * 24 * time.Hour)
	sub := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: namespaceSubject(aliceSpace.ID), CreatedBy: alice.ID, PlanID: "P-TEST",
		Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingActive, CurrentPeriodEnd: &end, ActivatedAt: &now}
	if _, err := st.SaveBillingSubscription(ctx, sub); err != nil {
		t.Fatal(err)
	}
	taken := sub
	taken.Subject = namespaceSubject(bobSpace.ID)
	if _, err := st.SaveBillingSubscription(ctx, taken); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("another space took a subscription: %v", err)
	}
	enterpriseOnSpace := sub
	enterpriseOnSpace.SubscriptionID, enterpriseOnSpace.Tier, enterpriseOnSpace.Status = domain.NewID("I-"), domain.BillingTierEnterprise, domain.BillingApprovalPending
	if _, err := st.SaveBillingSubscription(ctx, enterpriseOnSpace); err == nil {
		t.Fatal("a space bought Enterprise from PayPal")
	}
	cancelled := sub
	cancelled.Status, cancelled.CurrentPeriodEnd, cancelled.ActivatedAt = domain.BillingCancelled, nil, nil
	saved, err := st.SaveBillingSubscription(ctx, cancelled)
	if err != nil || saved.CreatedBy != alice.ID || saved.CurrentPeriodEnd == nil || !saved.CurrentPeriodEnd.Equal(end) || saved.ActivatedAt == nil {
		t.Fatalf("cancellation kept %+v %v", saved, err)
	}
	// One active subscription per space, however two saves arrive.
	second := sub
	second.SubscriptionID, second.Status, second.CurrentPeriodEnd, second.ActivatedAt = domain.NewID("I-"), domain.BillingActive, &end, &now
	reactivated := sub
	reactivated.Status = domain.BillingActive
	if _, err := st.SaveBillingSubscription(ctx, reactivated); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBillingSubscription(ctx, second); !errors.Is(err, domain.ErrSubscriptionExists) {
		t.Fatalf("a second active subscription: %v", err)
	}
	second.Status = domain.BillingCancelled
	if _, err := st.SaveBillingSubscription(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := st.ClearBillingPeriod(ctx, domain.BillingProviderPayPal, second.SubscriptionID); err != nil {
		t.Fatal(err)
	}
	if cleared, err := st.GetBillingSubscription(ctx, domain.BillingProviderPayPal, second.SubscriptionID); err != nil || cleared.CurrentPeriodEnd != nil || cleared.ActivatedAt != nil || cleared.Entitles(time.Now()) {
		t.Fatalf("a refused subscription keeps a period: %+v %v", cleared, err)
	}
	// A later read of the refused subscription, cancelled at PayPal with a
	// next billing time, does not give it a period back; nor does a first
	// save of a subscription that was never active.
	again := second
	again.Status, again.CurrentPeriodEnd, again.ActivatedAt = domain.BillingCancelled, &end, nil
	if kept, err := st.SaveBillingSubscription(ctx, again); err != nil || kept.CurrentPeriodEnd != nil || kept.Entitles(time.Now()) {
		t.Fatalf("a refused subscription took a period from a later read: %+v %v", kept, err)
	}
	never := second
	never.SubscriptionID, never.Status, never.CurrentPeriodEnd, never.ActivatedAt = domain.NewID("I-"), domain.BillingCancelled, &end, nil
	if kept, err := st.SaveBillingSubscription(ctx, never); err != nil || kept.CurrentPeriodEnd != nil || kept.Entitles(time.Now()) {
		t.Fatalf("a subscription never active was stored with a period: %+v %v", kept, err)
	}
	if err := st.ClearBillingPeriod(ctx, domain.BillingProviderPayPal, sub.SubscriptionID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the period of an active subscription was cleared: %v", err)
	}
	// Bob's space is untouched by Alice's subscription.
	if subs, err := st.ListBillingSubscriptions(ctx, namespaceSubject(bobSpace.ID)); err != nil || len(subs) != 0 {
		t.Fatalf("bob's space has %d subscriptions %v", len(subs), err)
	}
	event := domain.NewID("WH-")
	if fresh, err := st.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event, "BILLING.SUBSCRIPTION.ACTIVATED", sub.SubscriptionID); err != nil || !fresh {
		t.Fatalf("first event %v %v", fresh, err)
	}
	if fresh, err := st.RecordBillingEvent(ctx, domain.BillingProviderPayPal, event, "BILLING.SUBSCRIPTION.ACTIVATED", sub.SubscriptionID); err != nil || fresh {
		t.Fatalf("repeated event %v %v", fresh, err)
	}
	if _, err := st.PruneBillingEvents(ctx, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if seen, err := st.BillingEventRecorded(ctx, domain.BillingProviderPayPal, event); err != nil || seen {
		t.Fatalf("pruned event %v %v", seen, err)
	}
	first, err := st.BillingStartedAt(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := st.BillingStartedAt(ctx, now.Add(time.Hour)); err != nil || !again.Equal(first) {
		t.Fatalf("billing start moved: %v %v", again, err)
	}
}

// Plans belong to their units: a repository buys Basic, a personal space or
// an organization Pro, an enterprise Enterprise. Pro caps its space at
// 10 GiB a seat; Enterprise and Free only measure the space. A plan from
// above covers what is below it: Pro a space's repositories, Enterprise its
// organizations and their repositories. Grants follow the rules of a checkout and hold at least the
// seats or bundles the people need. Enterprise people count once across its
// organizations.
func TestPGBillingPlansBelongToSpaces(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	owner, personal := billingStoreUser(t, ids, "spaces")
	writer, _ := billingStoreUser(t, ids, "writer")
	org, err := ids.CreateOrganization(ctx, owner, "Spaces Org", "spaces-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	other, err := ids.CreateOrganization(ctx, owner, "Spaces Other", "spaces-other-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	enterprise, err := ids.CreateEnterprise(ctx, owner, "Spaces Group", "spaces-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := ids.LinkEnterpriseOrganization(ctx, owner.ID, enterprise.ID, org.ID, true); err != nil {
		t.Fatal(err)
	}
	personalRepo, err := ids.CreateRepository(ctx, owner, "personal-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: personalRepo.ID, UserID: writer.ID, Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	otherRepo, err := ids.CreateOrganizationRepository(ctx, owner, other.ID, "other-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	orgRepo, err := ids.CreateOrganizationRepository(ctx, owner, org.ID, "org-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	repoSubject := func(id string) domain.BillingSubject {
		return domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: id}
	}
	plan := func(ns string) domain.StoragePolicy {
		t.Helper()
		usage, err := st.ReadStorageUsage(ctx, ns, time.Now().Add(-time.Hour), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return usage.Policy
	}
	now := time.Now().UTC()

	// What an owner manages: each space followed by its repositories, then
	// the enterprises.
	managed, err := st.BillingManagedSubjects(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, m := range managed {
		kinds = append(kinds, m.Kind)
		if m.Kind == "repository" && (m.Parent == nil || !strings.Contains(m.Slug, "/")) {
			t.Fatalf("repository without its space %+v", m)
		}
	}
	if strings.Join(kinds, ",") != "user,repository,organization,repository,organization,repository,enterprise" {
		t.Fatalf("managed order %v", kinds)
	}
	if ok, err := st.BillingCanManage(ctx, owner.ID, repoSubject(personalRepo.ID)); err != nil || !ok {
		t.Fatalf("the owner manages a repository of its space: %v %v", ok, err)
	}
	stranger, _ := billingStoreUser(t, ids, "stranger")
	if ok, err := st.BillingCanManage(ctx, stranger.ID, namespaceSubject(personal.ID)); err != nil || ok {
		t.Fatalf("a stranger manages a personal space: %v %v", ok, err)
	}
	if ok, err := st.BillingCanManage(ctx, stranger.ID, repoSubject(personalRepo.ID)); err != nil || ok {
		t.Fatalf("a stranger manages a repository: %v %v", ok, err)
	}
	// A writer of the repository who owns nothing does not manage its plan.
	if ok, err := st.BillingCanManage(ctx, writer.ID, repoSubject(personalRepo.ID)); err != nil || ok {
		t.Fatalf("a writer manages a repository: %v %v", ok, err)
	}
	if found, err := st.BillingFindSubject(ctx, domain.BillingSubjectNamespace, personal.Slug); err != nil || found.Subject.ID != personal.ID || found.Kind != "user" {
		t.Fatalf("find a personal space %+v %v", found, err)
	}
	described, err := st.BillingDescribeSubject(ctx, repoSubject(otherRepo.ID))
	if err != nil || described.Kind != "repository" || described.Slug != other.Slug+"/"+otherRepo.Slug || described.Parent == nil || described.Parent.ID != other.NamespaceID {
		t.Fatalf("describe repository %+v %v", described, err)
	}
	if found, err := st.BillingFindSubject(ctx, domain.BillingSubjectRepository, other.Slug+"/"+otherRepo.Slug); err != nil || found.Subject.ID != otherRepo.ID {
		t.Fatalf("find repository %+v %v", found, err)
	}
	if _, err := st.BillingFindSubject(ctx, domain.BillingSubjectRepository, "no-slash"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("find a malformed repository: %v", err)
	}

	// A repository's Basic changes no policy of its space: it is a policy of
	// the repository (storage_repository_pg_test.go). A live Basic belongs
	// to a repository only.
	basic := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: repoSubject(personalRepo.ID), CreatedBy: owner.ID, PlanID: "P-TEST",
		Tier: domain.BillingTierBasic, Interval: domain.BillingMonthly, Quantity: 2, Status: domain.BillingActive, ActivatedAt: &now}
	if _, err := st.SaveBillingSubscription(ctx, basic); err != nil {
		t.Fatal(err)
	}
	wrongUnit := basic
	wrongUnit.SubscriptionID, wrongUnit.Subject = domain.NewID("I-"), namespaceSubject(personal.ID)
	if _, err := st.SaveBillingSubscription(ctx, wrongUnit); err == nil {
		t.Fatal("a live Basic on a namespace was stored")
	}
	if covered, err := st.BillingCoveredBy(ctx, repoSubject(personalRepo.ID), now); err != nil || covered.By != "" {
		t.Fatalf("a personal repository covered by %q %v", covered, err)
	}
	if storage, err := st.BillingSubjectStorage(ctx, repoSubject(personalRepo.ID)); err != nil || storage.LimitBytes != 0 && storage.LimitBytes != 10*domain.GiB {
		t.Fatalf("a repository's storage %+v %v", storage, err)
	}
	if _, err := st.ApplyBillingPolicies(ctx, nil, now); err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{personal.ID, org.NamespaceID, other.NamespaceID} {
		if p := plan(ns); p.Plan != "" {
			t.Fatalf("a space without Pro has plan %+v", p)
		}
	}

	// Pro caps a personal space at 10 GiB a seat; a grant holds at least
	// the seats its writers need (the owner and the writer), or more.
	proGrant, err := GrantBilling(ctx, st, BillingGrant{Subject: namespaceSubject(personal.ID), Actor: "test-operator"}, now)
	if err != nil || proGrant.Tier != domain.BillingTierPro || proGrant.Quantity != 2 {
		t.Fatalf("Pro for a personal space %+v %v", proGrant, err)
	}
	if p := plan(personal.ID); p.Plan != "pro" || p.IncludedBytes != 20*domain.GiB {
		t.Fatalf("personal space on Pro %+v", p)
	}
	otherGrant, err := GrantBilling(ctx, st, BillingGrant{Subject: namespaceSubject(other.NamespaceID), Quantity: 5, Actor: "test-operator"}, now)
	if err != nil || otherGrant.Quantity != 5 {
		t.Fatalf("Pro for an organization %+v %v", otherGrant, err)
	}
	if p := plan(other.NamespaceID); p.Plan != "pro" || p.IncludedBytes != 50*domain.GiB {
		t.Fatalf("organization on Pro %+v", p)
	}
	// Pro covers its space's repositories: they buy no Basic of their own.
	for _, repo := range []string{otherRepo.ID, personalRepo.ID} {
		if covered, err := st.BillingCoveredBy(ctx, repoSubject(repo), now); err != nil || covered != (domain.BillingCoverage{By: domain.BillingTierPro, Lasting: domain.BillingTierPro}) {
			t.Fatalf("a repository of a space on Pro covered by %q %v", covered, err)
		}
	}
	if _, err := GrantBilling(ctx, st, BillingGrant{Subject: repoSubject(otherRepo.ID), Actor: "test-operator"}, now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("Basic granted to a repository Pro covers: %v", err)
	}

	// Enterprise covers its organizations, and limits nothing.
	found, err := st.BillingFindSubject(ctx, domain.BillingSubjectEnterprise, enterprise.Slug)
	if err != nil || found.Subject.ID != enterprise.ID || found.Name != "Spaces Group" {
		t.Fatalf("find enterprise %+v %v", found, err)
	}
	grant, err := GrantBilling(ctx, st, BillingGrant{Subject: found.Subject, Quantity: 2, Actor: "test-operator"}, now)
	if err != nil || grant.Quantity != 2 {
		t.Fatal(grant, err)
	}
	if p := plan(org.NamespaceID); p.Plan != "" {
		t.Fatalf("organization of the enterprise %+v", p)
	}
	for _, subject := range []domain.BillingSubject{namespaceSubject(org.NamespaceID), repoSubject(orgRepo.ID)} {
		if covered, err := st.BillingCoveredBy(ctx, subject, now); err != nil || covered != (domain.BillingCoverage{By: domain.BillingTierEnterprise, Lasting: domain.BillingTierEnterprise}) {
			t.Fatalf("%v covered by %q %v", subject, covered, err)
		}
	}
	if _, err := GrantBilling(ctx, st, BillingGrant{Subject: namespaceSubject(org.NamespaceID), Actor: "test-operator"}, now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("Pro granted to an organization Enterprise covers: %v", err)
	}
	storage, err := st.BillingSubjectStorage(ctx, found.Subject)
	if err != nil || storage.LimitBytes != 0 || storage.State != "metering" {
		t.Fatalf("enterprise storage %+v %v", storage, err)
	}

	// People count once across the enterprise: the owner of two of its
	// organizations, and a member of both.
	second, err := ids.CreateOrganization(ctx, owner, "Spaces Second", "spaces-second-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := ids.LinkEnterpriseOrganization(ctx, owner.ID, enterprise.ID, second.ID, true); err != nil {
		t.Fatal(err)
	}
	both, _ := billingStoreUser(t, ids, "both")
	for _, o := range []domain.Organization{org, second} {
		if err := ids.UpdateOrganizationMember(ctx, owner.ID, o.ID, both.ID, domain.OrganizationOwner); err != nil {
			t.Fatal(err)
		}
	}
	if people, err := st.BillingPeople(ctx, found.Subject); err != nil || people != 2 {
		t.Fatalf("enterprise people %d %v, want 2", people, err)
	}

	// The operator is told about a space without a paid plan past 10 GiB and
	// an enterprise past 400 GiB a bundle; nothing is refused.
	freeUser, freeSpace := billingStoreUser(t, ids, "free-alert")
	freeRepo, err := ids.CreateRepository(ctx, freeUser, "free-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := st.PutRepo(ctx, domain.Repo{ID: domain.HashContent([]byte(freeRepo.ID)), RepositoryID: freeRepo.ID, RemoteURL: "https://example.test/" + freeRepo.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	// What the repository holds counts in its own account and once in its
	// space's; the alert counts the Free repositories' objects.
	if _, err := db.Exec(ctx, `SELECT cxt_storage_repository_apply($1,'blob:alert-test',$2,'test',true)`, freeRepo.ID, 11*domain.GiB); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `SELECT cxt_storage_apply($1,'blob:alert-test',$2,'test')`, freeSpace.ID, 11*domain.GiB); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `SELECT cxt_storage_apply($1,'blob:alert-test',$2,'test')`, second.NamespaceID, 800*domain.GiB+1); err != nil {
		t.Fatal(err)
	}
	alerts, err := st.BillingOperatorAlerts(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[domain.BillingSubject]int64{}
	for _, a := range alerts {
		seen[a.Subject] = a.AlertBytes
	}
	if seen[namespaceSubject(freeSpace.ID)] != domain.FreeSpaceAlertBytes || seen[found.Subject] != 800*domain.GiB {
		t.Fatalf("alerts %+v", alerts)
	}
	if _, ok := seen[namespaceSubject(second.NamespaceID)]; ok {
		t.Fatal("an organization of an enterprise on Enterprise was told as a free space")
	}
	// A personal space's slug is its user's name: the alert names it by id.
	for _, a := range alerts {
		if a.Subject == namespaceSubject(freeSpace.ID) && a.Slug != "" {
			t.Fatalf("a personal space's alert carries its slug %q", a.Slug)
		}
	}
	// The operator is told about each at most once a day, whichever process
	// asks.
	for _, step := range []struct {
		at   time.Time
		want bool
	}{{now, true}, {now.Add(time.Hour), false}, {now.Add(23 * time.Hour), false}, {now.Add(24 * time.Hour), true}, {now.Add(25 * time.Hour), false}} {
		if due, err := st.ClaimBillingAlert(ctx, found.Subject, step.at); err != nil || due != step.want {
			t.Fatalf("an alert at %s: %v %v, want %v", step.at.Sub(now), due, err, step.want)
		}
	}
	if due, err := st.ClaimBillingAlert(ctx, namespaceSubject(freeSpace.ID), now.Add(time.Hour)); err != nil || !due {
		t.Fatalf("another subject's alert: %v %v", due, err)
	}
	for _, ns := range []string{freeSpace.ID, second.NamespaceID} {
		if _, err := db.Exec(ctx, `SELECT cxt_storage_apply($1,'blob:alert-test',0,'test')`, ns); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `SELECT cxt_storage_repository_apply($1,'blob:alert-test',0,'test',true)`, freeRepo.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := RevokeBillingGrant(ctx, st, grant.SubscriptionID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if covered, err := st.BillingCoveredBy(ctx, namespaceSubject(org.NamespaceID), now.Add(2*time.Second)); err != nil || covered.By != "" {
		t.Fatalf("a revoked grant still covers %q %v", covered, err)
	}
	if _, err := RevokeBillingGrant(ctx, st, grant.SubscriptionID, now.Add(2*time.Second)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("revoked twice: %v", err)
	}
	// Grants follow the rules of a checkout.
	for _, bad := range []BillingGrant{
		{Subject: namespaceSubject(org.NamespaceID), Tier: domain.BillingTierEnterprise, Actor: "test-operator"},
		{Subject: namespaceSubject(org.NamespaceID), Quantity: -1, Actor: "test-operator"},
		{Subject: namespaceSubject(org.NamespaceID), Quantity: 1001, Actor: "test-operator"},
		{Subject: found.Subject, Quantity: 101, Actor: "test-operator"},
	} {
		if _, err := GrantBilling(ctx, st, bad, now.Add(3*time.Second)); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("granted %+v: %v", bad, err)
		}
	}
	if g, err := GrantBilling(ctx, st, BillingGrant{Subject: namespaceSubject(org.NamespaceID), Actor: "test-operator"}, now.Add(3*time.Second)); err != nil || g.Tier != domain.BillingTierPro || g.Quantity != 2 {
		t.Fatalf("Pro for the organization once Enterprise ended %+v %v", g, err)
	}
	created, err := st.BillingEnterpriseCreatedAt(ctx, enterprise.ID)
	if err != nil || created.Sub(enterprise.CreatedAt).Abs() > time.Second {
		t.Fatalf("enterprise created at %v %v (want %v)", created, err, enterprise.CreatedAt)
	}
}
