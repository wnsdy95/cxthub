//go:build postgres

package http

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// trialsOpen makes the server one that opened trials at a time and sells the
// tiers of plans.
func (f *billingPG) trialsOpen(st outbound.BillingStore, from time.Time, plans map[domain.BillingPlanKey]string) {
	f.t.Helper()
	client, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: f.fake.URL})
	if err != nil {
		f.t.Fatal(err)
	}
	billing, err := app.NewBillingService(client, st, app.BillingConfig{Plans: plans, ReturnURL: "https://cxthub.test/settings/billing", EnterpriseGrace: app.DefaultEnterpriseGrace, TrialsFrom: from})
	if err != nil {
		f.t.Fatal(err)
	}
	if mismatched, err := billing.VerifyPlans(f.ctx); err != nil || len(mismatched) != 0 {
		f.t.Fatalf("plans: %v %v", mismatched, err)
	}
	f.ids.SetEnterpriseSettingsPolicy(billing)
	f.ids.SetSpaceDeletionBilling(billing)
	f.ids.SetRepositoryStoragePolicy(billing)
	f.billing = billing
	f.allowed()
}

// allowed makes the same server without the tries of the last minute.
func (f *billingPG) allowed() {
	server := NewServer(app.NewService(f.st, f.st, f.st), f.ids)
	server.SetBilling(f.billing)
	f.handler = server.Handler()
	f.exec(`DELETE FROM request_allowances`)
}

// newOpenTrialPG is a server whose trials are open, with a post box.
func newOpenTrialPG(t *testing.T) (*billingPG, *pauseFlow) {
	t.Helper()
	f := newTrialPG(t)
	f.trialsOpen(f.st, time.Now().Add(-time.Hour), paypaltest.Plans())
	post := &pauseFlow{billingPG: f, mail: &pauseMail{}}
	if err := f.ids.ConfigureInvitationEmail(post.mail, "CXTHub <noreply@example.test>", "https://example.test"); err != nil {
		t.Fatal(err)
	}
	f.exec(`DELETE FROM notice_emails`)
	// Nobody is told about the trials of an earlier test.
	f.exec(`UPDATE billing_subscriptions SET status='EXPIRED', current_period_end=least(current_period_end, now()) WHERE provider='operator' AND plan_id='trial' AND status='ACTIVE'`)
	return f, post
}

const (
	trialName  = "Alexandra Answered"
	trialOther = "keeping meeting notes"
)

func trialAnswers() map[string]any {
	return map[string]any{"name": " " + trialName + " ", "job_level": "lead", "role": "platform", "company_size": "s11_50", "purposes": []string{"review", "other"}, "purpose_other": trialOther}
}

// tryAnswering starts a trial of a tier with other answers and, unless
// marketing is nil, a word on advertising.
func (f *billingPG) tryAnswering(token string, subject domain.BillingSubject, tier domain.BillingTier, answers map[string]any, marketing any) (int, map[string]any) {
	f.t.Helper()
	body := map[string]any{"subject": subject, "tier": tier, "answers": answers}
	if marketing != nil {
		body["marketing"] = marketing
	}
	return f.call("POST", "/api/v1/billing/trial", token, body, nil)
}

func (f *billingPG) try(token string, subject domain.BillingSubject, tier domain.BillingTier) (int, map[string]any) {
	f.t.Helper()
	return f.tryAnswering(token, subject, tier, trialAnswers(), nil)
}

// tried starts a trial over HTTP and answers its ID.
func (f *billingPG) tried(token string, subject domain.BillingSubject, tier domain.BillingTier) string {
	f.t.Helper()
	if status, out := f.try(token, subject, tier); status != http.StatusOK {
		f.t.Fatalf("a trial of %s: %d %v", tier, status, out)
	}
	return f.mustSpace(token, subject).Entitlement.SubscriptionID
}

func (f *billingPG) refused(when, token string, subject domain.BillingSubject, tier domain.BillingTier, status int, code string) {
	f.t.Helper()
	before := f.trialRows(subject)
	got, out := f.try(token, subject, tier)
	if got != status || errorCode(out) != code {
		f.t.Fatalf("%s: %d %v, want %d %s", when, got, out, status, code)
	}
	if after := f.trialRows(subject); after != before {
		f.t.Fatalf("%s: %d trials stored, before %d", when, after, before)
	}
}

func (f *billingPG) trialRows(subject domain.BillingSubject) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(f.ctx, `SELECT count(*) FROM billing_subscriptions WHERE provider='operator' AND plan_id='trial' AND subject_kind=$1 AND subject_id=$2`, string(subject.Kind), subject.ID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *billingPG) offered(when, token string, subject domain.BillingSubject, state domain.BillingTrialState) *time.Time {
	f.t.Helper()
	s := f.mustSpace(token, subject)
	if state == "" {
		if s.Trial != nil {
			f.t.Fatalf("%s: the trial is %+v, want none", when, s.Trial)
		}
		return nil
	}
	if s.Trial == nil || s.Trial.State != state || (s.Trial.EndsAt != nil) != (state == domain.BillingTrialRunning || state == domain.BillingTrialEnded) {
		f.t.Fatalf("%s: the trial is %+v, want %s", when, s.Trial, state)
	}
	return s.Trial.EndsAt
}

// Each plan is tried by those who may buy it, and by nobody else. What it
// gives is there at once, PayPal is asked for nothing, and the overview says
// what runs, until when, and what the account answered.
func TestPGTrialStartsForWhoMayBuyThePlan(t *testing.T) {
	f, _ := newOpenTrialPG(t)
	alex, token := f.login("alex")
	mina, minaToken := f.login("mina")
	enterprise, org := f.trialGroup(alex)
	if err := f.ids.UpdateOrganizationMember(f.ctx, alex.ID, org.ID, mina.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	inside := repositoryOf(f.repositoryIn(alex, org).ID)
	own, err := f.ids.CreateRepository(f.ctx, alex, "own-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	personal := personalSpace(t, f.overview(minaToken)).Subject

	_, catalog := f.call("GET", "/api/v1/billing/plans", "", nil, nil)
	days := map[any]any{}
	for _, plan := range catalog["plans"].([]any) {
		plan := plan.(map[string]any)
		days[plan["terms"].(map[string]any)["tier"]] = plan["trial_days"]
	}
	if want := map[any]any{"free": nil, "basic": 14.0, "pro": 14.0, "enterprise": nil}; !maps.Equal(days, want) {
		t.Fatalf("the days in the catalog: %v, want %v", days, want)
	}

	calls := len(slices.Collect(maps.Keys(f.fake.Requests)))
	for _, c := range []struct {
		name            string
		subject         domain.BillingSubject
		tier            domain.BillingTier
		length          time.Duration
		owner, somebody string
	}{
		{"a repository", repositoryOf(own.ID), "basic", 14 * 24 * time.Hour, token, minaToken},
		{"a personal space", personal, "pro", 14 * 24 * time.Hour, minaToken, token},
		{"an organization", namespaceOf(org.NamespaceID), "pro", 14 * 24 * time.Hour, token, minaToken},
	} {
		f.refused(c.name+", by somebody else", c.somebody, c.subject, c.tier, http.StatusForbidden, "forbidden")
		f.refused(c.name+", by nobody", "", c.subject, c.tier, http.StatusUnauthorized, "unauthenticated")
		if ends := f.offered(c.name+" before", c.owner, c.subject, domain.BillingTrialOffered); ends != nil {
			t.Fatal("an offer with an end")
		}
		began := time.Now()
		status, out := f.try(c.owner, c.subject, c.tier)
		if status != http.StatusOK || out["spaces"] == nil {
			t.Fatalf("%s: %d %v", c.name, status, out)
		}
		ends := f.offered(c.name+" after", c.owner, c.subject, domain.BillingTrialRunning)
		if ends.Before(began.Add(c.length-time.Second)) || ends.After(time.Now().Add(c.length+time.Second)) {
			t.Fatalf("%s ends %s", c.name, ends)
		}
		s := f.mustSpace(c.owner, c.subject)
		if s.Entitlement.Tier != c.tier || s.Subscription == nil || s.NextBillingAt != nil || s.CoveredUntil != nil {
			t.Fatalf("%s in its trial: %+v", c.name, s)
		}
		// There is nothing to change or to cancel: it ends by itself.
		for path, body := range map[string]map[string]any{"cancel": {"subject": c.subject}, "quantity": {"subject": c.subject, "quantity": 3}} {
			if status, out := f.call("POST", "/api/v1/billing/"+path, c.owner, body, nil); status != http.StatusNotFound || errorCode(out) != "not_found" {
				t.Fatalf("%s of %s: %d %v", path, c.name, status, out)
			}
		}
	}
	if now := len(slices.Collect(maps.Keys(f.fake.Requests))); now != calls {
		t.Fatalf("a trial asked PayPal: %v", f.fake.Requests)
	}
	f.limited("in the trial", repositoryOf(own.ID), "basic", 10*domain.GiB, false)
	f.offered("an enterprise", token, enterpriseOf(enterprise.ID), "")

	// What a trial covers says until when: it can be bought meanwhile.
	overview := f.overview(token)
	if a := overview.TrialAnswers; a == nil || a.Name != trialName || a.JobLevel != "lead" || a.Role != "platform" || a.CompanySize != "s11_50" || !slices.Equal(a.Purposes, []string{"review", "other"}) || a.PurposeOther != trialOther {
		t.Fatalf("the answers in the overview: %+v", a)
	}
	until := f.offered("", token, namespaceOf(org.NamespaceID), domain.BillingTrialRunning)
	if s, _ := space(overview, inside); s.CoveredBy != domain.BillingTierPro || s.CoveredUntil == nil || !s.CoveredUntil.Equal(*until) || s.Trial != nil {
		t.Fatalf("a repository under the trial: %+v", s)
	}
	f.subscribe(token, namespaceOf(org.NamespaceID), "pro", "monthly", 0)
	if s := f.mustSpace(token, inside); s.CoveredUntil != nil || s.CoveredBy == "" {
		t.Fatalf("a repository under a plan that lasts: %+v", s)
	}
	if s := f.mustSpace(token, namespaceOf(org.NamespaceID)); s.Trial != nil {
		t.Fatalf("an organization that bought its plan: %+v", s.Trial)
	}
	if a := f.overview(minaToken).TrialAnswers; a == nil || a.Name != trialName {
		t.Fatalf("mina's answers: %+v", a)
	}
}

// Beside a Basic somebody pays for, a trial of Pro shares nothing: the answers
// show 10 GiB for each private repository and no limit for their space.
func TestPGTrialStartsBesideAPaidBasic(t *testing.T) {
	f, _ := newOpenTrialPG(t)
	alex, token := f.login("alex")
	org, subject := f.organization(alex, "Acme Labs")
	paid, beside := repositoryOf(f.repositoryIn(alex, org).ID), repositoryOf(f.repositoryIn(alex, org).ID)
	f.subscribe(token, paid, "basic", "annual", 0)
	f.tried(token, subject, "pro")
	overview := f.overview(token)
	if s, _ := space(overview, subject); s.Entitlement.Tier != domain.BillingTierPro || s.Storage.Plan != "" || s.Storage.LimitBytes != 0 {
		t.Fatalf("the space in its trial: %+v", s)
	}
	for _, repository := range []domain.BillingSubject{paid, beside} {
		if s, _ := space(overview, repository); s.CoveredBy != domain.BillingTierPro || s.CoveredUntil == nil || s.Storage.Plan != "basic" || s.Storage.LimitBytes != 10*domain.GiB {
			t.Fatalf("a repository in it: %+v", s)
		}
		if status, out := f.call("GET", "/api/v1/repositories/"+repository.ID+"/storage", token, nil, nil); status != http.StatusOK || out["scope"] != "repository" || out["plan"] != "basic" || out["limit_bytes"] != float64(10*domain.GiB) {
			t.Fatalf("the storage of a repository in it: %d %v", status, out)
		}
	}
}

// Every rule about when a trial may not start, with its answer. The overview
// offers none of them.
func TestPGTrialIsRefused(t *testing.T) {
	f, _ := newOpenTrialPG(t)
	fresh := func(name string) (domain.User, string, domain.Organization, domain.BillingSubject) {
		t.Helper()
		user, token := f.login(name)
		org, subject := f.organization(user, "Trying "+name)
		return user, token, org, subject
	}

	alex, token, _, subject := fresh("alex")
	f.refused("a tier of another kind", token, subject, "enterprise", http.StatusUnprocessableEntity, "validation")
	f.refused("Free", token, subject, "free", http.StatusUnprocessableEntity, "validation")
	f.refused("nothing that exists", token, repositoryOf("ws_nothing"), "basic", http.StatusForbidden, "forbidden")
	first := f.tried(token, subject, "pro")
	f.refused("again while it runs", token, subject, "pro", http.StatusConflict, "subscription_exists")
	_, second := f.organization(alex, "Second Org")
	f.allowed()
	enterprise, _ := f.trialGroup(alex)
	f.refused("an enterprise", token, enterpriseOf(enterprise.ID), "enterprise", http.StatusUnprocessableEntity, "validation")
	f.offered("a second organization", token, second, domain.BillingTrialAccountUsed)
	f.refused("a second one by the same account", token, second, "pro", http.StatusConflict, "trial_used")
	f.outlive(first)
	f.pass()
	f.offered("after its end", token, subject, domain.BillingTrialEnded)
	f.refused("again after its end", token, subject, "pro", http.StatusConflict, "trial_used")
	// Another owner has a trial of Pro left, but not for this organization.
	mina, minaToken, _, _ := fresh("mina")
	var orgID string
	if err := f.db.QueryRow(f.ctx, `SELECT organization_id FROM namespaces WHERE id=$1`, subject.ID).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if err := f.ids.UpdateOrganizationMember(f.ctx, alex.ID, orgID, mina.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	f.offered("to another owner after its end", minaToken, subject, domain.BillingTrialEnded)
	f.refused("again by another owner", minaToken, subject, "pro", http.StatusConflict, "trial_used")

	_, token, _, subject = fresh("paid")
	f.subscribe(token, subject, "pro", "monthly", 0)
	f.offered("on a plan", token, subject, "")
	f.refused("on a plan", token, subject, "pro", http.StatusConflict, "subscription_exists")
	f.exec(`UPDATE billing_subscriptions SET status='EXPIRED', current_period_end=now()-interval '1 day', ended_at=now() WHERE subject_id=$1`, subject.ID)
	f.offered("after a plan", token, subject, "")
	f.refused("after a plan", token, subject, "pro", http.StatusConflict, "trial_used")

	_, token, _, subject = fresh("granted")
	granted, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: subject, Actor: "test-operator"}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	f.refused("on a grant", token, subject, "pro", http.StatusConflict, "subscription_exists")
	if _, err := app.RevokeBillingGrant(f.ctx, f.st, granted.SubscriptionID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	f.refused("after a grant", token, subject, "pro", http.StatusConflict, "trial_used")

	// Covered from above, by a plan and by a trial.
	owner, token, org, subject := fresh("covered")
	repository := repositoryOf(f.repositoryIn(owner, org).ID)
	trial := f.tried(token, subject, "pro")
	f.offered("under a trial", token, repository, "")
	f.refused("under a trial", token, repository, "basic", http.StatusConflict, "conflict")
	f.outlive(trial)
	f.subscribe(token, subject, "pro", "monthly", 0)
	f.refused("under a plan", token, repository, "basic", http.StatusConflict, "conflict")

	// A space whose plan the operator provisioned, and its repository.
	owner, token, org, subject = fresh("provisioned")
	repository = repositoryOf(f.repositoryIn(owner, org).ID)
	if err := f.st.ConfigureStoragePolicy(f.ctx, subject.ID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 5 * domain.GiB}, "test-operator", "team contract"); err != nil {
		t.Fatal(err)
	}
	f.offered("with an operator's plan", token, subject, "")
	f.refused("with an operator's plan", token, subject, "pro", http.StatusConflict, "conflict")
	f.refused("in a space with an operator's plan", token, repository, "basic", http.StatusConflict, "conflict")

	// Public, and deleted.
	owner, token, org, subject = fresh("public")
	public := f.repositoryIn(owner, org)
	f.exec(`UPDATE repositories SET visibility='public' WHERE id=$1`, public.ID)
	f.offered("a public repository", token, repositoryOf(public.ID), "")
	f.refused("a public repository", token, repositoryOf(public.ID), "basic", http.StatusConflict, "conflict")
	if err := f.ids.DeleteOrganization(f.ctx, owner.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	f.refused("a deleted organization", token, subject, "pro", http.StatusForbidden, "forbidden")

	// Five tries a minute.
	for range 3 {
		f.refused("a deleted organization", token, subject, "pro", http.StatusForbidden, "forbidden")
	}
	f.refused("a sixth try", token, subject, "pro", http.StatusTooManyRequests, "rate_limited")
}

// An answer that is missing or not in its list is refused with the name of its
// field, and never with what was answered.
func TestPGTrialAnswersAreChecked(t *testing.T) {
	f, _ := newOpenTrialPG(t)
	logged := captureLog(t)
	_, token := f.login("alex")
	subject := personalSpace(t, f.overview(token)).Subject
	for field, value := range map[string]any{"name": strings.Repeat("Secretly Long ", 20), "job_level": "undisclosed", "role": "a secretly typed role", "company_size": nil,
		"purposes": []string{"secretly"}, "purpose_other": " ", "unknown": "secretly"} {
		answers := trialAnswers()
		answers[field] = value
		f.allowed()
		status, out := f.tryAnswering(token, subject, "pro", answers, true)
		message, _ := out["error"].(map[string]any)["message"].(string)
		want, code := http.StatusUnprocessableEntity, "validation"
		if field == "unknown" {
			want, code = http.StatusBadRequest, "bad_request"
		}
		if status != want || errorCode(out) != code || !strings.Contains(message, field) || strings.Contains(strings.ToLower(message), "secretly") {
			t.Fatalf("%s: %d %v", field, status, out)
		}
	}
	if f.trialRows(subject) != 0 || f.overview(token).TrialAnswers != nil || f.consent(token) != nil {
		t.Fatal("a refused start stored something")
	}
	f.allowed()
	f.tried(token, subject, "pro")
	f.pass()
	for _, answer := range []string{"secretly", "Secretly", trialName, trialOther, "s11_50"} {
		if strings.Contains(logged.String(), answer) {
			t.Fatalf("an answer in the log: %s", logged.String())
		}
	}
	if !strings.Contains(logged.String(), "started; it ends") {
		t.Fatalf("no line about the trial: %s", logged.String())
	}
}

// While the operator has not opened trials nothing says that there are any.
// One that runs when they are closed again goes on to its end.
func TestPGTrialsAreClosedUntilTheOperatorOpensThem(t *testing.T) {
	f := newTrialPG(t)
	alex, token := f.login("alex")
	_, subject := f.organization(alex, "Trying Org")
	closed := func(when string) {
		t.Helper()
		status, catalog := f.call("GET", "/api/v1/billing/plans", "", nil, nil)
		if status != http.StatusOK {
			t.Fatalf("the catalog: %d %v", status, catalog)
		}
		for _, plan := range catalog["plans"].([]any) {
			if _, ok := plan.(map[string]any)["trial_days"]; ok {
				t.Fatalf("%s the catalog tells of trials: %v", when, plan)
			}
		}
		_, overview := f.call("GET", "/api/v1/billing", token, nil, nil)
		for _, space := range overview["spaces"].([]any) {
			if trial, ok := space.(map[string]any)["trial"]; ok && trial.(map[string]any)["state"] != "running" {
				t.Fatalf("%s the overview tells of trials: %v", when, space)
			}
		}
		if _, ok := overview["trial_answers"]; ok {
			t.Fatalf("%s the overview holds answers: %v", when, overview)
		}
		f.allowed()
		f.refused(when, token, subject, "pro", http.StatusServiceUnavailable, "billing_unavailable")
	}
	closed("without a time")
	f.trialsOpen(f.st, time.Now().Add(time.Hour), paypaltest.Plans())
	closed("before the time")

	f.trialsOpen(f.st, time.Now().Add(-time.Second), paypaltest.Plans())
	trial := f.tried(token, subject, "pro")
	f.trialsOpen(f.st, time.Time{}, paypaltest.Plans())
	closed("after they were closed again")
	f.pass()
	f.running("after they were closed again", trial)
	f.offered("after they were closed again", token, subject, domain.BillingTrialRunning)

	// A plan this server does not sell cannot be tried.
	withoutBasic := paypaltest.Plans()
	maps.DeleteFunc(withoutBasic, func(key domain.BillingPlanKey, _ string) bool { return key.Tier == domain.BillingTierBasic })
	f.trialsOpen(f.st, time.Now().Add(-time.Second), withoutBasic)
	repository, err := f.ids.CreateRepository(f.ctx, alex, "unsold-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	f.offered("a plan not on sale", token, repositoryOf(repository.ID), "")
	f.allowed()
	f.refused("a plan not on sale", token, repositoryOf(repository.ID), "basic", http.StatusServiceUnavailable, "billing_plan_unverified")

	f.allowed()
	f.handler = NewServer(app.NewService(f.st, f.st, f.st), f.ids).Handler()
	f.refused("without billing", token, repositoryOf(repository.ID), "basic", http.StatusServiceUnavailable, "billing_unavailable")
}

// waitingStore lets every start wait, after its checks, for what meanwhile
// does.
type waitingStore struct {
	*store.PostgresStore
	meanwhile func()
}

func (s *waitingStore) WithinBilling(ctx context.Context, fn func(context.Context) error) error {
	if s.meanwhile != nil {
		s.meanwhile()
	}
	return s.PostgresStore.WithinBilling(ctx, fn)
}

// Of two starts at the same moment one goes through, whoever starts and
// whatever for. A purchase that activates at that moment stays.
func TestPGTrialsStartedAtTheSameMoment(t *testing.T) {
	f, _ := newOpenTrialPG(t)
	st := &waitingStore{PostgresStore: f.st}
	f.trialsOpen(st, time.Now().Add(-time.Hour), paypaltest.Plans())
	alex, token := f.login("alex")
	mina, minaToken := f.login("mina")
	org, subject := f.organization(alex, "Trying Org")
	if err := f.ids.UpdateOrganizationMember(f.ctx, alex.ID, org.ID, mina.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	type start struct {
		token   string
		subject domain.BillingSubject
	}
	race := func(name, code string, starts ...start) {
		t.Helper()
		var ready sync.WaitGroup
		ready.Add(len(starts))
		st.meanwhile = func() { ready.Done(); ready.Wait() }
		type answer struct {
			status int
			out    map[string]any
		}
		answers := make(chan answer, len(starts))
		for _, s := range starts {
			go func() {
				status, out := f.try(s.token, s.subject, "pro")
				answers <- answer{status, out}
			}()
		}
		statuses := map[int]int{}
		for range starts {
			a := <-answers
			statuses[a.status]++
			if a.status != http.StatusOK && errorCode(a.out) != code {
				t.Errorf("%s: %d %v, want %s", name, a.status, a.out, code)
			}
		}
		st.meanwhile = nil
		if statuses[http.StatusOK] != 1 || statuses[http.StatusConflict] != 1 {
			t.Fatalf("%s: %v", name, statuses)
		}
	}
	race("two owners of one organization", "subscription_exists", start{token, subject}, start{minaToken, subject})
	if n := f.trialRows(subject); n != 1 {
		t.Fatalf("%d trials of one organization", n)
	}
	sam, samToken := f.login("sam")
	_, left := f.organization(sam, "Left Org")
	_, right := f.organization(sam, "Right Org")
	race("one account, two organizations", "trial_used", start{samToken, left}, start{samToken, right})
	if n := f.trialRows(left) + f.trialRows(right); n != 1 {
		t.Fatalf("%d trials of one account", n)
	}

	kim, kimToken := f.login("kim")
	_, bought := f.organization(kim, "Buying Org")
	status, out := f.checkout(kimToken, bought, "pro", "monthly", 0)
	if status != http.StatusOK {
		t.Fatalf("checkout %d %v", status, out)
	}
	id := out["subscription_id"].(string)
	f.fake.Approve(id, time.Now())
	st.meanwhile = func() {
		st.meanwhile = nil
		if _, err := f.billing.Confirm(f.ctx, kim.ID, id); err != nil {
			t.Error(err)
		}
	}
	f.refused("beside a purchase", kimToken, bought, "pro", http.StatusConflict, "subscription_exists")
	if stored := f.row("paypal", id); stored.Status != domain.BillingActive || !stored.Entitles(time.Now()) || len(f.changedAtPayPal(id)) != 0 {
		t.Fatalf("the purchase: %+v, asked of PayPal: %v", stored, f.changedAtPayPal(id))
	}
	if f.overview(kimToken).TrialAnswers != nil {
		t.Fatal("answers without a trial")
	}
}

// Whoever started a trial is told once that it ends soon, three days before,
// and only while the text is true and there is somebody to tell.
func TestPGTrialReminder(t *testing.T) {
	f, post := newOpenTrialPG(t)
	f.billing.SetTrialNotices(f.ids)
	told := func(when string, want int) string {
		t.Helper()
		f.pass()
		f.pass()
		mails := post.mails()
		if len(mails) != want {
			t.Fatalf("%s: %d e-mails, want %d: %v", when, len(mails), want, mails)
		}
		post.mail.sent = nil
		return strings.Join(mails, "\n")
	}
	ends := func(id string, in time.Duration) time.Time {
		t.Helper()
		f.exec(`UPDATE billing_subscriptions SET current_period_end=$2 WHERE subscription_id=$1`, id, time.Now().Add(in))
		return *f.row("operator", id).CurrentPeriodEnd
	}
	const day = 24 * time.Hour
	begin := func(name string) (domain.User, string, domain.Organization, domain.BillingSubject, string) {
		t.Helper()
		user, token := f.login(name)
		org, subject := f.organization(user, "Trying "+name)
		return user, token, org, subject, f.tried(token, subject, "pro")
	}

	alex, _, org, _, pro := begin("alex")
	ends(pro, 3*day+time.Hour)
	told("four days before", 0)
	end := ends(pro, 3*day-time.Hour)
	text := told("three days before", 1)
	date := end.UTC().Format("January 2, 2006")
	for _, line := range []string{"Your Pro trial on CXTHub ends on " + date, "The Pro trial of " + org.Slug + " ends on " + date,
		"The trial ends by itself. Nothing is charged, and nothing you stored is deleted.",
		"After that " + org.Slug + " is on Free, with 1 GiB for each private repository.", "An owner can keep Pro under Settings > Billing."} {
		if !strings.Contains(text, line) {
			t.Fatalf("no %q in: %s", line, text)
		}
	}
	for _, no := range []string{"$", "discount", trialName, "{{"} {
		if strings.Contains(text, no) {
			t.Fatalf("%q in: %s", no, text)
		}
	}
	told("told already", 0)

	_, token, _, subject, trial := begin("buyer")
	ends(trial, 2*day)
	f.subscribe(token, subject, "pro", "monthly", 0)
	told("after a purchase", 0)

	user, _, _, _, trial := begin("silent")
	ends(trial, 2*day)
	f.exec(`UPDATE users SET email='' WHERE id=$1`, user.ID)
	told("without an address", 0)

	// Who no longer may buy the plan is told nothing about it.
	user, _, org, _, trial = begin("former")
	ends(trial, 2*day)
	if err := f.ids.UpdateOrganizationMember(f.ctx, user.ID, org.ID, alex.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	if err := f.ids.UpdateOrganizationMember(f.ctx, alex.ID, org.ID, user.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	told("no longer an owner", 0)

	// Nor who would not be on Free after it.
	user, token = f.login("covered")
	org, subject = f.organization(user, "Trying Basic")
	trial = f.tried(token, repositoryOf(f.repositoryIn(user, org).ID), "basic")
	ends(trial, 2*day)
	f.subscribe(token, subject, "pro", "monthly", 0)
	told("the plan of its space covers it at the end", 0)
	if running := f.row("operator", trial); !running.Entitles(time.Now()) {
		t.Fatalf("the trial under the plan of its space: %+v", running)
	}

	user, _, org, _, trial = begin("deleter")
	ends(trial, 2*day)
	if err := f.ids.DeleteOrganization(f.ctx, user.ID, org.ID, org.Slug); err != nil {
		t.Fatal(err)
	}
	told("while it is deleted", 0)
	views, err := f.ids.ListDeletions(f.ctx, user.ID)
	if err != nil || len(views) != 1 {
		t.Fatalf("the deletions: %+v %v", views, err)
	}
	if _, err := f.ids.RestoreDeletion(f.ctx, user.ID, views[0].ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.ProcessPauses(f.ctx); err != nil {
		t.Fatal(err)
	}
	told("restored", 1)
}

// A second trial replaces the answers, and after twelve months they are gone,
// also from a server without billing.
func TestPGTrialAnswersAreForgotten(t *testing.T) {
	f, post := newOpenTrialPG(t)
	alex, token := f.login("alex")
	mina, minaToken := f.login("mina")
	f.tried(minaToken, personalSpace(t, f.overview(minaToken)).Subject, "pro")
	f.tried(token, personalSpace(t, f.overview(token)).Subject, "pro")
	org, _ := f.organization(alex, "Trying Basic")
	answers := trialAnswers()
	answers["purposes"], answers["role"] = []string{"audit"}, "security"
	delete(answers, "purpose_other")
	if status, out := f.tryAnswering(token, repositoryOf(f.repositoryIn(alex, org).ID), "basic", answers, nil); status != http.StatusOK {
		t.Fatalf("a second trial: %d %v", status, out)
	}
	if a := f.overview(token).TrialAnswers; a == nil || a.Role != "security" || !slices.Equal(a.Purposes, []string{"audit"}) || a.PurposeOther != "" {
		t.Fatalf("the answers after a second trial: %+v", a)
	}
	worker, ok := post.ids.NoticeEmailWorker()
	if !ok {
		t.Fatal("no notice worker")
	}
	now := time.Now()
	f.exec(`UPDATE billing_trial_answers SET answered_at=$2 WHERE account_id=$1`, alex.ID, now.AddDate(0, -12, 0).Add(-time.Hour))
	f.exec(`UPDATE billing_trial_answers SET answered_at=$2 WHERE account_id=$1`, mina.ID, now.AddDate(0, -12, 0).Add(time.Hour))
	if err := worker.Prune(f.ctx, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.BillingTrialAnswers(f.ctx, alex.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("answers older than twelve months: %v", err)
	}
	if _, err := f.st.BillingTrialAnswers(f.ctx, mina.ID); err != nil {
		t.Fatalf("answers of the last twelve months: %v", err)
	}
	// The trial itself stays known.
	f.allowed()
	f.refused("again", token, personalSpace(t, f.overview(token)).Subject, "pro", http.StatusConflict, "subscription_exists")
}

// A deleted repository's trial waits, and comes back with its original end.
// One whose end passed meanwhile does not.
func TestPGTrialOfADeletedRepositoryKeepsItsEnd(t *testing.T) {
	f, _ := newOpenTrialPG(t)
	for _, over := range []bool{false, true} {
		alex, token := f.login("alex")
		repository, err := f.ids.CreateRepository(f.ctx, alex, "tried-"+domain.NewID("")[:8])
		if err != nil {
			t.Fatal(err)
		}
		trial := f.tried(token, repositoryOf(repository.ID), "basic")
		before := f.row("operator", trial)
		if status, out := f.deleteSpace("/api/v1/repositories/"+repository.ID, token, alex.Username+"/"+repository.Slug); status != http.StatusNoContent {
			t.Fatalf("deletion: %d %v", status, out)
		}
		if deleted := f.row("operator", trial); deleted.Entitles(time.Now()) || deleted.Status == domain.BillingActive {
			t.Fatalf("the trial of a deleted repository: %+v", deleted)
		}
		f.pass()
		end := *before.CurrentPeriodEnd
		if over {
			end = time.Now().Add(-time.Minute)
			f.exec(`UPDATE billing_subscriptions SET current_period_end=$2 WHERE subscription_id=$1`, trial, end)
			f.exec(`UPDATE billing_pauses SET period_end=$2 WHERE subscription_id=$1`, trial, end)
		}
		views, err := f.ids.ListDeletions(f.ctx, alex.ID)
		if err != nil || len(views) != 1 {
			t.Fatalf("the deletions: %+v %v", views, err)
		}
		if _, err := f.ids.RestoreDeletion(f.ctx, alex.ID, views[0].ID, nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := f.billing.ProcessPauses(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.pass()
		after := f.row("operator", trial)
		if after.CurrentPeriodEnd == nil || after.CurrentPeriodEnd.Sub(end).Abs() > time.Millisecond || after.Entitles(time.Now()) == over {
			t.Fatalf("over %t: the restored trial ends %v, want %s: %+v", over, after.CurrentPeriodEnd, end, after)
		}
		state := domain.BillingTrialRunning
		if over {
			state = domain.BillingTrialEnded
		}
		f.offered("restored", token, repositoryOf(repository.ID), state)
	}
}
