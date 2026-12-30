package main

import (
	"testing"
	"time"
)

// Trials open at the time the operator writes, and without one when the terms
// name them. "off", or a value that cannot be read, closes them, and billing
// stays on.
func TestTrialsFrom(t *testing.T) {
	opens := time.Date(2027, 1, 7, 0, 0, 0, 0, time.FixedZone("Seoul", 9*60*60))
	for raw, want := range map[string]time.Time{
		"": opens, " ": opens, "off": {}, "2027-02-01": {}, "soon": {},
		"2027-02-01T09:00:00+09:00": time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC),
		" 2027-02-01T00:00:00Z ":    time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC),
	} {
		t.Setenv("BILLING_TRIALS_FROM", raw)
		if got := trialsFrom(); !got.Equal(want) || got.IsZero() != want.IsZero() {
			t.Errorf("%q: %s, want %s", raw, got, want)
		}
	}
}
