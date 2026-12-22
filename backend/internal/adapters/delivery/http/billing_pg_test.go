//go:build postgres

package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type billingPG struct {
	t       *testing.T
	ctx     context.Context
	st      *store.PostgresStore
	db      *pgxpool.Pool
	ids     *app.IdentityService
	fake    *paypaltest.Server
	billing *app.BillingService
	handler http.Handler
}

func newBillingPG(t *testing.T, promotion time.Time) *billingPG {
	t.Helper()
	dsn := os.Getenv("CXT_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated test DSN required")
	}
	ctx := context.Background()
	st, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if _, err = st.ApplyMigrations(ctx, "../../../../../schemas/db/migrations"); err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	// Billing started before every enterprise a test makes: none has the
	// grace of an enterprise that existed before billing.
	if _, err := db.Exec(ctx, `INSERT INTO billing_state(key,value) VALUES('started_at', now()-interval '1 hour') ON CONFLICT (key) DO UPDATE SET value=LEAST(billing_state.value, excluded.value)`); err != nil {
		t.Fatal(err)
	}
	fake := paypaltest.New()
	t.Cleanup(fake.Close)
	client, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	billing, err := app.NewBillingService(client, st, app.BillingConfig{Plans: paypaltest.Plans(), Promotion: domain.BillingPromotion{Until: promotion}, ReturnURL: "https://cxthub.test/settings/billing", EnterpriseGrace: app.DefaultEnterpriseGrace})
	if err != nil {
		t.Fatal(err)
	}
	if mismatched, err := billing.VerifyPlans(ctx); err != nil || len(mismatched) != 0 {
		t.Fatalf("plans: %v %v", mismatched, err)
	}
	ids := app.NewIdentityService(auth.NewDevVerifier(), st)
	server := NewServer(app.NewService(st, st, st), ids)
	server.SetBilling(billing)
	ids.SetEnterpriseSettingsPolicy(billing)
	ids.SetSpaceDeletionBilling(billing)
	return &billingPG{t: t, ctx: ctx, st: st, db: db, ids: ids, fake: fake, billing: billing, handler: server.Handler()}
}

func (f *billingPG) login(name string) (domain.User, string) {
	f.t.Helper()
	u, session, err := f.ids.Login(f.ctx, "dev:"+domain.NewID(name+"-")+"@example.test", name)
	if err != nil {
		f.t.Fatal(err)
	}
	return u, session.Token
}

func (f *billingPG) call(method, path, token string, body any, headers http.Header) (int, map[string]any) {
	f.t.Helper()
	var raw []byte
	switch b := body.(type) {
	case nil:
	case []byte:
		raw = b
	default:
		raw, _ = json.Marshal(b)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if raw != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header[k] = v
	}
	res := httptest.NewRecorder()
	f.handler.ServeHTTP(res, req)
	out := map[string]any{}
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	return res.Code, out
}

func errorCode(out map[string]any) string {
	if e, ok := out["error"].(map[string]any); ok {
		code, _ := e["code"].(string)
		return code
	}
	return ""
}

func (f *billingPG) overview(token string) domain.BillingOverview {
	f.t.Helper()
	req := httptest.NewRequest("GET", "/api/v1/billing", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	f.handler.ServeHTTP(res, req)
	if res.Code != 200 {
		f.t.Fatalf("overview %d %s", res.Code, res.Body.String())
	}
	var out domain.BillingOverview
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// space answers the overview's entry for a subject; ok false when the
// account does not manage it.
func space(o domain.BillingOverview, subject domain.BillingSubject) (domain.BillingSpace, bool) {
	for _, s := range o.Spaces {
		if s.Subject == subject {
			return s, true
		}
	}
	return domain.BillingSpace{}, false
}

func personalSpace(t *testing.T, o domain.BillingOverview) domain.BillingSpace {
	t.Helper()
	for _, s := range o.Spaces {
		if s.Kind == "user" {
			return s
		}
	}
	t.Fatalf("no personal space in %+v", o.Spaces)
	return domain.BillingSpace{}
}

func (f *billingPG) mustSpace(token string, subject domain.BillingSubject) domain.BillingSpace {
	f.t.Helper()
	s, ok := space(f.overview(token), subject)
	if !ok {
		f.t.Fatalf("%v is not managed", subject)
	}
	return s
}

func (f *billingPG) checkout(token string, subject domain.BillingSubject, tier, interval string, quantity int) (int, map[string]any) {
	f.t.Helper()
	body := map[string]any{"subject": subject, "tier": tier, "interval": interval}
	if quantity != 0 {
		body["quantity"] = quantity
	}
	return f.call("POST", "/api/v1/billing/checkout", token, body, nil)
}

// subscribe checks out, approves at the stand-in and confirms; it answers the
// subscription ID.
func (f *billingPG) subscribe(token string, subject domain.BillingSubject, tier, interval string, quantity int) string {
	f.t.Helper()
	status, out := f.checkout(token, subject, tier, interval, quantity)
	if status != 200 {
		f.t.Fatalf("checkout %v %s %s: %d %v", subject, tier, interval, status, out)
	}
	id := out["subscription_id"].(string)
	f.fake.Approve(id, time.Now())
	if status, out := f.call("POST", "/api/v1/billing/confirm", token, map[string]any{"subscription_id": id}, nil); status != 200 {
		f.t.Fatalf("confirm %d %v", status, out)
	}
	return id
}

func (f *billingPG) webhook(d paypaltest.Delivery) (int, map[string]any) {
	return f.call("POST", "/api/v1/billing/paypal/webhook", "", d.Body, d.Headers)
}

func (f *billingPG) events(id string) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(f.ctx, `SELECT count(*) FROM billing_events WHERE event_id=$1`, id).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *billingPG) eventID(d paypaltest.Delivery) string {
	var e struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(d.Body, &e)
	return e.ID
}

func (f *billingPG) plan(ns string) (string, int64) {
	f.t.Helper()
	var plan string
	var included int64
	if err := f.db.QueryRow(f.ctx, `SELECT coalesce(a.plan,''), coalesce(a.included_bytes,0) FROM namespaces n LEFT JOIN storage_accounts a ON a.namespace_id=n.id WHERE n.id=$1`, ns).Scan(&plan, &included); err != nil {
		f.t.Fatal(err)
	}
	return plan, included
}

func namespaceOf(id string) domain.BillingSubject {
	return domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: id}
}

func enterpriseOf(id string) domain.BillingSubject {
	return domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: id}
}

// addWriters makes n new people members of an organization whose default
// repository role gives write access.
func (f *billingPG) addWriters(owner domain.User, org domain.Organization, n int) {
	f.t.Helper()
	policy, err := f.ids.GetOrganizationPolicy(f.ctx, owner.ID, org.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	if policy.DefaultRepositoryRole != domain.RoleMember {
		policy.DefaultRepositoryRole = domain.RoleMember
		if _, err := f.ids.UpdateOrganizationPolicy(f.ctx, owner.ID, policy); err != nil {
			f.t.Fatal(err)
		}
	}
	for range n {
		person, _ := f.login("writer")
		if err := f.ids.UpdateOrganizationMember(f.ctx, owner.ID, org.ID, person.ID, domain.OrganizationMember); err != nil {
			f.t.Fatalf("adding a writer: %v", err)
		}
	}
}

func TestPGBillingWithoutConfigurationAnswers503(t *testing.T) {
	dsn := os.Getenv("CXT_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated test DSN required")
	}
	st, err := store.NewPostgresStore(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	handler := NewServer(app.NewService(st, st, st), app.NewIdentityService(auth.NewDevVerifier(), st)).Handler()
	for _, path := range []string{"/api/v1/billing/plans", "/api/v1/billing/paypal/webhook"} {
		method := "GET"
		if strings.HasSuffix(path, "webhook") {
			method = "POST"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), "billing_unavailable") {
			t.Fatalf("%s without billing: %d %s", path, res.Code, res.Body.String())
		}
	}
}

// organization makes an organization owned by owner and answers it with its
// billing subject.
func (f *billingPG) organization(owner domain.User, name string) (domain.Organization, domain.BillingSubject) {
	f.t.Helper()
	org, err := f.ids.CreateOrganization(f.ctx, owner, name, strings.ToLower(strings.ReplaceAll(name, " ", "-"))+"-"+domain.NewID("")[:10])
	if err != nil {
		f.t.Fatal(err)
	}
	return org, namespaceOf(org.NamespaceID)
}

// An organization on Pro monthly with the launch promotion: checkout,
// confirmation, webhooks, seats for new writers, cancellation, the end of the
// cancelled period, and the storage that follows from each. Pro is bought for
// each person with write access and holds 10 GiB for each seat; people past
// the seats are let in, and the owners are asked for the seats. Without a
// paid plan a space has no limit.
func TestPGBillingSubscriptionLifecycle(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("alice")
	bob, bobToken := f.login("bob")
	org, subject := f.organization(alice, "Lifecycle Org")
	_, bobOrg := f.organization(bob, "Bob Org")

	if status, out := f.call("GET", "/api/v1/billing/plans", "", nil, nil); status != 200 || out["promotion_active"] != true || len(out["plans"].([]any)) != 4 {
		t.Fatalf("plans %d %v", status, out)
	}
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	o := f.overview(aliceToken)
	personal := personalSpace(t, o)
	s := f.mustSpace(aliceToken, subject)
	if s.Kind != "organization" || s.Entitlement.Tier != domain.BillingTierFree || !s.PromotionEligible || s.Storage.Plan != "" || s.Storage.LimitBytes != 0 || s.Storage.State != "metering" {
		t.Fatalf("free organization %+v", s)
	}
	// Without a paid plan a space has no limit: 101 GiB is taken.
	if _, err := f.db.Exec(f.ctx, `SELECT cxt_storage_apply($1,'blob:billing-test',$2,'test')`, subject.ID, 101*domain.GiB); err != nil {
		t.Fatalf("a space without a plan refused storage: %v", err)
	}

	// A client cannot name an amount, only a subject, a tier and an interval.
	if status, _ := f.call("POST", "/api/v1/billing/checkout", aliceToken, map[string]any{"subject": subject, "tier": "pro", "interval": "monthly", "amount": "0.01"}, nil); status != http.StatusBadRequest {
		t.Fatalf("checkout with an amount: %d", status)
	}
	if status, out := f.checkout(aliceToken, domain.BillingSubject{}, "pro", "monthly", 0); status != http.StatusUnprocessableEntity {
		t.Fatalf("checkout without a subject: %d %v", status, out)
	}
	if status, out := f.checkout(aliceToken, bobOrg, "pro", "monthly", 0); status != http.StatusForbidden {
		t.Fatalf("checkout for another's organization: %d %v", status, out)
	}
	// Checkouts are rate limited to ten a minute. A space buys Pro, in seats:
	// none fewer than none, none past the contract limit.
	status, out := f.checkout(aliceToken, subject, "enterprise", "monthly", 0)
	if message, _ := out["error"].(map[string]any)["message"].(string); status != http.StatusUnprocessableEntity || !strings.Contains(message, "an organization to Pro") {
		t.Fatalf("enterprise for an organization: %d %v", status, out)
	}
	if status, out := f.checkout(aliceToken, subject, "pro", "monthly", -1); status != http.StatusUnprocessableEntity {
		t.Fatalf("pro with fewer than no seats: %d %v", status, out)
	}
	status, out = f.checkout(aliceToken, subject, "pro", "monthly", 1001)
	if message, _ := out["error"].(map[string]any)["message"].(string); status != http.StatusUnprocessableEntity || !strings.Contains(message, "custom contract") {
		t.Fatalf("pro past the contract limit: %d %v", status, out)
	}
	if s.People != 1 || s.RequiredQuantity != 1 {
		t.Fatalf("an organization of one writer %+v", s)
	}
	status, out = f.checkout(aliceToken, subject, "pro", "monthly", 0)
	if status != 200 || !strings.HasPrefix(out["approve_url"].(string), "https://www.sandbox.paypal.com/") {
		t.Fatalf("checkout %d %v", status, out)
	}
	id := out["subscription_id"].(string)
	created := f.fake.Subscription(id)
	if created.PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true}) || created.Quantity != 1 || created.CustomID != subject.String() {
		t.Fatalf("PayPal subscription %+v", created)
	}
	if body := string(f.fake.Bodies["POST /v1/billing/subscriptions"]); !strings.Contains(body, `"quantity":"1"`) {
		t.Fatalf("a seat plan was sent no quantity: %s", body)
	}

	// Another account cannot take the subscription over.
	f.fake.Approve(id, time.Now())
	if status, out := f.call("POST", "/api/v1/billing/confirm", bobToken, map[string]any{"subscription_id": id}, nil); status != http.StatusForbidden {
		t.Fatalf("confirm by another account: %d %v", status, out)
	}
	stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
	if err != nil || stored.CreatedBy != alice.ID || stored.Subject != subject || stored.Status != domain.BillingApprovalPending {
		t.Fatalf("stored after the refused confirmation %+v %v", stored, err)
	}
	if status, out := f.call("POST", "/api/v1/billing/confirm", aliceToken, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatalf("confirm %d %v", status, out)
	}
	s = f.mustSpace(aliceToken, subject)
	if s.Entitlement.Tier != domain.BillingTierPro || s.NextBillingAt == nil || s.Subscription == nil || !s.Subscription.Promo || s.PromotionEligible || s.PayerLeft {
		t.Fatalf("pro organization %+v", s)
	}
	if s.Storage.Plan != "pro" || s.Storage.LimitBytes != 10*domain.GiB {
		t.Fatalf("pro storage %+v", s.Storage)
	}
	// Pro bought while the organization holds more than its seats include
	// gives it a grace (0191): 7 days at up to 10 times the limit. 101 GiB is
	// past even that.
	if s.Storage.GraceUntil == nil || s.Storage.GraceLimitBytes != 100*domain.GiB || s.Storage.State != "read_only" {
		t.Fatalf("pro storage past its first limit %+v", s.Storage)
	}
	// The launch promotion is once for each account that pays: Alice's
	// personal space no longer has it.
	if p := f.mustSpace(aliceToken, personal.Subject); p.PromotionEligible || p.People != 1 || p.RequiredQuantity != 1 {
		t.Fatalf("personal space after the organization's promotion %+v", p)
	}
	if status, out := f.checkout(aliceToken, subject, "pro", "annual", 0); status != http.StatusConflict || errorCode(out) != "subscription_exists" {
		t.Fatalf("second checkout %d %v", status, out)
	}

	repo, err := f.ids.CreateOrganizationRepository(f.ctx, alice, org.ID, "pro-repo-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}

	// Webhooks: a forged one is refused and leaves nothing; a verified one is
	// processed once, however often it arrives.
	f.fake.SetStatus(id, domain.BillingSuspended)
	forged := paypaltest.Event(domain.NewID("WH-"), "BILLING.SUBSCRIPTION.SUSPENDED", id, false)
	if status, out := f.webhook(forged); status != http.StatusBadRequest || errorCode(out) != "webhook_unverified" {
		t.Fatalf("forged webhook %d %v", status, out)
	}
	if s := f.mustSpace(aliceToken, subject); s.Entitlement.Tier != domain.BillingTierPro {
		t.Fatalf("a forged webhook changed the plan: %+v", s.Entitlement)
	}
	suspended := paypaltest.Event(domain.NewID("WH-"), "BILLING.SUBSCRIPTION.SUSPENDED", id, true)
	if status, out := f.webhook(suspended); status != 200 || out["accepted"] != true {
		t.Fatalf("webhook %d %v", status, out)
	}
	if s := f.mustSpace(aliceToken, subject); s.Entitlement.Tier != domain.BillingTierFree || s.Storage.Plan != "" {
		t.Fatalf("suspended subscription still entitles: %+v", s)
	}
	reads := f.fake.Requests["GET /v1/billing/subscriptions/"+id]
	f.fake.SetStatus(id, domain.BillingActive)
	if status, _ := f.webhook(suspended); status != 200 {
		t.Fatalf("repeated webhook %d", status)
	}
	if f.fake.Requests["GET /v1/billing/subscriptions/"+id] != reads || f.events(f.eventID(suspended)) != 1 || f.mustSpace(aliceToken, subject).Entitlement.Tier != domain.BillingTierFree {
		t.Fatal("a repeated event was processed again")
	}
	f.fake.Approve(id, time.Now())
	if status, _ := f.webhook(paypaltest.Event(domain.NewID("WH-"), "PAYMENT.SALE.COMPLETED", id, true)); status != 200 {
		t.Fatalf("payment webhook %d", status)
	}
	if s := f.mustSpace(aliceToken, subject); s.Entitlement.Tier != domain.BillingTierPro || s.NextBillingAt == nil {
		t.Fatalf("payment webhook did not restore the plan: %+v", s)
	}

	// People with write access past the seats are let in at once; the owners
	// are asked to approve the seats before the next payment.
	for range 6 {
		person, _ := f.login("writer")
		invite, err := f.ids.Invite(f.ctx, alice.ID, repo.ID, person.Email, domain.RoleMember, 0)
		if err != nil {
			t.Fatalf("inviting a writer on Pro: %v", err)
		}
		if _, err := f.ids.AcceptInvite(f.ctx, person, invite.Token); err != nil {
			t.Fatalf("accepting a writer on Pro: %v", err)
		}
	}
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	s = f.mustSpace(aliceToken, subject)
	if s.People != 7 || s.RequiredQuantity != 7 || s.Subscription == nil || s.Subscription.ShortfallDueAt == nil || s.Storage.LimitBytes != 10*domain.GiB {
		t.Fatalf("short of seats %+v %+v", s, s.Subscription)
	}
	if status, out := f.call("POST", "/api/v1/billing/quantity", bobToken, map[string]any{"subject": subject, "quantity": 0}, nil); status != http.StatusForbidden {
		t.Fatalf("seats asked by another account: %d %v", status, out)
	}
	status, out = f.call("POST", "/api/v1/billing/quantity", aliceToken, map[string]any{"subject": subject, "quantity": 0}, nil)
	if status != 200 || !strings.HasPrefix(out["approve_url"].(string), "https://www.sandbox.paypal.com/") {
		t.Fatalf("seats %d %v", status, out)
	}
	if body := string(f.fake.Bodies["POST /v1/billing/subscriptions/"+id+"/revise"]); !strings.Contains(body, `"quantity":"7"`) || strings.Contains(body, "plan_id") {
		t.Fatalf("revision sent %s", body)
	}
	f.fake.ApproveRevision(id)
	if status, out := f.call("POST", "/api/v1/billing/confirm", aliceToken, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatalf("confirm after the revision %d %v", status, out)
	}
	s = f.mustSpace(aliceToken, subject)
	if s.Subscription == nil || s.Subscription.Quantity != 7 || s.Subscription.ShortfallDueAt != nil || s.Storage.LimitBytes != 70*domain.GiB {
		t.Fatalf("after approving the seats %+v %+v", s, s.Subscription)
	}

	// With seven seats the grace runs on at 10 times their 70 GiB; once it
	// ends, past the seats' 70 GiB (the 101 GiB held before them) the
	// organization takes no new uploads; nothing is deleted.
	if s.Storage.State != "grace" || s.Storage.GraceLimitBytes != 700*domain.GiB {
		t.Fatalf("seven seats during the grace %+v", s.Storage)
	}
	if _, err := f.db.Exec(f.ctx, `UPDATE storage_accounts SET grace_until=clock_timestamp()-interval '1 second' WHERE namespace_id=$1`, subject.ID); err != nil {
		t.Fatal(err)
	}
	contentRepo := domain.HashContent([]byte(repo.ID))
	if _, err := f.st.PutRepo(f.ctx, domain.Repo{ID: contentRepo, RepositoryID: repo.ID, RemoteURL: "https://example.test/" + repo.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, `SELECT cxt_storage_apply($1,'blob:billing-more',$2,'test')`, subject.ID, domain.GiB); err == nil {
		t.Fatal("a Pro organization over its 70 GiB took more storage")
	}
	if s := f.mustSpace(aliceToken, subject); s.Storage.State != "read_only" || s.Storage.CurrentBytes < 101*domain.GiB {
		t.Fatalf("over Pro %+v", s.Storage)
	}
	uploads := []string{"PUT /anchored-sessions/claude/session-1", "POST /push/chunks", "POST /push/objects", "POST /push/doc-jobs"}
	for _, route := range uploads {
		method, suffix, _ := strings.Cut(route, " ")
		status, out := f.call(method, "/api/v1/repos/"+string(contentRepo)+suffix, aliceToken, map[string]any{}, nil)
		message, _ := out["error"].(map[string]any)["message"].(string)
		if status != http.StatusPaymentRequired || errorCode(out) != "storage_limit" || !strings.Contains(message, "plan includes 70.0 GiB") {
			t.Fatalf("%s on a full organization: %d %v", route, status, out)
		}
	}

	// Cancellation, by subject, keeps the plan until the end of the period
	// paid for.
	if status, out := f.call("POST", "/api/v1/billing/cancel", bobToken, map[string]any{"subject": subject}, nil); status != http.StatusForbidden {
		t.Fatalf("cancel by another account: %d %v", status, out)
	}
	if status, out := f.call("POST", "/api/v1/billing/cancel", aliceToken, map[string]any{"subject": subject}, nil); status != 200 {
		t.Fatalf("cancel %d %v", status, out)
	}
	s = f.mustSpace(aliceToken, subject)
	if s.Entitlement.Tier != domain.BillingTierPro || s.EndsAt == nil || s.NextBillingAt != nil || f.fake.Subscription(id).Status != domain.BillingCancelled {
		t.Fatalf("cancelled organization %+v", s)
	}

	// When the period ends the organization has no plan, and no limit: the
	// uploads pass the storage check again. What it holds is unchanged.
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET current_period_end=now()-interval '1 minute' WHERE subscription_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	s = f.mustSpace(aliceToken, subject)
	if s.Entitlement.Tier != domain.BillingTierFree || s.Storage.Plan != "" || s.Storage.State != "metering" || s.Storage.CurrentBytes < 101*domain.GiB {
		t.Fatalf("after the period %+v %+v", s.Entitlement, s.Storage)
	}
	for _, route := range uploads {
		method, suffix, _ := strings.Cut(route, " ")
		if status, out := f.call(method, "/api/v1/repos/"+string(contentRepo)+suffix, aliceToken, map[string]any{}, nil); status == http.StatusPaymentRequired {
			t.Fatalf("%s refused for storage without a plan: %v", route, out)
		}
	}
	var held int64
	if err := f.db.QueryRow(f.ctx, `SELECT bytes FROM storage_usage_objects WHERE namespace_id=$1 AND object_key='blob:billing-test'`, subject.ID).Scan(&held); err != nil || held != 101*domain.GiB {
		t.Fatalf("what the organization holds was changed: %d %v", held, err)
	}

	// A later checkout gets the regular plan: the promotion is once a subject.
	status, out = f.checkout(aliceToken, subject, "pro", "annual", 0)
	if status != 200 {
		t.Fatalf("second subscription %d %v", status, out)
	}
	if again := f.fake.Subscription(out["subscription_id"].(string)); again.PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingAnnual}) {
		t.Fatalf("second subscription %+v", again)
	}
	if _, err := f.db.Exec(f.ctx, `SELECT cxt_storage_apply($1,'blob:billing-test',0,'test')`, subject.ID); err != nil {
		t.Fatal(err)
	}
}

// A personal space buys Pro too, for its user and the people who write to
// its repositories. The launch promotion is once for each account that pays:
// two checkouts with it started before either was approved, for two spaces of
// one payer, activate one; the other is cancelled at PayPal and grants
// nothing.
func TestPGBillingPersonalSpacePro(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("personal-owner")
	_, bobToken := f.login("personal-stranger")
	personal := personalSpace(t, f.overview(aliceToken))
	subject := personal.Subject
	if personal.Entitlement.Tier != domain.BillingTierFree || !personal.PromotionEligible || personal.People != 1 || personal.RequiredQuantity != 1 || personal.CoveredBy != "" {
		t.Fatalf("free personal space %+v", personal)
	}
	if status, out := f.checkout(bobToken, subject, "pro", "monthly", 0); status != http.StatusForbidden {
		t.Fatalf("Pro by a stranger: %d %v", status, out)
	}
	status, out := f.checkout(aliceToken, subject, "enterprise", "monthly", 0)
	if message, _ := out["error"].(map[string]any)["message"].(string); status != http.StatusUnprocessableEntity || !strings.Contains(message, "a personal space or an organization to Pro") {
		t.Fatalf("Enterprise for a personal space: %d %v", status, out)
	}
	_, org := f.organization(alice, "Personal Payer Org")
	start := func(subject domain.BillingSubject) string {
		t.Helper()
		status, out := f.checkout(aliceToken, subject, "pro", "monthly", 0)
		if status != 200 {
			t.Fatalf("checkout %v: %d %v", subject, status, out)
		}
		id := out["subscription_id"].(string)
		if sub := f.fake.Subscription(id); sub.PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true}) || sub.CustomID != subject.String() || sub.Quantity != 1 {
			t.Fatalf("Pro subscription %+v", sub)
		}
		f.fake.Approve(id, time.Now())
		return id
	}
	first, second := start(subject), start(org)
	if status, out := f.call("POST", "/api/v1/billing/confirm", aliceToken, map[string]any{"subscription_id": first}, nil); status != 200 {
		t.Fatalf("confirm %d %v", status, out)
	}
	p := f.mustSpace(aliceToken, subject)
	if p.Entitlement.Tier != domain.BillingTierPro || p.Subscription == nil || !p.Subscription.Promo || p.NextBillingAt == nil || p.Storage.Plan != "pro" || p.Storage.LimitBytes != 10*domain.GiB {
		t.Fatalf("personal space on Pro %+v", p)
	}
	if o := f.mustSpace(aliceToken, org); o.PromotionEligible {
		t.Fatalf("the payer's organization kept the promotion: %+v", o)
	}
	if status, out := f.call("POST", "/api/v1/billing/confirm", aliceToken, map[string]any{"subscription_id": second}, nil); status != 200 {
		t.Fatalf("confirm of the second promotion %d %v", status, out)
	}
	if f.fake.Subscription(second).Status != domain.BillingCancelled {
		t.Fatalf("the second promotion at PayPal: %s", f.fake.Subscription(second).Status)
	}
	if o := f.mustSpace(aliceToken, org); o.Entitlement.Tier != domain.BillingTierFree {
		t.Fatalf("the second promotion granted a plan: %+v", o.Entitlement)
	}
	// A checkout for the organization now gets the regular price.
	status, out = f.checkout(aliceToken, org, "pro", "monthly", 0)
	if status != 200 || f.fake.Subscription(out["subscription_id"].(string)).PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly}) {
		t.Fatalf("regular checkout for the organization: %d %v", status, out)
	}

	// Someone who writes to a personal repository needs a seat of the space.
	repo, err := f.ids.CreateRepository(f.ctx, alice, "personal-pro-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	person, _ := f.login("personal-writer")
	invite, err := f.ids.Invite(f.ctx, alice.ID, repo.ID, person.Email, domain.RoleMember, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.AcceptInvite(f.ctx, person, invite.Token); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	if p := f.mustSpace(aliceToken, subject); p.People != 2 || p.RequiredQuantity != 2 || p.Subscription == nil || p.Subscription.ShortfallDueAt == nil {
		t.Fatalf("personal space short of a seat %+v %+v", p, p.Subscription)
	}
	if status, out := f.call("POST", "/api/v1/billing/cancel", aliceToken, map[string]any{"subject": subject}, nil); status != 200 {
		t.Fatalf("cancel %d %v", status, out)
	}
	if p := f.mustSpace(aliceToken, subject); p.Entitlement.Tier != domain.BillingTierPro || p.EndsAt == nil {
		t.Fatalf("cancelled personal Pro %+v", p)
	}
}

// Plans belong to their units, not to whoever pays: every owner of an
// organization manages its Pro; it stays when the owner who paid leaves,
// and its other owners are told to replace the payment.
func TestPGBillingPlansAttachToSpaces(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("payer")
	bob, bobToken := f.login("co-owner")
	org, orgSubject := f.organization(alice, "Spaces Org")
	if _, ok := space(f.overview(bobToken), orgSubject); ok {
		t.Fatal("a non-owner manages the organization's plan")
	}
	id := f.subscribe(aliceToken, orgSubject, "pro", "annual", 0)
	if sub := f.fake.Subscription(id); sub.PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingAnnual, Promo: true}) || sub.CustomID != orgSubject.String() {
		t.Fatalf("organization subscription %+v", sub)
	}
	if plan, included := f.plan(org.NamespaceID); plan != "pro" || included != 10*domain.GiB {
		t.Fatalf("organization plan %q %d", plan, included)
	}
	if err := f.ids.UpdateOrganizationMember(f.ctx, alice.ID, org.ID, bob.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	if s := f.mustSpace(bobToken, orgSubject); s.Entitlement.Tier != domain.BillingTierPro || s.PayerLeft {
		t.Fatalf("co-owner's view %+v", s)
	}
	if err := f.ids.UpdateOrganizationMember(f.ctx, bob.ID, org.ID, alice.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	s := f.mustSpace(bobToken, orgSubject)
	if s.Entitlement.Tier != domain.BillingTierPro || !s.PayerLeft {
		t.Fatalf("after the payer left %+v", s)
	}
	if plan, _ := f.plan(org.NamespaceID); plan != "pro" {
		t.Fatalf("the organization lost its plan when its payer left: %q", plan)
	}
	if _, ok := space(f.overview(aliceToken), orgSubject); ok {
		t.Fatal("the payer still manages an organization it no longer owns")
	}
	if status, out := f.call("POST", "/api/v1/billing/cancel", aliceToken, map[string]any{"subject": orgSubject}, nil); status != http.StatusForbidden {
		t.Fatalf("cancel by the payer who left: %d %v", status, out)
	}
	if status, out := f.call("POST", "/api/v1/billing/cancel", bobToken, map[string]any{"subject": orgSubject}, nil); status != 200 {
		t.Fatalf("cancel by the other owner: %d %v", status, out)
	}
}

// Enterprise is bought in bundles of ten people for the enterprise account;
// its organizations share the bundles' storage. People past the bundles are
// let in at once; the owners are asked to approve more bundles before the
// next payment, and until they do the enterprise's settings stop changing
// once that payment is due. Nothing else stops.
func TestPGBillingEnterpriseBundles(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, ownerToken := f.login("ent-owner")
	_, strangerToken := f.login("stranger")
	enterprise, err := f.ids.CreateEnterprise(f.ctx, owner, "Bundles Group", "bundles-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	org, err := f.ids.CreateOrganization(f.ctx, owner, "Bundles Org", "bundles-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.ids.CreateOrganization(f.ctx, owner, "Bundles Second", "bundles-second-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []domain.Organization{org, second} {
		if err := f.ids.LinkEnterpriseOrganization(f.ctx, owner.ID, enterprise.ID, o.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	f.addWriters(owner, org, 12)
	subject := enterpriseOf(enterprise.ID)

	// Without Enterprise the enterprise's settings do not change.
	if err := f.billing.RequireEnterpriseSettings(f.ctx, enterprise.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("settings without Enterprise: %v", err)
	}
	s := f.mustSpace(ownerToken, subject)
	if s.People != 13 || s.RequiredQuantity != 2 || s.EnterpriseSettings == nil || s.EnterpriseSettings.Open || s.EnterpriseSettings.Reason != "no_subscription" {
		t.Fatalf("enterprise before checkout %+v %+v", s, s.EnterpriseSettings)
	}
	if status, out := f.checkout(strangerToken, subject, "enterprise", "monthly", 0); status != http.StatusForbidden {
		t.Fatalf("checkout by a stranger: %d %v", status, out)
	}
	if status, out := f.checkout(ownerToken, subject, "pro", "monthly", 0); status != http.StatusUnprocessableEntity {
		t.Fatalf("pro for an enterprise: %d %v", status, out)
	}
	// An organization of the enterprise is counted with the enterprise, not
	// on its own, once Enterprise covers it.
	if s := f.mustSpace(ownerToken, namespaceOf(org.NamespaceID)); s.People != 13 || s.RequiredQuantity != 13 {
		t.Fatalf("organization before Enterprise %+v", s)
	}
	// Fewer bundles than the people need buys what they need.
	id := f.subscribe(ownerToken, subject, "enterprise", "monthly", 1)
	sub := f.fake.Subscription(id)
	if sub.PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierEnterprise, Interval: domain.BillingMonthly, Promo: true}) || sub.Quantity != 2 || sub.CustomID != subject.String() {
		t.Fatalf("enterprise subscription %+v", sub)
	}
	// Enterprise has no storage limit: its organizations are measured only.
	for _, o := range []domain.Organization{org, second} {
		if plan, included := f.plan(o.NamespaceID); plan != "" || included != 0 {
			t.Fatalf("organization of the enterprise: %q %d", plan, included)
		}
		if s := f.mustSpace(ownerToken, namespaceOf(o.NamespaceID)); s.CoveredBy != domain.BillingTierEnterprise || s.People != 0 || s.RequiredQuantity != 0 {
			t.Fatalf("organization of the enterprise not covered: %+v", s)
		}
	}
	if status, out := f.checkout(ownerToken, namespaceOf(org.NamespaceID), "pro", "monthly", 0); status != http.StatusConflict {
		t.Fatalf("Pro for an organization Enterprise covers: %d %v", status, out)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, enterprise.ID); err != nil {
		t.Fatalf("settings with Enterprise: %v", err)
	}

	// Ten more people are let in at once.
	f.addWriters(owner, second, 10)
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	s = f.mustSpace(ownerToken, subject)
	if s.People != 23 || s.RequiredQuantity != 3 || s.Subscription == nil || s.Subscription.ShortfallDueAt == nil || s.NextBillingAt == nil || !s.Subscription.ShortfallDueAt.Equal(*s.NextBillingAt) {
		t.Fatalf("short of bundles %+v %+v", s, s.Subscription)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, enterprise.ID); err != nil {
		t.Fatalf("settings before the payment the bundles are due by: %v", err)
	}
	// Past that payment, settings stop changing until the bundles are
	// approved; uploads and sign-ins go on.
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET shortfall_due_at=now()-interval '1 minute' WHERE subscription_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, enterprise.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("settings past the due payment: %v", err)
	}
	if s := f.mustSpace(ownerToken, subject); s.EnterpriseSettings.Open || s.EnterpriseSettings.Reason != "bundles" {
		t.Fatalf("settings past the due payment %+v", s.EnterpriseSettings)
	}
	if plan, _ := f.plan(org.NamespaceID); plan != "" {
		t.Fatalf("the shortfall changed storage: %q", plan)
	}
	status, out := f.call("POST", "/api/v1/billing/quantity", ownerToken, map[string]any{"subject": subject, "quantity": 0}, nil)
	if status != 200 || !strings.HasPrefix(out["approve_url"].(string), "https://www.sandbox.paypal.com/") {
		t.Fatalf("bundles %d %v", status, out)
	}
	if body := string(f.fake.Bodies["POST /v1/billing/subscriptions/"+id+"/revise"]); !strings.Contains(body, `"quantity":"3"`) || strings.Contains(body, "plan_id") {
		t.Fatalf("revision sent %s", body)
	}
	f.fake.ApproveRevision(id)
	if status, out := f.call("POST", "/api/v1/billing/confirm", ownerToken, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatalf("confirm after the revision %d %v", status, out)
	}
	s = f.mustSpace(ownerToken, subject)
	if s.Subscription == nil || s.Subscription.Quantity != 3 || s.Subscription.ShortfallDueAt != nil || !s.EnterpriseSettings.Open || s.Storage.LimitBytes != 0 || s.Entitlement.Quantity != 3 {
		t.Fatalf("after approving the bundles %+v %+v", s, s.Subscription)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, enterprise.ID); err != nil {
		t.Fatalf("settings after approving the bundles: %v", err)
	}
	if plan, _ := f.plan(second.NamespaceID); plan != "" {
		t.Fatalf("storage after approving the bundles: %q", plan)
	}
}

// An enterprise that existed before billing started keeps its settings open
// for the grace period without a subscription; one made later has none.
func TestPGBillingEnterpriseGrace(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, ownerToken := f.login("grace-owner")
	old, err := f.ids.CreateEnterprise(f.ctx, owner, "Old Group", "old-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, `UPDATE enterprises SET record=jsonb_set(record,'{created_at}',to_jsonb('2020-01-01T00:00:00Z'::text)) WHERE id=$1`, old.ID); err != nil {
		t.Fatal(err)
	}
	fresh, err := f.ids.CreateEnterprise(f.ctx, owner, "New Group", "new-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, old.ID); err != nil {
		t.Fatalf("an enterprise from before billing: %v", err)
	}
	s := f.mustSpace(ownerToken, enterpriseOf(old.ID))
	if !s.EnterpriseSettings.Open || s.EnterpriseSettings.GraceUntil == nil {
		t.Fatalf("grace %+v", s.EnterpriseSettings)
	}
	if err := f.billing.RequireEnterpriseSettings(f.ctx, fresh.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("an enterprise made after billing: %v", err)
	}
	// After the grace the old one needs Enterprise too.
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_state SET value=now()-interval '31 days' WHERE key='started_at'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.db.Exec(context.Background(), `UPDATE billing_state SET value=now()-interval '1 hour' WHERE key='started_at'`)
	})
	if err := f.billing.RequireEnterpriseSettings(f.ctx, old.ID); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("after the grace: %v", err)
	}
}

// A configured plan whose prices at PayPal differ from the server's refuses
// checkout instead of charging another amount.
func TestPGBillingRefusesAPlanWithOtherPrices(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	key := domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true}
	f.fake.PlanPrices[paypaltest.PlanID(key)] = domain.BillingCyclePrice{FixedCents: 100}
	client, _ := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: f.fake.URL})
	billing, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: paypaltest.Plans(), Promotion: domain.BillingPromotion{Until: time.Now().Add(time.Hour)}, ReturnURL: "https://cxthub.test/settings/billing"})
	if err != nil {
		t.Fatal(err)
	}
	mismatched, err := billing.VerifyPlans(f.ctx)
	if err != nil || len(mismatched) != 1 || !strings.HasPrefix(mismatched[0], key.EnvName()) {
		t.Fatalf("mismatched %v %v", mismatched, err)
	}
	u, _ := f.login("priced")
	_, org := f.organization(u, "Priced Org")
	enterprise, err := f.ids.CreateEnterprise(f.ctx, u, "Priced Group", "priced-group-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := billing.Checkout(f.ctx, u.ID, domain.BillingCheckout{Subject: org, Tier: domain.BillingTierPro, Interval: domain.BillingMonthly}); !errors.Is(err, domain.ErrBillingPlanUnverified) {
		t.Fatalf("checkout on a plan with other prices: %v", err)
	}
	// A tier is sold on all its plans or on none, as the catalog says: its
	// annual plan, whose prices match, is refused too.
	if _, err := billing.Checkout(f.ctx, u.ID, domain.BillingCheckout{Subject: org, Tier: domain.BillingTierPro, Interval: domain.BillingAnnual}); !errors.Is(err, domain.ErrBillingPlanUnverified) {
		t.Fatalf("checkout on another plan of a tier the catalog marks unavailable: %v", err)
	}
	if _, err := billing.Checkout(f.ctx, u.ID, domain.BillingCheckout{Subject: enterpriseOf(enterprise.ID), Tier: domain.BillingTierEnterprise, Interval: domain.BillingMonthly}); err != nil {
		t.Fatalf("checkout on a verified plan: %v", err)
	}
	if catalog := billing.Catalog(); catalog.Plans[2].Terms.Tier != domain.BillingTierPro || catalog.Plans[2].Available || !catalog.Plans[3].Available || !catalog.Plans[1].Available {
		t.Fatalf("catalog availability %+v", catalog.Plans)
	}
}

// Two checkouts started before either was approved, or an old approval link
// used after the promotion was had: the second activation is cancelled at
// PayPal and grants nothing.
func TestPGBillingSupersededActivationGrantsNothing(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, token := f.login("twice")
	_, subject := f.organization(owner, "Twice Org")
	checkout := func(interval string) string {
		t.Helper()
		status, out := f.checkout(token, subject, "pro", interval, 0)
		if status != 200 {
			t.Fatalf("checkout %d %v", status, out)
		}
		return out["subscription_id"].(string)
	}
	first, second := checkout("monthly"), checkout("annual")
	for _, id := range []string{first, second} {
		f.fake.Approve(id, time.Now())
	}
	if status, _ := f.call("POST", "/api/v1/billing/confirm", token, map[string]any{"subscription_id": first}, nil); status != 200 {
		t.Fatal("first confirmation", status)
	}
	// While PayPal does not apply the cancellation, nothing is stored and the
	// subscription still grants nothing.
	f.fake.IgnoreCancel = true
	if status, out := f.call("POST", "/api/v1/billing/confirm", token, map[string]any{"subscription_id": second}, nil); status != http.StatusBadGateway {
		t.Fatalf("confirmation while PayPal keeps it active: %d %v", status, out)
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", second); err != nil || stored.Status != domain.BillingApprovalPending || stored.Entitles(time.Now()) {
		t.Fatalf("stored while PayPal keeps it active: %+v %v", stored, err)
	}
	f.fake.IgnoreCancel = false
	if status, _ := f.call("POST", "/api/v1/billing/confirm", token, map[string]any{"subscription_id": second}, nil); status != 200 {
		t.Fatal("second confirmation", status)
	}
	if f.fake.Subscription(second).Status != domain.BillingCancelled || f.fake.Subscription(first).Status != domain.BillingActive {
		t.Fatalf("at PayPal: first %s, second %s", f.fake.Subscription(first).Status, f.fake.Subscription(second).Status)
	}
	s := f.mustSpace(token, subject)
	if s.Entitlement.SubscriptionID != first || s.Entitlement.Tier != domain.BillingTierPro {
		t.Fatalf("entitlement %+v", s.Entitlement)
	}
	stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", second)
	if err != nil || stored.Status != domain.BillingCancelled || stored.CurrentPeriodEnd != nil || stored.Entitles(time.Now()) {
		t.Fatalf("superseded subscription %+v %v", stored, err)
	}
}

// The launch promotion is also once for each PayPal account that pays: two
// people's spaces paid by one PayPal account get it once, whichever CXTHub
// account checked out. Two activations at the same moment are decided by the
// unique index on the payer's promotion.
func TestPGBillingPromotionOnceForEachPayPalPayer(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	_, aliceToken := f.login("payer-alice")
	_, bobToken := f.login("payer-bob")
	alice := personalSpace(t, f.overview(aliceToken)).Subject
	bob := personalSpace(t, f.overview(bobToken)).Subject
	payer := "PAYER" + strings.ToUpper(domain.NewID("")[:8])
	start := func(token string, subject domain.BillingSubject) string {
		t.Helper()
		status, out := f.checkout(token, subject, "pro", "monthly", 0)
		if status != 200 {
			t.Fatalf("checkout %v: %d %v", subject, status, out)
		}
		id := out["subscription_id"].(string)
		if f.fake.Subscription(id).PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true}) {
			t.Fatal("the checkout did not get the promotion")
		}
		f.fake.Approve(id, time.Now())
		f.fake.SetPayer(id, payer)
		return id
	}
	first, second := start(aliceToken, alice), start(bobToken, bob)
	for _, c := range []struct {
		token, id string
	}{{aliceToken, first}, {bobToken, second}} {
		if status, out := f.call("POST", "/api/v1/billing/confirm", c.token, map[string]any{"subscription_id": c.id}, nil); status != 200 {
			t.Fatalf("confirm %s: %d %v", c.id, status, out)
		}
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", first); err != nil || stored.Status != domain.BillingActive || stored.PayerID != payer {
		t.Fatalf("the first promotion %+v %v", stored, err)
	}
	if f.fake.Subscription(second).Status != domain.BillingCancelled {
		t.Fatalf("the payer's second promotion at PayPal: %s", f.fake.Subscription(second).Status)
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", second); err != nil || stored.Entitles(time.Now()) {
		t.Fatalf("the payer's second promotion %+v %v", stored, err)
	}
	// The index refuses a second activated promotion of the payer, as when
	// both activations are read at the same moment.
	now := time.Now().UTC()
	race := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: bob, CreatedBy: "payer-bob", PlanID: "P-TEST",
		Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingCancelled, Promo: true, ActivatedAt: &now, PayerID: payer}
	if _, err := f.st.SaveBillingSubscription(f.ctx, race); !errors.Is(err, domain.ErrPromotionPayerUsed) {
		t.Fatalf("a second activated promotion of the payer was stored: %v", err)
	}
	race.Promo = false
	if _, err := f.st.SaveBillingSubscription(f.ctx, race); err != nil {
		t.Fatalf("a regular subscription of the payer: %v", err)
	}
}

// A promotion checkout started while the promotion ran, but approved after it
// ended and its grace passed, is refused when it activates: it would
// otherwise have the promotion's price for good.
func TestPGBillingPromotionEndsAtActivation(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(time.Hour))
	owner, token := f.login("late")
	_, subject := f.organization(owner, "Late Org")
	status, out := f.checkout(token, subject, "pro", "monthly", 0)
	if status != 200 {
		t.Fatalf("checkout %d %v", status, out)
	}
	id := out["subscription_id"].(string)
	if f.fake.Subscription(id).PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true}) {
		t.Fatal("the checkout did not get the promotion")
	}
	f.fake.Approve(id, time.Now())
	// The same server, its promotion over for longer than the grace.
	client, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: f.fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	ended := time.Now().Add(-domain.BillingPromotionActivationGrace - time.Minute)
	later, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: paypaltest.Plans(), Promotion: domain.BillingPromotion{Until: ended}, ReturnURL: "https://cxthub.test/settings/billing", EnterpriseGrace: app.DefaultEnterpriseGrace})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := later.Confirm(f.ctx, owner.ID, id); err != nil {
		t.Fatal(err)
	}
	if f.fake.Subscription(id).Status != domain.BillingCancelled {
		t.Fatalf("PayPal still holds the late promotion: %s", f.fake.Subscription(id).Status)
	}
	stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
	if err != nil || stored.Status != domain.BillingCancelled || stored.CurrentPeriodEnd != nil || stored.Entitles(time.Now()) {
		t.Fatalf("the late promotion %+v %v", stored, err)
	}
	// One that PayPal says activated before the grace ended activates,
	// however late the server reads it.
	// (Another account: the promotion is once for each account that pays.)
	earlyOwner, earlyToken := f.login("early")
	_, other := f.organization(earlyOwner, "Early Org")
	status, out = f.checkout(earlyToken, other, "pro", "monthly", 0)
	if status != 200 {
		t.Fatalf("checkout %d %v", status, out)
	}
	early := out["subscription_id"].(string)
	f.fake.Approve(early, time.Now().Add(-domain.BillingPromotionActivationGrace-2*time.Minute))
	if _, err := later.Confirm(f.ctx, earlyOwner.ID, early); err != nil {
		t.Fatal(err)
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", early); err != nil || stored.Status != domain.BillingActive || !stored.Entitles(time.Now()) {
		t.Fatalf("a promotion PayPal activated within the grace, read late %+v %v", stored, err)
	}
	// Within the grace, it activates.
	status, out = f.checkout(token, subject, "pro", "monthly", 0)
	if status != 200 {
		t.Fatalf("checkout %d %v", status, out)
	}
	if id = out["subscription_id"].(string); f.fake.Subscription(id).PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true}) {
		t.Fatal("the second checkout did not get the promotion")
	}
	f.fake.Approve(id, time.Now())
	within, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: paypaltest.Plans(), Promotion: domain.BillingPromotion{Until: time.Now().Add(-time.Minute)}, ReturnURL: "https://cxthub.test/settings/billing", EnterpriseGrace: app.DefaultEnterpriseGrace})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := within.Confirm(f.ctx, owner.ID, id); err != nil {
		t.Fatal(err)
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id); err != nil || stored.Status != domain.BillingActive || !stored.Entitles(time.Now()) {
		t.Fatalf("a promotion activated within the grace %+v %v", stored, err)
	}
}

// A subscription the server holds as active, which PayPal has since
// cancelled (the webhook was lost), does not refuse a new checkout.
func TestPGBillingCheckoutReadsAStaleSubscriptionAgain(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, token := f.login("stale")
	_, subject := f.organization(owner, "Stale Org")
	id := f.subscribe(token, subject, "pro", "monthly", 0)
	f.fake.SetStatus(id, domain.BillingCancelled)
	if status, out := f.checkout(token, subject, "pro", "annual", 0); status != 200 {
		t.Fatalf("checkout after a lost cancellation webhook: %d %v", status, out)
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id); err != nil || stored.Status != domain.BillingCancelled {
		t.Fatalf("the stale subscription was not read again: %+v %v", stored, err)
	}
}

// The annual first-year offers are a trial cycle at the discount, then the
// regular annual price, for the space's seats.
func TestPGBillingAnnualPromotionIsActive(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, token := f.login("annual")
	_, subject := f.organization(owner, "Annual Org")
	id := f.subscribe(token, subject, "pro", "annual", 0)
	sub := f.fake.Subscription(id)
	if sub.PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingAnnual, Promo: true}) || sub.Status != domain.BillingActive {
		t.Fatalf("annual promotion %+v", sub)
	}
	s := f.mustSpace(token, subject)
	if s.Entitlement.Tier != domain.BillingTierPro || s.Subscription == nil || !s.Subscription.Promo || s.Subscription.Interval != domain.BillingAnnual || s.NextBillingAt == nil || s.NextBillingAt.Before(time.Now().AddDate(0, 11, 0)) {
		t.Fatalf("annual space %+v", s)
	}
	// The discounted year is the one under way: the next payment is the
	// regular one, and reading it asks PayPal nothing.
	asked := func() (n int) {
		for request, count := range f.fake.Requests {
			if strings.HasPrefix(request, "GET ") {
				n += count
			}
		}
		return n
	}
	before := asked()
	if s := f.mustSpace(token, subject); s.Subscription.NextPaymentCents != 8000 || asked() != before {
		t.Fatalf("next payment %d, %d questions to PayPal", s.Subscription.NextPaymentCents, asked()-before)
	}
	// No amount from a price list PayPal did not confirm, nor for a plan that
	// is no longer the configured one.
	client, _ := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: f.fake.URL})
	plans := paypaltest.Plans()
	for _, verify := range []bool{false, true} {
		if verify {
			plans[domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingAnnual, Promo: true}] = "P-ANOTHER"
		}
		other, err := app.NewBillingService(client, f.st, app.BillingConfig{Plans: plans, Promotion: domain.BillingPromotion{Until: time.Now().Add(time.Hour)}, ReturnURL: "https://cxthub.test/settings/billing"})
		if err != nil {
			t.Fatal(err)
		}
		if verify {
			_, _ = other.VerifyPlans(f.ctx)
		}
		o, err := other.Overview(f.ctx, owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		if s, ok := space(o, subject); !ok || s.Subscription == nil || s.NextBillingAt == nil || s.Subscription.NextPaymentCents != 0 {
			t.Fatalf("an amount the server is not certain of (verified %v): %+v", verify, s.Subscription)
		}
	}
	f.fake.SetStatus(id, domain.BillingSuspended)
	if status, out := f.webhook(paypaltest.Event(domain.NewID("WH-"), "BILLING.SUBSCRIPTION.SUSPENDED", id, true)); status != 200 {
		t.Fatalf("webhook %d %v", status, out)
	}
	if s := f.mustSpace(token, subject); s.Subscription == nil || s.Subscription.NextPaymentCents != 0 {
		t.Fatalf("a suspended subscription has a next payment %+v", s.Subscription)
	}
}

// An operator's grant follows the billing units: a personal space or an
// organization is given Pro without payment, for at least the seats its
// writers need, its storage follows, and a checkout is refused while the
// grant lasts.
func TestPGBillingOperatorGrant(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, token := f.login("operator-owned")
	personal := personalSpace(t, f.overview(token)).Subject
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: personal, Quantity: -1, Actor: "test-operator"}, time.Now().UTC()); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a grant of fewer than no seats: %v", err)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: personal, Quantity: 1001, Actor: "test-operator"}, time.Now().UTC()); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a grant past the contract limit: %v", err)
	}
	personalGrant, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: personal, Quantity: 3, Actor: "test-operator"}, time.Now().UTC())
	if err != nil {
		t.Fatalf("Pro granted to a personal space: %v", err)
	}
	if plan, included := f.plan(personal.ID); plan != "pro" || included != 30*domain.GiB || personalGrant.Quantity != 3 {
		t.Fatalf("granted personal space %q %d %+v", plan, included, personalGrant)
	}
	if _, err := app.RevokeBillingGrant(f.ctx, f.st, personalGrant.SubscriptionID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	org, err := f.ids.CreateOrganization(f.ctx, owner, "Granted Org", "granted-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	subject := namespaceOf(org.NamespaceID)
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: subject, Tier: domain.BillingTierEnterprise, Actor: "test-operator"}, time.Now().UTC()); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("Enterprise granted to an organization: %v", err)
	}
	grant, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: subject, Actor: "test-operator"}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if plan, included := f.plan(subject.ID); plan != "pro" || included != 10*domain.GiB {
		t.Fatalf("granted organization %q %d", plan, included)
	}
	s := f.mustSpace(token, subject)
	if s.Entitlement.Tier != domain.BillingTierPro || s.PayerLeft || s.Subscription == nil || s.Subscription.Provider != domain.BillingProviderOperator || s.Subscription.NextPaymentCents != 0 {
		t.Fatalf("granted overview %+v", s)
	}
	if status, out := f.checkout(token, subject, "pro", "monthly", 0); status != http.StatusConflict || errorCode(out) != "subscription_exists" {
		t.Fatalf("checkout over a grant: %d %v", status, out)
	}
	if _, err := app.RevokeBillingGrant(f.ctx, f.st, grant.SubscriptionID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if plan, _ := f.plan(subject.ID); plan != "" {
		t.Fatalf("after the grant %q", plan)
	}
	// A grant that has ended no longer holds the space.
	until := time.Now().UTC().Add(time.Second)
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: subject, Until: &until, Actor: "test-operator"}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET current_period_end=now()-interval '1 minute' WHERE provider='operator' AND subject_id=$1 AND status='ACTIVE'`, subject.ID); err != nil {
		t.Fatal(err)
	}
	if status, out := f.checkout(token, subject, "pro", "monthly", 0); status != 200 {
		t.Fatalf("checkout after a grant ended: %d %v", status, out)
	}
}
