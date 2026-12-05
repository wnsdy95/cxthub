package paypal_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// The last completed payment of a subscription is read in the server's
// terms, and part of it is refunded once whatever the retries; PayPal refunds
// no more than was paid, and nothing of a payment it no longer refunds.
func TestLastPaymentAndPartialRefund(t *testing.T) {
	ctx := context.Background()
	fake := paypaltest.New()
	defer fake.Close()
	c := client(t, fake, paypaltest.ClientSecret)
	created, err := c.CreateSubscription(ctx, outbound.BillingSubscriptionRequest{PlanID: paypaltest.PlanID(domain.BillingPlanKey{Tier: domain.BillingTierPro, Interval: domain.BillingMonthly}), CustomID: "namespace:ns_refund", Quantity: 1, ReturnURL: "https://cxthub.test/r", CancelURL: "https://cxthub.test/c", RequestID: "req-refund"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := c.LastPayment(ctx, created.ID, now.Add(-48*time.Hour)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a subscription never paid: %v", err)
	}
	fake.Pay(created.ID, 2400, now.Add(-40*24*time.Hour))
	last := fake.Pay(created.ID, 2400, now.Add(-10*24*time.Hour))
	payment, err := c.LastPayment(ctx, created.ID, now.Add(-60*24*time.Hour))
	if err != nil || payment.ID != last || payment.Cents != 2400 || payment.Currency != "USD" || now.Sub(payment.Time) < 9*24*time.Hour {
		t.Fatalf("the last payment: %+v %v", payment, err)
	}
	refund := outbound.BillingRefundRequest{PaymentID: last, Cents: 1600, Currency: "USD", Note: "the rest of the period", RequestID: "cxt-coverage-" + created.ID}
	first, err := c.RefundPayment(ctx, refund)
	if err != nil || first == "" {
		t.Fatalf("a refund: %q %v", first, err)
	}
	again, err := c.RefundPayment(ctx, refund)
	if err != nil || again != first || len(fake.RefundsOf(last)) != 1 || fake.RefundsOf(last)[0].Cents != 1600 {
		t.Fatalf("a retried refund: %q %v %+v", again, err, fake.RefundsOf(last))
	}
	if _, err := c.RefundPayment(ctx, outbound.BillingRefundRequest{PaymentID: last, Cents: 1000, Currency: "USD", RequestID: "another"}); !errors.Is(err, domain.ErrBillingRefundUnavailable) {
		t.Fatalf("more than was paid: %v", err)
	}
	fake.RefuseRefunds[last] = true
	if _, err := c.RefundPayment(ctx, outbound.BillingRefundRequest{PaymentID: last, Cents: 100, Currency: "USD", RequestID: "late"}); !errors.Is(err, domain.ErrBillingRefundUnavailable) {
		t.Fatalf("a payment PayPal no longer refunds: %v", err)
	}
	if _, err := c.RefundPayment(ctx, outbound.BillingRefundRequest{PaymentID: last, Cents: 100, Currency: "EUR", RequestID: "euro"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("another currency: %v", err)
	}
}
