package domain

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// storedRange is a range of a stored report, named by its first and last
// record, as BuildAnchoredUploadPlan makes it.
func storedRange(first, last string, firstOrdinal, lastOrdinal int, started, ended string) AnchoredRange {
	return AnchoredRange{First: first, Last: last, FirstOrdinal: firstOrdinal, LastOrdinal: lastOrdinal, StartedAt: started, EndedAt: ended}
}

// readOf lists records read in their order, each the session's own.
func readOf(ranges ...[]string) []SessionRecordRead {
	var out []SessionRecordRead
	for _, ids := range ranges {
		for _, id := range ids {
			out = append(out, SessionRecordRead{ID: id})
		}
	}
	return out
}

// storedReport is a report the server holds: two segments, a1..a3 and
// b1..b2, and an uncommitted part u1..u3.
func storedReport() AnchoredSessionBody {
	return AnchoredSessionBody{RuleVersion: AnchoredSessionRuleVersion, Records: 8,
		Segments: []AnchoredSegment{
			{AnchoredRange: storedRange("a1", "a3", 0, 2, "2031-01-02T03:00:00Z", "2031-01-02T03:10:00Z")},
			{AnchoredRange: storedRange("b1", "b2", 3, 4, "2031-01-02T03:20:00Z", "2031-01-02T03:30:00Z")},
		},
		Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("u1", "u3", 5, 7, "2031-01-02T04:00:00Z", "2031-01-02T04:30:00Z")},
	}
}

func TestStoredRecordsLackingFindsNothingWhereEveryRecordIsStillRead(t *testing.T) {
	never := func(int) bool { return true }
	for name, held := range map[string][][]string{
		// The same records, cut the same way.
		"the same records": {{"a1", "a2", "a3"}, {"b1", "b2"}, {"u1", "u2", "u3"}},
		// The session went on: more turns, and a segment where the
		// uncommitted part was.
		"a session that only grew": {{"a1", "a2", "a3"}, {"b1", "b2"}, {"u1", "u2", "u3", "v1"}, {"v2", "v3"}},
		// Other linking rules cut the same records elsewhere.
		"a re-cut of the same records": {{"a1"}, {"a2", "a3", "b1", "b2", "u1"}, {"u2"}, {"u3"}},
		// Another file of the same session, read with it now, comes first.
		"a second file read before": {{"x1", "x2", "x3", "x4"}, {"a1", "a2", "a3", "b1", "b2", "u1", "u2", "u3"}},
		// ... or its records fall between the ones the report had.
		"records added between": {{"a1", "x1", "a2", "x2", "a3"}, {"b1", "b2", "u1", "u2", "x3", "u3"}},
	} {
		if lacking := StoredRecordsLacking(storedReport(), readOf(held...), never); !reflect.DeepEqual(lacking, RecordsLacking{}) {
			t.Errorf("%s: %+v", name, lacking)
		}
	}
	// A report that holds no record lacks nothing, and neither does one
	// whose ranges are not named by their records, as one not open to the
	// reader.
	if lacking := StoredRecordsLacking(AnchoredSessionBody{}, nil, nil); !reflect.DeepEqual(lacking, RecordsLacking{}) {
		t.Fatalf("an empty report: %+v", lacking)
	}
	hidden := storedReport()
	hidden.Segments[0].First, hidden.Segments[0].Last = "", ""
	if lacking := StoredRecordsLacking(hidden, readOf([]string{"b1", "b2"}, []string{"u1", "u2", "u3"}), nil); !reflect.DeepEqual(lacking, RecordsLacking{}) {
		t.Fatalf("a hidden range: %+v", lacking)
	}
}

// The file was begun anew: the records before a point are gone, and what the
// tool wrote since is read. The report is longer than the one the server
// holds, and still lacks what it had.
func TestStoredRecordsLackingCountsWhatAFileThatWasBegunAnewLost(t *testing.T) {
	held := [][]string{{"n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8", "n9", "n10"}, {"n11", "n12"}}
	lacking := StoredRecordsLacking(storedReport(), readOf(held...), nil)
	if lacking.Records != 8 || lacking.From != "2031-01-02T03:00:00Z" || lacking.To != "2031-01-02T04:30:00Z" {
		t.Fatalf("lacking = %+v", lacking)
	}
	if span := lacking.Span(); span != "from 2031-01-02T03:00:00Z to 2031-01-02T04:30:00Z" {
		t.Fatalf("span = %q", span)
	}
	// Only the beginning was lost: the first segment, and the first record
	// of the second.
	lacking = StoredRecordsLacking(storedReport(), readOf([]string{"b2"}, []string{"u1", "u2", "u3", "n1"}), nil)
	if lacking.Records != 4 || lacking.From != "2031-01-02T03:00:00Z" || lacking.To != "2031-01-02T03:30:00Z" {
		t.Fatalf("a lost beginning: %+v", lacking)
	}
	// The end was cut off: the last record of the uncommitted part, and only
	// that one.
	lacking = StoredRecordsLacking(storedReport(), readOf([]string{"a1", "a2", "a3"}, []string{"b1", "b2"}, []string{"u1", "u2"}), nil)
	if lacking.Records != 1 || lacking.From != "2031-01-02T04:00:00Z" || lacking.To != "2031-01-02T04:30:00Z" {
		t.Fatalf("a lost end: %+v", lacking)
	}
	// Records between the two ends of a range were lost: the difference.
	lacking = StoredRecordsLacking(storedReport(), readOf([]string{"a1", "a3"}, []string{"b1", "b2"}, []string{"u1", "u2", "u3"}), nil)
	if lacking.Records != 1 || lacking.From != "2031-01-02T03:00:00Z" || lacking.To != "2031-01-02T03:10:00Z" {
		t.Fatalf("a lost middle: %+v", lacking)
	}
	// Nothing at all is read of the session any more.
	if lacking := StoredRecordsLacking(storedReport(), nil, nil); lacking.Records != 8 {
		t.Fatalf("no records: %+v", lacking)
	}
}

// One end of a range is read and the other is not: the range keeps what is
// read from that end up to the next range, or after the one before, and lacks
// the rest, not all but one of its records.
func TestStoredRecordsLackingCountsFromTheEndThatIsStillRead(t *testing.T) {
	ids := make([]string, 100)
	for index := range ids {
		ids[index] = "r" + strconv.Itoa(index+1)
	}
	one := AnchoredSessionBody{Records: 100, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("r1", "r100", 0, 99, "2031-01-02T03:00:00Z", "2031-01-02T04:00:00Z")}}
	if lacking := StoredRecordsLacking(one, readOf(ids[:90]), nil); lacking.Records != 10 {
		t.Fatalf("the last 10 lost: %+v", lacking)
	}
	if lacking := StoredRecordsLacking(one, readOf(ids[10:]), nil); lacking.Records != 10 {
		t.Fatalf("the first 10 lost: %+v", lacking)
	}
	// The next range bounds what counts for the one before it.
	if lacking := StoredRecordsLacking(storedReport(), readOf([]string{"a1", "a2"}, []string{"b1", "b2"}, []string{"u1", "u2", "u3"}), nil); lacking.Records != 1 {
		t.Fatalf("a3 lost: %+v", lacking)
	}
	if lacking := StoredRecordsLacking(storedReport(), readOf([]string{"a1", "a2", "a3"}, []string{"b2"}, []string{"u1", "u2", "u3"}), nil); lacking.Records != 1 {
		t.Fatalf("b1 lost: %+v", lacking)
	}
	// A record appended after the cut is no record of the range; the end
	// that is gone is lacking all the same.
	if lacking := StoredRecordsLacking(storedReport(), readOf([]string{"a1", "a2", "a3"}, []string{"b1", "b2"}, []string{"u1", "u2", "n1", "n2"}), nil); lacking.Records != 1 {
		t.Fatalf("u3 lost and records appended: %+v", lacking)
	}
}

// Records that now belong to another session of the same run, because a
// session that started earlier holds copies of them too, are not lost while
// this session's files still hold them and the session they belong to is
// sent. A record that is only in the other session's file is not read here.
func TestStoredRecordsLackingCountsCopiesOnlyWhereTheyAreKept(t *testing.T) {
	copies := map[string]bool{"a1": true, "a2": true, "a3": true, "b1": true}
	read := func(ids ...string) []SessionRecordRead {
		out := make([]SessionRecordRead, len(ids))
		for index, id := range ids {
			out[index] = SessionRecordRead{ID: id, Copy: copies[id]}
		}
		return out
	}
	all := read("a1", "a2", "a3", "b1", "b2", "u1", "u2", "u3")
	sent := func(position int) bool { return true }
	if lacking := StoredRecordsLacking(storedReport(), all, sent); lacking.Records != 0 {
		t.Fatalf("moved records: %+v", lacking)
	}
	// The session they belong to is not sent: removed, outside the
	// automatic scope, or not named. They would be on the server nowhere.
	notSent := func(position int) bool { return !all[position].Copy }
	if lacking := StoredRecordsLacking(storedReport(), all, notSent); lacking.Records != 4 {
		t.Fatalf("copies of a session that is not sent: %+v", lacking)
	}
	// A range of which one end moved and the other is gone still lacks.
	if lacking := StoredRecordsLacking(storedReport(), read("a1", "a2", "b1", "b2", "u1", "u2", "u3"), sent); lacking.Records != 1 {
		t.Fatalf("half moved, half gone: %+v", lacking)
	}
	// The incident with a fork: the first end of the range is now only in
	// the fork's file, which begins with copies of m1..m6, and this file
	// was begun anew keeping m9 and m10. m7 and m8 are gone, and nothing
	// says which of the fork's records were the range's: the range is not
	// held.
	fork := AnchoredSessionBody{Records: 10, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("m1", "m10", 0, 9, "2031-01-02T03:00:00Z", "2031-01-02T03:10:00Z")}}
	if lacking := StoredRecordsLacking(fork, readOf([]string{"m9", "m10", "n1"}), nil); lacking.Records != 8 {
		t.Fatalf("one end only in another session's file: %+v", lacking)
	}
}

// Why records are lacking: the files set aside still hold them, or another
// session the run does not send now owns them, or neither.
func TestExplainRecordsLackingNamesWhatStillHoldsThem(t *testing.T) {
	stored := storedReport()
	// The uncommitted part is in a file of the session that worked in a
	// worktree since removed.
	read := readOf([]string{"a1", "a2", "a3"}, []string{"b1", "b2"})
	lacking := StoredRecordsLacking(stored, read, nil)
	aside := &RecordedAside{Folders: []string{"/work/app-topic"}, Read: []string{"a1", "a2", "a3", "b1", "b2", "u1", "u2", "u3"}}
	explained := ExplainRecordsLacking(stored, lacking, read, CopyOwners{}, aside)
	if explained.Records != 3 || explained.Held != 3 || !reflect.DeepEqual(explained.Folders, []string{"/work/app-topic"}) || explained.Sessions != nil {
		t.Fatalf("set aside: %+v", explained)
	}
	key := SessionUploadKey{Provider: ProviderClaude, SessionID: "session-1"}
	reason := RecordsLackingReason(key, explained)
	for _, want := range []string{"holds 3 records of this session", "this session's files on this computer still hold them, from work in /work/app-topic, which is no longer inside one of the repository's worktrees",
		"git worktree add /work/app-topic", "cxt segments push claude session-1 --drop-missing"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("missing %q in %q", want, reason)
		}
	}
	if fix := RecordsLackingFix(key, explained); fix != "git worktree add /work/app-topic" {
		t.Fatalf("fix: %q", fix)
	}
	// Files set aside that hold nothing of the report are not named.
	unrelated := &RecordedAside{Folders: []string{"/work/other"}, Read: []string{"a1", "a2", "a3", "b1", "b2", "x1"}}
	if explained := ExplainRecordsLacking(stored, lacking, read, CopyOwners{}, unrelated); explained.Held != 0 || explained.Folders != nil {
		t.Fatalf("unrelated files set aside: %+v", explained)
	}
	// Copies of a session the run does not send.
	copied := []SessionRecordRead{{ID: "a1"}, {ID: "a2"}, {ID: "a3"}, {ID: "b1"}, {ID: "b2"}, {ID: "u1", Copy: true}, {ID: "u2", Copy: true}, {ID: "u3", Copy: true}}
	lacking = StoredRecordsLacking(stored, copied, func(position int) bool { return !copied[position].Copy })
	explained = ExplainRecordsLacking(stored, lacking, copied, CopyOwners{Unsent: []string{"claude fork"}}, nil)
	if explained.Held != 3 || !reflect.DeepEqual(explained.Sessions, []string{"claude fork"}) || RecordsLackingFix(key, explained) != "cxt segments push" ||
		!strings.Contains(explained.Says(), "as records that now belong to claude fork, which this run does not send") {
		t.Fatalf("copies not sent: %+v %q", explained, explained.Says())
	}
	// Records that are gone stay the command that drops them: b1 and b2
	// are in no file, the uncommitted part is in the file set aside.
	gone := StoredRecordsLacking(stored, readOf([]string{"a1", "a2", "a3"}), nil)
	partly := &RecordedAside{Folders: []string{"/work/app-topic"}, Read: []string{"a1", "a2", "a3", "u1", "u2", "u3"}}
	explained = ExplainRecordsLacking(stored, gone, readOf([]string{"a1", "a2", "a3"}), CopyOwners{}, partly)
	if explained.Records != 5 || explained.Held != 3 || RecordsLackingFix(key, explained) != DropMissingCommand(key) ||
		!strings.Contains(explained.Says(), "still hold 3 of them") || !strings.Contains(explained.Says(), "the other 2 are in none of its files on this computer") {
		t.Fatalf("partly gone: %+v %q", explained, explained.Says())
	}
}

// Records in a file set aside whose folder is there, as the home folder a
// session began in, are not a worktree to add back; records that wait on
// another session the server did not store have no command of their own;
// and a way back is said only when it brings back every record lacking.
func TestExplainRecordsLackingSaysAWayBackOnlyWhereThereIsOne(t *testing.T) {
	stored := storedReport()
	key := SessionUploadKey{Provider: ProviderClaude, SessionID: "session-1"}
	read := readOf([]string{"a1", "a2", "a3"}, []string{"b1", "b2"})
	lacking := StoredRecordsLacking(stored, read, nil)
	home := &RecordedAside{Elsewhere: true, Read: []string{"a1", "a2", "a3", "b1", "b2", "u1", "u2", "u3"}}
	explained := ExplainRecordsLacking(stored, lacking, read, CopyOwners{}, home)
	if explained.Held != 3 || explained.Folders != nil || !explained.Elsewhere || explained.Remedy() != "" || RecordsLackingFix(key, explained) != DropMissingCommand(key) ||
		!strings.Contains(explained.Says(), "still hold them, in a file of the session that no longer works inside the repository") ||
		strings.Contains(RecordsLackingReason(key, explained), "git worktree add") {
		t.Fatalf("a folder that is there: %+v %q", explained, RecordsLackingReason(key, explained))
	}
	// Only some of them are in the worktree's file: adding it back would
	// not be enough, and it is not offered as the way.
	gone := StoredRecordsLacking(stored, readOf([]string{"a1", "a2", "a3"}), nil)
	partly := &RecordedAside{Folders: []string{"/work/app-topic"}, Read: []string{"a1", "a2", "a3", "u1", "u2", "u3"}}
	explained = ExplainRecordsLacking(stored, gone, readOf([]string{"a1", "a2", "a3"}), CopyOwners{}, partly)
	if explained.Held != 3 || explained.Records != 5 || explained.Remedy() != "" || strings.Contains(RecordsLackingReason(key, explained), "the next upload sends them with the rest") {
		t.Fatalf("partly in the worktree's file: %+v %q", explained, RecordsLackingReason(key, explained))
	}
	// They now belong to a session the server did not store in this run.
	copied := []SessionRecordRead{{ID: "a1"}, {ID: "a2"}, {ID: "a3"}, {ID: "b1"}, {ID: "b2"}, {ID: "u1", Copy: true}, {ID: "u2", Copy: true}, {ID: "u3", Copy: true}}
	lacking = StoredRecordsLacking(stored, copied, func(position int) bool { return !copied[position].Copy })
	explained = ExplainRecordsLacking(stored, lacking, copied, CopyOwners{Unstored: []string{"claude earlier"}}, nil)
	if explained.Held != 3 || !reflect.DeepEqual(explained.Unstored, []string{"claude earlier"}) || explained.Sessions != nil || RecordsLackingFix(key, explained) != "" ||
		!strings.Contains(explained.Says(), "now belong to claude earlier, which the server did not store in this run") ||
		explained.Remedy() != "once the server stores claude earlier, the next upload keeps them on the server with it" {
		t.Fatalf("an owner not stored: %+v %q", explained, explained.Remedy())
	}
	// The server refused that session for a reason another upload meets
	// again: there is no way back but to give them up, and no "once the
	// server stores it".
	explained = ExplainRecordsLacking(stored, lacking, copied, CopyOwners{Refused: []string{"claude earlier"}}, nil)
	if explained.Held != 3 || !reflect.DeepEqual(explained.Refused, []string{"claude earlier"}) || explained.Unstored != nil || explained.Remedy() != "" ||
		RecordsLackingFix(key, explained) != DropMissingCommand(key) ||
		!strings.Contains(explained.Says(), "now belong to claude earlier, whose report the server refused in this run for a reason another upload meets again") ||
		strings.Contains(RecordsLackingReason(key, explained), "Once the server stores") {
		t.Fatalf("an owner refused for good: %+v %q", explained, RecordsLackingReason(key, explained))
	}
	// That session was removed from the server: an upload of every session
	// does not send it, so that is not the fix; allowing it again is said as
	// the other way, since it uploads the session again.
	explained = ExplainRecordsLacking(stored, lacking, copied, CopyOwners{Removed: []string{"claude fork"}}, nil)
	reason := RecordsLackingReason(key, explained)
	if explained.Held != 3 || !reflect.DeepEqual(explained.Removed, []string{"claude fork"}) || explained.Sessions != nil || explained.Remedy() != "" ||
		RecordsLackingFix(key, explained) != DropMissingCommand(key) ||
		!strings.Contains(explained.Says(), "now belong to claude fork, which was removed from the server") ||
		!strings.Contains(reason, "Allowing claude fork again (cxt segments allow claude fork) keeps on the server those that belong to it, and uploads it again") ||
		strings.Contains(reason, "cxt segments push.") {
		t.Fatalf("an owner removed: %+v %q", explained, reason)
	}
	// With another that the next upload would put right, the removed one
	// still leaves no way but to give them up.
	explained = ExplainRecordsLacking(stored, lacking, copied, CopyOwners{Unstored: []string{"claude earlier"}, Removed: []string{"claude fork"}}, nil)
	if RecordsLackingFix(key, explained) != DropMissingCommand(key) || explained.Remedy() != "" {
		t.Fatalf("an owner removed and one not stored: %+v fix %q", explained, RecordsLackingFix(key, explained))
	}
}

// The records a stored report is known to hold: those of each range whose
// two ends are read with exactly as many records from the one to the other
// as the range counts.
func TestStoredRecordsWithinNamesOnlyRangesTheRecordsFit(t *testing.T) {
	stored := storedReport()
	names := func(within map[string]bool) string {
		var out []string
		for _, id := range []string{"a1", "a2", "a3", "x", "b1", "b2", "u1", "u2", "u3"} {
			if within[id] {
				out = append(out, id)
			}
		}
		return strings.Join(out, " ")
	}
	if got := names(StoredRecordsWithin(stored, readOf([]string{"a1", "a2", "a3"}, []string{"b1", "b2"}, []string{"u1", "u2", "u3"}), nil)); got != "a1 a2 a3 b1 b2 u1 u2 u3" {
		t.Fatalf("every range: %q", got)
	}
	// A record between the ends of a range that it does not count may be
	// one it never held, and an end that is gone says nothing of the rest.
	added := readOf([]string{"a1", "x", "a2", "a3"}, []string{"b2"}, []string{"u1", "u2", "u3"})
	if got := names(StoredRecordsWithin(stored, added, nil)); got != "u1 u2 u3" {
		t.Fatalf("a record added between, an end gone: %q", got)
	}
	// A copy of a kept session's record between the ends is not one a report
	// built of the session counts, as a report built with it holds it there:
	// left out of the count, the range fits, and the copy is not named.
	if got := names(StoredRecordsWithin(stored, added, func(position int) bool { return added[position].ID != "x" })); got != "a1 a2 a3 u1 u2 u3" {
		t.Fatalf("a copy left out of the count: %q", got)
	}
	// An end left out of the count, as a record that moved to another
	// session since the report was built, still fits when every record read
	// gives the count.
	whole := readOf([]string{"a1", "a2", "a3"}, []string{"b2"}, []string{"u1", "u2", "u3"})
	if got := names(StoredRecordsWithin(stored, whole, func(position int) bool { return whole[position].ID != "a1" })); got != "a1 a2 a3 u1 u2 u3" {
		t.Fatalf("an end left out of the count: %q", got)
	}
	// The two ends count either way, though they belong to another session
	// now: r1..r7 held r1, r2 and r7; r4 is a copy it did not count, and r7
	// moved to another session since.
	moved := AnchoredSessionBody{Records: 3, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("r1", "r7", 0, 2, "2031-01-02T03:00:00Z", "2031-01-02T04:00:00Z")}}
	movedRead := []SessionRecordRead{{ID: "r1", Copy: true}, {ID: "r2", Copy: true}, {ID: "r4", Copy: true}, {ID: "r7", Copy: true}, {ID: "r15"}}
	if got := StoredRecordsWithin(moved, movedRead, func(position int) bool { return position < 2 || position == 4 }); !reflect.DeepEqual(got, map[string]bool{"r1": true, "r2": true, "r7": true}) {
		t.Fatalf("an end that moved to another session: %v", got)
	}
	// Fitting neither way names nothing of the range.
	if got := names(StoredRecordsWithin(stored, added, func(position int) bool { return added[position].ID != "a1" })); got != "u1 u2 u3" {
		t.Fatalf("a range that fits neither way: %q", got)
	}
	// The records a report names: those of the ranges that fit, and the
	// ends read of those that do not.
	if got := names(StoredRecordsNamed(stored, added, nil, nil, nil, nil, 0, nil)); got != "a1 a3 b2 u1 u2 u3" {
		t.Fatalf("named: %q", got)
	}
	// A copy of part of a range: of the records counted, those whose time
	// lies within the range's are named with the end that is read. Records
	// of other times are not, and neither are they while the removed
	// session's own files still hold both ends.
	part := readOf([]string{"a1", "a2", "x"})
	times := map[string]string{"a1": "2031-01-02T03:00:00Z", "a2": "2031-01-02T03:05:00Z", "x": "2031-01-02T03:15:00Z"}
	at := func(position int) (int64, bool) {
		when, err := time.Parse(time.RFC3339, times[part[position].ID])
		return when.UnixMilli(), err == nil
	}
	if got := names(StoredRecordsNamed(stored, part, nil, at, nil, nil, 0, nil)); got != "a1 a2" {
		t.Fatalf("a copy of part of a range: %q", got)
	}
	times["x"] = "2031-01-02T03:08:00Z"
	if got := names(StoredRecordsNamed(stored, part, nil, at, nil, nil, 0, nil)); got != "a1 a2 x" {
		t.Fatalf("a record of its own in the time of the range: %q", got)
	}
	if got := names(StoredRecordsNamed(stored, part, nil, at, func(id string) bool { return id == "a1" || id == "a3" }, nil, 0, nil)); got != "a1" {
		t.Fatalf("the removed session's files hold the range: %q", got)
	}
	// A copy of the middle of a range, with neither end: only the records
	// whose time is one of the range's records' (copied) are named, not a
	// record of its own written in the same time.
	middle := readOf([]string{"a2", "x"})
	times["x"] = "2031-01-02T03:08:00Z"
	at = func(position int) (int64, bool) {
		when, err := time.Parse(time.RFC3339, times[middle[position].ID])
		return when.UnixMilli(), err == nil
	}
	a2, _ := time.Parse(time.RFC3339, times["a2"])
	copied := func(ms int64) bool { return ms == a2.UnixMilli() }
	if got := names(StoredRecordsNamed(stored, middle, nil, at, nil, copied, 0, nil)); got != "a2" {
		t.Fatalf("a copy of the middle of a range: %q", got)
	}
	// Without the times of the range's records, the whole of its time is
	// taken.
	if got := names(StoredRecordsNamed(stored, middle, nil, at, nil, nil, 0, nil)); got != "a2 x" {
		t.Fatalf("a copy of the middle of a range, its records' times unknown: %q", got)
	}
}

// Of a range with one end among converted Codex records, as many of them are
// taken from there on as the range and what the report left out had records,
// and none at all when the records are only looked for as held.
func TestStoredRecordsNamedTakesOnlySoManyConvertedRecords(t *testing.T) {
	read := make([]SessionRecordRead, 9)
	for index := range read {
		read[index].ID = fmt.Sprintf("rollout-%d/item-%d", 2*index+2, index+1)
		read[index].Key = fmt.Sprintf("%s@%d", read[index].ID, index)
	}
	read[8] = SessionRecordRead{ID: "turn/own"}
	at := func(int) (int64, bool) { return 0, false }
	for name, test := range map[string]struct {
		first, last string
		records     int
		leftOut     int
		at          func(int) (int64, bool)
		still       func(string) bool
		want        string
	}{
		"from its first record":                 {"rollout-4/item-2", "gone", 3, 0, at, nil, "2 3 4"},
		"with what the report left out":         {"rollout-4/item-2", "gone", 3, 2, at, nil, "2 3 4 5 6"},
		"back from its last record":             {"gone", "rollout-10/item-5", 3, 0, at, nil, "3 4 5"},
		"no further than its last record":       {"rollout-4/item-2", "rollout-8/item-4", 9, 0, at, nil, "2 3 4"},
		"only converted records":                {"rollout-14/item-7", "gone", 5, 0, at, nil, "7 8"},
		"the removed session's file has both":   {"rollout-4/item-2", "gone", 3, 0, at, func(string) bool { return true }, "2"},
		"no end is here":                        {"gone", "gone too", 3, 0, at, nil, ""},
		"only as what the server holds of it":   {"rollout-4/item-2", "gone", 3, 0, nil, nil, "2"},
		"as held, and the report left some out": {"rollout-4/item-2", "gone", 3, 2, nil, nil, "2"},
	} {
		stored := AnchoredSessionBody{Records: test.records, Uncommitted: &AnchoredUncommitted{AnchoredRange: AnchoredRange{First: test.first, Last: test.last, LastOrdinal: test.records - 1}}}
		named := StoredRecordsNamed(stored, read, nil, test.at, test.still, nil, test.leftOut, nil)
		var got []string
		for index, record := range read {
			if named[record.ID] {
				got = append(got, strconv.Itoa(index+1))
			}
		}
		if strings.Join(got, " ") != test.want {
			t.Errorf("%s: %q, want %q", name, strings.Join(got, " "), test.want)
		}
	}
}

// What a report left out of its ranges is taken once, whatever the number of
// them: another session that shares a name of each loses no more records than
// the removed session had.
func TestStoredRecordsNamedTakesWhatWasLeftOutOnce(t *testing.T) {
	stored := AnchoredSessionBody{Records: 4}
	for index, ends := range [][2]string{{"rollout-2/item-1", "gone"}, {"rollout-40/item-20", "gone too"}} {
		stored.Segments = append(stored.Segments, AnchoredSegment{AnchoredRange: AnchoredRange{First: ends[0], Last: ends[1], FirstOrdinal: 2 * index, LastOrdinal: 2*index + 1}})
	}
	var read []SessionRecordRead
	for k := 1; k <= 40; k++ {
		id := fmt.Sprintf("rollout-%d/item-%d", 2*k, k)
		read = append(read, SessionRecordRead{ID: id, Key: id + "@1"})
	}
	at := func(int) (int64, bool) { return 0, false }
	for leftOut, want := range map[int]int{0: 4, 4: 8} {
		if named := StoredRecordsNamed(stored, read, nil, at, nil, nil, leftOut, nil); len(named) != want {
			t.Errorf("%d left out: %d taken, want %d", leftOut, len(named), want)
		}
	}
}

// Threads that share only a name of converted records are not known for
// copies by it: of an ordinary record written within the range's time, the
// times of the range's records decide.
func TestStoredRecordsNamedTakesNoTurnsByAConvertedName(t *testing.T) {
	stored := AnchoredSessionBody{Records: 3, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("rollout-2/item-1", "gone", 0, 2, "2031-01-02T03:00:00Z", "2031-01-02T04:00:00Z")}}
	read := []SessionRecordRead{{ID: "rollout-2/item-1", Key: "rollout-2/item-1@1"}, {ID: "turn/a"}, {ID: "turn/b"}}
	from, _ := time.Parse(time.RFC3339, "2031-01-02T03:00:00Z")
	at := func(position int) (int64, bool) { return from.UnixMilli() + int64(position)*60000, true }
	copied := func(ms int64) bool { return ms == from.UnixMilli()+2*60000 }
	if got := StoredRecordsNamed(stored, read, nil, at, nil, copied, 0, nil); !reflect.DeepEqual(got, map[string]bool{"rollout-2/item-1": true, "turn/b": true}) {
		t.Fatalf("named: %v", got)
	}

	// A turn the last report of the session passed over is taken whatever its
	// time, as it has the one of its own fork. A converted record is not: the
	// count of the range speaks for those.
	read = append(read, SessionRecordRead{ID: "turn/c"}, SessionRecordRead{ID: "rollout-4/item-2", Key: "rollout-4/item-2@2"}, SessionRecordRead{ID: "rollout-6/item-3", Key: "rollout-6/item-3@3"}, SessionRecordRead{ID: "rollout-8/item-4", Key: "rollout-8/item-4@4"})
	at = func(position int) (int64, bool) { return from.UnixMilli() + int64(position)*3600000, true }
	copied = func(int64) bool { return false }
	passed := func(position int) bool { return position > 1 }
	if got := StoredRecordsNamed(stored, read, nil, at, nil, copied, 0, passed); !reflect.DeepEqual(got, map[string]bool{"rollout-2/item-1": true, "rollout-4/item-2": true, "rollout-6/item-3": true, "turn/b": true, "turn/c": true}) {
		t.Fatalf("named with what the last report passed over: %v", got)
	}
	// Nothing is taken for it where no converted end is here.
	if got := StoredRecordsNamed(stored, read[1:], nil, at, nil, copied, 0, func(int) bool { return true }); len(got) != 0 {
		t.Fatalf("named without an end: %v", got)
	}
}

// A report built while another session's record lay between the ends of one
// of its ranges leaves it out, and says so, whether that record was withheld
// or a copy of a record of a session that is kept; while the server holds
// that report, the record is not lacking from it, though the count cannot
// tell.
func TestStoredRecordsLackingTakesNoRecordTheReportLeftOut(t *testing.T) {
	stored := AnchoredSessionBody{Records: 3, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("a1", "c1", 0, 2, "2031-01-02T03:00:00Z", "2031-01-02T04:00:00Z")}}
	read := []SessionRecordRead{{ID: "x0", Copy: true}, {ID: "a1"}, {ID: "k1", Copy: true}, {ID: "a2"}, {ID: "a3", Copy: true, Withheld: true}, {ID: "c1"}}
	if left := ReportLeavesOut(stored, read); !reflect.DeepEqual(left, []string{"k1", "a3"}) {
		t.Fatalf("left out: %v", left)
	}
	read = []SessionRecordRead{{ID: "a1"}, {ID: "a2"}, {ID: "a3", Copy: true, Withheld: true}, {ID: "c1"}}
	kept := func(position int) bool { return position != 2 }
	if lacking := StoredRecordsLacking(stored, read, kept); lacking.Records != 1 {
		t.Fatalf("a withheld record between the ends, not known to be left out: %+v", lacking)
	}
	if lacking := StoredRecordsLacking(stored, LeftOut(read, []string{"a3"}), kept); lacking.Records != 0 {
		t.Fatalf("a withheld record the report left out: %+v", lacking)
	}
	if !read[2].Withheld {
		t.Fatal("LeftOut changed the records it was given")
	}
	// The line that names the copy is the one whose marks count.
	record := SessionUploadRecord{Report: &stored, Log: []SessionUploadLogEntry{
		{Report: SegmentPushStored, ReportHash: Fingerprint(stored), ServerHash: "sha256:a", LeftOut: []string{"a3"}},
		{Report: SegmentPushProtected},
	}}
	if line, hash, ok := record.TakenLine(); !ok || hash != "sha256:a" || !reflect.DeepEqual(line.LeftOut, []string{"a3"}) {
		t.Fatalf("taken line: %+v %q %v", line, hash, ok)
	}
	if ids, ok := record.LeftOutOf("sha256:a"); !ok || !reflect.DeepEqual(ids, []string{"a3"}) {
		t.Fatalf("left out of the report the server holds: %v %v", ids, ok)
	}
	if _, ok := record.LeftOutOf("sha256:b"); ok {
		t.Fatal("the marks of a report the server no longer holds count")
	}
	record.Log = append(record.Log, SessionUploadLogEntry{Report: SegmentPushStored, ReportHash: "another"})
	if _, _, ok := record.TakenLine(); ok {
		t.Fatal("a copy the newest stored line does not name is not taken")
	}
}

// Without a log line, a range that counts just the session's own records
// between its ends holds no withheld one there. That is taken only of records
// with a Key: another session may have their names. It is not taken at all where
// one of the session's own records may be missing from the report, since another
// session has its name: the withheld one then makes up the count.
func TestLeftOutByCount(t *testing.T) {
	keyed := SessionRecordRead{ID: "rollout-4/item-2", Key: "rollout-4/item-2@1", Copy: true, Withheld: true}
	plain := SessionRecordRead{ID: "a3", Copy: true, Withheld: true}
	first := SessionRecordRead{ID: "a1", Copy: true, Withheld: true, Key: "a1@1"}
	own, unique := SessionRecordRead{ID: "rollout-6/item-3", Key: "rollout-6/item-3@1"}, SessionRecordRead{ID: "rollout-7/item-3", Key: "rollout-7/item-3@1"}
	begin := SessionRecordRead{ID: "a1", Key: "a1@2"}
	shared := func(id string) bool { return id == own.ID || id == "a1" }
	for name, test := range map[string]struct {
		read    []SessionRecordRead
		records int
		cleared bool
	}{
		"just its own are counted":       {[]SessionRecordRead{{ID: "a1"}, keyed, {ID: "a2"}, {ID: "c1"}}, 3, true},
		"a kept copy is not counted":     {[]SessionRecordRead{{ID: "a1"}, keyed, {ID: "k", Copy: true}, {ID: "a2"}, {ID: "c1"}}, 3, true},
		"one more is counted":            {[]SessionRecordRead{{ID: "a1"}, keyed, {ID: "a2"}, {ID: "c1"}}, 4, false},
		"its own are more than counted":  {[]SessionRecordRead{{ID: "a1"}, keyed, {ID: "a2"}, {ID: "b2"}, {ID: "c1"}}, 3, false},
		"the removed session's for sure": {[]SessionRecordRead{{ID: "a1"}, plain, {ID: "a2"}, {ID: "c1"}}, 3, false},
		"after the range":                {[]SessionRecordRead{{ID: "a1"}, {ID: "a2"}, {ID: "c1"}, keyed}, 3, false},
		"an end is withheld":             {[]SessionRecordRead{first, keyed, {ID: "a2"}, {ID: "b2"}, {ID: "c1"}}, 3, false},
		"an end is gone":                 {[]SessionRecordRead{{ID: "a1"}, keyed, {ID: "a2"}, {ID: "b2"}}, 3, false},
		"its own has another's name":     {[]SessionRecordRead{{ID: "a1"}, keyed, own, {ID: "c1"}}, 3, false},
		"its own has a name of its own":  {[]SessionRecordRead{{ID: "a1"}, keyed, unique, {ID: "c1"}}, 3, true},
		"an end has another's name":      {[]SessionRecordRead{begin, keyed, {ID: "a2"}, {ID: "c1"}}, 3, true},
	} {
		stored := AnchoredSessionBody{Records: test.records, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("a1", "c1", 0, test.records-1, "2031-01-02T03:00:00Z", "2031-01-02T04:00:00Z")}}
		before, cleared := append([]SessionRecordRead(nil), test.read...), 0
		for position, record := range LeftOutByCount(stored, test.read, shared) {
			if test.read[position].Withheld && !record.Withheld {
				cleared++
			}
		}
		if cleared > 1 || (cleared == 1) != test.cleared || !reflect.DeepEqual(before, test.read) {
			t.Errorf("%s: %d cleared", name, cleared)
		}
	}
}

// What the last report of a session passed over lies before its last record and
// in none of its ranges, or is named as left out between the ends of one.
func TestPassedOver(t *testing.T) {
	stored := AnchoredSessionBody{Records: 3,
		Segments:    []AnchoredSegment{{AnchoredRange: storedRange("a1", "a3", 0, 1, "2031-01-02T03:00:00Z", "2031-01-02T03:10:00Z")}},
		Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("b1", "b1", 2, 2, "2031-01-02T04:00:00Z", "2031-01-02T04:00:00Z")}}
	for ids, want := range map[string]string{
		"c1 a1 c2 a3 c3 b1 d1": "c1 c2 c3",
		"a1 a3 b1 d1":          "",
		"c1 a1 a3 d1":          "", // b1 is gone
		"d1 d2":                "",
	} {
		read := readOf(strings.Fields(ids))
		var got []string
		for position, passed := range PassedOver(stored, read, []string{"c2", "d1"}) {
			if passed {
				got = append(got, read[position].ID)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %v, want %q", ids, got, want)
		}
	}
}

// The copy kept here is the report the server holds as far as this
// computer knows, until a later line names another report the server held.
func TestLastKnownReport(t *testing.T) {
	body := AnchoredSessionBody{Records: 1, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("a1", "a1", 0, 0, "2031-01-02T03:00:00Z", "2031-01-02T03:00:00Z")}}
	record := SessionUploadRecord{Report: &body, Log: []SessionUploadLogEntry{{Report: SegmentPushStored, ReportHash: Fingerprint(body), ServerHash: "sha256:a"}}}
	if !record.LastKnownReport() {
		t.Fatal("the copy the server took is known")
	}
	record.Log = append(record.Log, SessionUploadLogEntry{Action: "not sent"})
	if !record.LastKnownReport() {
		t.Fatal("a line without a hash changes nothing")
	}
	record.Log = append(record.Log, SessionUploadLogEntry{Report: SegmentPushProtected, ServerHash: "sha256:b"})
	if record.LastKnownReport() {
		t.Fatal("a later line names another report the server held")
	}
}

// The positions of a report's ranges in the files it was built from: from
// the first to the last record of each range whose two ends are read, with
// what lies between them.
func TestStoredRangePositions(t *testing.T) {
	stored := AnchoredSessionBody{Records: 3,
		Segments:    []AnchoredSegment{{AnchoredRange: storedRange("a1", "a3", 0, 1, "2031-01-02T03:00:00Z", "2031-01-02T03:10:00Z")}},
		Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("b1", "b2", 2, 3, "2031-01-02T04:00:00Z", "2031-01-02T04:10:00Z")}}
	read := readOf([]string{"c1", "a1", "c2", "a3", "c3", "b2"})
	if got := StoredRangePositions(stored, read); !reflect.DeepEqual(got, []bool{false, true, true, true, false, false}) {
		t.Fatalf("positions: %v", got)
	}
}

// An end of a range is a record the range holds: read and not kept, it is
// lacking, whatever else between the ends is kept. Another session's copy
// kept between them does not stand in for it.
func TestStoredRecordsLackingCountsAnEndThatIsNotKept(t *testing.T) {
	// The server's report holds x1..h2 as one range of two records; read
	// now: x1, the copy h1 of a session that is stored, and h2.
	stored := AnchoredSessionBody{Records: 2, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("x1", "h2", 0, 1, "2031-01-02T03:00:00Z", "2031-01-02T04:00:00Z")}}
	read := []SessionRecordRead{{ID: "x1", Copy: true}, {ID: "h1", Copy: true}, {ID: "h2"}}
	if lacking := StoredRecordsLacking(stored, read, func(position int) bool { return position != 0 }); lacking.Records != 1 {
		t.Fatalf("an end not kept: %+v", lacking)
	}
	if lacking := StoredRecordsLacking(stored, read, nil); lacking.Records != 0 {
		t.Fatalf("every record kept: %+v", lacking)
	}
	// Both ends not kept, with as many kept between as the range counts.
	stored.Records, stored.Uncommitted.LastOrdinal = 3, 2
	if lacking := StoredRecordsLacking(stored, read, func(position int) bool { return position == 1 }); lacking.Records != 2 {
		t.Fatalf("both ends not kept: %+v", lacking)
	}
	// One end read and not kept, the other gone.
	if lacking := StoredRecordsLacking(stored, read[:2], func(position int) bool { return position == 1 }); lacking.Records != 2 {
		t.Fatalf("one end not kept, the other gone: %+v", lacking)
	}
	// A withheld record between the ends that is not kept is one of the
	// range's: a kept copy of another session's record does not stand in
	// for it.
	stored.Records, stored.Uncommitted.LastOrdinal = 3, 2
	withheld := []SessionRecordRead{{ID: "x1"}, {ID: "x2", Copy: true, Withheld: true}, {ID: "h1", Copy: true}, {ID: "h2"}}
	if lacking := StoredRecordsLacking(stored, withheld, func(position int) bool { return position != 1 }); lacking.Records != 1 {
		t.Fatalf("a withheld record between the ends: %+v", lacking)
	}
	withheld[1].Withheld = false
	if lacking := StoredRecordsLacking(stored, withheld, func(position int) bool { return position != 1 }); lacking.Records != 0 {
		t.Fatalf("a copy that is not withheld: %+v", lacking)
	}
	// A range of one record, read and not kept.
	single := AnchoredSessionBody{Records: 1, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("x1", "x1", 0, 0, "2031-01-02T03:00:00Z", "2031-01-02T03:00:00Z")}}
	if lacking := StoredRecordsLacking(single, read, func(position int) bool { return position != 0 }); lacking.Records != 1 {
		t.Fatalf("a single record not kept: %+v", lacking)
	}
}

// The fingerprint of what a run compares changes with the records read and
// with which copies are kept.
func TestRecordsReadFingerprintNamesTheRecordsAndWhatIsKept(t *testing.T) {
	read := []SessionRecordRead{{ID: "a1"}, {ID: "u1", Copy: true}}
	all := RecordsReadFingerprint(read, nil)
	if all != RecordsReadFingerprint(read, func(int) bool { return true }) || all == RecordsReadFingerprint(read, func(position int) bool { return position == 0 }) ||
		all == RecordsReadFingerprint(append(read, SessionRecordRead{ID: "a2"}), nil) {
		t.Fatal("the fingerprint does not follow the records and what is kept")
	}
}

// A copy kept under .cxt/sessions stands for records whose files are gone:
// the records it names, with as many between them as it counts.
func TestAnchoredSessionRecordsNamedStandForTheCopy(t *testing.T) {
	copyOf := storedReport()
	named := AnchoredSessionRecordsNamed(copyOf)
	if len(named) != 8 || named[0].ID != "a1" || named[2].ID != "a3" || named[3].ID != "b1" || named[7].ID != "u3" {
		t.Fatalf("named: %+v", named)
	}
	if lacking := StoredRecordsLacking(copyOf, named, nil); lacking.Records != 0 {
		t.Fatalf("the copy against itself: %+v", lacking)
	}
	// The server holds a newer report: the copy's records and five more.
	newer := storedReport()
	newer.Records = 13
	newer.Segments = append(newer.Segments, AnchoredSegment{AnchoredRange: newer.Uncommitted.AnchoredRange})
	newer.Uncommitted = &AnchoredUncommitted{AnchoredRange: storedRange("x1", "x5", 8, 12, "2031-01-02T05:00:00Z", "2031-01-02T05:30:00Z")}
	if lacking := StoredRecordsLacking(newer, named, nil); lacking.Records != 5 || lacking.From != "2031-01-02T05:00:00Z" {
		t.Fatalf("a newer report: %+v", lacking)
	}
}

// Codex names a record by its turn and item; the comparison is the same.
func TestStoredRecordsLackingReadsCodexRecordsByTurnAndItem(t *testing.T) {
	stored := AnchoredSessionBody{Records: 3, Uncommitted: &AnchoredUncommitted{AnchoredRange: storedRange("turn-1/item-1", "turn-2/item-1", 0, 2, "2031-01-02T03:00:00Z", "2031-01-02T03:05:00Z")}}
	if lacking := StoredRecordsLacking(stored, readOf([]string{"turn-1/item-1", "turn-1/item-2", "turn-2/item-1", "turn-3/item-1"}), nil); lacking.Records != 0 {
		t.Fatalf("a thread that went on: %+v", lacking)
	}
	if lacking := StoredRecordsLacking(stored, readOf([]string{"turn-3/item-1"}), nil); lacking.Records != 3 || lacking.Span() != "from 2031-01-02T03:00:00Z to 2031-01-02T03:05:00Z" {
		t.Fatalf("a thread that lost its turns: %+v", lacking)
	}
}

func TestRecordsLackingReasonNamesTheCountTheTimesAndTheCommand(t *testing.T) {
	key := SessionUploadKey{Provider: ProviderClaude, SessionID: "session-1"}
	reason := RecordsLackingReason(key, RecordsLacking{Records: 8, From: "2031-01-02T03:00:00Z", To: "2031-01-02T04:30:00Z"})
	for _, want := range []string{"holds 8 records", "from 2031-01-02T03:00:00Z to 2031-01-02T04:30:00Z", "that this session's files on this computer no longer have", "cxt segments push claude session-1 --drop-missing"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("missing %q in %q", want, reason)
		}
	}
	one := RecordsLacking{Records: 1, From: "2031-01-02T03:00:00Z", To: "2031-01-02T03:00:00Z"}
	if span := one.Span(); span != "at 2031-01-02T03:00:00Z" {
		t.Fatalf("one moment: %q", span)
	}
	if says := one.Says(); !strings.HasPrefix(says, "1 record of this session, at 2031-01-02T03:00:00Z, ") {
		t.Fatalf("one record: %q", says)
	}
}

// A copy is the server's report when the newest line that says the server
// took a report names it; lines that sent nothing do not change that. The
// hash is the one the server answered for it.
func TestTakenCopyIsTheReportTheLogSaysTheServerTook(t *testing.T) {
	report := storedReport()
	hash := Fingerprint(report)
	taken := func(log ...SessionUploadLogEntry) (ContentHash, bool) {
		return SessionUploadRecord{Report: &report, Log: log}.TakenCopy()
	}
	stored := SessionUploadLogEntry{At: "2031-01-02T03:00:00Z", Report: SegmentPushStored, Revision: 3, ReportHash: hash, ServerHash: "sha256:server"}
	if got, ok := taken(stored, SessionUploadLogEntry{At: "2031-01-02T03:01:00Z", Report: SegmentPushRefused, ReportHash: "other"},
		SessionUploadLogEntry{At: "2031-01-02T03:02:00Z", Report: SegmentPushProtected}, SessionUploadLogEntry{At: "2031-01-02T03:03:00Z", Action: "not sent"}); !ok || got != "sha256:server" {
		t.Fatalf("the copy the server last took is not recognized: %q %v", got, ok)
	}
	// A line of the same report that gave no hash, as one whose summaries
	// alone were stored, takes the hash of the line before it.
	if got, ok := taken(stored, SessionUploadLogEntry{At: "2031-01-02T03:04:00Z", Report: SegmentPushUnchanged, ReportHash: hash, Summaries: 1}); !ok || got != "sha256:server" {
		t.Fatalf("the hash of an earlier line: %q %v", got, ok)
	}
	if got, ok := taken(SessionUploadLogEntry{At: "2031-01-02T03:00:00Z", Report: SegmentPushStored, ReportHash: hash}); !ok || got != "" {
		t.Fatalf("a line without a hash: %q %v", got, ok)
	}
	// A copy that could not be written stays the one before, which the
	// newest stored line does not name.
	if _, ok := taken(stored, SessionUploadLogEntry{At: "2031-01-02T03:01:00Z", Report: SegmentPushStored, ReportHash: "newer", CopyReason: "synthetic disk failure"}); ok {
		t.Fatal("a copy older than what the server took counts as taken")
	}
	if _, ok := taken(); ok {
		t.Fatal("a copy without a line counts as taken")
	}
	if _, ok := (SessionUploadRecord{Log: []SessionUploadLogEntry{stored}}).TakenCopy(); ok {
		t.Fatal("a line without a copy counts as taken")
	}
}
