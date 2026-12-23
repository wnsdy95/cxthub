package domain

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// Every record in these tests is synthetic.

// usageAt is a time on 2 January 2031, UTC.
func usageAt(hour, minute, second, ms int) int64 {
	return time.Date(2031, 1, 2, hour, minute, second, ms*int(time.Millisecond), time.UTC).UnixMilli()
}

func usageItem(id string, atMs int64, message string, output, input, cacheWrite, cacheRead int64) RecordedItem {
	item := RecordedItem{ID: id, Turn: "t1", AtMs: atMs, Folder: "/work/app", Branch: "main"}
	if message != "" || output != 0 || input != 0 {
		item.Usage = &RecordedUsage{MessageID: message, Output: output, Input: input, CacheWrite: cacheWrite, CacheRead: cacheRead}
	}
	return item
}

// One answer written as several records is counted once, at its first
// record, with the largest count any of its records carries.
func TestSessionUsageSlotsCountEachAnswerOnce(t *testing.T) {
	own := []RecordedItem{
		usageItem("u1", usageAt(3, 0, 0, 0), "", 0, 0, 0, 0),
		// msg-1 is written as three records; the last one carries a larger
		// output count, as a tool that wrote the final count late would.
		usageItem("a1", usageAt(3, 0, 1, 0), "msg-1", 10, 3, 100, 1000),
		usageItem("a2", usageAt(3, 0, 2, 0), "msg-1", 10, 3, 100, 1000),
		usageItem("a3", usageAt(3, 16, 0, 0), "msg-1", 12, 2, 90, 1000),
		// A record that names no answer is not counted.
		usageItem("a4", usageAt(3, 0, 3, 0), "", 999, 999, 0, 0),
		usageItem("a5", usageAt(3, 0, 4, 0), "msg-2", 5, 1, 0, 50),
	}
	got := SessionUsageSlots(own, []int{0})
	want := []AnchoredUsageSlot{{At: "2031-01-02T03:00:00Z", FirstOrdinal: 1, LastOrdinal: 5, Output: 17, Input: 4, CacheWrite: 100, CacheRead: 1050, Messages: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("slots:\n got %+v\nwant %+v", got, want)
	}
	// No answer at all is no slot, and never nil.
	if none := SessionUsageSlots(own[:1], []int{0}); none == nil || len(none) != 0 {
		t.Fatalf("a session without answers: %#v", none)
	}
	if none := SessionUsageSlots(nil, nil); none == nil || len(none) != 0 {
		t.Fatalf("a session without records: %#v", none)
	}
}

// An answer belongs to the 15-minute UTC slot of its first record and to the
// range that holds that record: one slot of time is split where a range
// begins, and the result is ordered by time and then by ordinal.
func TestSessionUsageSlotsSplitAtSlotsAndRanges(t *testing.T) {
	own := []RecordedItem{
		usageItem("a0", usageAt(3, 14, 59, 999), "m0", 1, 0, 0, 0),
		usageItem("a1", usageAt(3, 15, 0, 0), "m1", 2, 0, 0, 0),
		usageItem("a2", usageAt(3, 20, 0, 0), "m2", 4, 0, 0, 0),
		// A range begins here, within the same slot of time.
		usageItem("a3", usageAt(3, 25, 0, 0), "m3", 8, 0, 0, 0),
		usageItem("a4", usageAt(3, 29, 59, 0), "m4", 16, 0, 0, 0),
		// Another range, and the next slot of time.
		usageItem("a5", usageAt(3, 30, 0, 0), "m5", 32, 0, 0, 0),
		// An answer whose first record is earlier in time than the record
		// before it is still counted at its own time and ordinal.
		usageItem("a6", usageAt(3, 10, 0, 0), "m6", 64, 0, 0, 0),
	}
	got := SessionUsageSlots(own, []int{0, 3, 5})
	want := []AnchoredUsageSlot{
		{At: "2031-01-02T03:00:00Z", FirstOrdinal: 0, LastOrdinal: 0, Output: 1, Messages: 1},
		{At: "2031-01-02T03:00:00Z", FirstOrdinal: 6, LastOrdinal: 6, Output: 64, Messages: 1},
		{At: "2031-01-02T03:15:00Z", FirstOrdinal: 1, LastOrdinal: 2, Output: 6, Messages: 2},
		{At: "2031-01-02T03:15:00Z", FirstOrdinal: 3, LastOrdinal: 4, Output: 24, Messages: 2},
		{At: "2031-01-02T03:30:00Z", FirstOrdinal: 5, LastOrdinal: 5, Output: 32, Messages: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("slots:\n got %+v\nwant %+v", got, want)
	}
	for _, slot := range got {
		at, err := time.Parse(time.RFC3339, slot.At)
		if err != nil || at.Unix()%AnchoredUsageSlotSeconds != 0 || at.Location() != time.UTC {
			t.Fatalf("slot %s is not a 15-minute mark in UTC: %v", slot.At, err)
		}
	}
	if total := UsageOutput(got); total != 127 {
		t.Fatalf("output tokens: %d", total)
	}
	// An answer dated before 2020 has a clock that was wrong; the server
	// keeps no such slot.
	if wrong := SessionUsageSlots([]RecordedItem{usageItem("old", time.Date(2019, 12, 31, 23, 59, 0, 0, time.UTC).UnixMilli(), "m", 5, 0, 0, 0)}, []int{0}); len(wrong) != 0 {
		t.Fatalf("an answer from before 2020: %+v", wrong)
	}
}

// slotsInRanges checks that every slot lies within one range of the report
// the plan uploads, and returns each slot's output tokens by its time.
func slotsInRanges(t *testing.T, body AnchoredSessionBody, slots []AnchoredUsageSlot) map[string]int64 {
	t.Helper()
	type span struct{ first, last int }
	var ranges []span
	for _, segment := range body.Segments {
		ranges = append(ranges, span{segment.FirstOrdinal, segment.LastOrdinal})
	}
	if part := body.Uncommitted; part != nil {
		for index, turn := range part.Turns {
			last := part.LastOrdinal
			if index+1 < len(part.Turns) {
				last = part.Turns[index+1].FirstOrdinal - 1
			}
			ranges = append(ranges, span{turn.FirstOrdinal, last})
		}
	}
	byTime := map[string]int64{}
	for _, slot := range slots {
		inside := 0
		for _, r := range ranges {
			if r.first <= slot.FirstOrdinal && slot.LastOrdinal <= r.last {
				inside++
			}
		}
		if inside != 1 || slot.LastOrdinal >= body.Records {
			t.Fatalf("slot %+v lies in %d of the ranges %+v of a report of %d records", slot, inside, ranges, body.Records)
		}
		byTime[slot.At] += slot.Output
	}
	return byTime
}

// usageInputs is one Claude session that commits once and then goes on for
// two more turns, every record within one slot of time.
func usageInputs(sha string, worktree string) SegmentInputs {
	item := func(id, turn string, second int, message string, output int64, commands ...RecordedCommand) RecordedItem {
		recorded := usageItem(id, usageAt(3, 0, second, 0), message, output, 0, 0, 0)
		recorded.Turn, recorded.Folder, recorded.Commands = turn, worktree, commands
		return recorded
	}
	session := RecordedSession{Provider: ProviderClaude, ID: "s1", Scope: SessionScopeFolder, UsageRead: true, Items: []RecordedItem{
		item("u1", "t1", 0, "", 0),
		item("a1", "t1", 1, "m1", 10),
		item("u2", "t1", 3, "", 0, RecordedCommand{StartedMs: usageAt(3, 0, 1, 0), EndedMs: usageAt(3, 0, 3, 0), Folder: worktree, Tokens: []string{sha[:7]}}),
		item("a2", "t1", 4, "m2", 20),
		item("u3", "t2", 10, "", 0),
		item("a3", "t2", 11, "m3", 40),
		item("a4", "t2", 12, "m3", 40),
		item("u4", "t3", 20, "", 0),
		item("a5", "t3", 21, "m4", 80),
	}}
	git := GitRecords{Root: worktree, Worktrees: []RecordedWorktree{{Root: worktree, Main: true, Current: "main", Made: []MadeCommit{{SHA: sha, AtSec: usageAt(3, 0, 2, 0) / 1000}}}},
		Commits: []RecordedCommit{{SHA: sha, CreatedSec: usageAt(3, 0, 2, 0) / 1000, OnBranch: true}}}
	return SegmentInputs{Git: git, Sessions: []RecordedSession{session}}
}

// The usage built with the report is split at the report's own ranges: the
// segment, and each turn of the uncommitted part.
func TestBuildSegmentReportCountsUsageAtTheReportsRanges(t *testing.T) {
	sha := strings.Repeat("a", 40)
	report, records := BuildSegmentReportWithRecords(usageInputs(sha, "/work/app"))
	plan := BuildAnchoredUploadPlan(report, nil, sameSubject, "laptop", UploadingPlace{})
	body := plan.Uploads[0].Body
	if len(body.Segments) != 1 || body.Uncommitted == nil || len(body.Uncommitted.Turns) != 2 {
		t.Fatalf("report: %+v", body)
	}
	want := []AnchoredUsageSlot{
		{At: "2031-01-02T03:00:00Z", FirstOrdinal: 1, LastOrdinal: 3, Output: 30, Messages: 2},
		{At: "2031-01-02T03:00:00Z", FirstOrdinal: 5, LastOrdinal: 5, Output: 40, Messages: 1},
		{At: "2031-01-02T03:00:00Z", FirstOrdinal: 8, LastOrdinal: 8, Output: 80, Messages: 1},
	}
	if !reflect.DeepEqual(records[0].Usage, want) {
		t.Fatalf("usage:\n got %+v\nwant %+v", records[0].Usage, want)
	}
	slotsInRanges(t, body, records[0].Usage)

	// A tool whose usage is not read has none to send, not none recorded.
	inputs := usageInputs(sha, "/work/app")
	inputs.Sessions[0].UsageRead = false
	if _, records := BuildSegmentReportWithRecords(inputs); records[0].Usage != nil {
		t.Fatalf("usage of a tool that is not read: %+v", records[0].Usage)
	}
}

// A record copied into a resumed session is counted with the session that
// started first, and nowhere else.
func TestBuildSegmentReportCountsACopiedAnswerForItsOwnerOnly(t *testing.T) {
	sha := strings.Repeat("b", 40)
	inputs := usageInputs(sha, "/work/app")
	original := inputs.Sessions[0]
	resumed := RecordedSession{Provider: ProviderClaude, ID: "s2", Scope: SessionScopeFolder, UsageRead: true,
		Items: append(append([]RecordedItem(nil), original.Items...), usageItem("b1", usageAt(3, 40, 0, 0), "m9", 7, 0, 0, 0))}
	resumed.Items[len(resumed.Items)-1].Folder = "/work/app"
	inputs.Sessions = append(inputs.Sessions, resumed)
	report, records := BuildSegmentReportWithRecords(inputs)
	totals := map[string]int64{}
	for index, session := range report.Sessions {
		totals[session.ID] = UsageOutput(records[index].Usage)
	}
	if !reflect.DeepEqual(totals, map[string]int64{"s1": 150, "s2": 7}) {
		t.Fatalf("output tokens by session: %v", totals)
	}
}

// One session that worked in two repositories is uploaded to both, each time
// with all of its records, and each repository cuts it at its own commits.
// Its usage is the same in both for every slot of time, so the server, which
// takes the largest of a session's repositories for each slot, counts each
// answer once.
func TestSessionUsageOfASessionInTwoRepositoriesIsTheSameInBoth(t *testing.T) {
	sha, earlier := strings.Repeat("c", 40), strings.Repeat("e", 40)
	here := usageInputs(sha, "/work/app")
	// Here an earlier commit of the same turn cuts the turn after its
	// command, between the turn's two answers.
	here.Sessions[0].Items[1].Commands = []RecordedCommand{{StartedMs: usageAt(3, 0, 1, 0), EndedMs: usageAt(3, 0, 1, 0), Folder: "/work/app", Tokens: []string{earlier[:7]}}}
	here.Git.Worktrees[0].Made = append(here.Git.Worktrees[0].Made, MadeCommit{SHA: earlier, AtSec: usageAt(3, 0, 1, 0) / 1000})
	here.Git.Commits = append(here.Git.Commits, RecordedCommit{SHA: earlier, CreatedSec: usageAt(3, 0, 1, 0) / 1000, OnBranch: true})
	// The other repository holds no commit of the session: it is one
	// uncommitted part there.
	there := usageInputs(sha, "/work/other")
	there.Git.Worktrees[0].Made, there.Git.Commits = nil, nil
	reportHere, recordsHere := BuildSegmentReportWithRecords(here)
	reportThere, recordsThere := BuildSegmentReportWithRecords(there)
	bodyHere := BuildAnchoredUploadPlan(reportHere, nil, sameSubject, "", UploadingPlace{}).Uploads[0].Body
	bodyThere := BuildAnchoredUploadPlan(reportThere, nil, sameSubject, "", UploadingPlace{}).Uploads[0].Body
	if len(bodyHere.Segments) != 2 || len(bodyThere.Segments) != 0 || reflect.DeepEqual(recordsHere[0].Usage, recordsThere[0].Usage) {
		t.Fatalf("the two repositories cut the session alike: %+v / %+v", bodyHere, bodyThere)
	}
	byTimeHere, byTimeThere := slotsInRanges(t, bodyHere, recordsHere[0].Usage), slotsInRanges(t, bodyThere, recordsThere[0].Usage)
	if !reflect.DeepEqual(byTimeHere, byTimeThere) || byTimeHere["2031-01-02T03:00:00Z"] != 150 {
		t.Fatalf("output tokens by slot: here %v, there %v", byTimeHere, byTimeThere)
	}
}

func TestSameRangesComparesTheCutOnly(t *testing.T) {
	sha := strings.Repeat("d", 40)
	report, _ := BuildSegmentReportWithRecords(usageInputs(sha, "/work/app"))
	body := BuildAnchoredUploadPlan(report, nil, sameSubject, "laptop", UploadingPlace{}).Uploads[0].Body
	copyOf := func() AnchoredSessionBody {
		out := body
		out.Segments = append([]AnchoredSegment(nil), body.Segments...)
		part := *body.Uncommitted
		part.Turns = append([]AnchoredTurnMark(nil), part.Turns...)
		out.Uncommitted = &part
		return out
	}
	same := copyOf()
	// What the server attached, or another machine's label, is no other cut.
	same.Machine, same.Content, same.Segments[0].FirstEvent, same.Uncommitted.Turns[1].FirstEvent = "desktop", &AnchoredContent{Events: 9}, 4, 7
	if !body.SameRanges(same) {
		t.Fatal("the same cut with other content is another cut")
	}
	for name, change := range map[string]func(*AnchoredSessionBody){
		"more records":            func(b *AnchoredSessionBody) { b.Records++ },
		"no segment":              func(b *AnchoredSessionBody) { b.Segments = nil },
		"a segment ends later":    func(b *AnchoredSessionBody) { b.Segments[0].LastOrdinal++ },
		"another first record":    func(b *AnchoredSessionBody) { b.Segments[0].First = "other" },
		"no uncommitted part":     func(b *AnchoredSessionBody) { b.Uncommitted = nil },
		"a turn begins elsewhere": func(b *AnchoredSessionBody) { b.Uncommitted.Turns[1].FirstOrdinal++ },
		"one turn fewer":          func(b *AnchoredSessionBody) { b.Uncommitted.Turns = b.Uncommitted.Turns[:1] },
		"the part ends later":     func(b *AnchoredSessionBody) { b.Uncommitted.LastOrdinal++ },
	} {
		other := copyOf()
		change(&other)
		if body.SameRanges(other) || other.SameRanges(body) {
			t.Fatalf("%s: still the same cut", name)
		}
	}
}
