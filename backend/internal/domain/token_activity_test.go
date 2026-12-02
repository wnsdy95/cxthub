package domain

import (
	"errors"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestTokenActivityZoneFallsBackToUTC(t *testing.T) {
	for _, name := range []string{"", "Local", "Mars/Olympus_Mons", "Etc/Unknown", "../../etc/passwd", "/etc/localtime", "Asia/Seoul ",
		"Asia\\Seoul", strings.Repeat("A", 65), "America/" + strings.Repeat("x", 60)} {
		location, zone := TokenActivityZone(name)
		if location != time.UTC || zone != "UTC" {
			t.Errorf("zone %q: %v %q, want UTC", name, location, zone)
		}
	}
	for _, name := range []string{"Asia/Seoul", "America/Argentina/Buenos_Aires", "Etc/GMT+12", "UTC"} {
		location, zone := TokenActivityZone(name)
		if zone != name || location.String() != name {
			t.Errorf("zone %q: %v %q", name, location, zone)
		}
	}
	// A loaded zone is the same zone the second time.
	first, _ := TokenActivityZone("Pacific/Chatham")
	second, _ := TokenActivityZone("Pacific/Chatham")
	if first != second {
		t.Fatal("a zone was loaded twice")
	}
}

func TestParseTokenActivityRange(t *testing.T) {
	// 15:30 UTC on 30 November is already 1 December in Seoul.
	now := time.Date(2026, 11, 30, 15, 30, 0, 0, time.UTC)
	day := func(value string) time.Time {
		parsed, err := time.Parse("2006-01-02", value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	for _, test := range []struct {
		request    TokenActivityRequest
		zone       string
		from, to   string
		invalidity string
	}{
		{request: TokenActivityRequest{}, zone: "UTC", from: "2025-11-25", to: "2026-11-30"},
		{request: TokenActivityRequest{TZ: "Asia/Seoul"}, zone: "Asia/Seoul", from: "2025-11-26", to: "2026-12-01"},
		{request: TokenActivityRequest{TZ: "America/Los_Angeles"}, zone: "America/Los_Angeles", from: "2025-11-25", to: "2026-11-30"},
		{request: TokenActivityRequest{TZ: "Nowhere/Land", Days: "7"}, zone: "UTC", from: "2026-11-24", to: "2026-11-30"},
		{request: TokenActivityRequest{To: "2026-12-01", Days: "1"}, zone: "UTC", from: "2026-12-01", to: "2026-12-01"},
		{request: TokenActivityRequest{TZ: "Asia/Seoul", To: "2026-12-02", Days: "2"}, zone: "Asia/Seoul", from: "2026-12-01", to: "2026-12-02"},
		{request: TokenActivityRequest{To: "2024-02-29", Days: "371"}, zone: "UTC", from: "2023-02-24", to: "2024-02-29"},
		// The first day usage is kept for; from may lie before it.
		{request: TokenActivityRequest{To: "2020-01-01"}, zone: "UTC", from: "2018-12-27", to: "2020-01-01"},
		{request: TokenActivityRequest{To: "2019-12-31", Days: "1"}, invalidity: "before usage is kept"},
		{request: TokenActivityRequest{To: "0001-01-01"}, invalidity: "a from before year 1"},
		{request: TokenActivityRequest{To: "0000-01-01", Days: "1"}, invalidity: "year 0"},
		{request: TokenActivityRequest{To: "2026-12-02"}, invalidity: "two days ahead"},
		{request: TokenActivityRequest{To: "2026-11-31"}, invalidity: "no such date"},
		{request: TokenActivityRequest{To: "30.11.2026"}, invalidity: "not a date"},
		{request: TokenActivityRequest{To: "2026-11-30T00:00:00Z"}, invalidity: "a time"},
		{request: TokenActivityRequest{Days: "0"}, invalidity: "no days"},
		{request: TokenActivityRequest{Days: "372"}, invalidity: "more than 53 weeks"},
		{request: TokenActivityRequest{Days: "-1"}, invalidity: "negative days"},
		{request: TokenActivityRequest{Days: "seven"}, invalidity: "days that are not a number"},
	} {
		got, err := ParseTokenActivityRange(test.request, now)
		if test.invalidity != "" {
			if !errors.Is(err, ErrValidation) {
				t.Errorf("%s (%+v) was accepted: %+v %v", test.invalidity, test.request, got, err)
			}
			continue
		}
		if err != nil || got.Zone != test.zone || !got.From.Equal(day(test.from)) || !got.To.Equal(day(test.to)) {
			t.Errorf("%+v: %+v %v; want %s %s to %s", test.request, got, err, test.zone, test.from, test.to)
		}
	}
}

// Slots go to the date they fall on in the viewer's zone, whatever the zone's
// offset and on days that are 23 or 25 hours long.
func TestTokenActivityCountsLocalDays(t *testing.T) {
	utc := func(value string) time.Time {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed.UTC()
	}
	for _, test := range []struct {
		zone   string
		before string // the last slot of the earlier local day
		day    string
		first  string // the first slot of that day
		hours  int    // how long the day is
	}{
		{zone: "UTC", before: "2026-11-29T23:45:00Z", day: "2026-11-30", first: "2026-11-30T00:00:00Z", hours: 24},
		{zone: "Asia/Seoul", before: "2026-11-29T14:45:00Z", day: "2026-11-30", first: "2026-11-29T15:00:00Z", hours: 24},
		{zone: "America/New_York", before: "2026-03-08T04:45:00Z", day: "2026-03-08", first: "2026-03-08T05:00:00Z", hours: 23},
		{zone: "America/New_York", before: "2026-11-01T03:45:00Z", day: "2026-11-01", first: "2026-11-01T04:00:00Z", hours: 25},
		{zone: "Asia/Kolkata", before: "2026-11-29T18:15:00Z", day: "2026-11-30", first: "2026-11-29T18:30:00Z", hours: 24},
		{zone: "Asia/Kathmandu", before: "2026-11-29T18:00:00Z", day: "2026-11-30", first: "2026-11-29T18:15:00Z", hours: 24},
		{zone: "Pacific/Chatham", before: "2026-11-29T10:00:00Z", day: "2026-11-30", first: "2026-11-29T10:15:00Z", hours: 24},
		{zone: "Pacific/Chatham", before: "2026-06-29T11:00:00Z", day: "2026-06-30", first: "2026-06-29T11:15:00Z", hours: 24},
		{zone: "Pacific/Kiritimati", before: "2026-11-29T09:45:00Z", day: "2026-11-30", first: "2026-11-29T10:00:00Z", hours: 24},
		{zone: "America/St_Johns", before: "2026-11-30T03:15:00Z", day: "2026-11-30", first: "2026-11-30T03:30:00Z", hours: 24},
		{zone: "Etc/GMT+12", before: "2026-11-30T11:45:00Z", day: "2026-11-30", first: "2026-11-30T12:00:00Z", hours: 24},
	} {
		days, err := ParseTokenActivityRange(TokenActivityRequest{TZ: test.zone, To: test.day, Days: "3"}, utc("2026-12-31T00:00:00Z"))
		if err != nil {
			t.Fatal(err)
		}
		from, to := days.Window()
		// One token in every slot of the window: each day gets as many
		// tokens as it has slots.
		var slots []TokenUsageSlot
		for at := from; at.Before(to); at = at.Add(AnchoredUsageSlotSeconds * time.Second) {
			slots = append(slots, TokenUsageSlot{At: at, Tokens: 1})
		}
		counted, total := days.Count(slots)
		if len(counted) != 3 || counted[2].Date != test.day || counted[2].Tokens != int64(test.hours*4) {
			t.Errorf("%s %s: %+v", test.zone, test.day, counted)
			continue
		}
		if total != counted[0].Tokens+counted[1].Tokens+counted[2].Tokens {
			t.Errorf("%s: total %d of %+v", test.zone, total, counted)
		}
		// The day starts at the given instant, and the slot before it
		// belongs to the day before.
		edge, _ := days.Count([]TokenUsageSlot{{At: utc(test.before), Tokens: 1}, {At: utc(test.first), Tokens: 2}})
		previous := days.To.AddDate(0, 0, -1).Format("2006-01-02")
		if !reflect.DeepEqual(edge, []TokenActivityDay{{Date: previous, Tokens: 1}, {Date: test.day, Tokens: 2}}) {
			t.Errorf("%s around the start of %s: %+v", test.zone, test.day, edge)
		}
	}
}

// In zones whose clocks change at midnight the start of a day is not one
// particular instant; the window reaches beyond the range on both sides and
// slots are kept by the date they fall on.
func TestTokenActivityWindowCoversEveryZone(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for _, zone := range []string{"Pacific/Kiritimati", "Etc/GMT+12", "Etc/GMT-14", "America/Santiago", "America/Asuncion", "America/Havana", "Asia/Beirut", "Africa/Cairo"} {
		days, err := ParseTokenActivityRange(TokenActivityRequest{TZ: zone, To: "2026-09-07", Days: "371"}, now)
		if err != nil {
			t.Fatal(err)
		}
		from, to := days.Window()
		location := days.Location
		first := time.Date(days.From.Year(), days.From.Month(), days.From.Day(), 0, 0, 0, 0, location)
		last := time.Date(days.To.Year(), days.To.Month(), days.To.Day(), 23, 45, 0, 0, location)
		if first.Before(from) || !last.Before(to) {
			t.Errorf("%s: the days %v to %v are outside the window %v to %v", zone, first, last, from, to)
		}
		// A slot is counted on the date its instant falls on in the zone,
		// and nowhere else.
		var slots []TokenUsageSlot
		for at := from; at.Before(to); at = at.Add(time.Hour) {
			slots = append(slots, TokenUsageSlot{At: at, Tokens: 1})
		}
		counted, total := days.Count(slots)
		var inside int64
		for _, slot := range slots {
			if date := slot.At.In(location).Format("2006-01-02"); date >= "2025-09-02" && date <= "2026-09-07" {
				inside++
			}
		}
		if total != inside || counted[0].Date != "2025-09-02" || counted[len(counted)-1].Date != "2026-09-07" {
			t.Errorf("%s: %d counted of %d, %s to %s", zone, total, inside, counted[0].Date, counted[len(counted)-1].Date)
		}
	}
}

func TestTokenActivityCountIsSortedAndNeverNil(t *testing.T) {
	days, err := ParseTokenActivityRange(TokenActivityRequest{To: "2026-11-30", Days: "3"}, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	none, total := days.Count(nil)
	if none == nil || len(none) != 0 || total != 0 {
		t.Fatalf("no slots: %#v %d", none, total)
	}
	counted, total := days.Count([]TokenUsageSlot{
		{At: time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC), Tokens: 4},
		{At: time.Date(2026, 11, 28, 1, 0, 0, 0, time.UTC), Tokens: 1},
		{At: time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC), Tokens: 5},
		{At: time.Date(2026, 11, 27, 23, 45, 0, 0, time.UTC), Tokens: 100}, // before the range
		{At: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Tokens: 100},    // after it
		{At: time.Date(2026, 11, 29, 1, 0, 0, 0, time.UTC), Tokens: 0},
	})
	want := []TokenActivityDay{{Date: "2026-11-28", Tokens: 1}, {Date: "2026-11-30", Tokens: 9}}
	if !reflect.DeepEqual(counted, want) || total != 10 {
		t.Fatalf("counted %+v %d", counted, total)
	}
	empty := days.Empty(TokenActivityViewOpen)
	if empty.Days == nil || empty.Measure != TokenActivityMeasure || empty.From != "2026-11-28" || empty.To != "2026-11-30" || empty.TZ != "UTC" || empty.Hidden {
		t.Fatalf("empty answer %+v", empty)
	}
}

// The default of the setting is the one migration 0172 gives the column.
func TestTokenActivitySettingDefaultMatchesTheMigration(t *testing.T) {
	raw, err := os.ReadFile("../../../schemas/db/migrations/0172_anchored_session_usage.sql")
	if err != nil {
		t.Fatal(err)
	}
	column := regexp.MustCompile(`(?i)ADD COLUMN show_token_activity BOOLEAN NOT NULL DEFAULT (true|false)`).FindSubmatch(raw)
	if column == nil {
		t.Fatal("0172 adds no show_token_activity column with a default")
	}
	if (strings.ToLower(string(column[1])) == "true") != DefaultShowTokenActivity {
		t.Fatalf("the migration's default is %s, the code's %v", column[1], DefaultShowTokenActivity)
	}
	shown, hidden := true, false
	if (User{}).TokenActivityShown() != DefaultShowTokenActivity || !(User{ShowTokenActivity: &shown}).TokenActivityShown() ||
		(User{ShowTokenActivity: &hidden}).TokenActivityShown() {
		t.Fatal("the setting of a user")
	}
	if spelled := (User{}).WithTokenActivitySetting(); spelled.ShowTokenActivity == nil || *spelled.ShowTokenActivity != DefaultShowTokenActivity {
		t.Fatalf("the setting spelled out: %+v", spelled)
	}
	user, err := ApplyUserPreferences(User{ID: "u_1", Email: "a@example.com", Username: "a"}, UserPreferencesPatch{ShowTokenActivity: &hidden})
	if err != nil || user.TokenActivityShown() {
		t.Fatalf("a preference that hides: %+v %v", user, err)
	}
}
