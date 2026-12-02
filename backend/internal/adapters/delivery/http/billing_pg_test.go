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
	fake := paypaltest.New()
	t.Cleanup(fake.Close)
	client, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret, WebhookID: paypaltest.WebhookID, APIBase: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	billing, err := app.NewBillingService(client, st, app.BillingConfig{Plans: paypaltest.Plans(), Promotion: domain.BillingPromotion{Until: promotion}, ReturnURL: "https://cxthub.test/settings/billing"})
	if err != nil {
		t.Fatal(err)
	}
	if mismatched, err := billing.VerifyPlans(ctx); err != nil || len(mismatched) != 0 {
		t.Fatalf("plans: %v %v", mismatched, err)
	}
	ids := app.NewIdentityService(auth.NewDevVerifier(), st)
	server := NewServer(app.NewService(st, st, st), ids)
	server.SetBilling(billing)
	ids.SetSeatPolicy(billing)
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

// A checkout, its confirmation, the webhook, cancellation, the end of a
// cancelled period, and the storage and seats that follow from each.
func TestPGBillingSubscriptionLifecycle(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("alice")
	_, bobToken := f.login("bob")

	if status, out := f.call("GET", "/api/v1/billing/plans", "", nil, nil); status != 200 || out["promotion_active"] != true || len(out["plans"].([]any)) != 4 {
		t.Fatalf("plans %d %v", status, out)
	}
	if _, err := f.st.ApplyBillingPolicies(f.ctx, alice.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	o := f.overview(aliceToken)
	if o.Entitlement.Tier != domain.BillingTierFree || o.Seats != (domain.BillingSeatUsage{Used: 1, Unlimited: true}) || !o.PromotionEligible {
		t.Fatalf("free overview %+v", o)
	}
	if s := personalSpace(t, o); s.Plan != "free" || s.LimitBytes != domain.GiB {
		t.Fatalf("free space %+v", s)
	}

	// A client cannot name an amount, only a tier, an interval and people.
	if status, _ := f.call("POST", "/api/v1/billing/checkout", aliceToken, map[string]any{"tier": "pro", "interval": "monthly", "seats": 4, "amount": "0.01"}, nil); status != http.StatusBadRequest {
		t.Fatalf("checkout with an amount: %d", status)
	}
	if status, out := f.call("POST", "/api/v1/billing/checkout", aliceToken, map[string]any{"tier": "basic", "interval": "monthly", "seats": 6}, nil); status != http.StatusUnprocessableEntity {
		t.Fatalf("basic for six: %d %v", status, out)
	}
	status, out := f.call("POST", "/api/v1/billing/checkout", aliceToken, map[string]any{"tier": "pro", "interval": "monthly", "seats": 4}, nil)
	if status != 200 || !strings.HasPrefix(out["approve_url"].(string), "https://www.sandbox.paypal.com/") {
		t.Fatalf("checkout %d %v", status, out)
	}
	id := out["subscription_id"].(string)
	created := f.fake.Subscription(id)
	if created.PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Promo: true}) || created.Quantity != 4 || created.CustomID != alice.ID {
		t.Fatalf("PayPal subscription %+v", created)
	}

	// Another account cannot take the subscription over.
	f.fake.Approve(id, time.Now())
	if status, out := f.call("POST", "/api/v1/billing/confirm", bobToken, map[string]any{"subscription_id": id}, nil); status != http.StatusForbidden {
		t.Fatalf("confirm by another account: %d %v", status, out)
	}
	stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
	if err != nil || stored.AccountID != alice.ID || stored.Status != domain.BillingApprovalPending {
		t.Fatalf("stored after the refused confirmation %+v %v", stored, err)
	}

	if status, out := f.call("POST", "/api/v1/billing/confirm", aliceToken, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatalf("confirm %d %v", status, out)
	}
	o = f.overview(aliceToken)
	if o.Entitlement.Tier != domain.BillingTierPro || o.Seats.Limit != 4 || o.NextBillingAt == nil || o.Subscription == nil || !o.Subscription.Promo || o.PromotionEligible {
		t.Fatalf("pro overview %+v", o)
	}
	if s := personalSpace(t, o); s.Plan != "pro" || s.LimitBytes != 100*domain.GiB {
		t.Fatalf("pro space %+v", s)
	}
	if status, out := f.call("POST", "/api/v1/billing/checkout", aliceToken, map[string]any{"tier": "unlimited", "interval": "monthly", "seats": 10}, nil); status != http.StatusConflict || errorCode(out) != "subscription_exists" {
		t.Fatalf("second checkout %d %v", status, out)
	}

	// Webhooks: a forged one is refused and leaves nothing; a verified one is
	// processed once, however often it arrives.
	f.fake.SetStatus(id, domain.BillingSuspended)
	forged := paypaltest.Event(domain.NewID("WH-"), "BILLING.SUBSCRIPTION.SUSPENDED", id, false)
	if status, out := f.webhook(forged); status != http.StatusBadRequest || errorCode(out) != "webhook_unverified" {
		t.Fatalf("forged webhook %d %v", status, out)
	}
	if o := f.overview(aliceToken); o.Entitlement.Tier != domain.BillingTierPro {
		t.Fatalf("a forged webhook changed the plan: %+v", o.Entitlement)
	}
	suspended := paypaltest.Event(domain.NewID("WH-"), "BILLING.SUBSCRIPTION.SUSPENDED", id, true)
	if status, out := f.webhook(suspended); status != 200 || out["accepted"] != true {
		t.Fatalf("webhook %d %v", status, out)
	}
	o = f.overview(aliceToken)
	if o.Entitlement.Tier != domain.BillingTierFree || personalSpace(t, o).Plan != "free" {
		t.Fatalf("suspended subscription still entitles: %+v", o)
	}
	reads := f.fake.Requests["GET /v1/billing/subscriptions/"+id]
	f.fake.SetStatus(id, domain.BillingActive)
	if status, _ := f.webhook(suspended); status != 200 {
		t.Fatalf("repeated webhook %d", status)
	}
	if f.fake.Requests["GET /v1/billing/subscriptions/"+id] != reads || f.events(f.eventID(suspended)) != 1 || f.overview(aliceToken).Entitlement.Tier != domain.BillingTierFree {
		t.Fatal("a repeated event was processed again")
	}
	f.fake.Approve(id, time.Now())
	if status, _ := f.webhook(paypaltest.Event(domain.NewID("WH-"), "PAYMENT.SALE.COMPLETED", id, true)); status != 200 {
		t.Fatalf("payment webhook %d", status)
	}
	if o := f.overview(aliceToken); o.Entitlement.Tier != domain.BillingTierPro || o.NextBillingAt == nil {
		t.Fatalf("payment webhook did not restore the plan: %+v", o)
	}

	// Seats: four people with write access, then a fifth is refused.
	repo, err := f.ids.CreateRepository(f.ctx, alice, "billing-seats-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	people := make([]domain.User, 4)
	for i := range people {
		people[i], _ = f.login("writer")
	}
	for _, p := range people[:3] {
		invite, err := f.ids.Invite(f.ctx, alice.ID, repo.ID, p.Email, domain.RoleMember, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ids.AcceptInvite(f.ctx, p, invite.Token); err != nil {
			t.Fatal(err)
		}
	}
	if o := f.overview(aliceToken); o.Seats != (domain.BillingSeatUsage{Used: 4, Limit: 4}) {
		t.Fatalf("seats %+v", o.Seats)
	}
	if _, err := f.ids.Invite(f.ctx, alice.ID, repo.ID, people[3].Email, domain.RoleMember, 0); !errors.Is(err, domain.ErrSeatLimit) {
		t.Fatalf("invitation past the seats: %v", err)
	}
	// A reader takes no seat.
	readerInvite, err := f.ids.Invite(f.ctx, alice.ID, repo.ID, people[3].Email, domain.RoleViewer, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.AcceptInvite(f.ctx, people[3], readerInvite.Token); err != nil {
		t.Fatal(err)
	}
	// Making the reader a writer is refused, and changes nothing.
	if err := f.ids.UpdateMemberRole(f.ctx, alice.ID, repo.ID, people[3].ID, domain.RoleMember); !errors.Is(err, domain.ErrSeatLimit) {
		t.Fatalf("promotion past the seats: %v", err)
	}
	if role, _ := f.ids.RoleOf(f.ctx, repo.ID, people[3].ID); role != domain.RoleViewer {
		t.Fatalf("refused promotion left role %s", role)
	}
	// Existing writers keep writing; a writer who becomes a reader frees a seat.
	if err := f.ids.UpdateMemberRole(f.ctx, alice.ID, repo.ID, people[0].ID, domain.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if err := f.ids.UpdateMemberRole(f.ctx, alice.ID, repo.ID, people[3].ID, domain.RoleMember); err != nil {
		t.Fatalf("promotion into a freed seat: %v", err)
	}
	// The binding check is at acceptance: a link made while a seat was free
	// is refused once the seats are taken.
	if err := f.ids.UpdateMemberRole(f.ctx, alice.ID, repo.ID, people[3].ID, domain.RoleViewer); err != nil {
		t.Fatal(err)
	}
	link, err := f.ids.Invite(f.ctx, alice.ID, repo.ID, "", domain.RoleMember, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ids.UpdateMemberRole(f.ctx, alice.ID, repo.ID, people[0].ID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.AcceptInvite(f.ctx, people[3], link.Token); !errors.Is(err, domain.ErrSeatLimit) {
		t.Fatalf("acceptance past the seats: %v", err)
	}
	inviteURL := "/api/v1/repositories/" + repo.ID + "/invites"
	if status, out := f.call("POST", inviteURL, aliceToken, map[string]any{"email": "someone-" + domain.NewID("")[:8] + "@example.test", "role": "member"}, nil); status != http.StatusPaymentRequired || errorCode(out) != "seat_limit" {
		t.Fatalf("HTTP invitation past the seats: %d %v", status, out)
	}

	// More people: PayPal asks the subscriber to approve, then it lands.
	if status, out := f.call("POST", "/api/v1/billing/seats", aliceToken, map[string]any{"seats": 2}, nil); status != http.StatusUnprocessableEntity {
		t.Fatalf("fewer seats than writers: %d %v", status, out)
	}
	if status, out := f.call("POST", "/api/v1/billing/seats", aliceToken, map[string]any{"seats": 11}, nil); status != http.StatusUnprocessableEntity {
		t.Fatalf("more than the launch offer's cap: %d %v", status, out)
	}
	status, out = f.call("POST", "/api/v1/billing/seats", aliceToken, map[string]any{"seats": 6}, nil)
	if status != 200 || out["approve_url"] == "" {
		t.Fatalf("seats %d %v", status, out)
	}
	f.fake.ApproveRevision(id)
	if status, _ := f.call("POST", "/api/v1/billing/confirm", aliceToken, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatal("confirm after the revision", status)
	}
	if o := f.overview(aliceToken); o.Seats.Limit != 6 {
		t.Fatalf("seats after the revision %+v", o.Seats)
	}
	if _, err := f.ids.AcceptInvite(f.ctx, people[3], link.Token); err != nil {
		t.Fatalf("acceptance into a bought seat: %v", err)
	}

	// Cancellation keeps the plan until the end of the period paid for.
	if status, out := f.call("POST", "/api/v1/billing/cancel", aliceToken, map[string]any{}, nil); status != 200 {
		t.Fatalf("cancel %d %v", status, out)
	}
	o = f.overview(aliceToken)
	if o.Entitlement.Tier != domain.BillingTierPro || o.EndsAt == nil || o.NextBillingAt != nil || f.fake.Subscription(id).Status != domain.BillingCancelled {
		t.Fatalf("cancelled overview %+v", o)
	}

	// The space holds 2 GiB; when the period ends it falls back to Free and is
	// read-only: uploads are refused, nothing is deleted.
	space := personalSpace(t, o)
	if _, err := f.db.Exec(f.ctx, `SELECT cxt_storage_apply($1,'blob:billing-test',2147483648,'test')`, space.NamespaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, `UPDATE billing_subscriptions SET current_period_end=now()-interval '1 minute' WHERE subscription_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	o = f.overview(aliceToken)
	if s := personalSpace(t, o); o.Entitlement.Tier != domain.BillingTierFree || s.Plan != "free" || s.State != "read_only" || s.CurrentBytes < 2*domain.GiB {
		t.Fatalf("after the period %+v %+v", o.Entitlement, s)
	}
	contentRepo := domain.HashContent([]byte(repo.ID))
	if _, err := f.st.PutRepo(f.ctx, domain.Repo{ID: contentRepo, RepositoryID: repo.ID, RemoteURL: "https://example.test/" + repo.ID, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"PUT /anchored-sessions/claude/session-1", "POST /push/chunks", "POST /push/objects", "POST /push/doc-jobs"} {
		method, suffix, _ := strings.Cut(route, " ")
		status, out := f.call(method, "/api/v1/repos/"+string(contentRepo)+suffix, aliceToken, map[string]any{}, nil)
		message, _ := out["error"].(map[string]any)["message"].(string)
		if status != http.StatusPaymentRequired || errorCode(out) != "storage_limit" || !strings.Contains(message, "free plan includes 1.0 GiB") {
			t.Fatalf("%s on a read-only space: %d %v", route, status, out)
		}
	}
	var held int64
	if err := f.db.QueryRow(f.ctx, `SELECT bytes FROM storage_usage_objects WHERE namespace_id=$1 AND object_key='blob:billing-test'`, space.NamespaceID).Scan(&held); err != nil || held != 2*domain.GiB {
		t.Fatalf("what the space holds was changed: %d %v", held, err)
	}

	// A later checkout gets the regular plan: the promotion is once.
	status, out = f.call("POST", "/api/v1/billing/checkout", aliceToken, map[string]any{"tier": "unlimited", "interval": "monthly", "seats": 12}, nil)
	if status != 200 {
		t.Fatalf("second subscription %d %v", status, out)
	}
	again := f.fake.Subscription(out["subscription_id"].(string))
	if again.PlanID != paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierUnlimited, Interval: domain.BillingMonthly}) || again.Quantity != 2 {
		t.Fatalf("second subscription %+v", again)
	}
	if _, err := f.db.Exec(f.ctx, `SELECT cxt_storage_apply($1,'blob:billing-test',0,'test')`, space.NamespaceID); err != nil {
		t.Fatal(err)
	}
}

func (f *billingPG) eventID(d paypaltest.Delivery) string {
	var e struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(d.Body, &e)
	return e.ID
}

// An organization's spaces take the plan of its best entitled owner, and a
// default role that would give every member write access is refused when
// the plan has no seats for them.
func TestPGBillingOrganizationSeatsAndPlans(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, ownerToken := f.login("org-owner")
	org, err := f.ids.CreateOrganization(f.ctx, owner, "Billing Org", "billing-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.CreateOrganizationRepository(f.ctx, owner, org.ID, "org-repo"); err != nil {
		t.Fatal(err)
	}
	member, _ := f.login("org-member")
	if err := f.ids.UpdateOrganizationMember(f.ctx, owner.ID, org.ID, member.ID, domain.OrganizationMember); err != nil {
		t.Fatalf("a member without write access takes no seat: %v", err)
	}
	policy, err := f.ids.GetOrganizationPolicy(f.ctx, owner.ID, org.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Free has no limit on people: the default role may give every member
	// write access.
	policy.DefaultRepositoryRole = domain.RoleMember
	if _, err := f.ids.UpdateOrganizationPolicy(f.ctx, owner.ID, policy); err != nil {
		t.Fatalf("a default role on Free: %v", err)
	}
	status, out := f.call("POST", "/api/v1/billing/checkout", ownerToken, map[string]any{"tier": "basic", "interval": "monthly", "seats": 2}, nil)
	if status != 200 {
		t.Fatalf("checkout %d %v", status, out)
	}
	id := out["subscription_id"].(string)
	f.fake.Approve(id, time.Now())
	if status, _ := f.call("POST", "/api/v1/billing/confirm", ownerToken, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatal("confirm", status)
	}
	o := f.overview(ownerToken)
	var orgPlan string
	for _, s := range o.Spaces {
		if s.Kind == "organization" && s.NamespaceID == org.NamespaceID {
			orgPlan = s.Plan
		}
	}
	if o.Seats != (domain.BillingSeatUsage{Used: 2, Limit: 2}) || orgPlan != "basic" {
		t.Fatalf("organization overview %+v (organization plan %q)", o.Seats, orgPlan)
	}
	// A paid plan's people are its quantity: a third writer is refused.
	third, _ := f.login("org-third")
	if err := f.ids.UpdateOrganizationMember(f.ctx, owner.ID, org.ID, third.ID, domain.OrganizationMember); !errors.Is(err, domain.ErrSeatLimit) {
		t.Fatalf("a third writer on Basic for two: %v", err)
	}
}

// A configured plan whose prices at PayPal differ from the server's refuses
// checkout instead of charging another amount.
func TestPGBillingRefusesAPlanWithOtherPrices(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	key := domain.BillingPlanKey{Tier: domain.BillingTierBasic, Interval: domain.BillingMonthly, Promo: true}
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
	if _, err := billing.Checkout(f.ctx, u.ID, domain.BillingCheckout{Tier: domain.BillingTierBasic, Interval: domain.BillingMonthly, Seats: 1}); !errors.Is(err, domain.ErrBillingPlanUnverified) {
		t.Fatalf("checkout on a plan with other prices: %v", err)
	}
	if _, err := billing.Checkout(f.ctx, u.ID, domain.BillingCheckout{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly, Seats: 3}); err != nil {
		t.Fatalf("checkout on a verified plan: %v", err)
	}
}

// Two checkouts started before either was approved, or an old approval link
// used after the promotion was had: the second activation is cancelled at
// PayPal and grants nothing.
func TestPGBillingSupersededActivationGrantsNothing(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	_, token := f.login("twice")
	checkout := func(tier string) string {
		t.Helper()
		status, out := f.call("POST", "/api/v1/billing/checkout", token, map[string]any{"tier": tier, "interval": "monthly", "seats": 3}, nil)
		if status != 200 {
			t.Fatalf("checkout %d %v", status, out)
		}
		return out["subscription_id"].(string)
	}
	first, second := checkout("pro"), checkout("basic")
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
	o := f.overview(token)
	if o.Entitlement.SubscriptionID != first || o.Entitlement.Tier != domain.BillingTierPro {
		t.Fatalf("entitlement %+v", o.Entitlement)
	}
	stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", second)
	if err != nil || stored.Status != domain.BillingCancelled || stored.CurrentPeriodEnd != nil || stored.Entitles(time.Now()) {
		t.Fatalf("superseded subscription %+v %v", stored, err)
	}
}

// Making a paying account an owner of someone else's organization borrows
// nothing from its plan and counts nobody against its seats; an
// organization's repository made by a member takes a seat.
func TestPGBillingOrganizationIsBilledToItsCreator(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	payer, payerToken := f.login("payer")
	status, out := f.call("POST", "/api/v1/billing/checkout", payerToken, map[string]any{"tier": "pro", "interval": "monthly", "seats": 3}, nil)
	if status != 200 {
		t.Fatalf("checkout %d %v", status, out)
	}
	id := out["subscription_id"].(string)
	f.fake.Approve(id, time.Now())
	if status, _ := f.call("POST", "/api/v1/billing/confirm", payerToken, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatal("confirm", status)
	}
	founder, founderToken := f.login("founder")
	status, out = f.call("POST", "/api/v1/billing/checkout", founderToken, map[string]any{"tier": "basic", "interval": "monthly", "seats": 2}, nil)
	if status != 200 {
		t.Fatalf("founder checkout %d %v", status, out)
	}
	basic := out["subscription_id"].(string)
	f.fake.Approve(basic, time.Now())
	if status, _ := f.call("POST", "/api/v1/billing/confirm", founderToken, map[string]any{"subscription_id": basic}, nil); status != 200 {
		t.Fatal("founder confirm", status)
	}
	org, err := f.ids.CreateOrganization(f.ctx, founder, "Borrowing Org", "borrowing-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ids.UpdateOrganizationMember(f.ctx, founder.ID, org.ID, payer.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	o := f.overview(payerToken)
	for _, s := range o.Spaces {
		if s.NamespaceID == org.NamespaceID {
			t.Fatalf("the payer is billed for an organization it was made an owner of: %+v", o.Spaces)
		}
	}
	if o.Seats.Used != 1 {
		t.Fatalf("the payer's seats count another's organization: %+v", o.Seats)
	}
	var plan string
	if err := f.db.QueryRow(f.ctx, `SELECT coalesce(plan,'') FROM storage_accounts WHERE namespace_id=$1`, org.NamespaceID).Scan(&plan); err != nil || plan != "basic" {
		t.Fatalf("the organization has plan %q, not its founder's basic: %v", plan, err)
	}
	// The founder's two seats hold the two owners: a member who creates a
	// repository would take a third.
	policy, err := f.ids.GetOrganizationPolicy(f.ctx, founder.ID, org.ID)
	if err != nil {
		t.Fatal(err)
	}
	policy.RepositoryCreation = "members"
	if _, err := f.ids.UpdateOrganizationPolicy(f.ctx, founder.ID, policy); err != nil {
		t.Fatal(err)
	}
	member, _ := f.login("org-creator")
	if err := f.ids.UpdateOrganizationMember(f.ctx, founder.ID, org.ID, member.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.CreateOrganizationRepository(f.ctx, member, org.ID, "members-repo"); !errors.Is(err, domain.ErrSeatLimit) {
		t.Fatalf("a member's repository past the seats: %v", err)
	}
	// When the founder stops being an owner, the organization is billed to
	// nobody: Free, counted on its own, and still not the payer's.
	if err := f.ids.UpdateOrganizationMember(f.ctx, founder.ID, org.ID, founder.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow(f.ctx, `SELECT coalesce(plan,'') FROM storage_accounts WHERE namespace_id=$1`, org.NamespaceID).Scan(&plan); err != nil || plan != "free" {
		t.Fatalf("an organization billed to nobody has plan %q: %v", plan, err)
	}
	for _, s := range f.overview(payerToken).Spaces {
		if s.NamespaceID == org.NamespaceID {
			t.Fatal("the payer became billed for the organization its founder left")
		}
	}
	// Billed to nobody it is on Free, which has no limit on people.
	another, _ := f.login("another-owner")
	if err := f.ids.UpdateOrganizationMember(f.ctx, payer.ID, org.ID, another.ID, domain.OrganizationOwner); err != nil {
		t.Fatalf("a second writer in an organization billed to nobody: %v", err)
	}
	// Making the founder an owner again brings the organization's people
	// into the founder's Basic for two, which must hold them all.
	if err := f.ids.UpdateOrganizationMember(f.ctx, payer.ID, org.ID, founder.ID, domain.OrganizationOwner); !errors.Is(err, domain.ErrSeatLimit) {
		t.Fatalf("an organization joined a plan without seats for its people: %v", err)
	}
	if err := f.ids.UpdateOrganizationMember(f.ctx, payer.ID, org.ID, another.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	if err := f.ids.UpdateOrganizationMember(f.ctx, payer.ID, org.ID, founder.ID, domain.OrganizationOwner); err != nil {
		t.Fatalf("an organization joining a plan with seats for its people: %v", err)
	}
}

// A subscription the server holds as active, which PayPal has since
// cancelled (the webhook was lost), does not refuse a new checkout.
func TestPGBillingCheckoutReadsAStaleSubscriptionAgain(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	_, token := f.login("stale")
	status, out := f.call("POST", "/api/v1/billing/checkout", token, map[string]any{"tier": "basic", "interval": "monthly", "seats": 1}, nil)
	if status != 200 {
		t.Fatalf("checkout %d %v", status, out)
	}
	id := out["subscription_id"].(string)
	f.fake.Approve(id, time.Now())
	if status, _ := f.call("POST", "/api/v1/billing/confirm", token, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatal("confirm", status)
	}
	f.fake.SetStatus(id, domain.BillingCancelled)
	if status, out := f.call("POST", "/api/v1/billing/checkout", token, map[string]any{"tier": "pro", "interval": "annual", "seats": 3}, nil); status != 200 {
		t.Fatalf("checkout after a lost cancellation webhook: %d %v", status, out)
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id); err != nil || stored.Status != domain.BillingCancelled {
		t.Fatalf("the stale subscription was not read again: %+v %v", stored, err)
	}
}

// The Basic and Pro first-year offers are flat (PayPal takes no tiered price
// in a trial cycle). Adding people needs consent, stays within the launch
// offer's cap, moves the subscription to the regular annual plan with the new
// quantity once PayPal's approval comes back, and keeps the promotion period.
func TestPGBillingFirstYearOfferAddsPeopleAtTheRegularPrice(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, token := f.login("first-year")
	if status, out := f.call("POST", "/api/v1/billing/checkout", token, map[string]any{"tier": "pro", "interval": "annual", "seats": 5}, nil); status != http.StatusUnprocessableEntity {
		t.Fatalf("an offer for more people than it covers: %d %v", status, out)
	}
	status, out := f.call("POST", "/api/v1/billing/checkout", token, map[string]any{"tier": "pro", "interval": "annual", "seats": 3}, nil)
	if status != 200 {
		t.Fatalf("checkout %d %v", status, out)
	}
	id := out["subscription_id"].(string)
	promo := paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingAnnual, Promo: true})
	regular := paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingAnnual})
	if sub := f.fake.Subscription(id); sub.PlanID != promo || strings.Contains(string(f.fake.Bodies["POST /v1/billing/subscriptions"]), "quantity") {
		t.Fatalf("flat checkout %+v %s", sub, f.fake.Bodies["POST /v1/billing/subscriptions"])
	}
	f.fake.Approve(id, time.Now())
	if status, _ := f.call("POST", "/api/v1/billing/confirm", token, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatal("confirm", status)
	}
	o := f.overview(token)
	if o.Entitlement.Tier != domain.BillingTierPro || o.Seats.Limit != 3 || o.Subscription == nil || !o.Subscription.Promo || o.Subscription.PromoEndsAt == nil {
		t.Fatalf("first-year offer %+v %+v", o.Entitlement, o.Subscription)
	}
	ends := *o.Subscription.PromoEndsAt

	if status, out := f.call("POST", "/api/v1/billing/seats", token, map[string]any{"seats": 4}, nil); status != http.StatusPreconditionRequired || errorCode(out) != "consent_required" {
		t.Fatalf("adding people without consent: %d %v", status, out)
	}
	if status, out := f.call("POST", "/api/v1/billing/seats", token, map[string]any{"seats": 11, "accept_regular_price": true}, nil); status != http.StatusUnprocessableEntity {
		t.Fatalf("past the launch offer's cap of ten: %d %v", status, out)
	}
	status, out = f.call("POST", "/api/v1/billing/seats", token, map[string]any{"seats": 4, "accept_regular_price": true}, nil)
	if status != 200 || out["approve_url"] == "" {
		t.Fatalf("adding a person %d %v", status, out)
	}
	if body := string(f.fake.Bodies["POST /v1/billing/subscriptions/"+id+"/revise"]); !strings.Contains(body, `"plan_id":"`+regular+`"`) || !strings.Contains(body, `"quantity":"4"`) {
		t.Fatalf("revision %s", body)
	}
	// Nothing changes before PayPal's approval comes back.
	if o := f.overview(token); o.Seats.Limit != 3 {
		t.Fatalf("seats before the approval %+v", o.Seats)
	}
	f.fake.ApproveRevision(id)
	if status, _ := f.call("POST", "/api/v1/billing/confirm", token, map[string]any{"subscription_id": id}, nil); status != 200 {
		t.Fatal("confirm after the revision", status)
	}
	o = f.overview(token)
	if o.Seats.Limit != 4 || o.Subscription.Promo || o.Subscription.Interval != domain.BillingAnnual || o.Subscription.PromoEndsAt == nil || !o.Subscription.PromoEndsAt.Equal(ends) {
		t.Fatalf("after the revision %+v %+v", o.Seats, o.Subscription)
	}
	stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
	if err != nil || stored.PlanID != regular || stored.Quantity != 4 || stored.AccountID != alice.ID {
		t.Fatalf("stored after the revision %+v %v", stored, err)
	}
	// Still in the first year: the cap of ten holds on the regular plan too.
	if status, out := f.call("POST", "/api/v1/billing/seats", token, map[string]any{"seats": 11}, nil); status != http.StatusUnprocessableEntity {
		t.Fatalf("past the cap on the regular plan in the first year: %d %v", status, out)
	}
	if status, out := f.call("POST", "/api/v1/billing/seats", token, map[string]any{"seats": 10}, nil); status != 200 || out["approve_url"] == "" {
		t.Fatalf("up to the cap: %d %v", status, out)
	}
}

// Free has no limit on the people with write access (user decision,
// 2026-12-02); its storage stays 1 GiB a space.
func TestPGBillingFreeInvitesAnyNumberOfWriters(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	owner, token := f.login("free-team")
	repo, err := f.ids.CreateRepository(f.ctx, owner, "free-team-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		writer, _ := f.login("free-writer")
		status, out := f.call("POST", "/api/v1/repositories/"+repo.ID+"/invites", token, map[string]any{"email": writer.Email, "role": "member"}, nil)
		if status != 200 {
			t.Fatalf("invitation %d on Free: %d %v", i, status, out)
		}
		if _, err := f.ids.AcceptInvite(f.ctx, writer, out["token"].(string)); err != nil {
			t.Fatalf("acceptance %d on Free: %v", i, err)
		}
	}
	if err := f.billing.Pass(f.ctx); err != nil {
		t.Fatal(err)
	}
	o := f.overview(token)
	if o.Seats != (domain.BillingSeatUsage{Used: 9, Unlimited: true}) {
		t.Fatalf("free seats %+v", o.Seats)
	}
	if s := personalSpace(t, o); s.Plan != "free" || s.LimitBytes != domain.GiB {
		t.Fatalf("free storage %+v", s)
	}
}
