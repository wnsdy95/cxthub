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
