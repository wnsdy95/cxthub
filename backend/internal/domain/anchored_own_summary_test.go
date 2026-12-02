package domain

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// anchoredOwnMarks are the JSON names of what only a session's uploader is
// told of it in a list.
var anchoredOwnMarks = []string{`"open"`, `"open_part"`, `"opens_unstored"`, `"open_by"`, `"held_turns"`, `"held_from"`}

// The uploader's own summary says what of the session is open to the team:
// each commit's segment, and how far the part after the last commit is, with
// what the rule opens that is not stored apart from what is.
func TestOwnSummaryTellsItsUploaderWhatIsOpen(t *testing.T) {
	at := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)
	body := anchoredPublicationBody()
	hash, _ := body.Hash()
	session := AnchoredSession{RepoID: HashContent([]byte("repo")), Provider: ProviderClaude, SessionID: "session-1", Uploader: "member-a", Revision: 2, BodyHash: hash, CreatedAt: at, UpdatedAt: at, Body: body}
	byCommit := AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: anchoredTestSHA("c")}
	// byEarlier opened records while the session was cut another way: the
	// commit of a segment that is now the part after the last commit.
	byEarlier := AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: anchoredTestSHA("d")}
	byBranch := AnchoredPublicationReason{Kind: AnchoredPublishedByBranchPush, Branch: "main"}
	opened := func(first, last int, by AnchoredPublicationReason) AnchoredPublishedRange {
		return AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, At: at, By: by}
	}
	marks := func(summary AnchoredSessionSummary) (open []bool, unstored []bool) {
		for _, commit := range summary.Commits {
			if commit.Open == nil {
				t.Fatalf("an own commit without its mark: %+v", commit)
			}
			open, unstored = append(open, *commit.Open), append(unstored, commit.OpensUnstored)
		}
		return open, unstored
	}

	// Nothing is open: every segment says so, and the part is not open at all.
	summary := session.OwnSummary(nil, nil)
	if open, unstored := marks(summary); !reflect.DeepEqual(open, []bool{false, false, false}) || !reflect.DeepEqual(unstored, []bool{false, false, false}) {
		t.Fatalf("nothing open: %v %v", open, unstored)
	}
	if part := summary.Uncommitted; part == nil || part.Open != AnchoredOpenNone || part.OpenBy != nil || part.HeldTurns != 0 || part.HeldFrom != nil || part.OpensUnstored != "" {
		t.Fatalf("a part nothing of is open: %+v", part)
	}

	// The second segment, with both its commits, and the part's first turn
	// are open: the part is open in part, with one turn after it.
	stored := []AnchoredPublishedRange{opened(2, 3, byCommit), opened(4, 4, byEarlier)}
	summary = session.OwnSummary(stored, nil)
	if open, unstored := marks(summary); !reflect.DeepEqual(open, []bool{false, true, true}) || !reflect.DeepEqual(unstored, []bool{false, false, false}) {
		t.Fatalf("second segment open: %v %v", open, unstored)
	}
	part := summary.Uncommitted
	if part == nil || part.Open != AnchoredOpenPartial || part.OpenBy == nil || *part.OpenBy != byEarlier || part.HeldTurns != 1 || part.HeldFrom == nil ||
		!part.HeldFrom.Equal(*anchoredTestTime(45)) || part.OpensUnstored != "" {
		t.Fatalf("a part open up to its second turn: %+v", part)
	}
	// A range over only a piece of a segment does not open it, but says
	// that some of it is open: the team reads those records.
	summary = session.OwnSummary([]AnchoredPublishedRange{opened(0, 0, byEarlier)}, nil)
	if open, _ := marks(summary); open[0] {
		t.Fatal("a segment only partly covered was said to be open")
	}
	if got := summary.Commits; !got[0].OpenPart || got[1].OpenPart || got[2].OpenPart {
		t.Fatalf("which segments are open in part: %+v", got)
	}
	// A segment open as a whole is not said to be open in part.
	if got := session.OwnSummary(stored, nil).Commits; got[1].OpenPart || got[2].OpenPart || got[0].OpenPart {
		t.Fatalf("open in part beside a whole open segment: %+v", got)
	}

	// The rule also opens the first segment and the rest of the part with
	// what the server knows now, but nothing stores them: they are marked
	// apart, and what is stored is all that is said to be open.
	ruled := append(append([]AnchoredPublishedRange{}, stored...), opened(0, 1, byCommit), opened(4, 5, byEarlier))
	summary = session.OwnSummary(stored, ruled)
	if open, unstored := marks(summary); !reflect.DeepEqual(open, []bool{false, true, true}) || !reflect.DeepEqual(unstored, []bool{true, false, false}) {
		t.Fatalf("what the rule opens unstored: %v %v", open, unstored)
	}
	if part := summary.Uncommitted; part.Open != AnchoredOpenPartial || part.OpensUnstored != AnchoredOpenWhole || part.HeldTurns != 0 || part.HeldFrom != nil {
		t.Fatalf("a part the rule opens all of while only its beginning is stored: %+v", part)
	}
	// The rule opens only the part's first turn and nothing is stored: that
	// much is the server's to store, and the turn after it still waits for a
	// push, so it is counted as held.
	summary = session.OwnSummary(nil, []AnchoredPublishedRange{opened(4, 4, byEarlier)})
	if part := summary.Uncommitted; part.Open != AnchoredOpenNone || part.OpenBy != nil || part.OpensUnstored != AnchoredOpenPartial || part.HeldTurns != 1 ||
		part.HeldFrom == nil || !part.HeldFrom.Equal(*anchoredTestTime(45)) {
		t.Fatalf("a part the rule opens in part, nothing stored: %+v", part)
	}
	// The rule opens all of the part and nothing is stored: nothing of it
	// waits for a push.
	summary = session.OwnSummary(nil, []AnchoredPublishedRange{opened(4, 5, byEarlier)})
	if part := summary.Uncommitted; part.Open != AnchoredOpenNone || part.OpensUnstored != AnchoredOpenWhole || part.HeldTurns != 0 {
		t.Fatalf("a part the rule opens all of, nothing stored: %+v", part)
	}

	// A session opened as a whole, as one spawned at an open point is: all
	// of it is open, and the part says what opened it.
	bySpawn := AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: "parent-session"}
	summary = session.OwnSummary([]AnchoredPublishedRange{opened(0, 5, bySpawn)}, []AnchoredPublishedRange{opened(0, 5, bySpawn)})
	if open, unstored := marks(summary); !reflect.DeepEqual(open, []bool{true, true, true}) || !reflect.DeepEqual(unstored, []bool{false, false, false}) {
		t.Fatalf("a session open as a whole: %v %v", open, unstored)
	}
	if part := summary.Uncommitted; part.Open != AnchoredOpenWhole || part.OpenBy == nil || *part.OpenBy != bySpawn || part.HeldTurns != 0 || part.HeldFrom != nil || part.OpensUnstored != "" {
		t.Fatalf("the part of a session open as a whole: %+v", part)
	}
	// Of two stored ranges that open the part's beginning, the one that
	// reaches further says what opened it.
	summary = session.OwnSummary([]AnchoredPublishedRange{opened(4, 4, byEarlier), opened(4, 5, bySpawn)}, nil)
	if part := summary.Uncommitted; part.Open != AnchoredOpenWhole || part.OpenBy == nil || *part.OpenBy != bySpawn {
		t.Fatalf("the part opened by two ranges: %+v", part)
	}

	// A range a branch push opened is stored but opens nothing: not the
	// part, nor a piece of a segment, and it is never what opened anything.
	summary = session.OwnSummary([]AnchoredPublishedRange{opened(4, 5, byBranch), opened(0, 0, byBranch)}, []AnchoredPublishedRange{opened(4, 5, byBranch)})
	if part := summary.Uncommitted; part.Open != AnchoredOpenNone || part.OpenBy != nil || part.OpensUnstored != "" || part.HeldTurns != 0 {
		t.Fatalf("a part only a branch push opened: %+v", part)
	}
	if got := summary.Commits; got[0].OpenPart || *got[0].Open {
		t.Fatalf("a segment a branch push covered in part: %+v", got[0])
	}
	summary = session.OwnSummary([]AnchoredPublishedRange{opened(4, 5, byBranch), opened(4, 4, byEarlier)}, nil)
	if part := summary.Uncommitted; part.Open != AnchoredOpenPartial || part.OpenBy == nil || *part.OpenBy != byEarlier || part.HeldTurns != 1 {
		t.Fatalf("a part a branch push reached further into: %+v", part)
	}

	// The marks are the uploader's alone: what another account is listed
	// never carries them, whatever is open.
	for _, open := range [][]AnchoredPublishedRange{stored, ruled, {opened(0, 5, bySpawn)}, {opened(0, 0, byBranch), opened(2, 3, byCommit)}} {
		shared, ok := session.OpenSummary(open)
		if !ok {
			t.Fatal("nothing listed of an open session")
		}
		encoded, err := json.Marshal(shared)
		if err != nil {
			t.Fatal(err)
		}
		for _, mark := range anchoredOwnMarks {
			if strings.Contains(string(encoded), mark) {
				t.Errorf("another account is told %s: %s", mark, encoded)
			}
		}
		view, _ := session.OpenView(open)
		if encoded, _ := json.Marshal(view); strings.Contains(string(encoded), `"held_`) || strings.Contains(string(encoded), `"opens_unstored"`) || strings.Contains(string(encoded), `"open_part"`) {
			t.Errorf("the open view carries an own mark: %s", encoded)
		}
	}
	// Nor does the plain summary, which the open one is made from.
	if encoded, _ := json.Marshal(session.Summary()); strings.Contains(string(encoded), `"open"`) || strings.Contains(string(encoded), `"opens_unstored"`) {
		t.Errorf("the summary without marks carries one: %s", encoded)
	}
}

// The beginning of the part after the last commit was open while the session
// was cut another way; the session then commits without pushing, and that
// part becomes a segment that ends at the commit. The stored range still
// covers its beginning, so the team reads that much of it: the uploader is
// told the segment is open in part, not that the team cannot read it. A
// branch-push range over the same records says nothing of the kind: the team
// reads none of them.
func TestOwnSummarySaysASegmentOpenedInPartByAnEarlierCut(t *testing.T) {
	at := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)
	body := anchoredPublicationBody()
	// The part after the second commit, records 4 and 5, is committed: it is
	// now a third segment ending at a commit the remote does not hold.
	last := AnchoredSegment{AnchoredRange: AnchoredRange{FirstOrdinal: 4, LastOrdinal: 5, FirstEvent: 6, Events: 4, StartedAt: anchoredTestTime(40), EndedAt: anchoredTestTime(50)},
		Commits: []AnchoredCommit{{SHA: anchoredTestSHA("e"), Rule: AnchoredLinkPrintedNumber}}}
	body.Segments = append(body.Segments, last)
	body.Uncommitted = nil
	hash, _ := body.Hash()
	session := AnchoredSession{RepoID: HashContent([]byte("repo")), Provider: ProviderClaude, SessionID: "session-1", Uploader: "member-a", Revision: 3, BodyHash: hash, CreatedAt: at, UpdatedAt: at, Body: body}
	// What was open of those records before: their first turn.
	stored := []AnchoredPublishedRange{{FirstOrdinal: 4, LastOrdinal: 4, FirstEvent: 6, Events: 2, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: anchoredTestSHA("d")}}}
	summary := session.OwnSummary(stored, nil)
	commit := summary.Commits[len(summary.Commits)-1]
	if commit.SHA != anchoredTestSHA("e") || commit.Open == nil || *commit.Open || !commit.OpenPart || commit.OpensUnstored {
		t.Fatalf("the segment open in part: %+v", commit)
	}
	// Another member reads that much of its conversation, which is why the
	// uploader is told: the stored range opens the segment's first events.
	if open := PublishedEvents(stored); len(open) != 1 || open[0][0] != last.FirstEvent || open[0][1] <= open[0][0] || open[0][1] >= last.FirstEvent+last.Events {
		t.Fatalf("what another member reads of a segment open in part: %v", open)
	}
	// What another member is listed says nothing of it.
	shared, _ := session.OpenSummary(stored)
	if encoded, _ := json.Marshal(shared); strings.Contains(string(encoded), `"open_part"`) {
		t.Errorf("another account is told a segment is open in part: %s", encoded)
	}
	// The same records opened by a branch push: nothing of them is read.
	byBranch := stored[0]
	byBranch.By = AnchoredPublicationReason{Kind: AnchoredPublishedByBranchPush, Branch: "topic"}
	commit = session.OwnSummary([]AnchoredPublishedRange{byBranch}, nil).Commits[len(summary.Commits)-1]
	if commit.Open == nil || *commit.Open || commit.OpenPart || len(PublishedEvents([]AnchoredPublishedRange{byBranch})) != 0 {
		t.Fatalf("the segment a branch push covered in part: %+v", commit)
	}
}
