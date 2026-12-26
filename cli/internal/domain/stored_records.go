package domain

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// RecordsLacking is what the report a server holds of a session has of the
// session's records that the report built now would not keep on the server:
// how many, and the time of the first and the last range they lie in, as the
// report gives them.
type RecordsLacking struct {
	Records int    `json:"records"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	// Held counts those of them that the session's files on this computer
	// still hold, though the report built now leaves them out, for the
	// reasons the fields below give. The others are in none of the
	// session's files on this computer.
	Held int `json:"held,omitempty"`
	// Folders are where files of the session worked that are no longer
	// inside one of the repository's worktrees, and where no folder is now:
	// a worktree added there again brings their records back.
	Folders []string `json:"folders,omitempty"`
	// Elsewhere says that some are in a file of the session that no longer
	// works inside the repository and works in a folder that is there, as
	// the folder a session began in before it went into the repository:
	// no worktree can be added there.
	Elsewhere bool `json:"elsewhere,omitempty"`
	// Sessions are sessions some of them now belong to that the run does
	// not send, being outside what it was asked to send.
	Sessions []string `json:"sessions,omitempty"`
	// Unstored are sessions some of them now belong to that the run did
	// send, and that the server did not store in the run: their own report
	// was held back or kept as it was, refused for a reason the next upload
	// puts right, or stored without its conversation.
	Unstored []string `json:"unstored,omitempty"`
	// Refused are sessions some of them now belong to whose report the
	// server refused in the run for a reason another upload meets again,
	// such as a report too large.
	Refused []string `json:"refused,omitempty"`
	// Removed are sessions some of them now belong to that were removed
	// from the server.
	Removed []string `json:"removed,omitempty"`
}

// CopyOwners names, by why, the sessions that copies of records in a
// session's files belong to, whose report does not hold them on the server
// once the run is done. Each is named as "tool session".
type CopyOwners struct {
	// Unsent are outside what the run sends.
	Unsent []string
	// Unstored were sent and not stored, or stored without their
	// conversation, for a reason the next upload or the session's own fix
	// puts right.
	Unstored []string
	// Refused were refused for a reason another upload meets again.
	Refused []string
	// Removed were removed from the server.
	Removed []string
}

// SessionRecordRead is one record of a session's files, in their order.
type SessionRecordRead struct {
	ID string
	// Copy says that the record belongs to another session of the report: a
	// tool keeps copies of a record in the files of several sessions, and
	// it belongs to whichever of them started first.
	Copy bool
	// Withheld says that the record is one a session removed from the
	// server held (SegmentInputs.Withheld). Not kept, it is lacking from a
	// range it lies in, whatever else between the range's ends is kept.
	Withheld bool
	// Key names the record among the sessions of its tool where ID does not,
	// and AtMs is then its time (RecordedItem.copyKey).
	Key  string
	AtMs int64
}

// CopyKey names the record among the sessions of its tool: records of two
// sessions with the same key are copies of one another.
func (r SessionRecordRead) CopyKey() string {
	if r.Key != "" {
		return r.Key
	}
	return r.ID
}

// StoredRecordsLacking compares the report a server holds of a session with
// the session's records read now. read lists every record the session's
// files give, once and in their order: its own records and the copies of
// records that belong to another session. kept says whether the record at a
// position of read is on the server once the run is done: a record of the
// session's own always is, a copy only when the session it belongs to is
// sent too. A nil kept keeps every record of read.
//
// A record is known by its identifier, which the tool writes once and never
// changes: Claude Code's record uuid, and Codex's turn and item. So cutting
// the same records again by other rules, or reading them through another
// cache, finds every one of them again.
//
// The report names each of its ranges by its first and last record and the
// ordinals between them, so that the size of the range is known, and the
// count is made from the two ends. An end is a record the range holds, so an
// end that is not read, or is read and not kept, is lacking whatever else is
// kept; the records between the ends are counted apart from them:
//
//   - When both are read, the range keeps what is kept between the one and
//     the other, and lacks what that falls short of the records between.
//     Records may have been added in between, as when another file of the
//     same session is read with it.
//   - When only the first is read, the range keeps at most what is kept
//     after it up to the next end of a later range that is read; when only
//     the last is, what is kept after the last end of an earlier range that
//     is read, up to it. It lacks what that falls short of the records
//     between, and the end that is gone.
//   - When neither is read, the range lacks all its records.
//
// A record that is only in the files of another session is not read here: a
// range whose end moved into another session's file while this session's
// file lost it is not taken as held, since nothing tells which of that
// file's records were the range's. A range the report does not name by its
// records, as one that is not open to the reader, says nothing and is not
// counted.
func StoredRecordsLacking(stored AnchoredSessionBody, read []SessionRecordRead, kept func(position int) bool) RecordsLacking {
	at := make(map[string]int, len(read))
	// before[p] counts the records kept before position p, and
	// withheldGone[p] the withheld records not kept before it.
	before := make([]int, len(read)+1)
	withheldGone := make([]int, len(read)+1)
	for position, record := range read {
		if _, seen := at[record.ID]; !seen && record.ID != "" {
			at[record.ID] = position
		}
		before[position+1], withheldGone[position+1] = before[position], withheldGone[position]
		switch {
		case kept == nil || kept(position):
			before[position+1]++
		case record.Withheld:
			withheldGone[position+1]++
		}
	}
	ranges := reportRanges(stored)
	position := func(id string) int {
		if id == "" {
			return -1
		}
		if p, ok := at[id]; ok {
			return p
		}
		return -1
	}
	type ends struct{ first, last int }
	found := make([]ends, len(ranges))
	for index, r := range ranges {
		found[index] = ends{position(r.First), position(r.Last)}
	}
	// lost says whether the end at position p is lacking: not read, or read
	// and not kept.
	lost := func(p int) int {
		if p < 0 || kept != nil && !kept(p) {
			return 1
		}
		return 0
	}
	var out RecordsLacking
	for index, r := range ranges {
		size := r.LastOrdinal - r.FirstOrdinal + 1
		if r.First == "" || r.Last == "" || size <= 0 {
			continue
		}
		lacking := 0
		first, last := found[index].first, found[index].last
		// between is how many records the range holds between its two ends.
		between := max(0, size-2)
		// short counts what is lacking of the records between the ends, when
		// the positions from..to (to not included) keep kept of them: a
		// withheld record among them that is not kept is taken to be one of
		// the range's, and no other kept record stands in for it.
		short := func(from, to, kept int) int {
			gone := min(between, withheldGone[to]-withheldGone[from])
			return gone + max(0, between-gone-kept)
		}
		switch {
		case r.First == r.Last:
			lacking = size - 1 + lost(first)
		case first >= 0 && last >= 0:
			if first > last {
				first, last = last, first
			}
			lacking = lost(first) + lost(last) + short(first+1, last, before[last]-before[first+1])
		case first >= 0:
			bound := len(read)
			for _, later := range found[index+1:] {
				for _, p := range []int{later.first, later.last} {
					if p > first && p < bound {
						bound = p
					}
				}
			}
			lacking = 1 + lost(first) + short(first+1, bound, before[bound]-before[first+1])
		case last >= 0:
			bound := -1
			for _, earlier := range found[:index] {
				for _, p := range []int{earlier.first, earlier.last} {
					if p >= 0 && p < last && p > bound {
						bound = p
					}
				}
			}
			lacking = 1 + lost(last) + short(bound+1, last, before[last]-before[bound+1])
		default:
			lacking = size
		}
		if lacking == 0 {
			continue
		}
		if out.Records == 0 {
			out.From = r.StartedAt
			if out.From == "" {
				out.From = r.EndedAt
			}
		}
		out.Records += lacking
		if r.EndedAt != "" {
			out.To = r.EndedAt
		} else if r.StartedAt != "" {
			out.To = r.StartedAt
		}
	}
	return out
}

// reportRanges lists the ranges of a report: its segments, then its
// uncommitted part.
func reportRanges(body AnchoredSessionBody) []AnchoredRange {
	ranges := make([]AnchoredRange, 0, len(body.Segments)+1)
	for _, segment := range body.Segments {
		ranges = append(ranges, segment.AnchoredRange)
	}
	if body.Uncommitted != nil {
		ranges = append(ranges, body.Uncommitted.AnchoredRange)
	}
	return ranges
}

// StoredRecordsWithin names the records of read that the report stored is
// known to hold: every record from the first to the last of a range whose
// two ends are both read, when that is exactly as many records as the range
// counts. The records between the ends are counted in two ways, and the
// range fits when one of them gives its count: every record read, as when
// the report was built while the session owned them all; or only the
// positions counted names (when it is not nil), as the records the report
// held when it was built, without the copies of other sessions' records,
// which a report holds between its ends without counting them. The two ends
// are records the range holds, and count either way. Nothing else tells
// which records a range holds, so a range with an end that is not read, or
// with more or fewer records between its ends than it counts either way,
// names none of them: records may have been added between them since.
func StoredRecordsWithin(stored AnchoredSessionBody, read []SessionRecordRead, counted func(position int) bool) map[string]bool {
	at := make(map[string]int, len(read))
	for position, record := range read {
		if _, seen := at[record.ID]; !seen && record.ID != "" {
			at[record.ID] = position
		}
	}
	within := map[string]bool{}
	for _, r := range reportRanges(stored) {
		first, hasFirst := at[r.First]
		last, hasLast := at[r.Last]
		if r.First == "" || r.Last == "" || !hasFirst || !hasLast || last < first {
			continue
		}
		fits := func(keep func(position int) bool) bool {
			kept := func(position int) bool { return position == first || position == last || keep == nil || keep(position) }
			n := 0
			for position := first; position <= last; position++ {
				if kept(position) {
					n++
				}
			}
			if n-1 != r.LastOrdinal-r.FirstOrdinal {
				return false
			}
			for position := first; position <= last; position++ {
				if kept(position) && read[position].ID != "" {
					within[read[position].ID] = true
				}
			}
			return true
		}
		if !fits(nil) && counted != nil {
			fits(counted)
		}
	}
	return within
}

// StoredRecordsNamed names the records of read that the report stored names
// as far as it can be told, for a report of a session removed from the
// server and read the files of another session that copied from it: the
// records of each range StoredRecordsWithin names. Of a range that does not
// fit, it names the ends read holds, which are records the range holds
// whatever lies between them, and records counted whose time, as at gives
// it, lies within the range's. When read holds an end, every such record is
// taken: a copy of part of a range holds its records next to records of its
// own that no count tells apart, so the whole of that time is taken. When it
// holds neither, as a copy of the middle of a range, only those copied says
// are copies of the range's records: copied is given the time, and nil takes
// them all. An end that read holds with a Key is none by itself here, as
// converted Codex threads that have nothing to do with one another have the same
// names. still says which records the removed session's own files hold now; a
// range whose two ends they hold is known by them, and names only its ends here.
//
// Two forks that Codex made of one old file hold the same records with other
// times and one identifier each (RecordedItem.copyKey), and no time tells
// them. Of a range with one end that read holds with a Key, the records with
// a Key next to that end are taken, on the range's side of it: as many as the
// range has room for, and leftOut more over all ranges, the number of records
// the report left out of them. The turns after the conversion have names that
// two such forks share, and no time that tells whose they are: those passed
// marks are taken, whatever their time. They are the ones the last report of
// this session passed over (PassedOver), as it did while the files of the
// removed one were there.
//
// A nil at says that the records are not looked for to withhold them but as
// those the server holds. Then nothing is taken that the ranges do not name.
func StoredRecordsNamed(stored AnchoredSessionBody, read []SessionRecordRead, counted func(position int) bool, at func(position int) (int64, bool), still func(id string) bool, copied func(ms int64) bool, leftOut int, passed func(position int) bool) map[string]bool {
	named := StoredRecordsWithin(stored, read, counted)
	held := make(map[string]bool, len(read))
	keyed := map[string]int{}
	for position, record := range read {
		held[record.ID] = true
		if record.Key != "" {
			keyed[record.ID] = position
		}
	}
	for _, r := range reportRanges(stored) {
		if r.First == "" || r.Last == "" || named[r.First] && named[r.Last] {
			continue
		}
		ends := 0
		for _, id := range []string{r.First, r.Last} {
			if held[id] {
				named[id] = true
				if _, ok := keyed[id]; !ok {
					ends++
				}
			}
		}
		if at == nil || still != nil && still(r.First) && still(r.Last) {
			continue
		}
		position, step := 0, 0
		if first, ok := keyed[r.First]; ok {
			position, step = first, 1
		} else if last, ok := keyed[r.Last]; ok {
			position, step = last, -1
		}
		for size := r.LastOrdinal - r.FirstOrdinal + 1; step != 0 && size+leftOut > 0 && position >= 0 && position < len(read); position += step {
			if record := read[position]; record.Key != "" && (counted == nil || counted(position)) {
				named[record.ID] = true
				if size > 0 {
					size--
				} else {
					leftOut--
				}
			}
			if step > 0 && read[position].ID == r.Last {
				break
			}
		}
		for position, record := range read {
			if step != 0 && passed != nil && record.ID != "" && record.Key == "" && (counted == nil || counted(position)) && passed(position) {
				named[record.ID] = true
			}
		}
		from, fromErr := time.Parse(time.RFC3339Nano, r.StartedAt)
		to, toErr := time.Parse(time.RFC3339Nano, r.EndedAt)
		if fromErr != nil || toErr != nil {
			continue
		}
		for position, record := range read {
			if counted != nil && !counted(position) || record.ID == "" {
				continue
			}
			if ms, ok := at(position); ok && ms >= from.UnixMilli() && ms <= to.UnixMilli() && (ends > 0 || copied == nil || copied(ms)) {
				named[record.ID] = true
			}
		}
	}
	return named
}

// StoredRangePositions marks the positions of read from the first to the
// last record of each range of the report stored whose two ends read holds:
// the records a report built from these files held there.
func StoredRangePositions(stored AnchoredSessionBody, read []SessionRecordRead) []bool {
	at := make(map[string]int, len(read))
	for position, record := range read {
		if _, seen := at[record.ID]; !seen && record.ID != "" {
			at[record.ID] = position
		}
	}
	within := make([]bool, len(read))
	for _, r := range reportRanges(stored) {
		first, hasFirst := at[r.First]
		last, hasLast := at[r.Last]
		if r.First == "" || r.Last == "" || !hasFirst || !hasLast {
			continue
		}
		if first > last {
			first, last = last, first
		}
		for position := first; position <= last; position++ {
			within[position] = true
		}
	}
	return within
}

// PassedOver marks the positions of read whose records report, the last one
// sent of the session, leaves out though it went on after them: those before
// the last record of its ranges that no range holds, and those leftOut names,
// which lie between the ends of one. They were another session's when it was
// built. It marks none when read lacks an end of a range, since nothing then
// tells what that range holds.
func PassedOver(report AnchoredSessionBody, read []SessionRecordRead, leftOut []string) []bool {
	held := make(map[string]bool, len(read))
	for _, record := range read {
		held[record.ID] = true
	}
	for _, r := range reportRanges(report) {
		if r.First == "" || r.Last == "" || !held[r.First] || !held[r.Last] {
			return make([]bool, len(read))
		}
	}
	passed, last := StoredRangePositions(report, read), -1
	for position, within := range passed {
		if within {
			last = position
		}
	}
	between := make(map[string]bool, len(leftOut))
	for _, id := range leftOut {
		between[id] = true
	}
	for position := range passed {
		passed[position] = position < last && (!passed[position] || between[read[position].ID])
	}
	return passed
}

// RecordsReadFingerprint names what a run compares of a session with the
// report the server holds: the records read, in their order, and which of
// them are kept on the server. Two runs with the same fingerprint find the
// same records lacking in the same report.
func RecordsReadFingerprint(read []SessionRecordRead, kept func(position int) bool) string {
	marks := make([]string, len(read))
	for position, record := range read {
		mark := "+"
		if kept != nil && !kept(position) {
			mark = "-"
		}
		marks[position] = mark + record.ID
	}
	return Fingerprint(marks)
}

// RecordedAside is what a reader set aside of a session it read: the files
// of the same session that hold no work inside the repository's worktrees
// now, read on their own, as a session that went on in another repository
// is. It is there for a report the server holds of the session from when
// those folders were the repository's, as a worktree since removed.
type RecordedAside struct {
	// Folders are the working folders of the files set aside where no folder
	// is now, as a worktree removed with git worktree remove: a worktree can
	// be added there again.
	Folders []string
	// Elsewhere says that some files set aside work in a folder that is
	// there, or in none, and so cannot have been a worktree that is gone,
	// such as the folder a session began in before it went into the
	// repository.
	Elsewhere bool
	// Read lists the records of all the session's files, those set aside
	// too, once and in the order the session is read in.
	Read []string
}

// ExplainRecordsLacking says why the records lacking are lacking. lacking
// is what StoredRecordsLacking found for stored with read and the run's
// kept; owners names the sessions some copies in read belong to whose
// report does not hold them on the server once the run is done, and aside
// is what the reader set aside of the session's files. Nothing names the
// records between a range's ends, so the reasons are told apart by counting
// again: as if every session were stored, which leaves out what owners
// explain, and over all of the session's files, which leaves out what the
// files set aside explain. What is still lacking then is in none of the
// session's files on this computer.
func ExplainRecordsLacking(stored AnchoredSessionBody, lacking RecordsLacking, read []SessionRecordRead, owners CopyOwners, aside *RecordedAside) RecordsLacking {
	if lacking.Records == 0 {
		return lacking
	}
	everySent := StoredRecordsLacking(stored, read, nil)
	files := everySent
	if aside != nil {
		whole := make([]SessionRecordRead, len(aside.Read))
		for index, id := range aside.Read {
			whole[index] = SessionRecordRead{ID: id}
		}
		files = StoredRecordsLacking(stored, whole, nil)
	}
	held := lacking.Records - min(files.Records, lacking.Records)
	if held == 0 {
		return lacking
	}
	if everySent.Records < lacking.Records {
		named := func(names []string) []string {
			if len(names) == 0 {
				return nil
			}
			return append([]string(nil), names...)
		}
		lacking.Sessions, lacking.Unstored, lacking.Refused, lacking.Removed = named(owners.Unsent), named(owners.Unstored), named(owners.Refused), named(owners.Removed)
	}
	if aside != nil && files.Records < everySent.Records {
		if len(aside.Folders) > 0 {
			lacking.Folders = append([]string(nil), aside.Folders...)
		}
		// Files set aside whose folder is not known to be a worktree that is
		// gone are said as such, and not as a worktree to add again.
		lacking.Elsewhere = aside.Elsewhere || len(aside.Folders) == 0
	}
	if lacking.Sessions != nil || lacking.Unstored != nil || lacking.Refused != nil || lacking.Removed != nil || lacking.Folders != nil || lacking.Elsewhere {
		lacking.Held = held
	}
	return lacking
}

// AnchoredSessionRecordsNamed lists the records a report names, as far as it
// names them: for each range its first and last record, with as many
// records between them as the report counts there, which no other range has.
// It stands for the records of a session whose files are gone, as when the
// report is the copy kept under .cxt/sessions.
func AnchoredSessionRecordsNamed(body AnchoredSessionBody) []SessionRecordRead {
	var out []SessionRecordRead
	for index, r := range reportRanges(body) {
		size := r.LastOrdinal - r.FirstOrdinal + 1
		for ordinal := 0; ordinal < size; ordinal++ {
			// A record between the two ends is named by nothing the report
			// gives, so no record of any report is taken for it.
			id := "\x00" + strconv.Itoa(index) + "/" + strconv.Itoa(ordinal)
			switch {
			case ordinal == 0 && r.First != "":
				id = r.First
			case ordinal == size-1 && r.Last != "":
				id = r.Last
			}
			out = append(out, SessionRecordRead{ID: id})
		}
	}
	return out
}

// RecordCount says a number of records in words.
func RecordCount(n int) string {
	if n == 1 {
		return "1 record"
	}
	return strconv.Itoa(n) + " records"
}

// Span says the time range of the lacking records in words.
func (l RecordsLacking) Span() string {
	switch {
	case l.From != "" && l.To != "" && l.From != l.To:
		return "from " + l.From + " to " + l.To
	case l.From != "":
		return "at " + l.From
	case l.To != "":
		return "at " + l.To
	}
	return "at a time the report does not give"
}

// Says says in words what the server's report holds that the report built
// now would not keep there, and why, as far as it is known: "3 records of
// this session, from ... to ..., that this session's files on this computer
// no longer have".
func (l RecordsLacking) Says() string {
	head := RecordCount(l.Records) + " of this session, " + l.Span() + ", "
	if l.Held <= 0 {
		return head + "that this session's files on this computer no longer have"
	}
	var why []string
	if len(l.Folders) > 0 {
		why = append(why, "from work in "+strings.Join(l.Folders, ", ")+", which is no longer inside one of the repository's worktrees")
	}
	if l.Elsewhere {
		why = append(why, "in a file of the session that no longer works inside the repository")
	}
	if len(l.Sessions) > 0 {
		why = append(why, "as records that now belong to "+strings.Join(l.Sessions, ", ")+", which this run does not send")
	}
	if len(l.Unstored) > 0 {
		why = append(why, "as records that now belong to "+strings.Join(l.Unstored, ", ")+", which the server did not store in this run")
	}
	if len(l.Refused) > 0 {
		why = append(why, "as records that now belong to "+strings.Join(l.Refused, ", ")+", whose report the server refused in this run for a reason another upload meets again")
	}
	if len(l.Removed) > 0 {
		why = append(why, "as records that now belong to "+strings.Join(l.Removed, ", ")+", which was removed from the server")
	}
	held := "them"
	if l.Held < l.Records {
		held = strconv.Itoa(l.Held) + " of them"
	}
	out := head + "that the report built now leaves out: this session's files on this computer still hold " + held + ", " + strings.Join(why, ", and ")
	if lost := l.Records - l.Held; lost > 0 {
		out += "; the other " + strconv.Itoa(lost) + " are in none of its files on this computer"
	}
	return out
}

// Remedy says what keeps every one of the records on the server instead of
// dropping them, when there is such a way: the worktree added back, the
// other sessions uploaded with it, or the other sessions stored first. It is
// empty when some of them can only be dropped: when they are in none of the
// session's files, or belong to a session the server refused or removed.
// For a removed one, allowing it again would upload it, which is for the
// person who removed it to choose, and is said apart.
func (l RecordsLacking) Remedy() string {
	if l.Held <= 0 || l.Held < l.Records || l.Elsewhere || len(l.Refused) > 0 || len(l.Removed) > 0 {
		return ""
	}
	var ways []string
	if len(l.Folders) > 0 {
		ways = append(ways, "once "+l.Folders[0]+" is one of the repository's worktrees again (git worktree add "+l.Folders[0]+"), the next upload sends them with the rest")
	}
	if len(l.Sessions) > 0 {
		ways = append(ways, "an upload that sends "+strings.Join(l.Sessions, ", ")+" too keeps them on the server (cxt segments push)")
	}
	if len(l.Unstored) > 0 {
		ways = append(ways, "once the server stores "+strings.Join(l.Unstored, ", ")+", the next upload keeps them on the server with it")
	}
	return strings.Join(ways, "; ")
}

// DropMissingCommand is the command that replaces the server's report of a
// session even though it holds records this computer no longer has.
func DropMissingCommand(key SessionUploadKey) string {
	return "cxt segments push " + string(key.Provider) + " " + key.SessionID + " --drop-missing"
}

// RecordsLackingFix is the one command that puts a session that was not
// replaced right without losing anything, when there is one: adding the
// worktree back, or an upload of every session. It is empty when the
// records wait on another session that the server did not store, for a
// reason the next upload or that session's own fix puts right: that session
// is put right first, and this one follows with the next upload. Otherwise,
// as when they belong to a session the server refused for good or removed,
// it is the command that gives the records up.
func RecordsLackingFix(key SessionUploadKey, lacking RecordsLacking) string {
	if lacking.Held > 0 && lacking.Held == lacking.Records && !lacking.Elsewhere && len(lacking.Refused) == 0 && len(lacking.Removed) == 0 {
		switch {
		case len(lacking.Unstored) > 0 && len(lacking.Folders) == 0:
			return ""
		case len(lacking.Folders) > 0 && len(lacking.Sessions) == 0 && len(lacking.Unstored) == 0:
			return "git worktree add " + lacking.Folders[0]
		case len(lacking.Sessions) > 0 && len(lacking.Folders) == 0:
			return "cxt segments push"
		}
	}
	return DropMissingCommand(key)
}

// RecordsLackingReason says why a session's report was not replaced, and
// what replaces it all the same.
func RecordsLackingReason(key SessionUploadKey, lacking RecordsLacking) string {
	reason := "the server's report holds " + lacking.Says() + "; it was kept and nothing of the session was sent. "
	if remedy := lacking.Remedy(); remedy != "" {
		reason += strings.ToUpper(remedy[:1]) + remedy[1:] + ". "
	}
	if allow := lacking.AllowAgain(); allow != "" {
		reason += strings.ToUpper(allow[:1]) + allow[1:] + ". "
	}
	return reason + DropMissingCommand(key) + " replaces it and drops them from the server"
}

// AllowAgain says, when some of the records belong to sessions removed from
// the server, that allowing those sessions again keeps those records on the
// server, and that it uploads those sessions: the one way to keep them other
// than giving them up. It is empty otherwise.
func (l RecordsLacking) AllowAgain() string {
	if len(l.Removed) == 0 {
		return ""
	}
	commands := make([]string, len(l.Removed))
	for index, name := range l.Removed {
		commands[index] = "cxt segments allow " + name
	}
	return "allowing " + strings.Join(l.Removed, ", ") + " again (" + strings.Join(commands, "; ") + ") keeps on the server those that belong to it, and uploads it again"
}

// ResendLackingReason says why the copy of a session was not sent again: the
// server holds a report of the session with records the copy does not have.
func ResendLackingReason(key SessionUploadKey, revision int64, lacking RecordsLacking) string {
	return fmt.Sprintf("the server holds a report of this session (revision %d) with %s, %s, that the copy under .cxt/sessions does not have: it was uploaded from another computer or changed on the server since the copy was kept, and sending the copy would drop them from the server. cxt segments resend %s %s --drop-missing sends it all the same",
		revision, RecordCount(lacking.Records), lacking.Span(), key.Provider, key.SessionID)
}

// ResendRemovedReason says why the copy of a session was not sent again: it
// holds records of sessions removed from the server, named "tool session",
// that sending it would put back on the server under this session.
func ResendRemovedReason(removed []string) string {
	commands := make([]string, len(removed))
	for index, name := range removed {
		commands[index] = "cxt segments allow " + name
	}
	return "the copy under .cxt/sessions holds records that " + strings.Join(removed, ", ") + " held, which was removed from the server, and sending the copy would put them back on the server under this session. Allowing it again (" + strings.Join(commands, "; ") + ") lets the copy be sent; nothing else sends it"
}

// TakenCopy reports whether the report kept in the record is the one the
// server last took from this computer: the newest log line that says the
// server took a report names this one. A copy that could not be written
// stays the one before, and is then not the report that line names. The hash
// is the one the server answered for that report, from that line or, when it
// gave none, from an earlier line of the same report; empty when no line
// has it.
func (r SessionUploadRecord) TakenCopy() (ContentHash, bool) {
	_, hash, ok := r.TakenLine()
	return hash, ok
}

// TakenLine is TakenCopy with the newest log line that names the copy.
func (r SessionUploadRecord) TakenLine() (SessionUploadLogEntry, ContentHash, bool) {
	if r.Report == nil {
		return SessionUploadLogEntry{}, "", false
	}
	fingerprint := Fingerprint(*r.Report)
	for index := len(r.Log) - 1; index >= 0; index-- {
		entry := r.Log[index]
		if entry.Report != SegmentPushStored && entry.Report != SegmentPushUnchanged {
			continue
		}
		if entry.ReportHash == "" || entry.ReportHash != fingerprint {
			return SessionUploadLogEntry{}, "", false
		}
		for at := index; at >= 0; at-- {
			same := r.Log[at]
			if same.Report != SegmentPushStored && same.Report != SegmentPushUnchanged {
				continue
			}
			if same.ReportHash != fingerprint {
				break
			}
			if same.ServerHash != "" {
				return entry, same.ServerHash, true
			}
		}
		return entry, "", true
	}
	return SessionUploadLogEntry{}, "", false
}

// LastKnownReport reports whether the copy kept in the record is the report
// the server held when this computer last learned what it held: the copy is
// the one the server last took from here (TakenCopy), and no later line of
// the log names another hash the server answered or held, as a session held
// back over a report another computer or clone sent since.
func (r SessionUploadRecord) LastKnownReport() bool {
	_, taken, ok := r.TakenLine()
	if !ok || taken == "" {
		return false
	}
	for index := len(r.Log) - 1; index >= 0; index-- {
		if hash := r.Log[index].ServerHash; hash != "" {
			return hash == taken
		}
	}
	return false
}

// ReportLeavesOut names the records of read that lie between the ends of a
// range of the report body in read and that the report built from read
// leaves out of that range: the copies of records that belong to another
// session, or to none, as a removed session's withheld records do. Every
// other record between the ends is one of the range's own.
func ReportLeavesOut(body AnchoredSessionBody, read []SessionRecordRead) []string {
	var out []string
	for position, within := range StoredRangePositions(body, read) {
		if within && read[position].Copy && read[position].ID != "" {
			out = append(out, read[position].ID)
		}
	}
	return out
}

// LeftOutOf names the records the report kept in the record left out between
// the ends of its ranges (ReportLeavesOut), when that copy is the report the
// server last took from this computer and the server holds it now, by the
// hash it answered for it: ok is false otherwise. Every other record between
// the ends of one of its ranges was one of the range's own when it was built.
func (r SessionUploadRecord) LeftOutOf(hash ContentHash) (ids []string, ok bool) {
	line, taken, isCopy := r.TakenLine()
	if !isCopy || taken == "" || taken != hash {
		return nil, false
	}
	return line.LeftOut, true
}

// HoldsReport reports whether the record is of the report the server holds,
// by the hash it answered for it: LeftOutOf then says what that left out.
func (r SessionUploadRecord) HoldsReport(hash ContentHash) bool {
	_, ok := r.LeftOutOf(hash)
	return ok
}

// LeftOut is read with the records ids names no longer marked withheld: a
// report this computer built without them, and that the server still holds,
// does not hold them between the ends of its ranges (LeftOutOf), so they are
// not lacking from it.
func LeftOut(read []SessionRecordRead, ids []string) []SessionRecordRead {
	if len(ids) == 0 {
		return read
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	cleared := append([]SessionRecordRead(nil), read...)
	for position := range cleared {
		if cleared[position].Withheld && out[cleared[position].ID] {
			cleared[position].Withheld = false
		}
	}
	return cleared
}

// LeftOutByCount is read with the withheld records with a Key no longer marked
// withheld that the report stored cannot hold: those between the two ends of a
// range that counts just the records of the session's own there. It is for a
// report no log line speaks of, as after .cxt/sessions was deleted. Other
// withheld records stay marked: they are the removed session's for certain,
// and only a log line says that the server does not hold them.
//
// The count says so only when the report holds all the session's own records
// there. It need not hold one with a Key that another session has under the
// same name, as shared says: cxt 0.6.0 left the name out of every report but
// one, and it was left out while the other session was removed. Another record,
// a withheld one, then makes up the count, so nothing of such a range is
// cleared.
func LeftOutByCount(stored AnchoredSessionBody, read []SessionRecordRead, shared func(id string) bool) []SessionRecordRead {
	at := make(map[string]int, len(read))
	for position, record := range read {
		if _, seen := at[record.ID]; !seen && record.ID != "" {
			at[record.ID] = position
		}
	}
	var ids []string
	for _, r := range reportRanges(stored) {
		first, hasFirst := at[r.First]
		last, hasLast := at[r.Last]
		if r.First == "" || r.Last == "" || !hasFirst || !hasLast || last < first || read[first].Withheld || read[last].Withheld {
			continue
		}
		own, certain, withheld := 0, true, []string(nil)
		for position := first; position <= last; position++ {
			switch record := read[position]; {
			case !record.Copy:
				own++
				certain = certain && (record.Key == "" || position == first || position == last || !shared(record.ID))
			case record.Withheld && record.Key != "":
				withheld = append(withheld, record.ID)
			}
		}
		if certain && own == r.LastOrdinal-r.FirstOrdinal+1 {
			ids = append(ids, withheld...)
		}
	}
	return LeftOut(read, ids)
}

// NewerReportReason says why a session was not sent: another run on this
// computer, a person's push or the automatic collector, sent the session
// after this run read its records, and the server's report holds records
// this run did not read. Nothing is lost: the next run reads them.
func NewerReportReason(lacking RecordsLacking) string {
	return "another upload from this computer sent a newer report of this session while this run was reading it; the server's report holds " +
		lacking.Says() + ", and it was kept. Nothing of the session was sent; the next run reads the session again"
}
