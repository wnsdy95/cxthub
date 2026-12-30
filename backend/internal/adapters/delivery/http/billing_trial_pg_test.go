//go:build postgres

package http

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// startTrial gives a subject a trial of its plan, as a server that opened
// trials stores one, and answers its ID. An account has one trial of each plan.
func (f *billingPG) startTrial(subject domain.BillingSubject, by string, quantity int) string {
	f.t.Helper()
	tier := domain.BillingTierPro
	if subject.Kind == domain.BillingSubjectRepository {
		tier = domain.BillingTierBasic
	}
	now := time.Now().UTC()
	end := now.Add(14 * 24 * time.Hour)
	id := domain.NewID("trial-")
	if err := f.st.WithinBilling(f.ctx, func(ctx context.Context) error {
		if _, err := f.st.SaveBillingSubscription(ctx, domain.BillingSubscription{Provider: domain.BillingProviderOperator, SubscriptionID: id, Subject: subject, CreatedBy: by,
			PlanID: domain.BillingPlanTrial, Tier: tier, Interval: domain.BillingMonthly, Quantity: quantity, Status: domain.BillingActive, CurrentPeriodEnd: &end,
			ActivatedAt: &now, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		_, err := f.st.ApplyBillingPolicies(ctx, &subject, now)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// outlive moves the end of a trial, or of a paid period, into the past.
func (f *billingPG) outlive(id string) {
	f.t.Helper()
	f.exec(`UPDATE billing_subscriptions SET current_period_end=now()-interval '1 minute' WHERE subscription_id=$1`, id)
}

func (f *billingPG) row(provider, id string) domain.BillingSubscription {
	f.t.Helper()
	sub, err := f.st.GetBillingSubscription(f.ctx, provider, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return sub
}

// running fails unless a trial still runs with its end.
func (f *billingPG) running(when, id string) {
	f.t.Helper()
	if trial := f.row("operator", id); trial.Status != domain.BillingActive || !trial.Entitles(time.Now()) || trial.CurrentPeriodEnd.Before(time.Now().Add(13*24*time.Hour)) {
		f.t.Fatalf("%s the trial is %+v", when, trial)
	}
}

func (f *billingPG) pass() {
	f.t.Helper()
	if err := f.billing.Pass(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

// changedAtPayPal lists what the server asked PayPal to change about a
// subscription.
func (f *billingPG) changedAtPayPal(id string) []string {
	var out []string
	for request := range f.fake.Requests {
		if strings.HasPrefix(request, "POST ") && strings.Contains(request, id) {
			out = append(out, request)
		}
	}
	return out
}

// holds sets what a space or a repository holds.
func (f *billingPG) holds(subject domain.BillingSubject, bytes int64) {
	f.t.Helper()
	if subject.Kind == domain.BillingSubjectRepository {
		f.exec(`SELECT cxt_storage_repository_apply($1,'blob:trial',$2,'test',true)`, subject.ID, bytes)
		return
	}
	f.exec(`SELECT cxt_storage_apply($1,'blob:trial',$2,'test',true)`, subject.ID, bytes)
}

// limited fails unless a space or a repository has a storage plan, with a
// grace of seven days or with none.
func (f *billingPG) limited(when string, subject domain.BillingSubject, plan string, included int64, grace bool) {
	f.t.Helper()
	table, key := "storage_accounts", "namespace_id"
	if subject.Kind == domain.BillingSubjectRepository {
		table, key = "storage_repository_accounts", "repository_id"
	}
	var gotPlan string
	var gotIncluded, extra int64
	var until *time.Time
	if err := f.db.QueryRow(f.ctx, `SELECT coalesce(plan,''), included_bytes, grace_bytes, grace_until FROM `+table+` WHERE `+key+`=$1`, subject.ID).Scan(&gotPlan, &gotIncluded, &extra, &until); err != nil {
		f.t.Fatal(when, err)
	}
	week := until != nil && time.Until(*until) > 7*24*time.Hour-time.Hour && time.Until(*until) <= 7*24*time.Hour+time.Minute && extra == 9*included
	if gotPlan != plan || gotIncluded != included || week != grace || !grace && until != nil {
		f.t.Fatalf("%s: %s has %q %d bytes, grace %d until %v; want %q %d, a grace %t", when, subject, gotPlan, gotIncluded, extra, until, plan, included, grace)
	}
}

// trialGroup is an enterprise with an organization, both of one owner.
func (f *billingPG) trialGroup(owner domain.User) (domain.Enterprise, domain.Organization) {
	f.t.Helper()
	enterprise, err := f.ids.CreateEnterprise(f.ctx, owner, "Trying Group", "trying-"+domain.NewID("")[:10])
	if err != nil {
		f.t.Fatal(err)
	}
	org, _ := f.organization(owner, "Trying Org")
	if err := f.ids.LinkEnterpriseOrganization(f.ctx, owner.ID, enterprise.ID, org.ID, true); err != nil {
		f.t.Fatal(err)
	}
	return enterprise, org
}

func (f *billingPG) repositoryIn(owner domain.User, org domain.Organization) domain.Repository {
	f.t.Helper()
	repository, err := f.ids.CreateOrganizationRepository(f.ctx, owner, org.ID, "tried-"+domain.NewID("")[:8])
	if err != nil {
		f.t.Fatal(err)
	}
	return repository
}

func newTrialPG(t *testing.T) *billingPG {
	f := newBillingPG(t, time.Now().Add(-24*time.Hour))
	f.ids.SetRepositoryStoragePolicy(f.billing)
	return f
}

// A repository's paid Basic goes on renewing while its space tries Pro, and its
// owners still see it, with a payment that fails.
func TestPGTrialOfProLeavesAPaidBasicAlone(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	org, subject := f.organization(alex, "Trying Pro")
	repository := repositoryOf(f.repositoryIn(alex, org).ID)
	basic := f.subscribe(token, repository, "basic", "monthly", 0)
	trial := f.startTrial(subject, alex.ID, 1)
	f.pass()
	f.running("after a pass", trial)
	next := time.Now().Add(61 * 24 * time.Hour).UTC().Truncate(time.Second)
	f.fake.SetNextBilling(basic, next)
	if status, out := f.webhook(paypaltest.Event(domain.NewID("WH-"), "PAYMENT.SALE.COMPLETED", basic, true)); status != 200 {
		t.Fatalf("webhook: %d %v", status, out)
	}
	if stored := f.row("paypal", basic); stored.Status != domain.BillingActive || stored.CurrentPeriodEnd == nil || !stored.CurrentPeriodEnd.Equal(next) || len(f.changedAtPayPal(basic)) != 0 {
		t.Fatalf("the paid Basic under the trial: %+v, asked of PayPal: %v", stored, f.changedAtPayPal(basic))
	}
	if s := f.mustSpace(token, repository); s.Subscription == nil || s.Subscription.SubscriptionID != basic || s.NextBillingAt == nil || s.People != 1 || s.CoveredBy != domain.BillingTierPro {
		t.Fatalf("the repository's billing under the trial: %+v", s)
	}
	f.limited("in the trial", repository, "basic", 10*domain.GiB, false)
	for _, step := range []struct {
		status domain.BillingStatus
		event  string
	}{{domain.BillingSuspended, "BILLING.SUBSCRIPTION.SUSPENDED"}, {domain.BillingActive, "BILLING.SUBSCRIPTION.ACTIVATED"}} {
		f.fake.SetStatus(basic, step.status)
		if status, out := f.webhook(paypaltest.Event(domain.NewID("WH-"), step.event, basic, true)); status != 200 {
			t.Fatalf("webhook: %d %v", status, out)
		}
		if s := f.mustSpace(token, repository); s.Subscription == nil || s.Subscription.SubscriptionID != basic || s.Subscription.Status != step.status {
			t.Fatalf("%s under the trial: %+v", step.event, s)
		}
	}
	f.outlive(trial)
	f.pass()
	f.limited("after the trial", repository, "basic", 10*domain.GiB, false)
	if f.fake.Subscription(basic).Status != domain.BillingActive || len(f.changedAtPayPal(basic)) != 0 {
		t.Fatalf("after the trial, asked of PayPal: %v", f.changedAtPayPal(basic))
	}
}

// What is below a trial can be bought, or granted, while it runs.
func TestPGPlansAreBoughtUnderATrial(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	org, subject := f.organization(alex, "Trying Pro")
	trial := f.startTrial(subject, alex.ID, 1)
	basic := f.subscribe(token, repositoryOf(f.repositoryIn(alex, org).ID), "basic", "annual", 0)
	if stored := f.row("paypal", basic); stored.Status != domain.BillingActive || !stored.Entitles(time.Now()) || len(f.changedAtPayPal(basic)) != 0 {
		t.Fatalf("bought under a trial: %+v, asked of PayPal: %v", stored, f.changedAtPayPal(basic))
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: repositoryOf(f.repositoryIn(alex, org).ID), Actor: "test-operator"}, time.Now().UTC()); err != nil {
		t.Fatalf("a grant under a trial: %v", err)
	}
	f.running("after what is below was bought,", trial)
	// A plan that lasts still refuses what is below it.
	granted, grantedSubject := f.organization(alex, "Granted Org")
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: grantedSubject, Actor: "test-operator"}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if status, out := f.checkout(token, repositoryOf(f.repositoryIn(alex, granted).ID), "basic", "monthly", 0); status != http.StatusConflict {
		t.Fatalf("a Basic under a granted Pro: %d %v", status, out)
	}
}

// A plan can be bought during its own trial. The trial ends when PayPal's
// subscription is active, and not before: not at the checkout, and not when
// the activation is refused.
func TestPGTrialEndsWhenItsPlanIsBought(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alex, token := f.login("alex")
	_, subject := f.organization(alex, "Buying Org")
	trial := f.startTrial(subject, alex.ID, 5)
	f.holds(subject, 30*domain.GiB)
	payer := "PAYER" + strings.ToUpper(domain.NewID("")[:8])
	start := func(token string, subject domain.BillingSubject) string {
		t.Helper()
		status, out := f.checkout(token, subject, "pro", "monthly", 0)
		if status != 200 {
			t.Fatalf("checkout of %s: %d %v", subject, status, out)
		}
		return out["subscription_id"].(string)
	}
	// Both approve with one PayPal account, which has the promotion once.
	approve := func(token, id string) {
		t.Helper()
		f.fake.Approve(id, time.Now())
		f.fake.SetPayer(id, payer)
		if status, out := f.call("POST", "/api/v1/billing/confirm", token, map[string]any{"subscription_id": id}, nil); status != 200 {
			t.Fatalf("confirm %d %v", status, out)
		}
	}
	_, minaToken := f.login("mina")
	approve(minaToken, start(minaToken, personalSpace(t, f.overview(minaToken)).Subject))

	id := start(token, subject)
	// The trial did not use up the launch promotion.
	if f.fake.Subscription(id).PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true}) {
		t.Fatal("the checkout did not get the promotion")
	}
	f.pass()
	f.running("at PayPal's page", trial)
	if s := f.mustSpace(token, subject); !s.PendingApproval || !s.PromotionEligible || s.Entitlement.SubscriptionID != trial {
		t.Fatalf("billing at PayPal's page: %+v", s)
	}
	if approve(token, id); f.fake.Subscription(id).Status != domain.BillingCancelled {
		t.Fatalf("an activation to refuse is %s at PayPal", f.fake.Subscription(id).Status)
	}
	f.running("after a refused activation", trial)

	bought := f.subscribe(token, subject, "pro", "monthly", 0)
	if stored := f.row("paypal", bought); stored.Status != domain.BillingActive || !stored.Promo {
		t.Fatalf("the plan bought during the trial: %+v", stored)
	}
	if ended := f.row("operator", trial); ended.Status != domain.BillingCancelled || ended.Entitles(time.Now()) || ended.CurrentPeriodEnd.After(time.Now()) || ended.EndedAt != nil {
		t.Fatalf("the trial after the purchase: %+v", ended)
	}
	// One seat holds less than the trial's five did: seven days of grace.
	f.limited("after the purchase", subject, "pro", 10*domain.GiB, true)
	if s := f.mustSpace(token, subject); s.Entitlement.SubscriptionID != bought || s.Subscription == nil || s.Subscription.SubscriptionID != bought || s.PromotionEligible {
		t.Fatalf("billing after the purchase: %+v", s)
	}
	if status, out := f.checkout(token, subject, "pro", "monthly", 0); status != http.StatusConflict || errorCode(out) != "subscription_exists" {
		t.Fatalf("a second checkout: %d %v", status, out)
	}
	// A checkout opened before a trial still waits for its approval.
	_, waiting := f.organization(alex, "Waiting Org")
	id = start(token, waiting)
	mina, _ := f.login("mina")
	f.startTrial(waiting, mina.ID, 1)
	if s := f.mustSpace(token, waiting); !s.PendingApproval {
		t.Fatalf("a checkout opened before the trial: %+v", s)
	}
	// A payment that fails later is not hidden behind the trial, even when
	// the checkout was opened before it.
	f.exec(`UPDATE billing_subscriptions SET created_at=now()-interval '20 days' WHERE subscription_id=$1`, bought)
	f.fake.SetStatus(bought, domain.BillingSuspended)
	if status, out := f.webhook(paypaltest.Event(domain.NewID("WH-"), "BILLING.SUBSCRIPTION.SUSPENDED", bought, true)); status != 200 {
		t.Fatalf("webhook: %d %v", status, out)
	}
	if s := f.mustSpace(token, subject); s.Subscription == nil || s.Subscription.SubscriptionID != bought {
		t.Fatalf("a failed payment after the trial: %+v", s)
	}
}

// trialStore is the store of a server on which something happens as a
// purchase is stored.
type trialStore struct {
	*store.PostgresStore
	// began runs once, after the subject's trials were looked for.
	began func()
	// broken makes the policies fail.
	broken error
}

func (s *trialStore) EndBillingTrial(ctx context.Context, subject domain.BillingSubject, now time.Time) (bool, error) {
	ended, err := s.PostgresStore.EndBillingTrial(ctx, subject, now)
	if began := s.began; began != nil {
		s.began = nil
		began()
	}
	return ended, err
}

func (s *trialStore) ApplyBillingPolicies(ctx context.Context, subject *domain.BillingSubject, now time.Time) (int, error) {
	if s.broken != nil {
		return 0, s.broken
	}
	return s.PostgresStore.ApplyBillingPolicies(ctx, subject, now)
}

// The trial ends in the transaction that stores the purchase, and a trial
// that begins at that very moment gives way to it: PayPal is never told to
// cancel what somebody just paid for.
func TestPGPurchaseAndTrialAtTheSameMoment(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	st := &trialStore{PostgresStore: f.st}
	client, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: f.fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	billing, err := app.NewBillingService(client, st, app.BillingConfig{Plans: paypaltest.Plans(), ReturnURL: "https://cxthub.test/settings/billing", EnterpriseGrace: app.DefaultEnterpriseGrace})
	if err != nil {
		t.Fatal(err)
	}
	approved := func(subject domain.BillingSubject) string {
		t.Helper()
		status, out := f.checkout(token, subject, "pro", "monthly", 0)
		if status != 200 {
			t.Fatalf("checkout %d %v", status, out)
		}
		id := out["subscription_id"].(string)
		f.fake.Approve(id, time.Now())
		return id
	}

	_, first := f.organization(alex, "Unlucky Org")
	trial := f.startTrial(first, alex.ID, 1)
	bought := approved(first)
	st.broken = errors.New("the database went away")
	if _, err := billing.Confirm(f.ctx, alex.ID, bought); !errors.Is(err, st.broken) {
		t.Fatalf("a purchase that could not be stored: %v", err)
	}
	f.running("after a purchase that could not be stored", trial)
	if stored := f.row("paypal", bought); stored.Status == domain.BillingActive {
		t.Fatalf("the purchase that could not be stored: %+v", stored)
	}
	st.broken = nil

	_, second := f.organization(alex, "Racing Org")
	bought = approved(second)
	mina, _ := f.login("mina")
	st.began = func() { trial = f.startTrial(second, mina.ID, 1) }
	if _, err := billing.Confirm(f.ctx, alex.ID, bought); err != nil {
		t.Fatal(err)
	}
	if stored := f.row("paypal", bought); stored.Status != domain.BillingActive || !stored.Entitles(time.Now()) || len(f.changedAtPayPal(bought)) != 0 {
		t.Fatalf("the purchase beside a trial that began: %+v, asked of PayPal: %v", stored, f.changedAtPayPal(bought))
	}
	if ended := f.row("operator", trial); ended.Status != domain.BillingCancelled || ended.Entitles(time.Now()) {
		t.Fatalf("the trial that began beside a purchase: %+v", ended)
	}
}

// An enterprise that buys Enterprise ends the trials of Pro of its
// organizations: there is nothing to try any more, and nothing to refund.
func TestPGPaidEnterpriseEndsATrialOfPro(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	enterprise, org := f.trialGroup(alex)
	subject := namespaceOf(org.NamespaceID)
	trial := f.startTrial(subject, alex.ID, 1)
	f.subscribe(token, enterpriseOf(enterprise.ID), "enterprise", "monthly", 0)
	if ended := f.row("operator", trial); ended.Status != domain.BillingCancelled || ended.Entitles(time.Now()) {
		t.Fatalf("the trial under a paid Enterprise: %+v", ended)
	}
	if s := f.mustSpace(token, subject); s.CoverageRefund != nil || s.Entitlement.Tier != domain.BillingTierEnterprise || s.Subscription != nil {
		t.Fatalf("the organization's billing: %+v", s)
	}
	f.limited("under the paid Enterprise", subject, "", 0, false)
}

// At the end of a trial, each plan's repositories and spaces go on for seven
// days above their limit, which a paid plan that ends does not give a
// repository on Basic.
func TestPGTrialEndsWithSevenDaysOfGrace(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	private := func() domain.BillingSubject {
		t.Helper()
		repository, err := f.ids.CreateRepository(f.ctx, alex, "own-"+domain.NewID("")[:8])
		if err != nil {
			t.Fatal(err)
		}
		return repositoryOf(repository.ID)
	}
	tried, paid := private(), private()
	basicTrial := f.startTrial(tried, alex.ID, 1)
	basic := f.subscribe(token, paid, "basic", "monthly", 0)
	if status, out := f.call("POST", "/api/v1/billing/cancel", token, map[string]any{"subject": paid}, nil); status != 200 {
		t.Fatalf("cancel: %d %v", status, out)
	}
	f.limited("in the trial", tried, "basic", 10*domain.GiB, false)

	proOrg, proSubject := f.organization(alex, "Trying Pro")
	inPro := repositoryOf(f.repositoryIn(alex, proOrg).ID)
	proTrial := f.startTrial(proSubject, alex.ID, 2)
	f.limited("in the trial", proSubject, "pro", 20*domain.GiB, false)

	for _, subject := range []domain.BillingSubject{tried, paid, inPro, proSubject} {
		f.holds(subject, 3*domain.GiB)
	}
	for _, id := range []string{basicTrial, basic, proTrial} {
		f.outlive(id)
	}
	f.pass()
	f.limited("after its trial", tried, "free", domain.GiB, true)
	f.limited("after a paid Basic", paid, "free", domain.GiB, false)
	f.limited("after the trial of its space", inPro, "free", domain.GiB, true)
	f.limited("after its trial", proSubject, "", 0, false)
	for _, id := range []string{basicTrial, proTrial} {
		if ended := f.row("operator", id); ended.Status != domain.BillingExpired || ended.CurrentPeriodEnd == nil || time.Since(*ended.CurrentPeriodEnd) < time.Minute {
			t.Fatalf("a trial past its end: %+v", ended)
		}
	}
	// A trial that is over is no plan to show, and does not come back.
	if s := f.mustSpace(token, tried); s.Entitlement.Tier != domain.BillingTierFree || s.Subscription != nil || s.Storage.GraceUntil == nil {
		t.Fatalf("billing after the trial: %+v", s)
	}
	f.pass()
	f.limited("a pass later", tried, "free", domain.GiB, true)
}

// However a trial closes, the grace is the same: the operator ends it, or
// something else puts the storage policy before the next pass.
func TestPGTrialClosedEarlyHasTheSameGrace(t *testing.T) {
	f := newTrialPG(t)
	alex, _ := f.login("alex")
	org, _ := f.organization(alex, "Trying Basic")
	revoked, met := repositoryOf(f.repositoryIn(alex, org).ID), repositoryOf(f.repositoryIn(alex, org).ID)
	mina, _ := f.login("mina")
	revokedTrial, metTrial := f.startTrial(revoked, alex.ID, 1), f.startTrial(met, mina.ID, 1)
	f.holds(revoked, 3*domain.GiB)
	f.holds(met, 3*domain.GiB)
	ended, err := app.RevokeBillingGrant(f.ctx, f.st, revokedTrial, time.Now().UTC())
	if err != nil || ended.Status != domain.BillingCancelled || ended.Entitles(time.Now()) {
		t.Fatalf("a trial the operator ended: %+v %v", ended, err)
	}
	f.limited("after the operator ended the trial", revoked, "free", domain.GiB, true)
	if _, err := app.RevokeBillingGrant(f.ctx, f.st, revokedTrial, time.Now().UTC()); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("ending it again: %v", err)
	}

	f.outlive(metTrial)
	if err := f.billing.PutRepositoryStoragePolicy(f.ctx, met.ID); err != nil {
		t.Fatal(err)
	}
	f.limited("before the next pass", met, "free", domain.GiB, true)
	if closed := f.row("operator", metTrial); closed.Status != domain.BillingExpired {
		t.Fatalf("the trial another write met: %+v", closed)
	}
}

// A trial's seats follow the people upwards only, and never bring back a trial
// that ended. A trial never leaves a space with less storage than its own
// repositories give it.
func TestPGTrialOnlyRises(t *testing.T) {
	f := newTrialPG(t)
	alex, _ := f.login("alex")
	mina, _ := f.login("mina")
	org, subject := f.organization(alex, "Growing Org")
	basic := f.startTrial(repositoryOf(f.repositoryIn(alex, org).ID), alex.ID, 1)
	f.startTrial(repositoryOf(f.repositoryIn(alex, org).ID), mina.ID, 1)
	f.repositoryIn(alex, org)
	open := f.repositoryIn(alex, org)
	f.exec(`UPDATE repositories SET visibility='public' WHERE id=$1`, open.ID)
	trial := f.startTrial(subject, alex.ID, 1)
	// 10 + 10 + 1 GiB, and nothing for the public one.
	f.limited("with one seat", subject, "pro", 30*domain.GiB, false)
	// A Basic that ends meanwhile does not take storage away.
	f.outlive(basic)
	f.pass()
	f.limited("after a Basic ended", subject, "pro", 30*domain.GiB, false)

	f.addWriters(alex, org, 4)
	f.pass()
	if got := f.row("operator", trial).Quantity; got != 5 {
		t.Fatalf("%d seats for five people", got)
	}
	f.limited("with five people", subject, "pro", 50*domain.GiB, false)
	policy, err := f.ids.GetOrganizationPolicy(f.ctx, alex.ID, org.ID)
	if err != nil {
		t.Fatal(err)
	}
	policy.DefaultRepositoryRole = domain.RoleViewer
	if _, err := f.ids.UpdateOrganizationPolicy(f.ctx, alex.ID, policy); err != nil {
		t.Fatal(err)
	}
	if people, err := f.st.BillingPeople(f.ctx, subject); err != nil || people != 1 {
		t.Fatalf("%d people once four only read: %v", people, err)
	}
	f.pass()
	if got := f.row("operator", trial).Quantity; got != 5 {
		t.Fatalf("%d seats once four only read", got)
	}
	f.limited("once four only read", subject, "pro", 50*domain.GiB, false)

	if _, err := app.RevokeBillingGrant(f.ctx, f.st, trial, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := f.st.RaiseBillingTrial(f.ctx, trial, 9, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if ended := f.row("operator", trial); ended.Status != domain.BillingCancelled || ended.Quantity != 5 || ended.Entitles(time.Now()) {
		t.Fatalf("a trial raised after its end: %+v", ended)
	}
}

// upload gives a repository one more document of a size, as a push does: the
// store counts it, and refuses it past a limit.
func (f *billingPG) upload(repository string, bytes int64) error {
	f.t.Helper()
	checkout, blob := domain.HashContent([]byte("checkout of "+repository)), domain.HashContent([]byte(domain.NewID("blob-")))
	if _, err := f.st.PutRepo(f.ctx, domain.Repo{ID: checkout, RepositoryID: repository, RemoteURL: "https://example.test/" + repository, DefaultBranch: "main"}); err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO blobs(hash,bytes) VALUES($1,'x')`, string(blob))
	// A body in the bucket counts with the size it has there.
	f.exec(`INSERT INTO blob_remote_bodies(hash,layout,stored_bytes,stored_sha256) VALUES($1,'v1/chunk',$2,decode(repeat('00',32),'hex'))`, string(blob), bytes)
	_, err := f.db.Exec(f.ctx, `INSERT INTO repo_blobs(repo_id,kind,hash) VALUES($1,'memory',$2)`, string(checkout), string(blob))
	return err
}

func (f *billingPG) visible(owner domain.User, repository string, visibility domain.Visibility) {
	f.t.Helper()
	if _, err := f.ids.UpdateRepositorySettings(f.ctx, owner.ID, repository, app.RepositoryPatch{Visibility: &visibility}); err != nil {
		f.t.Fatal(err)
	}
}

// large makes a repository that holds more than Free, as one that was public
// may, and answers it public or private.
func (f *billingPG) large(owner domain.User, repository domain.Repository, bytes int64, visibility domain.Visibility) domain.Repository {
	f.t.Helper()
	f.visible(owner, repository.ID, domain.VisibilityPublic)
	if err := f.upload(repository.ID, bytes); err != nil {
		f.t.Fatal(err)
	}
	if visibility != domain.VisibilityPublic {
		f.visible(owner, repository.ID, visibility)
	}
	return repository
}

// deleted deletes a repository, runs what happens meanwhile, and restores it.
func (f *billingPG) deleted(owner domain.User, token string, repository domain.Repository, meanwhile func()) {
	f.t.Helper()
	if status, out := f.deleteSpace("/api/v1/repositories/"+repository.ID, token, f.repositoryName(repository)); status != http.StatusNoContent {
		f.t.Fatalf("deletion: %d %v", status, out)
	}
	meanwhile()
	views, err := f.ids.ListDeletions(f.ctx, owner.ID)
	if err != nil || len(views) != 1 {
		f.t.Fatalf("the deletions: %+v %v", views, err)
	}
	if _, err := f.ids.RestoreDeletion(f.ctx, owner.ID, views[0].ID, nil, nil); err != nil {
		f.t.Fatal("restore: ", err)
	}
}

func (f *billingPG) repositoryName(repository domain.Repository) string {
	f.t.Helper()
	var name string
	if err := f.db.QueryRow(f.ctx, `SELECT n.slug||'/'||w.slug FROM repositories w JOIN namespaces n ON n.id=w.owner_namespace_id WHERE w.id=$1`, repository.ID).Scan(&name); err != nil {
		f.t.Fatal(err)
	}
	return name
}

// A trial does not stop the uploads of a space that holds more than the plans
// of its repositories: it makes room for that when it starts, and for what a
// repository holds that comes to the space during the trial, once.
func TestPGTrialMakesRoomForWhatASpaceHolds(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	org, subject := f.organization(alex, "Holding Org")
	tried := f.repositoryIn(alex, org).ID
	f.startTrial(repositoryOf(tried), alex.ID, 1)
	if err := f.upload(tried, 5*domain.GiB); err != nil {
		t.Fatal(err)
	}
	large := f.large(alex, f.repositoryIn(alex, org), 30*domain.GiB, domain.VisibilityPrivate)
	open := f.large(alex, f.repositoryIn(alex, org), 20*domain.GiB, domain.VisibilityPublic)
	away := f.large(alex, f.repositoryIn(alex, org), 12*domain.GiB, domain.VisibilityPrivate)
	own, err := f.ids.CreateRepository(f.ctx, alex, "own-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	f.large(alex, own, 15*domain.GiB, domain.VisibilityPrivate)

	var trial string
	f.deleted(alex, token, away, func() {
		trial = f.startTrial(subject, alex.ID, 1)
		// 10 for the one that tries Basic, and the 30 the large one holds.
		f.limited("at its start", subject, "pro", 40*domain.GiB, false)
		if err := f.upload(tried, 5*domain.GiB); err != nil {
			t.Fatalf("an upload to the repository that tries Basic: %v", err)
		}
	})
	f.limited("with a restored repository", subject, "pro", 60*domain.GiB, false)
	if err := f.upload(tried, 7*domain.GiB); err != nil {
		t.Fatalf("an upload after the restore: %v", err)
	}
	// What is uploaded during the trial raises nothing, nor does a new
	// repository with room for it.
	f.repositoryIn(alex, org)
	f.repositoryIn(alex, org)
	f.pass()
	f.limited("a pass later", subject, "pro", 60*domain.GiB, false)
	if err := f.upload(large.ID, 2*domain.GiB); err == nil || !strings.Contains(err.Error(), "CXT01") {
		t.Fatalf("an upload past the trial's storage: %v", err)
	}

	// 17 + 30 + 12 + 20, and 1 for each of the empty ones.
	f.visible(alex, open.ID, domain.VisibilityPrivate)
	f.limited("with one made private", subject, "pro", 90*domain.GiB, false)
	request, err := f.ids.RequestRepositoryTransfer(f.ctx, alex.ID, own.ID, own.OwnerNamespaceID, own.Slug, org.Slug)
	if err != nil {
		t.Fatal(err)
	}
	// Whoever answers is not told that it does not fit.
	if transfers, err := f.ids.ListRepositoryTransfers(f.ctx, alex.ID); err != nil || len(transfers.Incoming) != 1 || transfers.Incoming[0].DestinationLimitBytes == nil || *transfers.Incoming[0].DestinationLimitBytes != 0 {
		t.Fatalf("the transfers: %+v %v", transfers, err)
	}
	if _, err := f.ids.AcceptRepositoryTransfer(f.ctx, alex.ID, request.ID); err != nil {
		t.Fatalf("a transfer into a space under a trial: %v", err)
	}
	f.limited("with one moved in", subject, "pro", 100*domain.GiB, false)
	if err := f.upload(tried, domain.GiB); err != nil {
		t.Fatalf("an upload with all of them: %v", err)
	}
	f.outlive(trial)
	f.pass()
	f.limited("after the trial", subject, "", 0, false)
	f.limited("after the trial", repositoryOf(large.ID), "free", domain.GiB, true)
}

// full fails unless a repository refuses an upload for its storage limit.
func (f *billingPG) full(when, repository string, bytes int64) {
	f.t.Helper()
	if err := f.upload(repository, bytes); err == nil || !strings.Contains(err.Error(), "CXT01") {
		f.t.Fatalf("%s: an upload of %d bytes: %v", when, bytes, err)
	}
}

// A Basic somebody pays for has its 10 GiB all through a trial of Pro that
// another person started: no other repository can use them up. So nothing is
// shared in such a space, and each private repository has 10 GiB of its own,
// one that comes later too.
func TestPGTrialLeavesAPaidBasicItsStorage(t *testing.T) {
	f := newTrialPG(t)
	alex, _ := f.login("alex")
	mina, minaToken := f.login("mina")
	org, subject := f.organization(alex, "Sharing Org")
	paid, beside := f.repositoryIn(alex, org).ID, f.repositoryIn(alex, org).ID
	if err := f.st.AddMember(f.ctx, domain.Membership{RepositoryID: paid, UserID: mina.ID, Role: domain.RoleOwner, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	basic := f.subscribe(minaToken, repositoryOf(paid), "basic", "annual", 0)
	if err := f.upload(paid, 2*domain.GiB); err != nil {
		t.Fatal(err)
	}
	f.large(alex, f.repositoryIn(alex, org), 30*domain.GiB, domain.VisibilityPrivate)
	f.full("without the trial", beside, 3*domain.GiB/2)

	trial := f.startTrial(subject, alex.ID, 1)
	f.full("more than its own", beside, 17*domain.GiB)
	if err := f.upload(beside, 9*domain.GiB); err != nil {
		t.Fatalf("an upload beside the paid one: %v", err)
	}
	later := f.repositoryIn(alex, org).ID
	if err := f.upload(later, 9*domain.GiB); err != nil {
		t.Fatalf("an upload to a repository made during the trial: %v", err)
	}
	f.pass()
	for _, repository := range []string{paid, beside, later} {
		f.limited("in the trial", repositoryOf(repository), "basic", 10*domain.GiB, false)
	}
	f.limited("in the trial", subject, "", 0, false)
	if err := f.upload(paid, 8*domain.GiB); err != nil {
		t.Fatalf("an upload to the paid one, up to its 10 GiB: %v", err)
	}
	f.full("past Basic", paid, domain.GiB)

	f.outlive(trial)
	f.pass()
	f.limited("after the trial", repositoryOf(paid), "basic", 10*domain.GiB, false)
	for _, repository := range []string{beside, later} {
		f.limited("after the trial", repositoryOf(repository), "free", domain.GiB, true)
	}
	if stored := f.row("paypal", basic); stored.Status != domain.BillingActive || len(f.changedAtPayPal(basic)) != 0 {
		t.Fatalf("the paid Basic: %+v, asked of PayPal: %v", stored, f.changedAtPayPal(basic))
	}
}

// A Basic that is bought during the trial of its space has its 10 GiB at once,
// also where the others used up what they shared. What was over the limit of
// Free only because of the trial has the seven days, whether the trial ends or
// a repository leaves its space.
func TestPGBasicBoughtUnderATrialHasItsStorage(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	org, subject := f.organization(alex, "Sharing Org")
	first, second, beside, moving := f.repositoryIn(alex, org), f.repositoryIn(alex, org), f.repositoryIn(alex, org), f.repositoryIn(alex, org)
	trial := f.startTrial(subject, alex.ID, 1)
	if err := f.upload(beside.ID, 9*domain.GiB); err != nil {
		t.Fatal(err)
	}
	f.full("of a limit the others used up", first.ID, 2*domain.GiB)
	ends := func(basic string, repository domain.Repository) {
		t.Helper()
		if status, out := f.call("POST", "/api/v1/billing/cancel", token, map[string]any{"subject": repositoryOf(repository.ID)}, nil); status != 200 {
			t.Fatalf("cancel: %d %v", status, out)
		}
		f.outlive(basic)
		f.pass()
	}
	firstBasic := f.subscribe(token, repositoryOf(first.ID), "basic", "monthly", 0)
	f.limited("once a Basic is bought", subject, "", 0, false)
	if err := f.upload(first.ID, 10*domain.GiB); err != nil {
		t.Fatalf("an upload to what was bought: %v", err)
	}

	if err := f.upload(moving.ID, 3*domain.GiB); err != nil {
		t.Fatal(err)
	}
	request, err := f.ids.RequestRepositoryTransfer(f.ctx, alex.ID, moving.ID, moving.OwnerNamespaceID, moving.Slug, alex.Username)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.AcceptRepositoryTransfer(f.ctx, alex.ID, request.ID); err != nil {
		t.Fatal(err)
	}
	f.limited("once it left the trial", repositoryOf(moving.ID), "free", domain.GiB, true)

	// Without a Basic among them they share again, with room for what they hold.
	ends(firstBasic, first)
	f.limited("once the Basic ended", subject, "pro", 20*domain.GiB, false)
	f.limited("once its Basic ended", repositoryOf(first.ID), "", 0, false)
	f.running("after it", trial)

	f.subscribe(token, repositoryOf(second.ID), "basic", "monthly", 0)
	f.limited("beside another Basic", repositoryOf(first.ID), "basic", 10*domain.GiB, false)
	f.outlive(trial)
	f.pass()
	f.limited("after the trial", repositoryOf(second.ID), "basic", 10*domain.GiB, false)
	for _, repository := range []domain.Repository{first, beside} {
		f.limited("after the trial", repositoryOf(repository.ID), "free", domain.GiB, true)
	}
}

// A billing pass that read the plans before a trial's limit was replaced does
// not put that limit back: the paid one would then come without its grace.
func TestPGPassBesideATrialThatCloses(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	// beside commits something while a pass waits between its read and what it
	// writes on a space.
	beside := func(space domain.BillingSubject, commit func()) {
		t.Helper()
		var first string
		for f.db.QueryRow(f.ctx, `SELECT namespace_id FROM storage_accounts WHERE namespace_id<$1 ORDER BY 1 LIMIT 1`, space.ID).Scan(&first) != nil {
			f.organization(alex, "Earlier Org")
			f.pass()
		}
		held, err := f.db.Begin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Rollback(f.ctx)
		if _, err := held.Exec(f.ctx, `SELECT 1 FROM storage_accounts WHERE namespace_id=$1 FOR UPDATE`, first); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := f.st.ApplyBillingPolicies(f.ctx, nil, time.Now().UTC())
			done <- err
		}()
		for waiting := false; !waiting; time.Sleep(5 * time.Millisecond) {
			if err := f.db.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock')`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				t.Fatalf("the pass did not wait: %v", err)
			default:
			}
		}
		commit()
		if err := held.Rollback(f.ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}

	_, buying := f.organization(alex, "Buying Org")
	f.startTrial(buying, alex.ID, 5)
	f.holds(buying, 30*domain.GiB)
	beside(buying, func() {
		f.subscribe(token, buying, "pro", "monthly", 0)
		f.limited("after the purchase", buying, "pro", 10*domain.GiB, true)
	})
	f.limited("after a pass that began before it", buying, "pro", 10*domain.GiB, true)
	f.pass()
	f.limited("a pass later", buying, "pro", 10*domain.GiB, true)
}

// An upload locks its space, then its repository. The end of a repository's
// trial, which changes the space's trial too, waits for it in that order.
func TestPGTrialEndsBesideAnUpload(t *testing.T) {
	f := newTrialPG(t)
	alex, _ := f.login("alex")
	org, space := f.organization(alex, "Uploading Org")
	repository := f.repositoryIn(alex, org).ID
	f.startTrial(space, alex.ID, 1)
	trial := f.startTrial(repositoryOf(repository), alex.ID, 1)
	f.pass()
	upload, err := f.db.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer upload.Rollback(f.ctx)
	if _, err := upload.Exec(f.ctx, `SELECT 1 FROM storage_accounts WHERE namespace_id=$1 FOR UPDATE`, space.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := app.RevokeBillingGrant(f.ctx, f.st, trial, time.Now().UTC())
		done <- err
	}()
	for waiting := false; !waiting; time.Sleep(5 * time.Millisecond) {
		if err := f.db.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("the end did not wait: %v", err)
		default:
		}
	}
	_, locked := upload.Exec(f.ctx, `SELECT 1 FROM storage_repository_accounts WHERE repository_id=$1 FOR UPDATE`, repository)
	if err := upload.Rollback(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || locked != nil {
		t.Fatalf("the end of the trial: %v; the upload: %v", err, locked)
	}
}

// A repository whose trial of Basic is over when it comes back has the seven
// days too, once.
func TestPGRestoredAfterItsTrialHasTheSameGrace(t *testing.T) {
	f := newTrialPG(t)
	ends := func(trial string) {
		f.outlive(trial)
		f.exec(`UPDATE billing_pauses SET period_end=now()-interval '1 minute', next_attempt=now()-interval '1 minute' WHERE subscription_id=$1`, trial)
	}
	for when, c := range map[string]struct{ before, meanwhile func(trial string) }{
		"with passes since": {meanwhile: func(trial string) {
			f.pass()
			ends(trial)
			if err := f.billing.ProcessPauses(f.ctx); err != nil {
				t.Fatal(err)
			}
			f.pass()
		}},
		"without a pass since":       {meanwhile: ends},
		"over before it was deleted": {before: f.outlive},
	} {
		alex, token := f.login("alex")
		repository, err := f.ids.CreateRepository(f.ctx, alex, "tried-"+domain.NewID("")[:8])
		if err != nil {
			t.Fatal(err)
		}
		subject := repositoryOf(repository.ID)
		trial := f.startTrial(subject, alex.ID, 1)
		if err := f.upload(repository.ID, 3*domain.GiB); err != nil {
			t.Fatal(err)
		}
		if c.before != nil {
			c.before(trial)
		}
		f.deleted(alex, token, repository, func() {
			if c.meanwhile != nil {
				c.meanwhile(trial)
			}
		})
		f.limited(when, subject, "free", domain.GiB, true)
		if ended := f.row("operator", trial); ended.Status != domain.BillingExpired || ended.EndedAt != nil || ended.Entitles(time.Now()) {
			t.Fatalf("%s: the trial is %+v", when, ended)
		}
		// Deleted and restored again, it has no other grace.
		f.exec(`UPDATE storage_repository_accounts SET grace_until=now()-interval '1 minute' WHERE repository_id=$1`, repository.ID)
		f.deleted(alex, token, repository, f.pass)
		if err := f.upload(repository.ID, domain.GiB); err == nil || !strings.Contains(err.Error(), "CXT01") {
			t.Fatalf("%s: an upload once the grace is over: %v", when, err)
		}
	}
}

// So do the repositories of an organization whose trial of Pro is over then.
func TestPGRestoredOrganizationAfterItsTrialHasTheSameGrace(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	org, subject := f.organization(alex, "Restored Org")
	repository := f.repositoryIn(alex, org).ID
	trial := f.startTrial(subject, alex.ID, 1)
	if err := f.upload(repository, 3*domain.GiB); err != nil {
		t.Fatal(err)
	}
	if status, out := f.deleteSpace("/api/v1/organizations/"+org.ID, token, org.Slug); status != http.StatusNoContent {
		t.Fatalf("deletion: %d %v", status, out)
	}
	f.outlive(trial)
	f.exec(`UPDATE billing_pauses SET period_end=now()-interval '1 minute' WHERE subscription_id=$1`, trial)
	f.pass()
	f.exec(`UPDATE storage_repository_accounts SET grace_until=now()-interval '1 minute' WHERE repository_id=$1`, repository)
	views, err := f.ids.ListDeletions(f.ctx, alex.ID)
	if err != nil || len(views) != 1 {
		t.Fatalf("the deletions: %+v %v", views, err)
	}
	if _, err := f.ids.RestoreDeletion(f.ctx, alex.ID, views[0].ID, nil, nil); err != nil {
		t.Fatal("restore: ", err)
	}
	f.limited("after the restore", repositoryOf(repository), "free", domain.GiB, true)
}

// The operator is told that a trial runs, and how to end it, before a grant.
// One past its end is not in the way.
func TestPGOperatorPlansAndATrial(t *testing.T) {
	f := newTrialPG(t)
	alex, _ := f.login("alex")
	_, subject := f.organization(alex, "Trying Pro")
	grant := app.BillingGrant{Subject: subject, Actor: "operator-a"}
	trial := f.startTrial(subject, alex.ID, 1)
	if _, err := app.GrantBilling(f.ctx, f.st, grant, time.Now().UTC()); !errors.Is(err, domain.ErrSubscriptionExists) || !strings.Contains(err.Error(), "billing-grant --revoke "+trial) {
		t.Fatalf("a grant during a trial: %v", err)
	}
	f.running("after it was refused", trial)
	f.outlive(trial)
	if _, err := app.GrantBilling(f.ctx, f.st, grant, time.Now().UTC()); err != nil {
		t.Fatalf("a grant after a trial: %v", err)
	}
	if ended := f.row("operator", trial); ended.Status != domain.BillingExpired {
		t.Fatalf("the trial before the grant: %+v", ended)
	}
}
