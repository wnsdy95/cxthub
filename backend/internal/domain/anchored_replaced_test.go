package domain

import (
	"errors"
	"testing"
	"time"
)

// droppedTestBody is a report of records records whose segments and
// uncommitted part have the ends given, as record and position pairs.
func droppedTestBody(records int, segments [][4]any, uncommitted *[4]any) AnchoredSessionBody {
	body := AnchoredSessionBody{Records: records}
	for _, each := range segments {
		body.Segments = append(body.Segments, AnchoredSegment{AnchoredRange: AnchoredRange{
			First: each[0].(string), FirstOrdinal: each[1].(int), Last: each[2].(string), LastOrdinal: each[3].(int)}})
	}
	if uncommitted != nil {
		body.Uncommitted = &AnchoredUncommitted{AnchoredRange: AnchoredRange{
			First: uncommitted[0].(string), FirstOrdinal: uncommitted[1].(int), Last: uncommitted[2].(string), LastOrdinal: uncommitted[3].(int)}}
	}
	return body
}

func TestAnchoredRecordsDropped(test *testing.T) {
	// Six records, two segments and an uncommitted part.
	before := droppedTestBody(6, [][4]any{{"m1", 0, "m2", 1}, {"m3", 2, "m4", 3}}, &[4]any{"m5", 4, "m6", 5})
	for _, fixture := range []struct {
		name    string
		next    AnchoredSessionBody
		dropped bool
	}{
		{name: "the same report", next: before},
		{name: "the session went on in its uncommitted part",
			next: droppedTestBody(9, [][4]any{{"m1", 0, "m2", 1}, {"m3", 2, "m4", 3}}, &[4]any{"m5", 4, "m9", 8})},
		{name: "a commit cut the uncommitted part into a segment",
			next: droppedTestBody(9, [][4]any{{"m1", 0, "m2", 1}, {"m3", 2, "m4", 3}, {"m5", 4, "m7", 6}}, &[4]any{"m8", 7, "m9", 8})},
		{name: "a later commit took the uncommitted part and more",
			next: droppedTestBody(8, [][4]any{{"m1", 0, "m2", 1}, {"m3", 2, "m8", 7}}, nil)},
		{name: "records found before an end move it further on",
			next: droppedTestBody(7, [][4]any{{"m1", 0, "m2", 2}, {"m3", 3, "m4", 4}}, &[4]any{"m5", 5, "m6", 6})},
		{name: "the same records cut otherwise",
			next: droppedTestBody(6, [][4]any{{"m1", 0, "m6", 5}}, nil)},
		{name: "fewer records", dropped: true,
			next: droppedTestBody(5, [][4]any{{"m1", 0, "m2", 1}, {"m3", 2, "m4", 3}}, &[4]any{"m5", 4, "m5", 4})},
		{name: "no records", dropped: true, next: AnchoredSessionBody{}},
		// The file was begun anew: the report starts again at another record
		// and runs longer than the one it replaces.
		{name: "a session file begun anew", dropped: true,
			next: droppedTestBody(8, [][4]any{{"n1", 0, "n4", 3}}, &[4]any{"n5", 4, "n8", 7})},
		{name: "the first records are gone", dropped: true,
			next: droppedTestBody(7, [][4]any{{"m3", 0, "m4", 1}}, &[4]any{"m5", 2, "m11", 6})},
		{name: "an end moved to an earlier position", dropped: true,
			next: droppedTestBody(7, [][4]any{{"m1", 0, "m2", 1}, {"m3", 2, "m4", 3}}, &[4]any{"m6", 4, "m12", 6})},
		{name: "another record at the position of an end", dropped: true,
			next: droppedTestBody(6, [][4]any{{"m1", 0, "m2", 1}, {"x3", 2, "m4", 3}}, &[4]any{"m5", 4, "m6", 5})},
	} {
		test.Run(fixture.name, func(test *testing.T) {
			if got := AnchoredRecordsDropped(before, fixture.next); got != fixture.dropped {
				test.Fatal("dropped", got, "want", fixture.dropped)
			}
		})
	}
	// A first report replaces nothing; one of no records replacing one of no
	// records drops nothing.
	if AnchoredRecordsDropped(AnchoredSessionBody{}, before) || AnchoredRecordsDropped(AnchoredSessionBody{}, AnchoredSessionBody{}) {
		test.Fatal("a report that replaces no records drops none")
	}
}

func TestAnchoredReplacedReportValidate(test *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	valid := AnchoredReplacedReport{Session: AnchoredSession{Revision: 4}, ReplacedAt: at, ReplacedBy: 5}
	if err := valid.Validate(); err != nil {
		test.Fatal(err)
	}
	for name, change := range map[string]func(*AnchoredReplacedReport){
		"no replacement time":        func(r *AnchoredReplacedReport) { r.ReplacedAt = time.Time{} },
		"replaced by itself":         func(r *AnchoredReplacedReport) { r.ReplacedBy = 4 },
		"replaced by an earlier one": func(r *AnchoredReplacedReport) { r.ReplacedBy = 3 },
	} {
		invalid := valid
		change(&invalid)
		if err := invalid.Validate(); !errors.Is(err, ErrValidation) {
			test.Fatal(name, err)
		}
	}
}

// No period keeps a replaced report with no time limit, the default; a period
// is a whole number of days up to ten years.
func TestReplacedReportRetention(test *testing.T) {
	if ReplacedReportRetention(0) != 0 || ReplacedReportRetention(-3) != 0 {
		test.Fatal("no period is no time limit")
	}
	if ReplacedReportRetention(30) != 30*24*time.Hour {
		test.Fatal("a period of 30 days", ReplacedReportRetention(30))
	}
	for days, valid := range map[int]bool{0: true, 1: true, 3650: true, -1: false, 3651: false} {
		if ValidReplacedReportRetentionDays(days) != valid {
			test.Error("retention period", days, valid)
		}
		record := Repository{ID: NewID("ws_"), OwnerID: NewID("user_"), ReplacedReportRetentionDays: days}
		if err := ValidateRepositoryRecord(record); (err == nil) != valid || (!valid && !errors.Is(err, ErrValidation)) {
			test.Error("a repository with a retention period of", days, err)
		}
	}
}
