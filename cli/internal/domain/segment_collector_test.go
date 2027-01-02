package domain

import (
	"strings"
	"testing"
	"time"
)

func TestAutomaticScopeIsWhatWasRecordedAfterItBegan(t *testing.T) {
	began := time.Date(2031, 1, 2, 3, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		session SegmentedSession
		want    bool
	}{
		"ended before":                  {SegmentedSession{StartedAt: "2031-01-01T00:00:00.000Z", EndedAt: "2031-01-02T02:59:59.999Z"}, false},
		"ended at the moment":           {SegmentedSession{EndedAt: "2031-01-02T03:00:00.000Z"}, true},
		"started before, still going":   {SegmentedSession{StartedAt: "2031-01-01T00:00:00.000Z", EndedAt: "2031-01-02T04:00:00.000Z"}, true},
		"no own record, started after":  {SegmentedSession{StartedAt: "2031-01-02T05:00:00.000Z"}, true},
		"no own record, started before": {SegmentedSession{StartedAt: "2031-01-01T05:00:00.000Z"}, false},
		"no time at all":                {SegmentedSession{}, false},
		"a time that cannot be read":    {SegmentedSession{EndedAt: "yesterday"}, false},
	} {
		if got := InAutomaticScope(test.session, began); got != test.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestSessionContentKeyFollowsRecordsRangesAndEpoch(t *testing.T) {
	records := SessionRecordRanges{Provider: ProviderClaude, ID: "s1", Source: "/home/dev/s1.jsonl", Ranges: [][]string{{"m1", "m2"}, {"m3"}}}
	key := SessionContentKey(records, "epoch-1")
	if key == "" || key != SessionContentKey(records, "epoch-1") {
		t.Fatal("the same records in the same epoch must give the same key")
	}
	// Where the tool keeps the records is not what they are.
	moved := records
	moved.Source = "/elsewhere/s1.jsonl"
	if SessionContentKey(moved, "epoch-1") != key {
		t.Fatal("the key follows the source path")
	}
	for name, other := range map[string]SessionRecordRanges{
		"an appended record": {Provider: ProviderClaude, ID: "s1", Ranges: [][]string{{"m1", "m2"}, {"m3", "m4"}}},
		"a moved boundary":   {Provider: ProviderClaude, ID: "s1", Ranges: [][]string{{"m1"}, {"m2", "m3"}}},
		"another session":    {Provider: ProviderClaude, ID: "s2", Ranges: [][]string{{"m1", "m2"}, {"m3"}}},
		"another tool":       {Provider: ProviderCodex, ID: "s1", Ranges: [][]string{{"m1", "m2"}, {"m3"}}},
		"one range, not two": {Provider: ProviderClaude, ID: "s1", Ranges: [][]string{{"m1", "m2", "m3"}}},
		"joined identifiers": {Provider: ProviderClaude, ID: "s1", Ranges: [][]string{{"m1m2"}, {"m3"}}},
	} {
		if SessionContentKey(other, "epoch-1") == key {
			t.Errorf("%s has the same key", name)
		}
	}
	if SessionContentKey(records, "epoch-2") == key {
		t.Fatal("another masking policy or document identity must give another key")
	}
	if Fingerprint(map[string]int{"a": 1}) != Fingerprint(map[string]int{"a": 1}) || Fingerprint(1) == Fingerprint(2) || Fingerprint(make(chan int)) != "" {
		t.Fatal("fingerprints")
	}
	if CollectorSessionKey(ProviderCodex, "t1") != "codex/t1" {
		t.Fatal("session key")
	}
}

// Runs are worth a word once they failed for hours, from the first failed run
// to the last: not to now, so that a night without any run says nothing.
func TestCollectorFailsForLong(t *testing.T) {
	run := func(at, failed string) CollectorRun {
		return CollectorRun{At: "2031-01-02T" + at + ":00Z", Error: failed}
	}
	before := run("01:00", "synthetic status 500")
	for name, test := range map[string]struct {
		last  *CollectorRun
		runs  []CollectorRun
		since string
		long  bool
	}{
		"no run":                          {},
		"one failed run":                  {runs: []CollectorRun{run("04:00", "x")}, since: "04:00"},
		"failing for less":                {runs: []CollectorRun{run("04:00", "x"), run("06:59", "x")}, since: "04:00"},
		"failing for hours":               {runs: []CollectorRun{run("04:00", "x"), run("05:00", "y"), run("07:00", "x")}, since: "04:00", long: true},
		"one that ended well between":     {runs: []CollectorRun{run("04:00", "x"), run("05:00", ""), run("07:00", "x")}, since: "07:00"},
		"the last one ended well":         {runs: []CollectorRun{run("04:00", "x"), run("09:00", "x"), run("09:10", "")}},
		"failed already under an old cxt": {last: &before, runs: []CollectorRun{run("04:00", "x")}, since: "01:00", long: true},
	} {
		t.Run(name, func(t *testing.T) {
			state := CollectorState{LastRun: test.last}
			for _, each := range test.runs {
				state.RunEnded(each)
			}
			want := ""
			if test.since != "" {
				want = "2031-01-02T" + test.since + ":00Z"
			}
			since, long := state.FailingLong()
			if state.FailingSince != want || long != test.long || long && since.Format(time.RFC3339) != want {
				t.Fatalf("since %q, long %v (%s)", state.FailingSince, long, since)
			}
		})
	}
	if line := UploadsFailingLine(time.Date(2031, 1, 2, 9, 30, 0, 0, time.FixedZone("", 9*3600))); !strings.Contains(line, "since 2031-01-02 00:30 UTC") || !strings.Contains(line, "`cxt segments doctor`") {
		t.Errorf("the line: %s", line)
	}
}
