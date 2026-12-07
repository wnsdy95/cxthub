package app

import (
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestBillingAwaitingApprovalIgnoresStaleCheckouts(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	checkout := func(id string, status domain.BillingStatus, age time.Duration) domain.BillingSubscription {
		return domain.BillingSubscription{SubscriptionID: id, Status: status, CreatedAt: now.Add(-age)}
	}
	activated := func(id string, age, activatedAgo time.Duration) domain.BillingSubscription {
		s := checkout(id, domain.BillingActive, age)
		at := now.Add(-activatedAgo)
		s.ActivatedAt = &at
		return s
	}
	cases := []struct {
		name string
		sub  domain.BillingSubscription
		subs []domain.BillingSubscription
		want bool
	}{
		{"a fresh pending checkout", checkout("I-1", domain.BillingApprovalPending, time.Hour), nil, true},
		{"a fresh approved checkout", checkout("I-1", domain.BillingApproved, time.Hour), nil, true},
		{"a checkout older than the approval window", checkout("I-1", domain.BillingApprovalPending, billingPendingApproval+time.Minute), nil, false},
		{"an approved checkout older than the approval window", checkout("I-1", domain.BillingApproved, billingPendingApproval+time.Minute), nil, false},
		{"an active subscription", activated("I-1", time.Hour, time.Hour), nil, false},
		{"a checkout another subscription activated after", checkout("I-1", domain.BillingApprovalPending, 5*time.Hour), []domain.BillingSubscription{activated("I-2", 4*time.Hour, 3*time.Hour)}, false},
		{"a checkout made after another subscription activated", checkout("I-1", domain.BillingApprovalPending, time.Hour), []domain.BillingSubscription{activated("I-2", 10*time.Hour, 9*time.Hour)}, true},
	}
	for _, c := range cases {
		subs := append([]domain.BillingSubscription{c.sub}, c.subs...)
		if got := awaitingApproval(c.sub, subs, now); got != c.want {
			t.Errorf("%s: awaitingApproval = %v, want %v", c.name, got, c.want)
		}
	}
}
