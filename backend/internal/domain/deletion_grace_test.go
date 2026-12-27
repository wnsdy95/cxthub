package domain

import (
	"testing"
	"time"
)

func TestDeletionGraceEndsAfterThreeCalendarMonths(t *testing.T) {
	seoul := time.FixedZone("KST", 9*60*60)
	for _, tc := range []struct {
		name          string
		deleted, ends time.Time
	}{
		{"an ordinary day", time.Date(2026, 12, 22, 13, 4, 5, 6000, time.UTC), time.Date(2027, 3, 22, 13, 4, 5, 6000, time.UTC)},
		{"a month without that day", time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC), time.Date(2027, 2, 28, 8, 0, 0, 0, time.UTC)},
		{"a leap year", time.Date(2027, 11, 30, 8, 0, 0, 0, time.UTC), time.Date(2028, 2, 29, 8, 0, 0, 0, time.UTC)},
		{"the 31st to a month of 30 days", time.Date(2027, 1, 31, 23, 59, 59, 0, time.UTC), time.Date(2027, 4, 30, 23, 59, 59, 0, time.UTC)},
		{"the day is counted in UTC", time.Date(2026, 12, 1, 5, 0, 0, 0, seoul), time.Date(2027, 2, 28, 20, 0, 0, 0, time.UTC)},
	} {
		if got := DeletionGraceEnds(tc.deleted); !got.Equal(tc.ends) || got.Location() != time.UTC {
			t.Errorf("%s: deleted %s, ends %s, want %s", tc.name, tc.deleted, got, tc.ends)
		}
	}
}

// A deletion nobody decided about ends with its year, and never less than a
// month after the last notice was queued and accepted, so never before the
// time the notice names, which counts from when it was queued.
func TestDeletionEnds(t *testing.T) {
	deleted := time.Date(2026, time.December, 17, 10, 0, 0, 0, time.UTC)
	year := time.Date(2027, time.December, 17, 10, 0, 0, 0, time.UTC)
	at := func(month time.Month, day, hour int) time.Time {
		return time.Date(2027, month, day, hour, 0, 0, 0, time.UTC)
	}
	for _, c := range []struct {
		name             string
		queued, accepted time.Time
		names, ends      time.Time
	}{
		{"a month before", at(time.November, 17, 10), at(time.November, 17, 10), year, year},
		{"earlier than a month before", at(time.November, 1, 0), at(time.November, 2, 0), year, year},
		{"accepted a day later", at(time.November, 17, 10), at(time.November, 18, 11), year, time.Date(2027, time.December, 18, 11, 0, 0, 0, time.UTC)},
		{"late, after a legal hold", at(time.December, 1, 7), at(time.December, 1, 8), time.Date(2028, time.January, 1, 7, 0, 0, 0, time.UTC), time.Date(2028, time.January, 1, 8, 0, 0, 0, time.UTC)},
		// The 28th and the 29th of January lead to the same day of February.
		{"accepted the next day, a month of 28 days", time.Date(2029, time.January, 28, 23, 0, 0, 0, time.UTC), time.Date(2029, time.January, 29, 1, 0, 0, 0, time.UTC), time.Date(2029, time.February, 28, 23, 0, 0, 0, time.UTC), time.Date(2029, time.February, 28, 23, 0, 0, 0, time.UTC)},
	} {
		names, ends := DeletionEnds(deleted, c.queued), DeletionEnds(deleted, c.queued, c.accepted)
		if !names.Equal(c.names) || !ends.Equal(c.ends) {
			t.Errorf("%s: the notice names %s, want %s; it ends %s, want %s", c.name, names, c.names, ends, c.ends)
		}
		if ends.Before(names) {
			t.Errorf("%s: it ends at %s, before the notice says (%s)", c.name, ends, names)
		}
	}
	if got := DeletionEnds(deleted); !got.Equal(year) {
		t.Errorf("without a notice: %s", got)
	}
}
