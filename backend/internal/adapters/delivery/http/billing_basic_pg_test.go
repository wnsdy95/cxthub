//go:build postgres

package http

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func repositoryOf(id string) domain.BillingSubject {
	return domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: id}
}

// repositoryPlan answers the storage plan billing put on a repository.
func (f *billingPG) repositoryPlan(id string) (string, int64) {
	f.t.Helper()
	var plan string
	var included int64
	if err := f.db.QueryRow(f.ctx, `SELECT coalesce(plan,''), included_bytes FROM storage_repository_accounts WHERE repository_id=$1`, id).Scan(&plan, &included); err != nil {
		f.t.Fatal(err)
	}
	return plan, included
}

// Basic is bought for one repository by the owners of its space, a seat for
// each person with write access to it: readers are free. It holds 10 GiB for
// the repository whatever its seats and changes no policy of the space.
// People past the seats are let in, and the owners are asked to approve
// more at PayPal.
func TestPGBillingRepositoryBasic(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("basic-owner")
	bob, bobToken := f.login("basic-writer")
	carol, _ := f.login("basic-reader")
	repo, err := f.ids.CreateRepository(f.ctx, alice, "basic-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	add := func(user domain.User, role domain.MemberRole) {
		t.Helper()
		if err := f.st.AddMember(f.ctx, domain.Membership{RepositoryID: repo.ID, UserID: user.ID, Role: role, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	add(bob, domain.RoleMember)
	add(carol, domain.RoleViewer)
	subject := repositoryOf(repo.ID)
	o := f.overview(aliceToken)
	personal := personalSpace(t, o)
	r, ok := space(o, subject)
	if !ok || r.Kind != "repository" || r.Parent == nil || *r.Parent != personal.Subject || r.CoveredBy != "" || r.Entitlement.Tier != domain.BillingTierFree ||
		!r.PromotionEligible || !strings.HasSuffix(r.Slug, "/"+repo.Slug) || r.People != 2 || r.RequiredQuantity != 2 {
		t.Fatalf("personal repository %+v", r)
	}
	if status, out := f.checkout(bobToken, subject, "basic", "monthly", 0); status != http.StatusForbidden {
		t.Fatalf("Basic by a writer who owns nothing: %d %v", status, out)
	}
	if status, out := f.checkout(aliceToken, subject, "pro", "monthly", 0); status != http.StatusUnprocessableEntity {
		t.Fatalf("Pro for a repository: %d %v", status, out)
	}
	if status, out := f.checkout(aliceToken, personal.Subject, "basic", "monthly", 0); status != http.StatusUnprocessableEntity {
		t.Fatalf("Basic for a space: %d %v", status, out)
	}
	if status, out := f.checkout(aliceToken, subject, "basic", "monthly", 1001); status != http.StatusUnprocessableEntity {
		t.Fatalf("more seats than a checkout sells: %d %v", status, out)
	}
	// A checkout buys at least the seats its writers need: alice and bob.
	id := f.subscribe(aliceToken, subject, "basic", "monthly", 1)
	if sub := f.fake.Subscription(id); sub.PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierBasic, Interval: domain.BillingMonthly, Promo: true}) ||
		sub.CustomID != subject.String() || sub.Quantity != 2 {
		t.Fatalf("Basic subscription %+v", sub)
	}
	r = f.mustSpace(aliceToken, subject)
	if r.Entitlement.Tier != domain.BillingTierBasic || r.Entitlement.StorageBytes != 10*domain.GiB || r.Subscription == nil || !r.Subscription.Promo || r.NextBillingAt == nil ||
		r.Subscription.Quantity != 2 || r.Storage.Plan != "basic" || r.Storage.LimitBytes != 10*domain.GiB {
		t.Fatalf("repository on Basic %+v", r)
	}
	if plan, included := f.repositoryPlan(repo.ID); plan != "basic" || included != 10*domain.GiB {
		t.Fatalf("the repository's policy %q %d", plan, included)
	}
	if plan, _ := f.plan(personal.Subject.ID); plan != "" {
		t.Fatalf("Basic changed the space's policy: %q", plan)
	}
	if p := f.mustSpace(aliceToken, personal.Subject); p.Entitlement.Tier != domain.BillingTierFree {
		t.Fatalf("the personal space took its repository's Basic: %+v", p.Entitlement)
	}

	// A third writer is let in at once; the owners are asked for a seat.
	dave, _ := f.login("basic-third")
	add(dave, domain.RoleMaintainer)
	if err := f.billing.CheckQuantities(f.ctx); err != nil {
		t.Fatal(err)
	}
	r = f.mustSpace(aliceToken, subject)
	if r.People != 3 || r.RequiredQuantity != 3 || r.Subscription == nil || r.Subscription.Quantity != 2 || r.Subscription.ShortfallDueAt == nil || r.Storage.LimitBytes != 10*domain.GiB {
		t.Fatalf("a writer past the seats %+v", r)
	}
	status, out := f.call("POST", "/api/v1/billing/quantity", aliceToken, map[string]any{"subject": subject, "quantity": 0}, nil)
	if status != 200 || !strings.HasPrefix(out["approve_url"].(string), "https://www.sandbox.paypal.com/") {
		t.Fatalf("seats %d %v", status, out)
	}
	if body := string(f.fake.Bodies["POST /v1/billing/subscriptions/"+id+"/revise"]); !strings.Contains(body, `"quantity":"3"`) {
		t.Fatalf("revision sent %s", body)
	}
	f.fake.ApproveRevision(id)
	if status, out := f.call("POST", "/api/v1/billing/confirm", aliceToken, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatalf("confirm after the revision %d %v", status, out)
	}
	if r = f.mustSpace(aliceToken, subject); r.Subscription == nil || r.Subscription.Quantity != 3 || r.Subscription.ShortfallDueAt != nil || r.Storage.LimitBytes != 10*domain.GiB {
		t.Fatalf("after the seats were approved %+v", r)
	}

	// The promotion is once for each account that pays: alice's second
	// repository pays the regular price.
	other, err := f.ids.CreateRepository(f.ctx, alice, "basic-other-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	if o := f.mustSpace(aliceToken, repositoryOf(other.ID)); o.PromotionEligible {
		t.Fatalf("a second repository of the same payer has the promotion: %+v", o)
	}
	if status, out := f.call("POST", "/api/v1/billing/cancel", aliceToken, map[string]any{"subject": subject}, nil); status != 200 {
		t.Fatalf("cancel Basic %d %v", status, out)
	}
	if r := f.mustSpace(aliceToken, subject); r.Entitlement.Tier != domain.BillingTierBasic || r.EndsAt == nil {
		t.Fatalf("cancelled Basic %+v", r)
	}
}

// A repository a plan above already covers buys nothing of its own (409):
// one of a space on Pro, of an organization of an enterprise on Enterprise,
// or of a space with a plan the operator provisioned.
func TestPGBillingBasicRefusedWhereAPlanCovers(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("covered-basic")
	now := time.Now().UTC()
	proOrg, proSubject := f.organization(alice, "Basic Pro")
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: proSubject, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	entOrg, _ := f.organization(alice, "Basic Enterprise")
	enterprise, err := f.ids.CreateEnterprise(f.ctx, alice, "Basic Group", "basic-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ids.LinkEnterpriseOrganization(f.ctx, alice.ID, enterprise.ID, entOrg.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: enterpriseOf(enterprise.ID), Quantity: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	teamOrg, _ := f.organization(alice, "Basic Team")
	if err := f.st.ConfigureStoragePolicy(f.ctx, teamOrg.NamespaceID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 5 * domain.GiB}, "test-operator", "team contract"); err != nil {
		t.Fatal(err)
	}
	for org, want := range map[string]domain.BillingTier{proOrg.ID: domain.BillingTierPro, entOrg.ID: domain.BillingTierEnterprise, teamOrg.ID: domain.BillingCoveredByOperator} {
		repo, err := f.ids.CreateOrganizationRepository(f.ctx, alice, org, "covered-"+domain.NewID("")[:8])
		if err != nil {
			t.Fatal(err)
		}
		s := f.mustSpace(aliceToken, repositoryOf(repo.ID))
		if s.CoveredBy != want || s.People != 0 || s.RequiredQuantity != 0 {
			t.Fatalf("repository of %s: %+v", want, s)
		}
		if status, out := f.checkout(aliceToken, repositoryOf(repo.ID), "basic", "monthly", 0); status != http.StatusConflict {
			t.Fatalf("Basic for a repository %s covers: %d %v", want, status, out)
		}
		if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: repositoryOf(repo.ID), Actor: "test-operator"}, now); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("Basic granted to a repository %s covers: %v", want, err)
		}
	}
}

// Basic's plans are optional. Without them, or with the fixed-price Basic
// plans of 2026-12-02 that take no quantity, billing stays on: Pro and
// Enterprise are sold, and only Basic's checkout is refused (503
// billing_plan_unverified).
func TestPGBillingRunsWithoutBasicPlans(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, _ := f.login("no-basic")
	repo, err := f.ids.CreateRepository(f.ctx, alice, "no-basic-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	_, org := f.organization(alice, "No Basic Org")
	client, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: f.fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	basicKeys := func() []domain.BillingPlanKey {
		var keys []domain.BillingPlanKey
		for _, key := range domain.BillingPlanKeys() {
			if key.Tier == domain.BillingTierBasic {
				keys = append(keys, key)
			}
		}
		return keys
	}
	check := func(name string, plans map[domain.BillingPlanKey]string, mismatches int) {
		t.Helper()
		billing, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: plans, Promotion: domain.BillingPromotion{Until: time.Now().Add(time.Hour)}, ReturnURL: "https://cxthub.test/settings/billing"})
		if err != nil {
			t.Fatalf("%s: billing is off: %v", name, err)
		}
		mismatched, err := billing.VerifyPlans(f.ctx)
		if err != nil || len(mismatched) != mismatches {
			t.Fatalf("%s: mismatched %v %v", name, mismatched, err)
		}
		for _, m := range mismatched {
			if !strings.HasPrefix(m, "PAYPAL_PLAN_BASIC_") || !strings.Contains(m, "quantity not supported") {
				t.Fatalf("%s: refused %s", name, m)
			}
		}
		catalog := billing.Catalog()
		for _, plan := range catalog.Plans {
			if plan.Available != (plan.Terms.Tier != domain.BillingTierBasic) {
				t.Fatalf("%s: catalog %s available %v", name, plan.Terms.Tier, plan.Available)
			}
		}
		if _, err := billing.Checkout(f.ctx, alice.ID, domain.BillingCheckout{Subject: repositoryOf(repo.ID), Tier: domain.BillingTierBasic, Interval: domain.BillingMonthly}); !errors.Is(err, domain.ErrBillingPlanUnverified) {
			t.Fatalf("%s: Basic checkout: %v", name, err)
		}
		redirect, err := billing.Checkout(f.ctx, alice.ID, domain.BillingCheckout{Subject: org, Tier: domain.BillingTierPro, Interval: domain.BillingMonthly})
		if err != nil {
			t.Fatalf("%s: Pro checkout: %v", name, err)
		}
		// Leave the space free for the next case.
		if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET status='EXPIRED' WHERE subscription_id=$1`, redirect.SubscriptionID); err != nil {
			t.Fatal(err)
		}
	}

	missing := paypaltest.Plans()
	for _, key := range basicKeys() {
		delete(missing, key)
	}
	check("no Basic plans", missing, 0)

	malformed := paypaltest.Plans()
	for _, key := range basicKeys() {
		malformed[key] = "not a plan id"
	}
	check("malformed Basic plans", malformed, 0)

	// Production still holds the fixed-price Basic IDs: PayPal answers
	// plans at $12 that take no quantity.
	for _, key := range basicKeys() {
		f.fake.FixedPlans[paypaltest.PlanID(key)] = true
		if !key.Promo || key.Interval == domain.BillingAnnual {
			price := domain.BillingCyclePrice{FixedCents: 1200}
			if key.Interval == domain.BillingAnnual {
				price.FixedCents = 12000
			}
			f.fake.PlanPrices[paypaltest.PlanID(key)] = price
		}
	}
	check("fixed-price Basic plans", paypaltest.Plans(), 4)

	// A required plan is never optional.
	noPro := paypaltest.Plans()
	delete(noPro, domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true})
	if _, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: noPro, Promotion: domain.BillingPromotion{Until: time.Now()}, ReturnURL: "https://cxthub.test/settings/billing"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("billing without a Pro plan: %v", err)
	}
	// An optional plan never takes a required one's ID.
	same := paypaltest.Plans()
	same[domain.BillingPlanKey{Tier: domain.BillingTierBasic, Interval: domain.BillingMonthly, Promo: true}] = same[domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true}]
	if _, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: same, Promotion: domain.BillingPromotion{Until: time.Now()}, ReturnURL: "https://cxthub.test/settings/billing"}); err != nil {
		t.Fatalf("a Basic plan with Pro's ID turned billing off: %v", err)
	}
}

// A Basic checkout left pending while a plan above comes to cover its
// repository (its space buys Pro, its organization joins an enterprise on
// Enterprise) is refused when the subscriber approves it: cancelled at
// PayPal, with no paid period and no promotion used, and the operator is
// told to refund a first payment.
func TestPGBillingBasicApprovedAfterCoverIsRefused(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("late-basic")
	now := time.Now().UTC()
	logged := captureLog(t)
	start := func(repo string) string {
		t.Helper()
		status, out := f.checkout(aliceToken, repositoryOf(repo), "basic", "monthly", 0)
		if status != 200 {
			t.Fatalf("checkout %d %v", status, out)
		}
		return out["subscription_id"].(string)
	}
	personalRepo, err := f.ids.CreateRepository(f.ctx, alice, "late-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	personalID := start(personalRepo.ID)
	org, _ := f.organization(alice, "Late Org")
	orgRepo, err := f.ids.CreateOrganizationRepository(f.ctx, alice, org.ID, "late-org-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	orgID := start(orgRepo.ID)

	// The personal space gets Pro, the organization joins an enterprise on
	// Enterprise; then both Basics are approved.
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: personalSpace(t, f.overview(aliceToken)).Subject, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	enterprise, err := f.ids.CreateEnterprise(f.ctx, alice, "Late Group", "late-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: enterpriseOf(enterprise.ID), Quantity: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.ids.LinkEnterpriseOrganization(f.ctx, alice.ID, enterprise.ID, org.ID, true); err != nil {
		t.Fatal(err)
	}
	for repo, id := range map[string]string{personalRepo.ID: personalID, orgRepo.ID: orgID} {
		f.fake.Approve(id, time.Now())
		if status, out := f.call("POST", "/api/v1/billing/confirm", aliceToken, map[string]any{"subscription_id": id}, nil); status != 200 {
			t.Fatalf("confirm %d %v", status, out)
		}
		if got := f.fake.Subscription(id).Status; got != domain.BillingCancelled {
			t.Fatalf("a covered Basic at PayPal: %s", got)
		}
		stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
		if err != nil || stored.Status != domain.BillingCancelled || stored.ActivatedAt != nil || stored.CurrentPeriodEnd != nil {
			t.Fatalf("a covered Basic stored %+v %v", stored, err)
		}
		if s := f.mustSpace(aliceToken, repositoryOf(repo)); s.Entitlement.Tier == domain.BillingTierBasic || s.CoveredBy == "" {
			t.Fatalf("the covered repository %+v", s)
		}
		if !strings.Contains(logged.String(), "operator alert: subscription "+id+" was cancelled when it activated, because a plan of the space it is in already covers the repository") {
			t.Fatalf("the operator was not told about %s: %s", id, logged.String())
		}
	}
	if used, err := f.st.BillingPromotionUsed(f.ctx, alice.ID, "", ""); err != nil || used {
		t.Fatalf("a refused Basic used the promotion: %v %v", used, err)
	}
}

// A Basic bought on a plan whose variable is later removed is still
// followed by what the server stored: its cancellation at PayPal lands, and
// the operator is told once that no variable names its plan.
func TestPGBillingFollowsASubscriptionOnAnUnknownPlan(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("unknown-plan")
	repo, err := f.ids.CreateRepository(f.ctx, alice, "unknown-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	id := f.subscribe(aliceToken, repositoryOf(repo.ID), "basic", "monthly", 0)
	plans := paypaltest.Plans()
	for _, key := range domain.BillingPlanKeys() {
		if key.Tier == domain.BillingTierBasic {
			delete(plans, key)
		}
	}
	client, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: f.fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	billing, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: plans, Promotion: domain.BillingPromotion{Until: time.Now().Add(time.Hour)}, ReturnURL: "https://cxthub.test/settings/billing"})
	if err != nil {
		t.Fatal(err)
	}
	logged := captureLog(t)
	for range 2 {
		if err := billing.UnknownPlanAlerts(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(logged.String(), "operator alert: subscription "+id+" (basic) is on a plan no PAYPAL_PLAN_* variable names"); n != 1 {
		t.Fatalf("told %d times: %s", n, logged.String())
	}
	f.fake.SetStatus(id, domain.BillingCancelled)
	if _, err := billing.Confirm(f.ctx, alice.ID, id); err != nil {
		t.Fatalf("a subscription on a plan no variable names: %v", err)
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id); err != nil || stored.Status != domain.BillingCancelled || stored.Tier != domain.BillingTierBasic {
		t.Fatalf("the cancellation did not land: %+v %v", stored, err)
	}
}

// A public repository is already free with no storage limit: billing shows
// it as public with no seats to buy, and refuses its Basic checkout (409).
// Made private, it may buy Basic again.
func TestPGBillingRefusesBasicForAPublicRepository(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("public-basic")
	repo, err := f.ids.CreateRepository(f.ctx, alice, "public-basic-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	visibility := domain.VisibilityPublic
	if _, err := f.ids.UpdateRepositorySettings(f.ctx, alice.ID, repo.ID, app.RepositoryPatch{Visibility: &visibility}); err != nil {
		t.Fatal(err)
	}
	s := f.mustSpace(aliceToken, repositoryOf(repo.ID))
	if !s.Public || s.People != 0 || s.RequiredQuantity != 0 {
		t.Fatalf("a public repository: %+v", s)
	}
	status, out := f.checkout(aliceToken, repositoryOf(repo.ID), "basic", "monthly", 0)
	if status != http.StatusConflict || !strings.Contains(errorMessage(out), "public") {
		t.Fatalf("Basic for a public repository: %d %v", status, out)
	}
	visibility = domain.VisibilityPrivate
	if _, err := f.ids.UpdateRepositorySettings(f.ctx, alice.ID, repo.ID, app.RepositoryPatch{Visibility: &visibility}); err != nil {
		t.Fatal(err)
	}
	if s := f.mustSpace(aliceToken, repositoryOf(repo.ID)); s.Public {
		t.Fatalf("a private repository: %+v", s)
	}
	if status, out := f.checkout(aliceToken, repositoryOf(repo.ID), "basic", "monthly", 0); status != http.StatusOK && status != http.StatusCreated {
		t.Fatalf("Basic for a private repository: %d %v", status, out)
	}
}
