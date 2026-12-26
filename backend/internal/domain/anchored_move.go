package domain

import (
	"sort"
	"time"
)

// AnchoredMove tells where the records of a session's report lie in the
// report that replaces it.
//
// What is open is stored by the positions of the records and of their events
// (AnchoredPublishedRange). A session that goes on adds records after the
// ones it had, and every position stays. But a later report can also hold
// records before or between them, or no longer hold some: records a tool
// copied belong to the session they were copied from, and to this one once
// that session's files are gone, or once cxt tells the two apart. A position
// then names another record, and what was opened by it would show work that
// was never pushed. So the stored positions move with the records.
//
// The server holds no list of records, only the first and the last of each
// range of a report, and when the turns after its last commit began. A record
// that is such an end in both reports is found in both, and so is a turn that
// began at the same time. Between two such places that are as many records
// apart in both reports, every record is taken to lie as far from them as it
// did. After the last of them, every record stays as far from it as it was
// while nothing speaks against it (follow): the session goes on in the middle
// of a turn, its commit can no longer be told, or a later commit of the same
// turn takes a part of what the one before it had, and what was an end of a
// range is none any more.
// Nothing says which records come before the first of them, or between two
// that are more or fewer records apart now. What was open there closes, and
// the rule opens it again at once when the report names, for the records
// there, a commit that is on the remote.
type AnchoredMove struct {
	cells []anchoredMoveCell
	// before is how many records the report before has; records and events
	// are those of the next one.
	before, records, events int
	// spawn is the spawn point the report before names.
	spawn *AnchoredSpawn
}

// anchoredMoveCell is a run of records that is as long in both reports, with
// its events. They are placed one by one only when they are as many in both.
type anchoredMoveCell struct {
	records, events     anchoredSpan
	toRecords, toEvents anchoredSpan
}

func (s anchoredSpan) size() int { return s.end - s.first }

func (s anchoredSpan) within(other anchoredSpan) anchoredSpan {
	return anchoredSpan{max(s.first, other.first), min(s.end, other.end)}
}

func (s anchoredSpan) shift(by int) anchoredSpan { return anchoredSpan{s.first + by, s.end + by} }

// anchoredBoundary is a place between two records of a report, by how many
// records and events come before it. It is where a range or a turn starts, or
// where a range ends. The record there is known for a range only (of), and its
// time, at, for a turn only: a range says when its earliest record was
// written, which need not be its first. uncounted says that its events are not
// known.
type anchoredBoundary struct {
	record          string
	starts          bool
	at              *time.Time
	of              *AnchoredRange
	records, events int
	uncounted       bool
}

// anchoredBoundaries lists the two ends of each range of a report, and where
// each turn after its last commit begins, in order.
func anchoredBoundaries(body AnchoredSessionBody) []anchoredBoundary {
	out := make([]anchoredBoundary, 0, 2*len(body.Segments)+2)
	start := func(r AnchoredRange, at *time.Time) {
		out = append(out, anchoredBoundary{record: r.First, starts: true, at: at, of: &r, records: r.FirstOrdinal, events: r.FirstEvent})
	}
	end := func(r AnchoredRange) {
		out = append(out, anchoredBoundary{record: r.Last, of: &r, records: r.LastOrdinal + 1, events: r.FirstEvent + r.Events})
	}
	for _, segment := range body.Segments {
		start(segment.AnchoredRange, nil)
		end(segment.AnchoredRange)
	}
	if part := body.Uncommitted; part != nil {
		turns := part.Turns
		if len(turns) > 0 && turns[0].FirstOrdinal == part.FirstOrdinal {
			start(part.AnchoredRange, turns[0].StartedAt)
			turns = turns[1:]
		} else {
			start(part.AnchoredRange, nil)
		}
		for _, turn := range turns {
			out = append(out, anchoredBoundary{starts: true, at: turn.StartedAt, records: turn.FirstOrdinal, events: turn.FirstEvent})
		}
		end(part.AnchoredRange)
	}
	return out
}

// anchoredPlaces finds the boundaries of a report by what names them: the
// record, or the time of a turn's first record.
type anchoredPlaces struct {
	records map[anchoredEnd]anchoredBoundary
	times   map[int64]anchoredBoundary
	twice   map[any]bool
}

type anchoredEnd struct {
	record string
	starts bool
}

func anchoredPlacesOf(boundaries []anchoredBoundary) anchoredPlaces {
	places := anchoredPlaces{records: map[anchoredEnd]anchoredBoundary{}, times: map[int64]anchoredBoundary{}, twice: map[any]bool{}}
	for _, boundary := range boundaries {
		// What names two places is none to go by.
		if boundary.record != "" {
			key := anchoredEnd{boundary.record, boundary.starts}
			_, seen := places.records[key]
			places.records[key], places.twice[key] = boundary, places.twice[key] || seen
		}
		if boundary.at != nil {
			key := boundary.at.UnixNano()
			_, seen := places.times[key]
			places.times[key], places.twice[key] = boundary, places.twice[key] || seen
		}
	}
	return places
}

// find answers where a boundary of another report is in this one.
func (p anchoredPlaces) find(boundary anchoredBoundary) (anchoredBoundary, bool) {
	if boundary.record != "" {
		key := anchoredEnd{boundary.record, boundary.starts}
		if found, ok := p.records[key]; ok {
			return found, !p.twice[key]
		}
	}
	if boundary.at == nil {
		return anchoredBoundary{}, false
	}
	key := boundary.at.UnixNano()
	found, ok := p.times[key]
	return found, ok && !p.twice[key] && (found.record == "" || boundary.record == "")
}

// AnchoredMoveBetween compares a report with the one that replaces it.
func AnchoredMoveBetween(before, next AnchoredSessionBody) AnchoredMove {
	move := AnchoredMove{before: before.Records, records: next.Records, spawn: before.Spawn}
	if next.Content != nil {
		move.events = next.Content.Events
	}
	was, is := anchoredBoundaries(before), anchoredBoundaries(next)
	places := anchoredPlacesOf(is)
	var from, to anchoredBoundary
	after, alike := 0, (before.Content == nil) == (next.Content == nil)
	for index, boundary := range was {
		found, ok := places.find(boundary)
		if !ok {
			continue
		}
		if after > 0 {
			move.place(from, to, boundary, found)
			if boundary.records-from.records == found.records-to.records && boundary.events-from.events != found.events-to.events {
				alike = false
			}
		}
		from, to, after = boundary, found, index+1
	}
	// With another number of copied records, records of this session became
	// another's, or another's this one's; and with fewer records after the
	// last place than there were, some are gone.
	if after > 0 && next.CopiedRecords == before.CopiedRecords && next.Records-to.records >= before.Records-from.records {
		move.follow(from, to, was[after:], is, alike)
	}
	return move
}

// place adds the records between two places found in both reports, when they
// are as many in both.
func (m *AnchoredMove) place(from, to, boundary, found anchoredBoundary) {
	cell := anchoredMoveCell{records: anchoredSpan{from.records, boundary.records}, events: anchoredSpan{from.events, boundary.events},
		toRecords: anchoredSpan{to.records, found.records}, toEvents: anchoredSpan{to.events, found.events}}
	if to.uncounted || found.uncounted {
		cell.toEvents = anchoredSpan{to.events, to.events}
	}
	if cell.records.size() > 0 && cell.records.size() == cell.toRecords.size() && cell.events.size() >= 0 && cell.toEvents.size() >= 0 {
		m.cells = append(m.cells, cell)
	}
}

// follow places the records after the last place both reports have, up to
// each boundary of the report before, as many records after that place as they
// were, while the times of the next report let it lie there (fits). It is not
// asked when the reports say that records changed hands. What is left are
// records of a file that is gone or found again in the same moment as the
// session went on: they show by the times of the ranges and turns around
// them, unless as many records of the same turn or segment made up for them.
// alike says that the events of both reports are counted the same way as far
// as it is known; where they are not, those of a boundary are known only where
// the next report has one too.
func (m *AnchoredMove) follow(from, to anchoredBoundary, rest, next []anchoredBoundary, alike bool) {
	for _, boundary := range rest {
		if !boundary.fits(to.records-from.records, to.records, next) {
			return
		}
		found := anchoredBoundary{records: to.records + boundary.records - from.records, events: to.events + boundary.events - from.events}
		index := sort.Search(len(next), func(index int) bool { return next[index].records >= found.records })
		if index == len(next) {
			return
		}
		switch {
		case next[index].records == found.records:
			found.events = next[index].events
		case !alike || to.uncounted || found.events > next[index].events || index > 0 && found.events < next[index-1].events:
			found.events, found.uncounted = to.events, true
		}
		m.place(from, to, boundary, found)
		from, to = boundary, found
	}
}

// fits reports whether the times let a boundary lie by records further on in
// another report, whose records before after are known to be others. The
// records of a session do not follow one another by their times: a message
// that waited for a turn to end is older than what the turn ended with. But
// where the records are the same, a range that lies within another holds no
// earlier and no later one than that does, a turn that starts within it
// starts between the two, and two turns that start at one place start at one
// time. Without a time nothing tells.
func (b anchoredBoundary) fits(by, after int, other []anchoredBoundary) bool {
	if b.of == nil && b.at == nil || b.of != nil && (b.of.StartedAt == nil || b.of.EndedAt == nil) {
		return false
	}
	within := func(inner, outer *AnchoredRange) bool {
		return anchoredBetween(inner.StartedAt, outer.StartedAt, outer.EndedAt) && anchoredBetween(inner.EndedAt, outer.StartedAt, outer.EndedAt)
	}
	for _, boundary := range other {
		r, turn := boundary.of, boundary.at != nil || boundary.of == nil
		if b.at != nil {
			at := b.records + by
			if turn && boundary.records == at && !anchoredBetween(boundary.at, b.at, b.at) ||
				r != nil && r.FirstOrdinal <= at && at <= r.LastOrdinal && !anchoredBetween(b.at, r.StartedAt, r.EndedAt) {
				return false
			}
		}
		if b.of == nil {
			continue
		}
		first, last := b.of.FirstOrdinal+by, b.of.LastOrdinal+by
		if turn && max(first, after) <= boundary.records && boundary.records <= last && !anchoredBetween(boundary.at, b.of.StartedAt, b.of.EndedAt) ||
			r != nil && max(first, after) <= r.FirstOrdinal && r.LastOrdinal <= last && !within(r, b.of) ||
			r != nil && first >= after && r.FirstOrdinal <= first && last <= r.LastOrdinal && !within(b.of, r) {
			return false
		}
	}
	return true
}

// anchoredBetween reports whether a time is not before one and not after
// another, when all three are known.
func anchoredBetween(at, first, last *time.Time) bool {
	return at != nil && first != nil && last != nil && !at.Before(*first) && !at.After(*last)
}

// Stays reports whether every record of the report before is known to have
// kept its position.
func (m AnchoredMove) Stays() bool {
	at := 0
	for _, cell := range m.cells {
		if cell.records.first != at || cell.toRecords != cell.records {
			return false
		}
		at = cell.records.end
	}
	return at == m.before
}

// Point answers where the record at a position of the earlier report is in
// the next one, when that is known.
func (m AnchoredMove) Point(ordinal int) (int, bool) {
	for _, cell := range m.cells {
		if ordinal >= cell.records.first && ordinal < cell.records.end {
			return ordinal - cell.records.first + cell.toRecords.first, true
		}
	}
	return 0, false
}

// Ranges answers the ranges stored of the session that moved with the
// positions their records have in next, its next report. A range is cut where
// records now lie between those it held, and what of it is not placed is left
// out. A spawned range opened the session as a whole, whichever records it
// had: while next names the point it opened at, its records need no placing,
// and it stays as far as there are records. One stored before the server
// recorded that point opened at the one the report before names.
func (m AnchoredMove) Ranges(stored []AnchoredPublishedRange, next AnchoredSessionBody) []AnchoredPublishedRange {
	out := make([]AnchoredPublishedRange, 0, len(stored))
	for _, published := range stored {
		switch {
		case published.StandsForNone():
		case next.namesPoint(published) && (published.By.AtRecord != "" || m.spawn == nil || m.spawn.AtRecord == next.Spawn.AtRecord):
			published.LastOrdinal = min(published.LastOrdinal, m.records-1)
			if events := (anchoredSpan{published.FirstEvent, published.FirstEvent + published.Events}).within(anchoredSpan{0, m.events}); events.size() < published.Events {
				published.FirstEvent, published.Events = min(published.FirstEvent, m.events), max(events.size(), 0)
			}
			if published.FirstOrdinal <= published.LastOrdinal {
				out = append(out, published)
			}
		default:
			out = append(out, m.pieces(published)...)
		}
	}
	return next.NamedPoint(out)
}

// pieces answers one range where its records are, in as few parts as they lie
// in.
func (m AnchoredMove) pieces(published AnchoredPublishedRange) []AnchoredPublishedRange {
	var out []AnchoredPublishedRange
	records := anchoredSpan{published.FirstOrdinal, published.LastOrdinal + 1}
	events := anchoredSpan{published.FirstEvent, published.FirstEvent + published.Events}
	for _, cell := range m.cells {
		held, said := records.within(cell.records), events.within(cell.events)
		if held.size() <= 0 {
			continue
		}
		toRecords, toEvents := cell.toRecords, cell.toEvents
		if held != cell.records || said.size() != cell.events.size() {
			// A part of the run: its events are found by their place.
			if cell.events.size() != cell.toEvents.size() {
				continue
			}
			toRecords, toEvents = held.shift(cell.toRecords.first-cell.records.first), anchoredSpan{}
			if said.size() >= 0 {
				toEvents = said.shift(cell.toEvents.first - cell.events.first)
			}
		}
		if last := len(out) - 1; last >= 0 && out[last].LastOrdinal+1 == toRecords.first && out[last].FirstEvent+out[last].Events == toEvents.first {
			out[last].LastOrdinal, out[last].Events = toRecords.end-1, toEvents.end-out[last].FirstEvent
			continue
		}
		piece := published
		piece.FirstOrdinal, piece.LastOrdinal = toRecords.first, toRecords.end-1
		piece.FirstEvent, piece.Events = toEvents.first, toEvents.size()
		out = append(out, piece)
	}
	return out
}

// Spawned answers the report of a session spawned in the one that moved, and
// the ranges stored of it, with the points they name where those records are
// now. counted says that the report counts by the one replaced, as one sent
// before that does. Any other was sent after it, or was read together with
// the next one and sent first: its point is known only where it is the same
// for both, or can be of the next one alone. A point that is not known is
// left out, and nothing is open by it until the session is sent again. An
// account changes no report but its own (own): the points of any other
// session stay in its report, by which nothing opens.
func (m AnchoredMove) Spawned(child AnchoredSessionBody, stored []AnchoredPublishedRange, counted, own bool) (AnchoredSessionBody, []AnchoredPublishedRange) {
	named := child.Spawn
	if named != nil && own {
		spawn := *named
		at, placed := m.Point(spawn.AtOrdinal)
		if !counted && (!placed || at != spawn.AtOrdinal) {
			at, placed = spawn.AtOrdinal, spawn.AtOrdinal >= m.before
		}
		if child.Spawn = nil; placed {
			spawn.AtOrdinal = at
			child.Spawn = &spawn
		}
	}
	out := make([]AnchoredPublishedRange, 0, len(stored))
	for _, published := range stored {
		if by := published.By; by.Kind == AnchoredPublishedBySpawn && by.AtRecord != "" && by.Parent == child.Parent {
			switch point, placed := m.Point(by.AtOrdinal); {
			case child.namesPoint(published):
				point = child.Spawn.AtOrdinal
				published.By.AtOrdinal = point
			case !placed || named != nil && named.AtRecord == by.AtRecord:
				continue
			default:
				published.By.AtOrdinal = point
			}
		}
		out = append(out, published)
	}
	return child, out
}

// namesPoint reports whether a spawned range rests on the record the report
// names as the session's spawn point: it opened there, or it was stored before
// the server recorded the point.
func (b AnchoredSessionBody) namesPoint(published AnchoredPublishedRange) bool {
	return b.Spawn != nil && published.By.Kind == AnchoredPublishedBySpawn && published.By.Parent == b.Parent &&
		(published.By.AtRecord == b.Spawn.AtRecord || published.By.AtRecord == "")
}

// NamedPoint answers the stored ranges of a session with the spawn point its
// report names at the position the report gives it. A point is a record: the
// newest report says where it is in the parent.
func (b AnchoredSessionBody) NamedPoint(stored []AnchoredPublishedRange) []AnchoredPublishedRange {
	out := append([]AnchoredPublishedRange(nil), stored...)
	for index := range out {
		if b.namesPoint(out[index]) && out[index].By.AtRecord != "" {
			out[index].By.AtOrdinal = b.Spawn.AtOrdinal
		}
	}
	return out
}

// StoredRanges is a list of ranges as a store keeps it, which holds at least
// one for a session anything was ever open of, and no more than it reads
// back: what is over closes. With none left, a range that stands for none
// (StandsForNone) takes their place, of the time of the first.
func StoredRanges(left, before []AnchoredPublishedRange) []AnchoredPublishedRange {
	if len(left) > 0 || len(before) == 0 {
		return left[:min(len(left), anchoredPublishedRangeLimit)]
	}
	return []AnchoredPublishedRange{{At: before[0].At, By: AnchoredPublicationReason{Kind: AnchoredPublishedByBranchPush}}}
}

// StandsForNone reports whether a stored range only holds the place of a
// session's ranges that all closed (StoredRanges). It is written as a range a
// branch push opened, of no branch: such a range does not count (Honoured),
// and every server that reads stored ranges reads it.
func (r AnchoredPublishedRange) StandsForNone() bool {
	return r.By == AnchoredPublicationReason{Kind: AnchoredPublishedByBranchPush} && r.LastOrdinal == 0 && r.Events == 0
}
