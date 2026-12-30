package domain

import (
	"math"
	"slices"
	"strings"
	"time"
)

// AnchoredSaidMark says of a place in a session: from this record on, all of
// it was said in the session itself, not copied into it, in a folder of this
// repository or of none, and at From or later. A person can show teammates
// what is said from some moment on before it is pushed; the server finds by
// the marks where that begins. Without a mark it stays closed, so whatever is
// not certain gives none.
type AnchoredSaidMark struct {
	FirstOrdinal int    `json:"first_ordinal"`
	FirstEvent   int    `json:"first_event,omitempty"`
	From         string `json:"from"`
}

// AnchoredSaidLimit bounds the marks of a report. The newest are kept.
const AnchoredSaidLimit = 1000

// SaidSinceMs is the day the marks begin, in milliseconds since 1970: nobody
// can have shown teammates anything before it. What was said earlier gives no
// mark, so the report of an older session is what it was and is not sent
// again.
var SaidSinceMs = time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC).UnixMilli()

// SetSaid records that the item, or something that is read with it, was said
// earlier than the item was written, as a message that waited while the agent
// worked. The earliest time counts.
func (i *RecordedItem) SetSaid(atMs int64) {
	if atMs > 0 && atMs < i.AtMs && i.said >= 0 && (i.said == 0 || atMs < i.said) {
		i.said = atMs
	}
}

// SetSaidElsewhere records that the item was copied into the session, or into
// this repository's part of it.
func (i *RecordedItem) SetSaidElsewhere() { i.said = -1 }

// Said is when the item was said: zero for the time it was written at, less
// for an item that was said elsewhere. It is what a read cache keeps.
func (i RecordedItem) Said() int64 { return i.said }

// SetForeignFolders names the folders the session, or the one that spawned it,
// was in that are or may be a checkout of another repository. One that cannot
// be named is given as "".
func (s *RecordedSession) SetForeignFolders(folders []string) {
	s.foreign = make(map[string]bool, len(folders))
	for _, folder := range folders {
		s.foreign[folder] = true
	}
}

// saidTurn is what is known of when and where one turn was said.
type saidTurn struct {
	// from is the earliest time of anything in the turn.
	from int64
	// unknown is set when it cannot be said of all of the turn that it was
	// said here at from or later.
	unknown bool
	// placed is whether a record of it names a folder, and outside whether
	// one of those is not this repository's.
	placed, outside bool
}

// said lists the marks of the session's own records, turn by turn. A turn a
// commit cuts in two is one turn. Its time is the earliest one of anything in
// it, and a mark gives the earliest time from there to the end of the session:
// there is one where that is later than at the mark before, and none before
// the last turn of which it is not known.
//
// A folder outside every checkout does not close a turn, as a session often
// begins in the folder above the repository, unless the session was in a
// checkout of another repository as well: such a folder can then be about
// that one.
func (s *segmentSessionState) said(roots worktreeRoots) []AnchoredSaidMark {
	items := s.record.Items
	if len(s.own) == 0 || items[s.own[len(s.own)-1]].AtMs < SaidSinceMs {
		return nil
	}
	ours := func(folder string) bool {
		started := strings.TrimRight(s.record.StartFolder, "/")
		return roots.of(folder) >= 0 || s.record.Scope == SessionScopeOriginURL && started != "" && folderWithin(folder, started, roots.caseInsensitive)
	}
	var turns []saidTurn
	of, named := make([]int, len(items)), map[string]int{}
	for index, item := range items {
		switch at, known := named[item.Turn]; {
		case index > 0 && item.Turn == items[index-1].Turn:
			// Records without a turn that follow each other are one: nothing
			// says where a turn began among them.
			of[index] = of[index-1]
		case known && item.Turn != "":
			of[index] = at
		default:
			of[index], named[item.Turn] = len(turns), len(turns)
			turns = append(turns, saidTurn{from: math.MaxInt64})
		}
		turn := &turns[of[index]]
		at, here := s.saidAt(item)
		turn.from = min(turn.from, at)
		turn.unknown = turn.unknown || !here
		item.eachFolder(func(folder string) {
			turn.placed = true
			turn.unknown = turn.unknown || s.record.foreign[folder]
			turn.outside = turn.outside || !ours(folder)
		})
	}
	for index := range turns {
		turn := &turns[index]
		if len(s.record.foreign) > 0 {
			// A turn without a folder is where the session is.
			turn.unknown = turn.unknown || turn.outside || !turn.placed && !ours(s.record.StartFolder)
		}
		turn.unknown = turn.unknown || turn.from < SaidSinceMs
	}
	first, low, lows := len(s.own), int64(math.MaxInt64), make([]int64, len(s.own))
	for first > 0 && !turns[of[s.own[first-1]]].unknown {
		first--
		low = min(low, turns[of[s.own[first]]].from)
		lows[first] = low
	}
	var marks []AnchoredSaidMark
	last := int64(0)
	for position := first; position < len(s.own); position++ {
		// The records of a turn have one time, so a mark is where one begins.
		if lows[position] > last {
			last = lows[position]
			marks = append(marks, AnchoredSaidMark{FirstOrdinal: position, From: segmentTime(last)})
		}
	}
	return slices.Clone(marks[max(0, len(marks)-AnchoredSaidLimit):])
}

// saidAt is the earliest time of anything in the item, and whether it was said
// in the session itself. What cxt or the conversion of an old file copied into
// a Codex thread is told by the name of its turn, and by a time before the
// thread was made.
func (s *segmentSessionState) saidAt(item RecordedItem) (atMs int64, here bool) {
	atMs, here = item.AtMs, item.AtMs > 0 && item.said >= 0
	if item.said > 0 {
		atMs = min(atMs, item.said)
	}
	for _, command := range item.Commands {
		if command.StartedMs > 0 {
			atMs = min(atMs, command.StartedMs)
		}
	}
	if s.record.Provider == ProviderCodex && (ConvertedCodexTurn(item.Turn) || strings.HasPrefix(item.Turn, s.record.ID+"-") || item.AtMs < s.record.StartedMs) {
		here = false
	}
	return atMs, here
}

// eachFolder passes on the folders the item was written in: its own, and those
// its commands began in. A folder that only a command's text goes to is not
// one: the session stayed where it was.
func (i RecordedItem) eachFolder(do func(folder string)) {
	if i.Folder != "" {
		do(i.Folder)
	}
	for _, command := range i.Commands {
		if command.Folder != "" && command.Folder != i.Folder {
			do(command.Folder)
		}
	}
}

// Folders are the folders the session names, each once: the one it began in,
// and those of its items.
func (s RecordedSession) Folders() []string {
	var folders []string
	seen := map[string]bool{"": true}
	add := func(folder string) {
		if !seen[folder] {
			seen[folder] = true
			folders = append(folders, folder)
		}
	}
	add(s.StartFolder)
	for _, item := range s.Items {
		item.eachFolder(add)
	}
	return folders
}

// SaidSince reports whether the session holds an item from the day the marks
// begin or later, so that it can have marks at all.
func (s RecordedSession) SaidSince() bool {
	return slices.ContainsFunc(s.Items, func(item RecordedItem) bool { return item.AtMs >= SaidSinceMs })
}

// PlaceSaid gives each mark the event its record begins at: counts holds the
// events of each of the session's own records, in order.
func PlaceSaid(marks []AnchoredSaidMark, counts []int) []AnchoredSaidMark {
	placed := slices.Clone(marks)
	at, events := 0, 0
	for index, mark := range placed {
		for ; at < mark.FirstOrdinal && at < len(counts); at++ {
			events += counts[at]
		}
		placed[index].FirstEvent = events
	}
	return placed
}

// WithoutSaid is the body without the marks of what was said when: what a
// server from before that field takes.
func (b AnchoredSessionBody) WithoutSaid() AnchoredSessionBody {
	b.Said = nil
	return b
}
