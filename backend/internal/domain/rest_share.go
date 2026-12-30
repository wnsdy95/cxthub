package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// RestShare is one person's choice to show teammates, in one repository, what
// is not pushed yet: what is said in the person's sessions from Since on. A
// share whose EndedAt is set is off: a change of the repository or of the
// person's membership ended it. A person who turned it off has none.
type RestShare struct {
	RepoID  ContentHash `json:"repo_id"`
	Account string      `json:"account"`
	Since   time.Time   `json:"since"`
	EndedAt *time.Time  `json:"ended_at,omitempty"`
}

// On reports whether the share shows anything.
func (s RestShare) On() bool { return s.EndedAt == nil }

// Validate checks a share before it is stored and after it is read.
func (s RestShare) Validate() error {
	if err := ValidateContentHash(s.RepoID); err != nil {
		return err
	}
	if err := ValidateExternalID(s.Account); err != nil {
		return err
	}
	if s.Since.IsZero() || (s.EndedAt != nil && s.EndedAt.IsZero()) {
		return fmt.Errorf("%w: a share of what is not pushed needs its times", ErrValidation)
	}
	return nil
}

// RestShareState is what a person is told of their own choice. Since is given
// while it is on. EndedAt is given when a change ended it, not the person.
type RestShareState struct {
	On      bool       `json:"on"`
	Since   *time.Time `json:"since,omitempty"`
	EndedAt *time.Time `json:"ended_at,omitempty"`
}

// RestShareState answers the choice of one person, nil for none.
func (s *RestShare) State() RestShareState {
	switch {
	case s == nil:
		return RestShareState{}
	case s.On():
		since := s.Since
		return RestShareState{On: true, Since: &since}
	}
	return RestShareState{EndedAt: s.EndedAt}
}

// AnchoredPiece is the end of a session that teammates read only because its
// author shows it: from the record at FirstOrdinal, whose event is FirstEvent,
// to the end. Since is the time from which on all of it was said, as the
// author's cxt marked it. LastTurnEvent is where its newest turn begins, and
// LastAt when the last of it was said.
//
// The piece is worked out at every read and never stored. What is open to
// everybody who may view the repository (CountedRanges) does not come from it
// and is not in it, although some of that can stand between its parts.
type AnchoredPiece struct {
	Since         time.Time
	FirstOrdinal  int
	FirstEvent    int
	LastTurnEvent int
	LastAt        time.Time
}

// AnchoredShown says of a session which part of it teammates read before it
// is pushed. Open is given only with the session itself, not in a list: the
// events of the piece as spans [from, to), without the summaries in it and
// without what everybody reads. The author is told Since and FirstEvent.
type AnchoredShown struct {
	Since         time.Time `json:"since"`
	FirstEvent    int       `json:"first_event"`
	LastTurnEvent *int      `json:"last_turn_event,omitempty"`
	Open          [][2]int  `json:"open,omitempty"`
}

// PieceSince returns the end of the session that its author shows teammates
// since that moment, beyond open, what everybody reads of it (CountedRanges).
// It is nil when there is none, and that is the answer whenever something is
// not known. The caller has checked that the reader is a teammate and that
// the author shows it; parentShown answers for a session another one spawned
// whether that reader reads the point where the parent spawned it.
//
// The piece begins at the first mark of the report (Said) that is late
// enough. The times of a report are the author's clock, so the moment is
// moved by as much as that clock was seen to run ahead (SeenAhead).
func (s AnchoredSession) PieceSince(since time.Time, open []AnchoredPublishedRange, parentShown func(parent string, ordinal int) bool) *AnchoredPiece {
	body := s.Body
	if since.IsZero() || body.EndedAt == nil {
		return nil
	}
	last := *body.EndedAt
	if last.After(s.UpdatedAt) {
		last = s.UpdatedAt
	}
	since = since.Add(s.SeenAhead())
	at := sort.Search(len(body.Said), func(index int) bool { return !body.Said[index].From.Before(since) })
	if at == len(body.Said) {
		return nil
	}
	if body.Sub || body.Parent != "" || body.Spawn != nil {
		if body.Parent == "" || body.Spawn == nil || parentShown == nil || !parentShown(body.Parent, body.Spawn.AtOrdinal) {
			return nil
		}
	}
	piece := AnchoredPiece{Since: body.Said[at].From, FirstOrdinal: body.Said[at].FirstOrdinal, FirstEvent: body.Said[at].FirstEvent, LastAt: last}
	// What everybody reads already is no part of it: it begins after that.
	ordinals, events := anchoredCovered(open), anchoredCoverage(PublishedEvents(open))
	if piece.FirstOrdinal = ordinals.after(piece.FirstOrdinal); piece.FirstOrdinal >= body.Records {
		return nil
	}
	piece.FirstEvent = events.after(piece.FirstEvent)
	for _, mark := range body.Said[at:] {
		if mark.FirstOrdinal <= piece.FirstOrdinal {
			piece.Since = mark.From
		}
	}
	// The newest turn that begins in the piece and has an event.
	piece.LastTurnEvent = piece.FirstEvent
	end := body.events()
	begins := func(ordinal, event int) {
		if ordinal >= piece.FirstOrdinal && event > piece.LastTurnEvent && event < end && !events.covers(event, event) {
			piece.LastTurnEvent = event
		}
	}
	for _, mark := range body.Said[at:] {
		begins(mark.FirstOrdinal, mark.FirstEvent)
	}
	if part := body.Uncommitted; part != nil {
		for _, turn := range part.Turns {
			begins(turn.FirstOrdinal, turn.FirstEvent)
		}
	}
	return &piece
}

// SeenAhead is by how much the clock behind the times of the session was seen
// to run ahead of the server's: no record is newer than the report's arrival,
// so at least by as much as a report seems to end after it. The most any
// report showed counts. A later one shows less, or nothing, when the session
// is sent again without new talk; with it alone, words the server already had
// when teammates were shown the rest would count as said after that.
func (s AnchoredSession) SeenAhead() time.Duration {
	ahead := max(s.ClockAhead, 0)
	if s.Body.EndedAt != nil {
		ahead = max(ahead, s.Body.EndedAt.Sub(s.UpdatedAt))
	}
	return ahead
}

// events is how many events the session's conversation has.
func (b AnchoredSessionBody) events() int {
	if b.Content == nil {
		return 0
	}
	return b.Content.Events
}

// after returns the first record at or after ordinal that is not open.
func (c anchoredCoverage) after(ordinal int) int {
	for _, span := range c {
		if span[0] <= ordinal && ordinal < span[1] {
			ordinal = span[1]
		}
	}
	return ordinal
}

// Spans returns the events of the piece as disjoint spans [from, to) in
// order. summaries are the events, by their place in the whole conversation,
// that retell what was said before them; they and what everybody reads
// (open) are left out.
func (p AnchoredPiece) Spans(body AnchoredSessionBody, open []AnchoredPublishedRange, summaries []int) [][2]int {
	left := PublishedEvents(open)
	for _, event := range summaries {
		left = append(left, [2]int{event, event + 1})
	}
	sort.Slice(left, func(a, b int) bool { return left[a][0] < left[b][0] })
	spans, from, end := [][2]int{}, p.FirstEvent, body.events()
	for _, out := range left {
		if out[1] <= from {
			continue
		}
		if to := min(out[0], end); to > from {
			spans = append(spans, [2]int{from, to})
		}
		from = max(from, out[1])
	}
	if from < end {
		spans = append(spans, [2]int{from, end})
	}
	return spans
}

// Shown is what a teammate is told of the piece, without its events.
func (p AnchoredPiece) Shown() *AnchoredShown {
	last := p.LastTurnEvent
	return &AnchoredShown{Since: p.Since, FirstEvent: p.FirstEvent, LastTurnEvent: &last}
}

// ShownToTeam is what the author is told of the piece.
func (p AnchoredPiece) ShownToTeam() *AnchoredShown {
	return &AnchoredShown{Since: p.Since, FirstEvent: p.FirstEvent}
}

// TeammateView returns the session as a teammate of its author reads it: what
// OpenView gives everybody, and the piece the author shows. Without a piece
// it is OpenView.
//
// A segment the piece holds is no longer hidden, and it and the part after
// the last commit say that only teammates read them. One whose beginning is
// not shown says so, gives the place and the time of the end that is, and
// neither its commands nor where it was worked, which are read from all of
// it. The title is given only when OpenView gives it: it is made from what
// was said before its record. When everybody reads the beginning of the part
// after the last commit and something between that and the piece is not shown,
// the part stays that beginning, marked as both partial and for members only,
// and Shown says where the rest begins.
func (s AnchoredSession) TeammateView(open []AnchoredPublishedRange, piece *AnchoredPiece) (AnchoredSession, bool) {
	view, shown := s.OpenView(open)
	if piece == nil {
		return view, shown
	}
	body := s.Body
	if !shown {
		since := piece.Since
		view = s
		view.ArchivedBy = ""
		view.Body = AnchoredSessionBody{RuleVersion: body.RuleVersion, Sub: body.Sub, Parent: body.Parent, Scope: body.Scope, StartedAt: &since,
			Segments: make([]AnchoredSegment, len(body.Segments))}
		if body.Spawn != nil {
			spawn := *body.Spawn
			view.Body.Spawn = &spawn
		}
		for index := range view.Body.Segments {
			view.Body.Segments[index] = AnchoredSegment{Commits: []AnchoredCommit{}, Hidden: true}
		}
		if body.Content != nil {
			view.Body.Content = &AnchoredContent{Events: body.Content.Events}
		}
	}
	// What the teammate reads in all, by records.
	cover := anchoredCoverage(PublishedOrdinals(append(append([]AnchoredPublishedRange{}, open...), AnchoredPublishedRange{FirstOrdinal: piece.FirstOrdinal, LastOrdinal: body.Records - 1})))
	// end is the range of a part's end that is shown.
	end := func(part AnchoredRange) AnchoredRange {
		since := piece.Since
		out := AnchoredRange{Last: part.Last, FirstOrdinal: piece.FirstOrdinal, LastOrdinal: part.LastOrdinal, StartedAt: &since, EndedAt: part.EndedAt}
		if part.Events > 0 {
			out.FirstEvent = min(max(part.FirstEvent, piece.FirstEvent), part.FirstEvent+part.Events)
			out.Events = part.FirstEvent + part.Events - out.FirstEvent
		}
		return out
	}
	for index, segment := range body.Segments {
		if !view.Body.Segments[index].Hidden || segment.LastOrdinal < piece.FirstOrdinal {
			continue
		}
		segment.Commits = append([]AnchoredCommit{}, segment.Commits...)
		for position := range segment.Commits {
			segment.Commits[position].AuthorEmail = ""
		}
		segment.MembersOnly = true
		if cover.covers(segment.FirstOrdinal, segment.LastOrdinal) {
			segment.Origin = segment.Origin.shared(segment.Commits)
			view.Body.Commands += segment.Commands
		} else {
			segment.AnchoredRange, segment.BeforeHidden, segment.Origin = end(segment.AnchoredRange), true, nil
			for position := range segment.Commits {
				segment.Commits[position].Session = ""
			}
		}
		view.Body.Segments[index] = segment
		view.Body.Records += segment.LastOrdinal - segment.FirstOrdinal + 1
	}
	if part := body.Uncommitted; part != nil && !anchoredCovered(open).covers(part.FirstOrdinal, part.LastOrdinal) && part.LastOrdinal >= piece.FirstOrdinal {
		beginning := view.Body.Uncommitted
		switch {
		case cover.covers(part.FirstOrdinal, part.LastOrdinal):
			whole := AnchoredUncommitted{AnchoredRange: part.AnchoredRange, Places: openPlaces(part.Places), Origin: part.Origin.shared(nil), MembersOnly: true}
			if beginning != nil {
				view.Body.Records -= beginning.LastOrdinal - beginning.FirstOrdinal + 1
			}
			view.Body.Uncommitted = &whole
			view.Body.Records += part.LastOrdinal - part.FirstOrdinal + 1
		case beginning != nil:
			beginning.MembersOnly = true
		default:
			view.Body.Uncommitted = &AnchoredUncommitted{AnchoredRange: end(part.AnchoredRange), Places: []AnchoredPlace{}, MembersOnly: true, BeforeHidden: true}
			view.Body.Records += part.LastOrdinal - piece.FirstOrdinal + 1
		}
	}
	view.Body.Shown = piece.Shown()
	return view, true
}

// retellingMarks are in the JSON of every event RetellsConversation knows: the
// kind or the flag by its name, or the words such a summary opens with.
var retellingMarks = func() [][]byte {
	marks := [][]byte{[]byte(`"` + string(EventCompaction) + `"`), []byte(`"compact_summary"`)}
	for _, opener := range slices.Concat(summaryOpenerPrefixes, seedSummaryPrefixes) {
		marks = append(marks, []byte(opener))
	}
	return marks
}()

// MayRetellConversation reports whether an event of a conversation can be one
// RetellsConversation knows. It only looks for their words in the event's
// JSON, so that the many that hold none need not be decoded. An event that
// spells a letter as an escape can be one.
func MayRetellConversation(raw []byte) bool {
	for _, mark := range retellingMarks {
		if bytes.Contains(raw, mark) {
			return true
		}
	}
	escape := []byte(`\u00`)
	for at := bytes.Index(raw, escape); at >= 0; at = bytes.Index(raw, escape) {
		raw = raw[at+len(escape):]
		// What is below a space is no letter, and < > & are often written so.
		if len(raw) >= 2 && raw[0] >= '2' && raw[0] <= '7' && !slices.Contains([]string{"26", "3c", "3e"}, string(raw[:2])) {
			return true
		}
	}
	return false
}

// RetellsConversation reports whether an event of a conversation retells what
// was said before it: a compaction, a message the tool flagged as the summary
// of one or that opens as such a summary does (a record can lack the flag),
// and a summary cxt put at the beginning of a session. raw is the event's
// JSON and entry what DecodeDocRangeMetadata read of it.
func RetellsConversation(raw []byte, entry DocRangeEntry) (bool, error) {
	if entry.Kind == EventCompaction || entry.CompactSummary || entry.SeedSummary {
		return true, nil
	}
	if entry.Kind != EventMessage {
		return false, nil
	}
	var message struct {
		Blocks []struct {
			Text string `json:"text"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return false, fmt.Errorf("%w: a stored event cannot be read", ErrIntegrity)
	}
	for _, block := range message.Blocks {
		if text := strings.TrimSpace(block.Text); text != "" {
			return startsWithAny(text, summaryOpenerPrefixes) || seedSummaryText(text), nil
		}
	}
	return false, nil
}
