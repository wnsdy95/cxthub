package paypal_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func client(t *testing.T, fake *paypaltest.Server, secret string) *paypal.Client {
	t.Helper()
	c, err := paypal.New(paypal.Config{Environment: paypal.Sandbox, ClientID: paypaltest.ClientID, ClientSecret: secret, WebhookID: paypaltest.WebhookID, APIBase: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Every plan is sold by quantity: Pro by the seat, Enterprise by the bundle.
// A subscription is created with the quantity bought, and never without one.
func TestEverySubscriptionIsCreatedWithItsQuantity(t *testing.T) {
	fake := paypaltest.New()
	defer fake.Close()
	c := client(t, fake, paypaltest.ClientSecret)
	plan := paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingAnnual, Promo: true})
	request := outbound.BillingSubscriptionRequest{PlanID: plan, Quantity: 3, CustomID: "namespace:ns_1", ReturnURL: "https://cxthub.test/r", CancelURL: "https://cxthub.test/c", RequestID: "checkout-seats"}
	created, err := c.CreateSubscription(context.Background(), request)
	if err != nil || created.Quantity != 3 || !strings.Contains(string(fake.Bodies["POST /v1/billing/subscriptions"]), `"quantity":"3"`) {
		t.Fatalf("Pro subscription %+v %v %s", created, err, fake.Bodies["POST /v1/billing/subscriptions"])
	}
	request.Quantity = 0
	if _, err := c.CreateSubscription(context.Background(), request); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a subscription without a quantity: %v", err)
	}
}

func TestNewRefusesIncompleteConfigurationWithoutEchoingValues(t *testing.T) {
	for _, cfg := range []paypal.Config{
		{Environment: "production", ClientID: "id", ClientSecret: "sekrit-value", WebhookID: "WH-1"},
		{Environment: paypal.Live, ClientSecret: "sekrit-value", WebhookID: "WH-1"},
		{Environment: paypal.Live, ClientID: "id", WebhookID: "WH-1"},
		{Environment: paypal.Live, ClientID: "id", ClientSecret: "sekrit-value", WebhookID: "not a webhook id"},
		{Environment: paypal.Sandbox, ClientID: "id", ClientSecret: "sekrit-value", WebhookID: "WH-1", APIBase: "https://evil.example.test"},
	} {
		_, err := paypal.New(cfg)
		if err == nil {
			t.Fatalf("%+v accepted", cfg.Environment)
		}
		if strings.Contains(err.Error(), "sekrit") || strings.Contains(err.Error(), "evil") {
			t.Fatalf("error echoes a value: %v", err)
		}
	}
}

func TestSubscriptionLifecycleAgainstTheStandIn(t *testing.T) {
	fake := paypaltest.New()
	defer fake.Close()
	c := client(t, fake, paypaltest.ClientSecret)
	ctx := context.Background()
	plan := paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierEnterprise, Interval: domain.BillingMonthly, Promo: true})
	created, err := c.CreateSubscription(ctx, outbound.BillingSubscriptionRequest{PlanID: plan, Quantity: 4, CustomID: "enterprise:ep_1", ReturnURL: "https://cxthub.test/settings/billing?paypal=return", CancelURL: "https://cxthub.test/settings/billing?paypal=cancel", RequestID: "checkout-1"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != domain.BillingApprovalPending || created.Quantity != 4 || created.CustomID != "enterprise:ep_1" || !strings.HasPrefix(created.ApproveURL, "https://www.sandbox.paypal.com/") {
		t.Fatalf("created %+v", created)
	}
	if body := string(fake.Bodies["POST /v1/billing/subscriptions"]); !strings.Contains(body, `"quantity":"4"`) || strings.Contains(body, "amount") || strings.Contains(body, "price") {
		t.Fatalf("checkout sent %s", body)
	}
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	fake.Approve(created.ID, now)
	read, err := c.GetSubscription(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.Status != domain.BillingActive || read.NextBillingTime == nil || !read.NextBillingTime.Equal(now.AddDate(0, 1, 0)) || read.ApproveURL != "" {
		t.Fatalf("read %+v", read)
	}
	revision, err := c.ReviseQuantity(ctx, outbound.BillingRevision{SubscriptionID: created.ID, Quantity: 5, ReturnURL: "https://cxthub.test/r", CancelURL: "https://cxthub.test/c"})
	if err != nil || revision.ApproveURL == "" || revision.Quantity != 5 {
		t.Fatalf("revision %+v %v", revision, err)
	}
	if err := c.CancelSubscription(ctx, created.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if err := c.CancelSubscription(ctx, created.ID, "again"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second cancellation: %v", err)
	}
	if _, err := c.GetSubscription(ctx, "I-NOSUCH"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown subscription: %v", err)
	}
	if _, err := c.GetSubscription(ctx, "../plans/P-1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a malformed ID reached a request path: %v", err)
	}
}

func TestASuspendedSubscriptionIsActivatedAgain(t *testing.T) {
	fake := paypaltest.New()
	defer fake.Close()
	c, ctx := client(t, fake, paypaltest.ClientSecret), context.Background()
	next := time.Date(2027, 3, 3, 10, 0, 0, 0, time.UTC)
	fake.Put(paypaltest.Subscription{ID: "I-PAUSE", PlanID: "P-1", Quantity: 3, Status: domain.BillingActive, NextBillingTime: &next})
	is := func(status domain.BillingStatus, billing *time.Time) {
		t.Helper()
		read, err := c.GetSubscription(ctx, "I-PAUSE")
		if err != nil || read.Status != status || read.Quantity != 3 || (read.NextBillingTime == nil) != (billing == nil) || (billing != nil && !read.NextBillingTime.Equal(*billing)) {
			t.Fatalf("%+v %v, want %s and next billing %v", read, err, status, billing)
		}
	}
	if err := c.ActivateSubscription(ctx, "I-PAUSE", "test"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("activating an active one: %v", err)
	}
	if err := c.SuspendSubscription(ctx, "I-PAUSE", "test"); err != nil {
		t.Fatal(err)
	}
	is(domain.BillingSuspended, nil)
	if err := c.SuspendSubscription(ctx, "I-PAUSE", "test"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("suspending twice: %v", err)
	}
	// PayPal does it, and its answer is lost: an error, and only a read
	// tells what holds.
	fake.LoseAnswers["activate"] = true
	if err := c.ActivateSubscription(ctx, "I-PAUSE", "test"); err == nil || errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a lost answer: %v", err)
	}
	is(domain.BillingActive, &next)
	if err := c.SuspendSubscription(ctx, "I-NOSUCH", "test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown subscription: %v", err)
	}
	if err := c.ActivateSubscription(ctx, "../plans/P-1", "test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a malformed ID reached a request path: %v", err)
	}
}

func TestPlansAreReadInTheServersTerms(t *testing.T) {
	fake := paypaltest.New()
	defer fake.Close()
	c := client(t, fake, paypaltest.ClientSecret)
	seats, err := c.GetPlan(context.Background(), paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingAnnual, Promo: true}))
	if err != nil {
		t.Fatal(err)
	}
	if !seats.QuantitySupported || seats.Status != "ACTIVE" || len(seats.Cycles) != 2 || !seats.Cycles[0].Trial || seats.Cycles[0].Unit != "YEAR" {
		t.Fatalf("seat plan %+v", seats)
	}
	if seats.Cycles[0].Price.Total(2) != 2*5600 || seats.Cycles[1].Price.Total(2) != 2*8000 {
		t.Fatalf("seat prices %+v", seats.Cycles)
	}
	bundles, err := c.GetPlan(context.Background(), paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierEnterprise, Interval: domain.BillingAnnual}))
	if err != nil {
		t.Fatal(err)
	}
	if !bundles.QuantitySupported || len(bundles.Cycles) != 1 || bundles.Cycles[0].Trial {
		t.Fatalf("enterprise plan %+v", bundles)
	}
	if got := bundles.Cycles[0].Price.Total(3); got != 3*190000 {
		t.Fatalf("regular price of three bundles: %d", got)
	}
}

func TestWebhookVerificationPassesTheEventBytesUnchanged(t *testing.T) {
	fake := paypaltest.New()
	defer fake.Close()
	c := client(t, fake, paypaltest.ClientSecret)
	delivery := func(d paypaltest.Delivery) outbound.BillingWebhookDelivery {
		return outbound.BillingWebhookDelivery{AuthAlgo: d.Headers.Get("PAYPAL-AUTH-ALGO"), CertURL: d.Headers.Get("PAYPAL-CERT-URL"), TransmissionID: d.Headers.Get("PAYPAL-TRANSMISSION-ID"),
			TransmissionSig: d.Headers.Get("PAYPAL-TRANSMISSION-SIG"), TransmissionTime: d.Headers.Get("PAYPAL-TRANSMISSION-TIME"), Body: d.Body}
	}
	ok, err := c.VerifyWebhook(context.Background(), delivery(paypaltest.Event("WH-EVT-1", "BILLING.SUBSCRIPTION.ACTIVATED", "I-1", true)))
	if err != nil || !ok {
		t.Fatalf("a signed delivery did not verify: %v %v", ok, err)
	}
	ok, err = c.VerifyWebhook(context.Background(), delivery(paypaltest.Event("WH-EVT-2", "BILLING.SUBSCRIPTION.ACTIVATED", "I-1", false)))
	if err != nil || ok {
		t.Fatalf("a forged delivery verified: %v %v", ok, err)
	}
	missing := delivery(paypaltest.Event("WH-EVT-3", "BILLING.SUBSCRIPTION.ACTIVATED", "I-1", true))
	missing.TransmissionSig = ""
	before := fake.Requests["POST /v1/notifications/verify-webhook-signature"]
	if ok, err := c.VerifyWebhook(context.Background(), missing); ok || err != nil || fake.Requests["POST /v1/notifications/verify-webhook-signature"] != before {
		t.Fatalf("a delivery without its signature was sent for verification: %v %v", ok, err)
	}
}

func TestFailuresCarryNoCredentialOrAnswer(t *testing.T) {
	fake := paypaltest.New()
	defer fake.Close()
	_, err := client(t, fake, "wrong-secret-value").GetSubscription(context.Background(), "I-1")
	if !errors.Is(err, domain.ErrBillingProvider) || strings.Contains(err.Error(), "wrong-secret") || strings.Contains(err.Error(), paypaltest.ClientID) {
		t.Fatalf("credential failure: %v", err)
	}
	fake.Down = true
	_, err = client(t, fake, paypaltest.ClientSecret).GetSubscription(context.Background(), "I-1")
	if !errors.Is(err, domain.ErrBillingProvider) || strings.Contains(err.Error(), "SERVICE_UNAVAILABLE") {
		t.Fatalf("provider failure: %v", err)
	}
}
