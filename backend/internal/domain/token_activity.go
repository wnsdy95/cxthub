package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"sync"
	"time"
	// The zone database is part of the server, so that a viewer's day does
	// not depend on what the image or the host has under /usr/share/zoneinfo.
	_ "time/tzdata"
)

// The token activity of a person is the tokens the person's sessions used,
// added up per day of the viewer's own calendar: the output tokens, what the
// coding agent wrote. The profile user's own view counts whole sessions;
// every other viewer counts only what is open of them, and only in the
// repositories that viewer may open. A person may hide their token activity
// from everyone else.

const (
	// TokenActivityMeasure names what a day's tokens are.
	TokenActivityMeasure = "output_tokens"
	// TokenActivityViewUploader is the view of the profile user: whole
	// sessions. TokenActivityViewOpen is everyone else's: the open parts.
	TokenActivityViewUploader = "uploader"
	TokenActivityViewOpen     = "open"
	// TokenActivityMaxDays is the longest range one read covers: 53 weeks.
	TokenActivityMaxDays = 371

	tokenActivityZoneLimit = 64
	tokenActivityDate      = "2006-01-02"
)

// DefaultShowTokenActivity is whether a person's token activity is shown to
// other viewers until the person chooses. Migration 0172 gives the column
// users.show_token_activity the same default; the two are changed together.
const DefaultShowTokenActivity = true

var tokenActivityZoneName = regexp.MustCompile(`^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+)*$`)

// tokenActivityZones keeps the zones loaded so far. Only names that load are
// kept, and there are a few hundred of them.
var tokenActivityZones sync.Map

// TokenActivityZone returns the zone a viewer's days are counted in and the
// name the answer gives for it. A zone the server does not know, as a name
// newer than its zone database, or anything that is not a zone name, falls
// back to UTC, so the viewer is shown UTC days rather than an error.
func TokenActivityZone(name string) (*time.Location, string) {
	if name == "" || name == "Local" || len(name) > tokenActivityZoneLimit || !tokenActivityZoneName.MatchString(name) {
		return time.UTC, "UTC"
	}
	if loaded, ok := tokenActivityZones.Load(name); ok {
		return loaded.(*time.Location), name
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC, "UTC"
	}
	tokenActivityZones.Store(name, location)
	return location, name
}

// TokenActivityRequest is a read as it was asked for: a zone, the last day
// and how many days, each as given (empty for the default).
type TokenActivityRequest struct {
	TZ   string
	To   string
	Days string
}

// TokenActivityRange is the days one read covers, in one zone. From and To
// are calendar days, held as midnight UTC of that date.
type TokenActivityRange struct {
	Location *time.Location
	Zone     string
	From, To time.Time
}

// ParseTokenActivityRange resolves a request at the given time. The zone
// falls back to UTC; to defaults to today in the zone and may be at most a day
// after it, for a client whose clock is ahead, and no earlier than the first
// day usage is kept for (2020-01-01), so that from is always a four-digit
// date; days goes from 1 to 371 and defaults to 371. An invalid to or days is
// ErrValidation.
func ParseTokenActivityRange(request TokenActivityRequest, now time.Time) (TokenActivityRange, error) {
	location, zone := TokenActivityZone(request.TZ)
	local := now.In(location)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	to := today
	if request.To != "" {
		parsed, err := time.Parse(tokenActivityDate, request.To)
		if err != nil {
			return TokenActivityRange{}, fmt.Errorf("%w: to is a date, YYYY-MM-DD", ErrValidation)
		}
		if parsed.After(today.AddDate(0, 0, 1)) {
			return TokenActivityRange{}, fmt.Errorf("%w: to is at most a day after today (%s in %s)", ErrValidation, today.Format(tokenActivityDate), zone)
		}
		if parsed.Before(anchoredUsageEpoch) {
			return TokenActivityRange{}, fmt.Errorf("%w: to is no earlier than %s, the first day usage is kept for", ErrValidation, anchoredUsageEpoch.Format(tokenActivityDate))
		}
		to = parsed
	}
	days := TokenActivityMaxDays
	if request.Days != "" {
		parsed, err := strconv.Atoi(request.Days)
		if err != nil || parsed < 1 || parsed > TokenActivityMaxDays {
			return TokenActivityRange{}, fmt.Errorf("%w: days is a number from 1 to %d", ErrValidation, TokenActivityMaxDays)
		}
		days = parsed
	}
	return TokenActivityRange{Location: location, Zone: zone, From: to.AddDate(0, 0, 1-days), To: to}, nil
}

// Window returns the instants to read slots between, [from, to). It is wider
// than the range by days on both sides: in a zone whose clocks change at
// midnight, the start of a local day is not one particular instant, so the
// slots are read with a margin and kept by the local date each falls on.
func (r TokenActivityRange) Window() (time.Time, time.Time) {
	return r.From.AddDate(0, 0, -2), r.To.AddDate(0, 0, 3)
}

// Count adds slots up into the range's days, in the range's zone. It answers
// only days with tokens, in order of date, never nil, and their total.
func (r TokenActivityRange) Count(slots []TokenUsageSlot) ([]TokenActivityDay, int64) {
	from, to := r.From.Format(tokenActivityDate), r.To.Format(tokenActivityDate)
	sums := map[string]int64{}
	var total int64
	for _, slot := range slots {
		date := slot.At.In(r.Location).Format(tokenActivityDate)
		if slot.Tokens <= 0 || date < from || date > to {
			continue
		}
		sums[date] += slot.Tokens
		total += slot.Tokens
	}
	days := make([]TokenActivityDay, 0, len(sums))
	for day := r.From; !day.After(r.To); day = day.AddDate(0, 0, 1) {
		date := day.Format(tokenActivityDate)
		if tokens := sums[date]; tokens > 0 {
			days = append(days, TokenActivityDay{Date: date, Tokens: tokens})
		}
	}
	return days, total
}

// Empty returns the answer for the range with nothing counted.
func (r TokenActivityRange) Empty(view string) TokenActivity {
	return TokenActivity{Measure: TokenActivityMeasure, View: view, TZ: r.Zone, From: r.From.Format(tokenActivityDate),
		To: r.To.Format(tokenActivityDate), Days: []TokenActivityDay{}}
}

// TokenActivityDay is one day with tokens.
type TokenActivityDay struct {
	Date   string `json:"date"`
	Tokens int64  `json:"tokens"`
}

// TokenActivity answers a read of one person's token activity. View says
// whose rule counted it; TZ is the zone actually used. Hidden is set, with no
// days, when the person hides their token activity from the viewer.
type TokenActivity struct {
	Measure string             `json:"measure"`
	View    string             `json:"view"`
	TZ      string             `json:"tz"`
	From    string             `json:"from"`
	To      string             `json:"to"`
	Days    []TokenActivityDay `json:"days"`
	Total   int64              `json:"total"`
	Hidden  bool               `json:"hidden"`
}
