package domain

import (
	"testing"
	"time"
)

// Ten days used of a thirty-day month leave twenty paid for; a day begun is
// used, a period has its own days, and a payment after the end comes back
// whole.
func TestCoverageRefundCents(t *testing.T) {
	start := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	month := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) // 30 days
	for name, c := range map[string]struct {
		paid       int64
		start, end time.Time
		ended      time.Time
		want       int64
	}{
		"ten days of thirty":          {2400, start, month, start.Add(10 * 24 * time.Hour), 1600},
		"a day begun is used":         {2400, start, month, start.Add(9*24*time.Hour + time.Minute), 1600},
		"at the payment":              {2400, start, month, start, 2400},
		"a payment after the end":     {2400, start, month, start.Add(-time.Hour), 2400},
		"the last day":                {2400, start, month, month.Add(-time.Hour), 0},
		"after the period":            {2400, start, month, month.Add(time.Hour), 0},
		"nothing paid":                {0, start, month, start.Add(24 * time.Hour), 0},
		"a year, a hundred days used": {24000, start, start.AddDate(1, 0, 0), start.Add(100 * 24 * time.Hour), 24000 * 265 / 365},
		"thirty-one days, cents down": {1000, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), 1000 * 30 / 31},
		"an empty period":             {2400, start, start, start, 0},
	} {
		if got := CoverageRefundCents(c.paid, c.start, c.end, c.ended); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

// A subscription that ended early entitles no more, whatever its status.
func TestEndedSubscriptionEntitlesNoMore(t *testing.T) {
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	later := now.Add(24 * time.Hour)
	sub := BillingSubscription{Provider: BillingProviderPayPal, Status: BillingActive, CurrentPeriodEnd: &later}
	if !sub.Entitles(now) {
		t.Fatal("an active subscription")
	}
	sub.EndedAt = &now
	if sub.Entitles(now) || sub.Entitles(later) {
		t.Fatal("an ended subscription entitles")
	}
	before := now.Add(-time.Hour)
	if !sub.Entitles(before) {
		t.Fatal("before it ended")
	}
}
