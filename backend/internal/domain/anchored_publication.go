package domain

import (
	"fmt"
	"slices"
	"sort"
	"time"
)

// Publication is which parts of a session the team may read. A session is on
// the server from the start, readable by its uploader only; a part opens to
// the team when what it explains is pushed:
//
//   - a segment, when one of its commits, or a copy of it, is on the remote;
//   - a spawned session as a whole, when the point of its parent where it was
//     spawned is open, in a parent the same account reported.
//
// The part after the last commit does not open by itself. It opens with the
// session when the session was spawned at an open point, and otherwise once
// its work is committed and that commit is pushed, as a segment. A push of a
// branch it passed through opened it once, up to the turns begun by the time
// the server saw the branch move; the server no longer opens anything that
// way, and the ranges it stored so are kept but do not count (Honoured).
//
// What was opened stays open. It is recorded as ranges of the session's own
// records, never as segment numbers, and a spawned range with the point of the
// parent it opened at, so cutting the session again, or a forced push that
// removes the commit, takes nothing back. The ranges name records by their
// position; when a report puts the records elsewhere, the ranges move with
// them, and what cannot be placed closes (AnchoredMove). The point a spawned
// range names is known by its record, and lies where the session's report last
// said that record is, or where the parent's records moved it to since.

const (
	AnchoredPublishedByCommit = "commit"
	// AnchoredPublishedByBranchPush is what a branch push opened, before the
	// server stopped opening by branch push. Such ranges are still stored and
	// still valid; they do not count (Honoured).
	AnchoredPublishedByBranchPush = "branch-push"
	AnchoredPublishedBySpawn      = "spawned"

	anchoredPublishedRangeLimit = 100000
)

// AnchoredPublicationReason says what opened a range: the remote commit a
// segment ends at (the commit itself or its copy), the parent session that
// spawned it, or, for a range stored before the server stopped opening by
// branch push, the pushed branch an uncommitted part passed through.
//
// A spawned range also names the point of the parent it opened at, the
// record and its position (AnchoredSpawn), and counts while that point is
// open, whatever the session's later reports say of where it was spawned. A
// spawned range stored before the server recorded the point names none
// (AtRecord is empty) and counts while the point the session's report names
// is open, until a spawned range of the same parent that names its point
// covers it (KeepSpawnPoints): what it opened then rests on that point.
type AnchoredPublicationReason struct {
	Kind      string `json:"kind"`
	Commit    string `json:"commit,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Parent    string `json:"parent,omitempty"`
	AtRecord  string `json:"at_record,omitempty"`
	AtOrdinal int    `json:"at_ordinal,omitempty"`
}

// AnchoredPublishedRange is a run of a session's own records that is open to
// the team, with its place in the content document.
type AnchoredPublishedRange struct {
	FirstOrdinal int                       `json:"first_ordinal"`
	LastOrdinal  int                       `json:"last_ordinal"`
	FirstEvent   int                       `json:"first_event,omitempty"`
	Events       int                       `json:"events,omitempty"`
	At           time.Time                 `json:"at"`
	By           AnchoredPublicationReason `json:"by"`
}

// Honoured reports whether a stored range counts: whether what it opened is
// open to the team. A range a branch push opened does not. The name of a
// branch that moved says nothing of what the commit it moved to holds, any
// account's push of that name moved it, and the time the server saw it move
// is the time of its read, not of the push, so such a range can open work
// that was never pushed. It stays stored as it was, so that counting it again
// is a change of this function alone.
//
// This is the one place that decides it. Every reader of stored ranges asks
// it: PublishedOrdinals, PublishedEvents, OrdinalOpen and the cover check of
// AddPublishedRanges skip a range it refuses, and CountedRanges leaves it
// out, together with the spawned ranges that rest on it.
func (r AnchoredPublishedRange) Honoured() bool { return r.By.Kind != AnchoredPublishedByBranchPush }

// AnchoredPublicationFacts is what the server knows from the hosting provider
// and from its own records when it decides what is open.
type AnchoredPublicationFacts struct {
	// OnRemote answers the commit on the remote that stands for a commit a
	// session made: the commit itself, or a copy of it.
	OnRemote func(commit AnchoredCommit) (string, bool)
	// ParentOpen reports whether the record at that position of the parent
	// session is open, by what counts of it (CountedRanges).
	ParentOpen func(parent string, ordinal int) bool
}

// PublishableRanges applies the rule to a report as it is cut now. The ranges
// carry no time; AddPublishedRanges stamps what is new. Nothing of the part
// after the last commit opens by itself: it opens with the session as a whole,
// when the session was spawned at an open point.
func (b AnchoredSessionBody) PublishableRanges(facts AnchoredPublicationFacts) []AnchoredPublishedRange {
	var ranges []AnchoredPublishedRange
	events := 0
	if b.Content != nil {
		events = b.Content.Events
	}
	if b.Spawn != nil && b.Parent != "" && b.Records > 0 && facts.ParentOpen != nil && facts.ParentOpen(b.Parent, b.Spawn.AtOrdinal) {
		return []AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: b.Records - 1, FirstEvent: 0, Events: events,
			By: AnchoredPublicationReason{Kind: AnchoredPublishedBySpawn, Parent: b.Parent, AtRecord: b.Spawn.AtRecord, AtOrdinal: b.Spawn.AtOrdinal}}}
	}
	for _, segment := range b.Segments {
		for _, commit := range segment.Commits {
			if facts.OnRemote == nil {
				break
			}
			if remote, ok := facts.OnRemote(commit); ok {
				ranges = append(ranges, AnchoredPublishedRange{FirstOrdinal: segment.FirstOrdinal, LastOrdinal: segment.LastOrdinal,
					FirstEvent: segment.FirstEvent, Events: segment.Events, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit, Commit: remote}})
				break
			}
		}
	}
	return ranges
}

// CountedRanges returns what of a session's stored ranges counts now: every
// honoured range, of which a spawned one only while the point of its parent
// it rests on is open, as parentOpen answers from what counts of the parent.
// That is the point the range opened at, or, for a range stored before the
// server recorded it, the point the report names (SpawnPoint). Such a range
// that a spawned range of the same parent naming its point covers counts no
// more by itself: what it opened rests on that point, and counting it at
// whatever point the next report names would open there what it did not
// open. A session spawned at a point that only a range that does not count
// opened is closed with that point, and so is every session it spawned in
// turn, as their parents are answered first. A spawned range of another
// parent than the report names does not count, and parentOpen answers false
// for a parent that another account reported. Nothing stored is changed:
// once the point opens again on its own grounds, the spawned range counts
// again. parentOpen is asked once for each point, and only when a spawned
// range is stored.
func (b AnchoredSessionBody) CountedRanges(stored []AnchoredPublishedRange, parentOpen func(parent string, ordinal int) bool) []AnchoredPublishedRange {
	counted := make([]AnchoredPublishedRange, 0, len(stored))
	var answers map[int]bool
	// The spawned ranges of the parent that name their point, read once.
	var pointed []AnchoredPublishedRange
	pointedRead := false
	for _, published := range stored {
		if !published.Honoured() {
			continue
		}
		if published.By.Kind == AnchoredPublishedBySpawn {
			if published.By.Parent != b.Parent || b.Parent == "" || parentOpen == nil {
				continue
			}
			if published.By.AtRecord == "" {
				if !pointedRead {
					for _, other := range stored {
						if other.By.Kind == AnchoredPublishedBySpawn && other.By.AtRecord != "" && other.By.Parent == b.Parent {
							pointed = append(pointed, other)
						}
					}
					pointedRead = true
				}
				if anchoredSpawnPointKept(pointed, published) {
					continue
				}
			}
			point, placed := b.SpawnPoint(published)
			if !placed {
				continue
			}
			open, asked := answers[point]
			if !asked {
				if answers == nil {
					answers = map[int]bool{}
				}
				open = parentOpen(b.Parent, point)
				answers[point] = open
			}
			if !open {
				continue
			}
		}
		counted = append(counted, published)
	}
	return counted
}

// SpawnPoint answers the position in the parent that a spawned range rests
// on: the one it opened at, or, for a range stored before the server recorded
// it, the one the report names. It answers false when neither is known.
func (b AnchoredSessionBody) SpawnPoint(published AnchoredPublishedRange) (int, bool) {
	switch {
	case published.By.Kind != AnchoredPublishedBySpawn:
		return 0, false
	case published.By.AtRecord != "":
		return published.By.AtOrdinal, true
	case b.Spawn != nil:
		return b.Spawn.AtOrdinal, true
	}
	return 0, false
}

// KeepSpawnPoints is what is stored of a session when its report before is
// replaced by next. A spawned range stored before the server recorded the
// point it opened at counts at the point the report names, so when next names
// another point, another parent or none, such a range of before's parent that
// counts until then (counted: what counts of stored, as before is cut) is
// stored again beside it with before's point and the same time. From then on
// what it opened rests on that point, the one it counted at, and it counts no
// more by itself (CountedRanges). The widest such range is stored again
// first, and one that a range stored so already covers is not, so that each
// is kept once, however often the session is cut again. One that did not
// count until then is left as it is: kept at before's point, it would count
// once that point opens, where it never counted. Cutting the session again
// so takes nothing back and opens nothing more. Nothing is removed or
// changed; it reports whether it added anything.
func KeepSpawnPoints(stored, counted []AnchoredPublishedRange, before, next AnchoredSessionBody) ([]AnchoredPublishedRange, bool) {
	if before.Spawn == nil || before.Parent == "" ||
		(next.Spawn != nil && next.Parent == before.Parent && next.Spawn.AtRecord == before.Spawn.AtRecord) {
		return stored, false
	}
	var counting []AnchoredPublishedRange
	for _, published := range counted {
		if published.By.Kind == AnchoredPublishedBySpawn && published.By.AtRecord == "" && published.By.Parent == before.Parent {
			counting = append(counting, published)
		}
	}
	// A range that covers another is at least as wide in records and in
	// events, so it comes first.
	sort.SliceStable(counting, func(left, right int) bool {
		leftRecords, rightRecords := counting[left].LastOrdinal-counting[left].FirstOrdinal, counting[right].LastOrdinal-counting[right].FirstOrdinal
		if leftRecords != rightRecords {
			return leftRecords > rightRecords
		}
		return counting[left].Events > counting[right].Events
	})
	kept, changed := stored, false
	for _, published := range counting {
		if anchoredSpawnPointKept(kept, published) {
			continue
		}
		published.By.AtRecord, published.By.AtOrdinal = before.Spawn.AtRecord, before.Spawn.AtOrdinal
		if !changed {
			kept = append([]AnchoredPublishedRange{}, stored...)
		}
		kept, changed = append(kept, published), true
	}
	return kept, changed
}

// anchoredSpawnPointKept reports whether stored holds a spawned range of the
// same parent as earlier, a range stored before the server recorded the
// point it opened at, that names its point and covers it in records and in
// events.
func anchoredSpawnPointKept(stored []AnchoredPublishedRange, earlier AnchoredPublishedRange) bool {
	for _, published := range stored {
		if published.By.Kind == AnchoredPublishedBySpawn && published.By.AtRecord != "" && published.By.Parent == earlier.By.Parent &&
			published.FirstOrdinal <= earlier.FirstOrdinal && earlier.LastOrdinal <= published.LastOrdinal &&
			(earlier.Events == 0 || (published.FirstEvent <= earlier.FirstEvent && earlier.FirstEvent+earlier.Events <= published.FirstEvent+published.Events)) {
			return true
		}
	}
	return false
}

// anchoredRangeStored reports whether stored holds that range, at any time:
// the same records, events and reason.
func anchoredRangeStored(stored []AnchoredPublishedRange, want AnchoredPublishedRange) bool {
	for _, published := range stored {
		if published.FirstOrdinal == want.FirstOrdinal && published.LastOrdinal == want.LastOrdinal &&
			published.FirstEvent == want.FirstEvent && published.Events == want.Events && published.By == want.By {
			return true
		}
	}
	return false
}

func (r AnchoredPublishedRange) validate() error {
	if r.FirstOrdinal < 0 || r.LastOrdinal < r.FirstOrdinal || r.FirstEvent < 0 || r.Events < 0 || r.At.IsZero() ||
		!anchoredOneOf(r.By.Kind, AnchoredPublishedByCommit, AnchoredPublishedByBranchPush, AnchoredPublishedBySpawn) ||
		r.By.AtOrdinal < 0 || (r.By.AtRecord == "" && r.By.AtOrdinal != 0) || (r.By.AtRecord != "" && r.By.Kind != AnchoredPublishedBySpawn) {
		return fmt.Errorf("%w: published range", ErrValidation)
	}
	return nil
}

// ValidateAnchoredPublishedRanges checks a stored list.
func ValidateAnchoredPublishedRanges(ranges []AnchoredPublishedRange) error {
	if len(ranges) > anchoredPublishedRangeLimit {
		return fmt.Errorf("%w: too many published ranges", ErrValidation)
	}
	for _, published := range ranges {
		if err := published.validate(); err != nil {
			return err
		}
	}
	return nil
}

type anchoredSpan struct{ first, end int } // [first, end)

// mergedSpans returns the union of the spans as disjoint spans in order.
func mergedSpans(spans []anchoredSpan) []anchoredSpan {
	sort.Slice(spans, func(left, right int) bool { return spans[left].first < spans[right].first })
	var merged []anchoredSpan
	for _, span := range spans {
		if span.end <= span.first {
			continue
		}
		if last := len(merged) - 1; last >= 0 && span.first <= merged[last].end {
			if span.end > merged[last].end {
				merged[last].end = span.end
			}
			continue
		}
		merged = append(merged, span)
	}
	return merged
}

func spansCover(spans []anchoredSpan, want anchoredSpan) bool {
	if want.end <= want.first {
		return true
	}
	for _, span := range spans {
		if span.first <= want.first && want.end <= span.end {
			return true
		}
	}
	return false
}

// PublishedOrdinals returns the open records as disjoint spans [first, end).
// A range that is not honoured opens none.
func PublishedOrdinals(ranges []AnchoredPublishedRange) [][2]int {
	spans := make([]anchoredSpan, 0, len(ranges))
	for _, published := range ranges {
		if published.Honoured() {
			spans = append(spans, anchoredSpan{published.FirstOrdinal, published.LastOrdinal + 1})
		}
	}
	out := [][2]int{}
	for _, span := range mergedSpans(spans) {
		out = append(out, [2]int{span.first, span.end})
	}
	return out
}

// PublishedEvents returns the open events of the content document as
// disjoint spans [first, end). A range that is not honoured opens none.
func PublishedEvents(ranges []AnchoredPublishedRange) [][2]int {
	spans := make([]anchoredSpan, 0, len(ranges))
	for _, published := range ranges {
		if published.Honoured() {
			spans = append(spans, anchoredSpan{published.FirstEvent, published.FirstEvent + published.Events})
		}
	}
	out := [][2]int{}
	for _, span := range mergedSpans(spans) {
		out = append(out, [2]int{span.first, span.end})
	}
	return out
}

// AddPublishedRanges adds what is newly open to what was open before and
// reports whether anything was added. A range that the honoured ones before
// it already cover, in records and in events, adds nothing; a range that is
// not honoured covers nothing, so that what opens again on grounds that count
// is stored. Nothing is ever removed.
func AddPublishedRanges(open, publishable []AnchoredPublishedRange, at time.Time) ([]AnchoredPublishedRange, bool) {
	return AddCountedRanges(open, open, publishable, at)
}

// AddCountedRanges is AddPublishedRanges for a session whose stored ranges
// do not all count: stored is what is stored of it and counted what of that
// counts (CountedRanges). A range that counted, with what this call adds
// before it, already covers adds nothing, and nor does a range stored
// already, counted or not: the same records, events and reason count or not
// alike, so storing it again would only grow the list. What is added is
// appended to stored, which keeps every range it held, counted or not.
func AddCountedRanges(stored, counted, publishable []AnchoredPublishedRange, at time.Time) ([]AnchoredPublishedRange, bool) {
	merged := append([]AnchoredPublishedRange{}, stored...)
	covering := append([]AnchoredPublishedRange{}, counted...)
	changed := false
	for _, candidate := range publishable {
		if anchoredRangeStored(merged, candidate) {
			continue
		}
		ordinals, events := make([]anchoredSpan, 0, len(covering)), make([]anchoredSpan, 0, len(covering))
		for _, published := range covering {
			if !published.Honoured() {
				continue
			}
			ordinals = append(ordinals, anchoredSpan{published.FirstOrdinal, published.LastOrdinal + 1})
			events = append(events, anchoredSpan{published.FirstEvent, published.FirstEvent + published.Events})
		}
		if spansCover(mergedSpans(ordinals), anchoredSpan{candidate.FirstOrdinal, candidate.LastOrdinal + 1}) &&
			spansCover(mergedSpans(events), anchoredSpan{candidate.FirstEvent, candidate.FirstEvent + candidate.Events}) {
			continue
		}
		candidate.At = at.UTC()
		merged, covering = append(merged, candidate), append(covering, candidate)
		changed = true
	}
	return merged, changed
}

// OrdinalOpen reports whether the record at that position is open. A range
// that is not honoured opens none.
func OrdinalOpen(ranges []AnchoredPublishedRange, ordinal int) bool {
	for _, published := range ranges {
		if published.Honoured() && ordinal >= published.FirstOrdinal && ordinal <= published.LastOrdinal {
			return true
		}
	}
	return false
}

// AnchoredPublication is what is open of one session.
type AnchoredPublication struct {
	Provider  ProviderKind             `json:"provider"`
	SessionID string                   `json:"session_id"`
	Ranges    []AnchoredPublishedRange `json:"ranges"`
}

// Validate checks a stored publication.
func (p AnchoredPublication) Validate() error {
	if !ValidAnchoredSessionKey(p.Provider, p.SessionID) {
		return fmt.Errorf("%w: publication key", ErrValidation)
	}
	return ValidateAnchoredPublishedRanges(p.Ranges)
}

// AnchoredContentAccess is what one reader may read of a session's
// conversation: the documents that hold it, in order, and the events open to
// that reader, as disjoint spans [first, end) in order.
//
// A memory the coding tool wrote when it compacted the conversation stands in
// an open part and may retell one that is not. OpenTo is how far into the
// conversation such a memory tells only of what is open to the reader
// (AnchoredCompactions.OpenTo), and Withheld names the open events that are
// one further on: the reader is told that it is there and not what it says.
type AnchoredContentAccess struct {
	Parts    []AnchoredContentPart
	Events   int
	Open     [][2]int
	OpenTo   int
	Withheld []int
}

// Withholds reports whether the event at index is a memory of the tool that
// the reader is not given.
func (a AnchoredContentAccess) Withholds(index int) bool {
	_, withheld := slices.BinarySearch(a.Withheld, index)
	return withheld
}

// Given is the access with the events it withholds taken out of what is open.
func (a AnchoredContentAccess) Given() AnchoredContentAccess {
	if len(a.Withheld) == 0 {
		return a
	}
	open := make([][2]int, 0, len(a.Open)+len(a.Withheld))
	for _, span := range a.Open {
		for _, at := range a.Withheld {
			if at < span[0] || at >= span[1] {
				continue
			}
			if span[0] < at {
				open = append(open, [2]int{span[0], at})
			}
			span[0] = at + 1
		}
		if span[0] < span[1] {
			open = append(open, span)
		}
	}
	a.Open, a.Withheld = open, nil
	return a
}

// Part returns the document that holds the event at index, and the events
// [first, end) of the conversation that document holds: the event is at
// index-first in it.
func (a AnchoredContentAccess) Part(index int) (doc ContentHash, first, end int, found bool) {
	for _, part := range a.Parts {
		if end = first + part.Events; index >= first && index < end {
			return part.Doc, first, end, true
		}
		first = end
	}
	return "", 0, 0, false
}

// Span returns the open span that holds the event at index.
func (a AnchoredContentAccess) Span(index int) ([2]int, bool) {
	for _, span := range a.Open {
		if index >= span[0] && index < span[1] {
			return span, true
		}
	}
	return [2]int{}, false
}

// From returns the first open event at or after index: index itself when it
// is open, otherwise the beginning of the next open span.
func (a AnchoredContentAccess) From(index int) (int, [2]int, bool) {
	for _, span := range a.Open {
		if index < span[0] {
			return span[0], span, true
		}
		if index < span[1] {
			return index, span, true
		}
	}
	return 0, [2]int{}, false
}

// AnchoredFragmentPage is a piece of a session's conversation as one reader
// may read it, cut to a size a tool takes at once: whole events where they
// fit, and a part of one event where it alone is larger. NextIndex is the
// event to go on with and NextOffset the byte within it; NextIndex is -1 at
// the end of what is open to that reader. Neither ever points into what is
// not open: reading goes on at the next open part.
type AnchoredFragmentPage struct {
	Fragments  []DocEventFragment `json:"fragments"`
	Total      int                `json:"total_events"`
	Open       [][2]int           `json:"open_events"`
	NextIndex  int                `json:"next_index"`
	NextOffset int                `json:"next_offset"`
}

// AnchoredEventPage is a page of a session's conversation as one reader may
// read it. Next is the next event to ask for, or -1 at the end of what is
// open to that reader from here; it never points into what is not.
type AnchoredEventPage struct {
	Events []DocViewEvent `json:"events"`
	Offset int            `json:"offset"`
	Next   int            `json:"next"`
}
