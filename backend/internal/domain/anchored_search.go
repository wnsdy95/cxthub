package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Searching the sessions tab. One query is looked for in everything the tab
// shows: pull request titles, branch names, commit subjects, the
// conversations of sessions and manual notes. Each hit says which of these it
// is. A reader is answered only from what that reader may read: a part of
// another account's session that is not open is never a hit.

const (
	AnchoredHitPull    = "pull"
	AnchoredHitBranch  = "branch"
	AnchoredHitCommit  = "commit"
	AnchoredHitSegment = "segment"
	AnchoredHitNote    = "note"

	// AnchoredSearchKindLimit is the most hits of one kind in an answer.
	AnchoredSearchKindLimit = 20
	// AnchoredSearchSessionHits is the most hits one session contributes.
	AnchoredSearchSessionHits = 3
	// AnchoredSearchSessions is the most conversations one query opens: those
	// whose texts are not indexed.
	AnchoredSearchSessions = 200

	anchoredSearchQueryMin = 2
	anchoredSearchQueryMax = 256
	anchoredSnippetRunes   = 160
	// anchoredSnippetPlaces is how many places of one word are looked at for
	// the one to show.
	anchoredSnippetPlaces = 64
)

// AnchoredSearchHit is one thing the query was found in.
type AnchoredSearchHit struct {
	Kind string `json:"kind"`
	// Title is the pull request's title, the branch name, the commit subject,
	// or who spoke the matching part of a conversation.
	Title string `json:"title"`
	// Snippet is the text around the match, for a conversation or a note.
	Snippet string `json:"snippet,omitempty"`

	Pull   int    `json:"pull,omitempty"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`

	// A conversation hit names the session and where the matching event is
	// in it: a segment, or the part after the last commit.
	Provider  ProviderKind `json:"provider,omitempty"`
	SessionID string       `json:"session_id,omitempty"`
	SegmentNo int          `json:"segment_no,omitempty"`
	Rest      bool         `json:"rest,omitempty"`
	Event     *int         `json:"event,omitempty"`

	// A note hit names the note and what it was written about.
	NoteID string              `json:"note_id,omitempty"`
	Target *AnchoredNoteTarget `json:"target,omitempty"`

	At *time.Time `json:"at,omitempty"`

	// Shown is set when this reader is given the hit only because the
	// session's uploader shows teammates what is not pushed yet: since when,
	// and from which event on.
	Shown *AnchoredShown `json:"shown,omitempty"`

	// Words are those of the answer's words that are in the message or title
	// itself, when the hit need not have all of them.
	Words []string `json:"words,omitempty"`
}

// How an answer holds the words of a query that nothing has as one phrase.
const (
	// AnchoredMatchMessage: each hit has every word.
	AnchoredMatchMessage = "message"
	// AnchoredMatchSegment: every word is in the segment the hit is in, and no
	// message there has more of them than the hit.
	AnchoredMatchSegment = "segment"
	// AnchoredMatchSome: each hit has most of the words.
	AnchoredMatchSome = "some"
)

// Why an answer has no hit. None of them tells of a text the reader may not
// read.
const (
	// AnchoredNothingHeld: nothing the reader may read has the words.
	AnchoredNothingHeld = "held"
	// AnchoredNothingShort: a query of two characters was not looked for in
	// the conversations.
	AnchoredNothingShort = "short"
	// AnchoredNothingPart: some conversations were not looked in for the
	// separate words, or not for every form of one.
	AnchoredNothingPart = "part"
	// AnchoredNothingInTime: the search stopped at its time limit.
	AnchoredNothingInTime = "time"
)

// AnchoredSearchResult is the answer to one query. Truncated is true when a
// kind reached its limit, not every conversation was read or a word was not
// looked for in every form: a narrower query finds what was left out.
type AnchoredSearchResult struct {
	Hits      []AnchoredSearchHit `json:"hits"`
	Truncated bool                `json:"truncated"`
	// Match is empty when the hits have the query as one phrase. Otherwise
	// nothing has it so, and Words are what was looked for in its place.
	Match string   `json:"match,omitempty"`
	Words []string `json:"words,omitempty"`
	// Nothing says why there are no hits, for the tool that puts it in words.
	Nothing string `json:"-"`
}

// NormalizeAnchoredSearchQuery returns the query as it is compared: without
// surrounding space and in lower case.
func NormalizeAnchoredSearchQuery(raw string) (string, error) {
	query := strings.ToLower(strings.TrimSpace(raw))
	if runes := len([]rune(query)); runes < anchoredSearchQueryMin || runes > anchoredSearchQueryMax {
		return "", fmt.Errorf("%w: a search needs %d to %d characters", ErrValidation, anchoredSearchQueryMin, anchoredSearchQueryMax)
	}
	return query, nil
}

// AnchoredSnippet returns the text around the first place the query, already
// normalized, is found in text, on one line. It answers false when the query
// is not in the text.
func AnchoredSnippet(text, query string) (string, bool) {
	low := strings.ToLower(text)
	at := strings.Index(low, query)
	if at < 0 {
		return "", false
	}
	return anchoredSnippetAt(text, low, utf8.RuneCountInString(low[:at])), true
}

// anchoredSnippetAt returns the text around a character, on one line. low is
// the text in lower case. That keeps the number of characters for the text
// this is used on; when it does not, the text is given from its beginning.
func anchoredSnippetAt(text, low string, start int) string {
	runes := []rune(text)
	if utf8.RuneCountInString(low) != len(runes) {
		start = 0
	}
	from := start - anchoredSnippetRunes/4
	if from < 0 {
		from = 0
	}
	to := from + anchoredSnippetRunes
	if to > len(runes) {
		to = len(runes)
	}
	snippet := strings.Join(strings.Fields(string(runes[from:to])), " ")
	if from > 0 {
		snippet = "…" + snippet
	}
	if to < len(runes) {
		snippet += "…"
	}
	return snippet
}

// EventPart says which part of the session an event of its conversation is
// in: the number of a segment, or the part after the last commit. In the
// view another account is given, a part that is not open holds no event, so
// an event of it is in no part.
func (b AnchoredSessionBody) EventPart(event int) (segmentNo int, rest bool, ok bool) {
	for index, segment := range b.Segments {
		if !segment.Hidden && event >= segment.FirstEvent && event < segment.FirstEvent+segment.Events {
			return index + 1, false, true
		}
	}
	if part := b.Uncommitted; part != nil && event >= part.FirstEvent && event < part.FirstEvent+part.Events {
		return 0, true, true
	}
	return 0, false, false
}

// OpenParts lists the parts of the session EventPart names, in their order.
func (b AnchoredSessionBody) OpenParts() []AnchoredRange {
	parts := make([]AnchoredRange, 0, len(b.Segments)+1)
	for _, segment := range b.Segments {
		if !segment.Hidden {
			parts = append(parts, segment.AnchoredRange)
		}
	}
	if b.Uncommitted != nil {
		parts = append(parts, b.Uncommitted.AnchoredRange)
	}
	return parts
}

// EventRuns are events of a session that follow one another, each run by its
// first event and the one after its last. The runs are in order, with other
// events between them.
type EventRuns [][2]int

// OpenEvents are the events EventPart places in the session. Whether one is
// open is found in them without going through all its segments.
func (b AnchoredSessionBody) OpenEvents() EventRuns {
	runs := EventRuns{}
	for _, part := range b.OpenParts() {
		first, end := part.FirstEvent, part.FirstEvent+part.Events
		if last := len(runs) - 1; last >= 0 && runs[last][1] == first {
			runs[last][1] = end
		} else if first < end {
			runs = append(runs, [2]int{first, end})
		}
	}
	return runs
}

// Hold reports whether any event from first up to end, which is not one of
// them, is in a run.
func (r EventRuns) Hold(first, end int) bool {
	at := sort.Search(len(r), func(run int) bool { return r[run][1] > first })
	return at < len(r) && r[at][0] < end
}

// With returns the runs together with more of them: those that touch are one.
func (r EventRuns) With(more [][2]int) EventRuns {
	all := append(append(EventRuns{}, r...), more...)
	sort.Slice(all, func(left, right int) bool { return all[left][0] < all[right][0] })
	runs := EventRuns{}
	for _, run := range all {
		if last := len(runs) - 1; last >= 0 && run[0] <= runs[last][1] {
			runs[last][1] = max(runs[last][1], run[1])
			continue
		}
		runs = append(runs, run)
	}
	return runs
}

// PartEndedAt is when the part of the body that EventPart names ended: a
// segment's end, or the end of the part after the last commit. A part whose
// end is not known gives the session's end.
func (b AnchoredSessionBody) PartEndedAt(segmentNo int, rest bool) *time.Time {
	if segmentNo > 0 && segmentNo <= len(b.Segments) && b.Segments[segmentNo-1].EndedAt != nil {
		return b.Segments[segmentNo-1].EndedAt
	}
	if rest && b.Uncommitted != nil && b.Uncommitted.EndedAt != nil {
		return b.Uncommitted.EndedAt
	}
	return b.EndedAt
}

// CIREventTime is the time a canonical event says it was recorded at, read
// from the start of its JSON when that start holds the whole event, or nil.
func CIREventTime(raw []byte) *time.Time {
	var event struct {
		TS string `json:"ts"`
	}
	if json.Unmarshal(raw, &event) != nil || event.TS == "" {
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, event.TS)
	if err != nil {
		return nil
	}
	return &at
}

// ErrSearchTooBroad refuses a search whose text match ran past its time
// limit (422 search_too_broad): a longer or more specific query finds it.
var ErrSearchTooBroad = errors.New("the search took too long; use a longer or more specific query")

// ErrSearchBusy refuses a search while another of the same person runs (429
// search_busy).
var ErrSearchBusy = errors.New("another search of yours is still running; try again when it ends")

// AnchoredSearchTextMin is the shortest query every conversation is searched
// for. Shorter ones (2 characters) are looked for in the search packs only
// (NewConversationShortQuery): no trigram index can serve them, and scanning
// every conversation for them is what overloaded the database.
const AnchoredSearchTextMin = 3

// AnchoredSessionMark says which stored version of a session's report, and of
// what is open of it, is the current one. The two marks mean nothing by
// themselves: another mark for the same session means that what is stored may
// have changed, and the same mark that it has not.
type AnchoredSessionMark struct {
	Provider  ProviderKind
	SessionID string
	Report    string
	// Open is empty when nothing is stored as open of the session.
	Open string
}

// ForSearch returns the session without what no search answers from and what
// is open of it does not rest on: the agent calls, the turn marks, the places
// and the names of the records. It keeps the cut of the session, its commits,
// its times, its parent and where it was spawned, so that OpenView and
// CountedRanges answer for it as for the whole report. The report it is made
// from is not changed.
func (s AnchoredSession) ForSearch() AnchoredSession {
	body := s.Body
	slim := AnchoredSessionBody{RuleVersion: body.RuleVersion, Sub: body.Sub, Parent: body.Parent, Spawn: body.Spawn, Scope: body.Scope,
		StartedAt: body.StartedAt, EndedAt: body.EndedAt, Records: body.Records, Segments: make([]AnchoredSegment, len(body.Segments)), Content: body.Content}
	for index, segment := range body.Segments {
		commits := make([]AnchoredCommit, len(segment.Commits))
		for position, commit := range segment.Commits {
			commits[position] = AnchoredCommit{SHA: commit.SHA, Rule: commit.Rule, CreatedAt: commit.CreatedAt, Subject: commit.Subject}
		}
		slim.Segments[index] = AnchoredSegment{AnchoredRange: segment.AnchoredRange.forSearch(), Commits: commits}
	}
	if part := body.Uncommitted; part != nil {
		slim.Uncommitted = &AnchoredUncommitted{AnchoredRange: part.AnchoredRange.forSearch(), Places: []AnchoredPlace{}, Unplaced: part.Unplaced, Partial: part.Partial}
	}
	s.Body = slim
	return s
}

func (r AnchoredRange) forSearch() AnchoredRange {
	r.First, r.Last, r.Commands, r.StartedAt = "", "", 0, nil
	return r
}

// ConversationBlock is one run of the events of an indexed conversation
// document: the place of its first event in the document, and the hash of what
// it holds. Blocks with the same hash hold the same events.
type ConversationBlock struct {
	FirstEvent int
	Hash       string
}

// ConversationBlockText is what a search reads of a block: the text of each
// of its events that has any, in lower case, in the order of the events.
type ConversationBlockText struct {
	Hash   string
	Events []ConversationBlockEvent
}

// ConversationBlockEvent is one event of a block by its place in it.
type ConversationBlockEvent struct {
	Ordinal int
	Text    string
}

// ConversationMatch names an event that holds a query, by its block and its
// place in it.
type ConversationMatch struct {
	Block   string
	Ordinal int
}

// ConversationEventRef names one event of a document by its block and its
// place in it.
type ConversationEventRef struct {
	Doc     ContentHash
	Block   ConversationBlock
	Ordinal int
}
