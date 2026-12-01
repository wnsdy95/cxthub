package domain

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

// anchoredPublicationBody is the well-formed report with content (segment 1:
// records 0-1, events 0-5; segment 2: records 2-3, no event; uncommitted:
// records 4-5, events 6-9, on branch main) and two turns in the uncommitted
// part, the second beginning at record 5, event 8, forty-five seconds in.
func anchoredPublicationBody() AnchoredSessionBody {
	body := anchoredTestBodyWithContent()
	body.Uncommitted.StartedAt, body.Uncommitted.EndedAt = anchoredTestTime(40), anchoredTestTime(50)
	body.Uncommitted.Turns = []AnchoredTurnMark{{FirstOrdinal: 4, FirstEvent: 6, StartedAt: anchoredTestTime(40)}, {FirstOrdinal: 5, FirstEvent: 8, StartedAt: anchoredTestTime(45)}}
	return body
}

func anchoredRemoteHolding(shas ...string) func(AnchoredCommit) (string, bool) {
	return func(commit AnchoredCommit) (string, bool) {
		for _, sha := range shas {
			if commit.SHA == sha {
				return sha, true
			}
		}
		return "", false
	}
}

func TestSegmentOpensWhenOneOfItsCommitsIsOnTheRemote(t *testing.T) {
	body := anchoredPublicationBody()
	if got := body.PublishableRanges(AnchoredPublicationFacts{}); len(got) != 0 {
		t.Fatalf("with nothing pushed: %+v", got)
	}
	// The second segment ends at two commits; one of them on the remote opens it.
	got := body.PublishableRanges(AnchoredPublicationFacts{OnRemote: anchoredRemoteHolding(anchoredTestSHA("c"))})
	want := []AnchoredPublishedRange{{FirstOrdinal: 2, LastOrdinal: 3, FirstEvent: 6, Events: 0, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: anchoredTestSHA("c")}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("second segment: %+v", got)
	}
	// A copy on the remote stands for the commit the session made.
	copySHA := anchoredTestSHA("9")
	got = body.PublishableRanges(AnchoredPublicationFacts{OnRemote: func(commit AnchoredCommit) (string, bool) {
		return copySHA, commit.SHA == anchoredTestSHA("a")
	}})
	want = []AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 6, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: copySHA}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("first segment through its copy: %+v", got)
	}
}

// The part after the last commit opens by no rule of its own: not by a push
// of a branch it passed through, whenever that was seen, nor by its turns.
// Only its commits, once made and pushed, or its parent's spawn point open it.
func TestThePartAfterTheLastCommitDoesNotOpenByItself(t *testing.T) {
	body := anchoredPublicationBody()
	every := AnchoredPublicationFacts{OnRemote: func(commit AnchoredCommit) (string, bool) { return commit.SHA, true }}
	got := body.PublishableRanges(every)
	if len(got) != 2 || got[0].LastOrdinal != 1 || got[1].LastOrdinal != 3 {
		t.Fatalf("with every commit on the remote: %+v", got)
	}
	for _, published := range got {
		if published.LastOrdinal >= body.Uncommitted.FirstOrdinal || published.By.Kind != AnchoredPublishedByCommit {
			t.Fatalf("the part after the last commit opened: %+v", got)
		}
	}
	// A part alone, whatever its places and turns say.
	alone := anchoredPublicationBody()
	alone.Segments = nil
	alone.Uncommitted.FirstOrdinal, alone.Uncommitted.First, alone.Uncommitted.FirstEvent, alone.Uncommitted.Events = 0, "m1", 0, 10
	alone.Uncommitted.Turns[0].FirstOrdinal, alone.Uncommitted.Turns[0].FirstEvent = 0, 0
	if err := alone.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := alone.PublishableRanges(every); len(got) != 0 {
		t.Fatalf("a session of only a part after its last commit: %+v", got)
	}
	// Spawned at an open point, the session opens as a whole, its part too.
	alone.Sub, alone.Parent, alone.Spawn = true, "parent-session", &AnchoredSpawn{AtRecord: "p1", AtOrdinal: 1, Rule: AnchoredSpawnToolCall}
	got = alone.PublishableRanges(AnchoredPublicationFacts{ParentOpen: func(string, int) bool { return true }})
	if len(got) != 1 || got[0].FirstOrdinal != 0 || got[0].LastOrdinal != 5 || got[0].By.Kind != AnchoredPublishedBySpawn {
		t.Fatalf("a part spawned at an open point: %+v", got)
	}
}

// What a branch push opened before the server stopped opening that way is
// still stored and still valid, but it opens nothing: no record, no event,
// no view, no spawn point. A later grant over the same records is added
// beside it, not swallowed by it.
func TestABranchPushRangeIsKeptButOpensNothing(t *testing.T) {
	at := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)
	byBranch := AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 5, FirstEvent: 0, Events: 10, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedByBranchPush, Branch: "main"}}
	stored := []AnchoredPublishedRange{byBranch}
	if err := ValidateAnchoredPublishedRanges(stored); err != nil || byBranch.Honoured() {
		t.Fatalf("a stored branch-push range: valid=%v honoured=%v", err, byBranch.Honoured())
	}
	if err := (AnchoredPublication{Provider: ProviderClaude, SessionID: "session-1", Ranges: stored}).Validate(); err != nil {
		t.Fatalf("a stored publication of a branch-push range: %v", err)
	}
	if got := PublishedOrdinals(stored); len(got) != 0 {
		t.Fatalf("records it opens: %v", got)
	}
	if got := PublishedEvents(stored); len(got) != 0 {
		t.Fatalf("events it opens: %v", got)
	}
	if OrdinalOpen(stored, 0) || OrdinalOpen(stored, 5) {
		t.Fatal("a branch-push range opened a spawn point")
	}
	body := anchoredPublicationBody()
	hash, _ := body.Hash()
	session := AnchoredSession{RepoID: HashContent([]byte("repo")), Provider: ProviderClaude, SessionID: "session-1", Uploader: "member-a", Revision: 1, BodyHash: hash, CreatedAt: at, UpdatedAt: at, Body: body}
	if view, ok := session.OpenView(stored); ok {
		t.Fatalf("another account reads of a session only a branch push opened: %+v", view.Body)
	}
	if _, ok := session.OpenSummary(stored); ok {
		t.Fatal("another account is listed a session only a branch push opened")
	}
	if counted := body.CountedRanges(stored, nil); len(counted) != 0 {
		t.Fatalf("what counts of it: %+v", counted)
	}
	// Beside a commit range, only the commit range opens.
	byCommit := AnchoredPublishedRange{FirstOrdinal: 2, LastOrdinal: 3, FirstEvent: 6, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: anchoredTestSHA("c")}}
	both := []AnchoredPublishedRange{byBranch, byCommit}
	if got := PublishedOrdinals(both); !reflect.DeepEqual(got, [][2]int{{2, 4}}) {
		t.Fatalf("records open beside a commit range: %v", got)
	}
	view, ok := session.OpenView(both)
	if !ok || !view.Body.Segments[0].Hidden || view.Body.Segments[1].Hidden || view.Body.Uncommitted != nil {
		t.Fatalf("what another account reads beside a commit range: %+v", view.Body)
	}
	// A grant over the records the hidden range covers is stored beside it.
	grant := body.PublishableRanges(AnchoredPublicationFacts{OnRemote: anchoredRemoteHolding(anchoredTestSHA("a"))})
	merged, changed := AddPublishedRanges(stored, grant, at.Add(time.Hour))
	if !changed || len(merged) != 2 || merged[0] != byBranch || merged[1].By.Kind != AnchoredPublishedByCommit || !reflect.DeepEqual(PublishedOrdinals(merged), [][2]int{{0, 2}}) {
		t.Fatalf("a commit grant over a branch-push range: %+v %v", merged, changed)
	}
}

// A spawned range counts only while the point of its parent where the
// session was spawned is open by what counts of the parent. What is stored is
// never changed: the range counts again once that point opens again.
func TestASpawnedRangeCountsOnlyWhileItsSpawnPointIsOpen(t *testing.T) {
	at := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)
	child := anchoredPublicationBody()
	child.Sub, child.Parent, child.Spawn = true, "parent-session", &AnchoredSpawn{AtRecord: "p3", AtOrdinal: 3, Rule: AnchoredSpawnToolCall}
	spawned := AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 5, FirstEvent: 0, Events: 10, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: "parent-session"}}
	byCommit := AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 6, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: anchoredTestSHA("a")}}
	byBranch := AnchoredPublishedRange{FirstOrdinal: 4, LastOrdinal: 5, FirstEvent: 6, Events: 4, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedByBranchPush, Branch: "main"}}
	stored := []AnchoredPublishedRange{byCommit, byBranch, spawned}
	asked := []string{}
	parentOpen := func(open bool) func(string, int) bool {
		return func(parent string, ordinal int) bool {
			asked = append(asked, fmt.Sprint(parent, ":", ordinal))
			return open
		}
	}
	if got := child.CountedRanges(stored, parentOpen(true)); !reflect.DeepEqual(got, []AnchoredPublishedRange{byCommit, spawned}) {
		t.Fatalf("with its spawn point open: %+v", got)
	}
	if got := child.CountedRanges(stored, parentOpen(false)); !reflect.DeepEqual(got, []AnchoredPublishedRange{byCommit}) {
		t.Fatalf("with its spawn point not open: %+v", got)
	}
	if !reflect.DeepEqual(asked, []string{"parent-session:3", "parent-session:3"}) {
		t.Fatalf("the parent was asked %v", asked)
	}
	if !reflect.DeepEqual(stored, []AnchoredPublishedRange{byCommit, byBranch, spawned}) {
		t.Fatalf("what is stored was changed: %+v", stored)
	}
	// Without a spawned range the parent is not asked.
	asked = nil
	if got := child.CountedRanges([]AnchoredPublishedRange{byCommit}, parentOpen(true)); len(got) != 1 || len(asked) != 0 {
		t.Fatalf("a session with no spawned range: %+v asked=%v", got, asked)
	}
	// A spawned range of another parent than the report names, or of a
	// report that names no spawn point, rests on nothing that can be told
	// open: it does not count.
	other := spawned
	other.By.Parent = "another-parent"
	if got := child.CountedRanges([]AnchoredPublishedRange{other}, parentOpen(true)); len(got) != 0 {
		t.Fatalf("a spawned range of another parent: %+v", got)
	}
	unplaced := child
	unplaced.Spawn = nil
	if got := unplaced.CountedRanges([]AnchoredPublishedRange{spawned}, parentOpen(true)); len(got) != 0 {
		t.Fatalf("a spawned range of a report without a spawn point: %+v", got)
	}
	if got := child.CountedRanges([]AnchoredPublishedRange{spawned}, nil); len(got) != 0 {
		t.Fatalf("a spawned range with nothing to ask: %+v", got)
	}
}

// A spawned range names the point of its parent it opened at and counts
// while that point is open, whatever later reports of the session say of
// where it was spawned: cutting the session again takes nothing back, and
// opens nothing more. A range stored before the server recorded the point
// counts at the point the report names.
func TestASpawnedRangeCountsAtThePointItOpenedAt(t *testing.T) {
	at := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)
	child := anchoredPublicationBody()
	child.Sub, child.Parent, child.Spawn = true, "parent-session", &AnchoredSpawn{AtRecord: "p1", AtOrdinal: 1, Rule: AnchoredSpawnToolCall}
	granted := child.PublishableRanges(AnchoredPublicationFacts{ParentOpen: func(string, int) bool { return true }})
	if len(granted) != 1 || granted[0].By != (AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: "parent-session", AtRecord: "p1", AtOrdinal: 1}) {
		t.Fatalf("what a spawn point opens: %+v", granted)
	}
	stamped, _ := AddPublishedRanges(nil, granted, at)
	if err := ValidateAnchoredPublishedRanges(stamped); err != nil {
		t.Fatal(err)
	}
	legacy := AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 5, FirstEvent: 0, Events: 10, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: "parent-session"}}
	// The parent's record 1 is open, its record 3 is not.
	asked := []int{}
	parentOpen := func(parent string, ordinal int) bool {
		asked = append(asked, ordinal)
		return parent == "parent-session" && ordinal <= 1
	}
	moved, dropped := child, child
	moved.Spawn = &AnchoredSpawn{AtRecord: "p3", AtOrdinal: 3, Rule: AnchoredSpawnStartTime}
	dropped.Spawn = nil
	for name, body := range map[string]AnchoredSessionBody{"as granted": child, "moved to a closed point": moved, "without a spawn point": dropped} {
		asked = nil
		if got := body.CountedRanges(stamped, parentOpen); !reflect.DeepEqual(got, stamped) || !reflect.DeepEqual(asked, []int{1}) {
			t.Fatalf("a range that names its point, %s: %+v asked=%v", name, got, asked)
		}
	}
	// A range that names no point counts at the report's, once for both,
	// beside one that names its point and does not cover it.
	asked = nil
	narrower := stamped[0]
	narrower.LastOrdinal, narrower.Events = 1, 2
	if got := child.CountedRanges([]AnchoredPublishedRange{legacy, narrower}, parentOpen); len(got) != 2 || !reflect.DeepEqual(asked, []int{1}) {
		t.Fatalf("a range stored before the point was recorded, at an open point: %+v asked=%v", got, asked)
	}
	if got := moved.CountedRanges([]AnchoredPublishedRange{legacy, stamped[0]}, parentOpen); !reflect.DeepEqual(got, stamped) {
		t.Fatalf("a range stored before the point was recorded, at a closed point: %+v", got)
	}
	if got := dropped.CountedRanges([]AnchoredPublishedRange{legacy}, parentOpen); len(got) != 0 {
		t.Fatalf("a range stored before the point was recorded, of a report without one: %+v", got)
	}
	// Once a spawned range of its parent that names a point covers it, what
	// it opened rests on that point, and it counts no more at the report's.
	keptAt := func(point int, first, last, firstEvent, events int, parent string) AnchoredPublishedRange {
		return AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, FirstEvent: firstEvent, Events: events, At: at,
			By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: parent, AtRecord: fmt.Sprintf("p%d", point), AtOrdinal: point}}
	}
	for name, test := range map[string]struct {
		kept  AnchoredPublishedRange
		count bool
	}{
		"covered at a closed point":            {keptAt(3, 0, 5, 0, 10, "parent-session"), false},
		"covered at an open point":             {keptAt(0, 0, 7, 0, 12, "parent-session"), false},
		"covered in records only":              {keptAt(0, 0, 5, 0, 9, "parent-session"), true},
		"covered in events only":               {keptAt(0, 0, 4, 0, 10, "parent-session"), true},
		"covered by a range of another parent": {keptAt(0, 0, 5, 0, 10, "another-parent"), true},
	} {
		got := child.CountedRanges([]AnchoredPublishedRange{legacy, test.kept}, parentOpen)
		if counts := anchoredRangeStored(got, legacy); counts != test.count {
			t.Fatalf("a range stored before the point was recorded, %s: %+v", name, got)
		}
	}
	// A session that names another parent counts none of them.
	other := child
	other.Parent = "another-parent"
	if got := other.CountedRanges(stamped, parentOpen); len(got) != 0 {
		t.Fatalf("a range of a parent the report no longer names: %+v", got)
	}
	// A point is named only by a spawned range, at a position.
	for _, bad := range []AnchoredPublicationReason{
		{Kind: AnchoredPublishedByCommit, Commit: anchoredTestSHA("a"), AtRecord: "p1"},
		{Kind: AnchoredPublishedBySpawn, Parent: "parent-session", AtOrdinal: 2},
		{Kind: AnchoredPublishedBySpawn, Parent: "parent-session", AtRecord: "p1", AtOrdinal: -1},
	} {
		if err := ValidateAnchoredPublishedRanges([]AnchoredPublishedRange{{LastOrdinal: 1, At: at, By: bad}}); !errors.Is(err, ErrValidation) {
			t.Fatalf("a range naming a point it cannot: %+v %v", bad, err)
		}
	}
}

// A report that replaces one naming another spawn point, another parent or
// none keeps a spawned range stored before the point was recorded at the
// point it counted at until then: it is stored again beside it with that
// point, once, and with the time it opened. One that did not count until
// then is left as it is, and of several the widest is kept.
func TestARecutSessionKeepsTheSpawnPointItsEarlierRangesCountedAt(t *testing.T) {
	at := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)
	before := anchoredPublicationBody()
	before.Sub, before.Parent, before.Spawn = true, "parent-session", &AnchoredSpawn{AtRecord: "p1", AtOrdinal: 1, Rule: AnchoredSpawnToolCall}
	legacy := AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 5, FirstEvent: 0, Events: 10, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: "parent-session"}}
	ofAnother := legacy
	ofAnother.By.Parent = "another-parent"
	byCommit := AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 6, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: anchoredTestSHA("a")}}
	stored := []AnchoredPublishedRange{byCommit, legacy, ofAnother}
	kept := legacy
	kept.By.AtRecord, kept.By.AtOrdinal = "p1", 1
	same := before
	same.Records = 7
	if got, changed := KeepSpawnPoints(stored, stored, before, same); changed || !reflect.DeepEqual(got, stored) {
		t.Fatalf("a report at the same point: %+v %v", got, changed)
	}
	moved, dropped, reparented := before, before, before
	moved.Spawn = &AnchoredSpawn{AtRecord: "p3", AtOrdinal: 3, Rule: AnchoredSpawnStartTime}
	dropped.Spawn = nil
	reparented.Parent = "another-parent"
	for name, next := range map[string]AnchoredSessionBody{"moved": moved, "dropped": dropped, "another parent": reparented} {
		got, changed := KeepSpawnPoints(stored, stored, before, next)
		if !changed || !reflect.DeepEqual(got, []AnchoredPublishedRange{byCommit, legacy, ofAnother, kept}) || ValidateAnchoredPublishedRanges(got) != nil {
			t.Fatalf("%s: %+v %v", name, got, changed)
		}
		if again, changed := KeepSpawnPoints(got, got, before, next); changed || !reflect.DeepEqual(again, got) {
			t.Fatalf("%s, again: %+v %v", name, again, changed)
		}
		// Kept once: it counts no more by itself, and is not kept again
		// at the next point.
		if counted := next.CountedRanges(got, func(string, int) bool { return true }); anchoredRangeStored(counted, legacy) {
			t.Fatalf("%s: the range kept still counts by itself: %+v", name, counted)
		}
		// A range that did not count until then is not kept at that point.
		if got, changed := KeepSpawnPoints(stored, []AnchoredPublishedRange{byCommit}, before, next); changed || !reflect.DeepEqual(got, stored) {
			t.Fatalf("%s, not counted: %+v %v", name, got, changed)
		}
		if !reflect.DeepEqual(stored, []AnchoredPublishedRange{byCommit, legacy, ofAnother}) {
			t.Fatalf("%s: what was stored was changed: %+v", name, stored)
		}
	}
	// A report that named no point says nothing of where they counted.
	unplaced := before
	unplaced.Spawn = nil
	if got, changed := KeepSpawnPoints(stored, stored, unplaced, before); changed || !reflect.DeepEqual(got, stored) {
		t.Fatalf("after a report without a point: %+v %v", got, changed)
	}
	// Of ranges an earlier server stored as the session grew, the widest is
	// kept, and covers the others.
	var grown []AnchoredPublishedRange
	for last := 5; last >= 1; last-- {
		grown = append(grown, AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: last, FirstEvent: 0, Events: 2 * last, At: at.Add(time.Duration(last) * time.Minute),
			By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: "parent-session"}})
	}
	grown[0], grown[2] = grown[2], grown[0]
	widest := grown[2]
	widest.By.AtRecord, widest.By.AtOrdinal = "p1", 1
	got, changed := KeepSpawnPoints(grown, grown, before, moved)
	if !changed || !reflect.DeepEqual(got, append(append([]AnchoredPublishedRange{}, grown...), widest)) {
		t.Fatalf("of ranges stored as the session grew: %+v %v", got, changed)
	}
	if counted := moved.CountedRanges(got, func(string, int) bool { return true }); !reflect.DeepEqual(counted, []AnchoredPublishedRange{widest}) {
		t.Fatalf("of ranges stored as the session grew, what counts once one is kept: %+v", counted)
	}
}

// A range stored already, counted or not, is not stored again: the same
// records, events and reason count or not alike, so it would only grow the
// list, as a loop of parents would make it every run.
func TestARangeStoredAlreadyIsNotStoredAgain(t *testing.T) {
	at := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)
	spawned := AnchoredPublishedRange{FirstOrdinal: 0, LastOrdinal: 5, FirstEvent: 0, Events: 10, By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: "parent-session", AtRecord: "p1", AtOrdinal: 1}}
	stored, changed := AddCountedRanges(nil, nil, []AnchoredPublishedRange{spawned}, at)
	if !changed || len(stored) != 1 {
		t.Fatalf("the first time: %+v %v", stored, changed)
	}
	// It does not count, yet it is not added again, at any time.
	if again, changed := AddCountedRanges(stored, nil, []AnchoredPublishedRange{spawned}, at.Add(time.Hour)); changed || !reflect.DeepEqual(again, stored) {
		t.Fatalf("stored already and not counted: %+v %v", again, changed)
	}
	// At another point it is another range.
	other := spawned
	other.By.AtOrdinal = 2
	if again, changed := AddCountedRanges(stored, nil, []AnchoredPublishedRange{other}, at); !changed || len(again) != 2 {
		t.Fatalf("at another point: %+v %v", again, changed)
	}
}

func TestSpawnedSessionOpensAsAWholeWithThePointItWasSpawnedAt(t *testing.T) {
	child := anchoredPublicationBody()
	child.Sub, child.Parent, child.Spawn = true, "parent-session", &AnchoredSpawn{AtRecord: "p3", AtOrdinal: 3, Rule: AnchoredSpawnToolCall}
	asked := []int{}
	facts := func(open bool) AnchoredPublicationFacts {
		return AnchoredPublicationFacts{ParentOpen: func(parent string, ordinal int) bool {
			asked = append(asked, ordinal)
			return open && parent == "parent-session"
		}}
	}
	if got := child.PublishableRanges(facts(false)); len(got) != 0 {
		t.Fatalf("a parent that is not open there: %+v", got)
	}
	want := []AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: 5, FirstEvent: 0, Events: 10, By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: "parent-session", AtRecord: "p3", AtOrdinal: 3}}}
	if got := child.PublishableRanges(facts(true)); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(asked, []int{3, 3}) {
		t.Fatalf("an open parent: %+v asked=%v", got, asked)
	}
	// Without a spawn point nothing says where in the parent it began.
	child.Spawn = nil
	if got := child.PublishableRanges(facts(true)); len(got) != 0 {
		t.Fatalf("a spawned session without a point: %+v", got)
	}
}

func TestWhatWasOpenedStaysOpen(t *testing.T) {
	first, later := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC), time.Date(2031, 1, 4, 0, 0, 0, 0, time.FixedZone("local", 9*3600))
	body := anchoredPublicationBody()
	onRemote := AnchoredPublicationFacts{OnRemote: anchoredRemoteHolding(anchoredTestSHA("a"))}
	open, changed := AddPublishedRanges(nil, body.PublishableRanges(onRemote), first)
	if !changed || len(open) != 1 || !open[0].At.Equal(first) || ValidateAnchoredPublishedRanges(open) != nil {
		t.Fatalf("first opening: %+v %v", open, changed)
	}
	// The same facts again add nothing.
	if again, changed := AddPublishedRanges(open, body.PublishableRanges(onRemote), later); changed || !reflect.DeepEqual(again, open) {
		t.Fatalf("the same facts again: %+v %v", again, changed)
	}
	// The commit is gone from the remote (a forced push): nothing is taken back.
	if kept, changed := AddPublishedRanges(open, body.PublishableRanges(AnchoredPublicationFacts{}), later); changed || !reflect.DeepEqual(kept, open) {
		t.Fatalf("after the commit left the remote: %+v %v", kept, changed)
	}
	// More is pushed: only what is new gets the later time. The part after
	// the last commit stays closed.
	more := AnchoredPublicationFacts{OnRemote: anchoredRemoteHolding(anchoredTestSHA("a"), anchoredTestSHA("b"))}
	open, changed = AddPublishedRanges(open, body.PublishableRanges(more), later)
	if !changed || len(open) != 2 || !open[0].At.Equal(first) || !open[1].At.Equal(later) || open[1].At.Location() != time.UTC {
		t.Fatalf("after more was pushed: %+v %v", open, changed)
	}
	if got := PublishedOrdinals(open); !reflect.DeepEqual(got, [][2]int{{0, 4}}) {
		t.Fatalf("open records: %v", got)
	}
	if got := PublishedEvents(open); !reflect.DeepEqual(got, [][2]int{{0, 6}}) {
		t.Fatalf("open events: %v", got)
	}
	if !OrdinalOpen(open, 3) || OrdinalOpen(open, 4) || OrdinalOpen(nil, 0) {
		t.Fatal("which records are open")
	}
	// The session is cut differently later: record 1 now belongs to a segment
	// whose commit was never pushed. What was open stays open.
	recut := anchoredPublicationBody()
	recut.Segments[0].LastOrdinal, recut.Segments[0].Last, recut.Segments[0].Events = 0, "m1", 3
	recut.Segments[1].FirstOrdinal, recut.Segments[1].First, recut.Segments[1].FirstEvent, recut.Segments[1].Events = 1, "m2", 3, 3
	if err := recut.Validate(); err != nil {
		t.Fatal(err)
	}
	kept, changed := AddPublishedRanges(open, recut.PublishableRanges(AnchoredPublicationFacts{OnRemote: anchoredRemoteHolding(anchoredTestSHA("a"))}), later)
	if changed || !reflect.DeepEqual(PublishedOrdinals(kept), [][2]int{{0, 4}}) {
		t.Fatalf("after the session was cut again: %+v %v", kept, changed)
	}
	for name, broken := range map[string]AnchoredPublishedRange{
		"no time":         {FirstOrdinal: 0, LastOrdinal: 1, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit}},
		"ends before it":  {FirstOrdinal: 2, LastOrdinal: 1, At: first, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit}},
		"an unknown kind": {FirstOrdinal: 0, LastOrdinal: 1, At: first, By: AnchoredPublicationReason{Kind: "guessed"}},
	} {
		if err := ValidateAnchoredPublishedRanges([]AnchoredPublishedRange{broken}); !errors.Is(err, ErrValidation) {
			t.Errorf("%s was accepted: %v", name, err)
		}
	}
}

func TestOpenViewHoldsOnlyWhatIsOpen(t *testing.T) {
	at := time.Date(2031, 1, 3, 0, 0, 0, 0, time.UTC)
	body := anchoredPublicationBody()
	hash, _ := body.Hash()
	session := AnchoredSession{RepoID: HashContent([]byte("repo")), Provider: ProviderClaude, SessionID: "session-1", Uploader: "member-a", Revision: 2, BodyHash: hash, CreatedAt: at, UpdatedAt: at, Body: body}
	if _, ok := session.OpenView(nil); ok {
		t.Fatal("a session nothing is open of was shown")
	}
	commit := func(first, last, firstEvent, events int) AnchoredPublishedRange {
		return AnchoredPublishedRange{FirstOrdinal: first, LastOrdinal: last, FirstEvent: firstEvent, Events: events, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit}}
	}
	// Only the second segment is open: the first keeps its place and says nothing.
	view, ok := session.OpenView([]AnchoredPublishedRange{commit(2, 3, 6, 0)})
	if !ok || len(view.Body.Segments) != 2 || !view.Body.Segments[0].Hidden || view.Body.Segments[0].First != "" || len(view.Body.Segments[0].Commits) != 0 ||
		view.Body.Segments[1].Hidden || view.Body.Segments[1].First != "m3" || len(view.Body.Segments[1].Commits) != 2 || view.Body.Uncommitted != nil {
		t.Fatalf("second segment open: %+v", view.Body)
	}
	// What is the uploader's alone is not in the view.
	if view.Uploader != "member-a" || view.Body.Machine != "" || view.Body.AgentCalls != nil || view.Body.Content == nil || len(view.Body.Content.Parts) != 0 ||
		view.Body.Content.Events != 10 || view.Body.Records != 2 || view.Body.EndedAt != nil {
		t.Fatalf("what the view carries: %+v", view.Body)
	}
	// The first segment's commit carries an author address in the report; the
	// view does not. The beginning of the part after the last commit was a
	// segment when the session was cut another way, and its commit was
	// pushed: that range opens it.
	whole := []AnchoredPublishedRange{commit(0, 1, 0, 6), commit(2, 3, 6, 0), commit(4, 4, 6, 2)}
	view, _ = session.OpenView(whole)
	if view.Body.Segments[0].Commits[0].AuthorEmail != "" || view.Body.Segments[0].Commits[0].Subject != "first" || session.Body.Segments[0].Commits[0].AuthorEmail == "" {
		t.Fatalf("commit facts in the view: %+v", view.Body.Segments[0].Commits)
	}
	// The uncommitted part is cut to its open beginning: places by branch only, no worktree, no turn marks.
	part := view.Body.Uncommitted
	if part == nil || !part.Partial || part.FirstOrdinal != 4 || part.LastOrdinal != 4 || part.FirstEvent != 6 || part.Events != 2 || part.First != "" || part.Turns != nil ||
		!reflect.DeepEqual(part.Places, []AnchoredPlace{{Branch: "main", Rule: AnchoredPlaceRecorded}}) {
		t.Fatalf("the open beginning of the uncommitted part: %+v", part)
	}
	// A branch-push range over the rest of it opens nothing more.
	branchPush := AnchoredPublishedRange{FirstOrdinal: 4, LastOrdinal: 5, FirstEvent: 6, Events: 4, At: at, By: AnchoredPublicationReason{Kind: AnchoredPublishedByBranchPush, Branch: "main"}}
	if again, _ := session.OpenView(append(whole, branchPush)); !reflect.DeepEqual(again, view) {
		t.Fatalf("a branch-push range opened more of the part: %+v", again.Body.Uncommitted)
	}
	// All of it open: the part is whole, still without worktree names.
	view, _ = session.OpenView(append(whole, commit(4, 5, 6, 4)))
	if part := view.Body.Uncommitted; part == nil || part.Partial || part.LastOrdinal != 5 || part.Events != 4 || part.Last != "m6" || len(part.Places) != 1 || part.Places[0].Worktree != "" {
		t.Fatalf("the whole uncommitted part: %+v", view.Body.Uncommitted)
	}
	// A range that covers only a piece of a segment shows no segment.
	if _, ok := session.OpenView([]AnchoredPublishedRange{commit(0, 0, 0, 3)}); ok {
		t.Fatal("a segment only partly open was shown")
	}

	summary, ok := session.OpenSummary([]AnchoredPublishedRange{commit(2, 3, 6, 0)})
	if !ok || !summary.Shared || summary.Uploader != "member-a" || summary.Segments != 1 || summary.Records != 2 || summary.Machine != "" || summary.Uncommitted != nil ||
		!reflect.DeepEqual(summary.Commits, []AnchoredSummaryCommit{{SHA: anchoredTestSHA("b"), SegmentNo: 2, Rule: AnchoredLinkFolderAndTime}, {SHA: anchoredTestSHA("c"), SegmentNo: 2, Rule: AnchoredLinkFolderAndTime}}) {
		t.Fatalf("summary of what is open: %+v", summary)
	}
	if own := session.Summary(); own.Shared || own.Uploader != "member-a" || own.Segments != 2 || own.Machine != "workstation" {
		t.Fatalf("the uploader's own summary: %+v", own)
	}
	// A report never carries the marks of a view.
	for name, change := range map[string]func(*AnchoredSessionBody){
		"a hidden segment": func(b *AnchoredSessionBody) { b.Segments[0].Hidden = true },
		"a partial rest":   func(b *AnchoredSessionBody) { b.Uncommitted.Partial = true },
	} {
		report := anchoredPublicationBody()
		change(&report)
		if err := report.Validate(); !errors.Is(err, ErrValidation) {
			t.Errorf("a report with %s was accepted: %v", name, err)
		}
	}
}

// An event is read from the document that holds it, at its place within that
// document.
func TestAnchoredContentAccessFindsTheDocumentOfAnEvent(t *testing.T) {
	first, second, third := HashContent([]byte("first")), HashContent([]byte("second")), HashContent([]byte("third"))
	access := AnchoredContentAccess{Parts: []AnchoredContentPart{{Doc: first, Events: 4}, {Doc: second, Events: 1}, {Doc: third, Events: 5}}, Events: 10}
	for index, want := range map[int]struct {
		doc        ContentHash
		first, end int
		found      bool
	}{
		0: {first, 0, 4, true}, 3: {first, 0, 4, true}, 4: {second, 4, 5, true}, 5: {third, 5, 10, true}, 9: {third, 5, 10, true},
		10: {}, -1: {}, 1000: {},
	} {
		doc, begins, end, found := access.Part(index)
		if doc != want.doc || begins != want.first || end != want.end || found != want.found {
			t.Errorf("event %d: document %s, events [%d, %d), found %v", index, doc, begins, end, found)
		}
	}
	if _, _, _, found := (AnchoredContentAccess{}).Part(0); found {
		t.Fatal("a conversation without documents held an event")
	}
}
