package domain

import "time"

// BillingRefundState is where the refund of a subscription that ended early
// stands.
type BillingRefundState string

const (
	// BillingRefundPending is to be settled at the provider.
	BillingRefundPending BillingRefundState = "pending"
	// BillingRefundRefunded was refunded at the provider.
	BillingRefundRefunded BillingRefundState = "refunded"
	// BillingRefundNone has nothing to refund: nothing was paid for the
	// rest of the period (a free first month, a grant), or none is left.
	BillingRefundNone BillingRefundState = "none"
	// BillingRefundManual is refunded by the operator: the provider no
	// longer refunds the payment (BillingRefundWindow after it) or refused.
	BillingRefundManual BillingRefundState = "manual"
)

// BillingRefundWindow is how long after a payment the provider refunds it
// (PayPal: 180 days).
const BillingRefundWindow = 180 * 24 * time.Hour

// BillingCoverageRefund is the refund of an organization's own subscription,
// ended when its enterprise's Enterprise plan began to cover it: what was paid
// for the days of the period left, from the last payment.
type BillingCoverageRefund struct {
	Provider       string             `json:"-"`
	SubscriptionID string             `json:"subscription_id"`
	Subject        BillingSubject     `json:"subject"`
	EnterpriseID   string             `json:"-"`
	EndedAt        time.Time          `json:"ended_at"`
	State          BillingRefundState `json:"state"`
	CaptureID      string             `json:"-"`
	Currency       string             `json:"currency,omitempty"`
	PaidCents      int64              `json:"paid_cents,omitempty"`
	RefundCents    int64              `json:"refund_cents,omitempty"`
	RefundID       string             `json:"-"`
	PeriodStart    *time.Time         `json:"period_start,omitempty"`
	PeriodEnd      *time.Time         `json:"period_end,omitempty"`
	Attempts       int                `json:"-"`
	LastError      string             `json:"-"`
	CreatedAt      time.Time          `json:"created_at"`
	UpdatedAt      time.Time          `json:"updated_at"`
}

// BillingCoveredPlan is an organization's own subscription that entitles
// while its enterprise's Enterprise plan covers it.
type BillingCoveredPlan struct {
	Subscription BillingSubscription
	EnterpriseID string
}

// CoverageRefundCents is what is refunded of paid cents for the period from
// start to end, ended at ended: the days not used, by the day. A day begun is
// a day used, the period has the days it has (28 to 31 for a month, 365 or
// 366 for a year), and the cents are rounded down. A payment made after the
// end (a renewal charged before the cancellation reached the provider) is
// refunded whole.
func CoverageRefundCents(paid int64, start, end, ended time.Time) int64 {
	if paid <= 0 || !end.After(start) {
		return 0
	}
	const day = 24 * time.Hour
	total := int64((end.Sub(start) + day/2) / day)
	if total < 1 {
		total = 1
	}
	used := int64(0)
	if elapsed := ended.Sub(start); elapsed > 0 {
		used = int64((elapsed + day - 1) / day)
	}
	if used >= total {
		return 0
	}
	return paid * (total - used) / total
}
