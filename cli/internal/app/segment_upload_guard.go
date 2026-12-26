package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// ownerOutcome is what becomes, once a run is done, of the records that
// belong to one session, for the guard of another session whose files hold
// copies of them.
type ownerOutcome int

const (
	// ownerStored: the server stored the session's report in the run, or
	// holds it unchanged, and keeps the records with it.
	ownerStored ownerOutcome = iota
	// ownerSkipped: an automatic run took the session's report as the one
	// it last sent and sent nothing of it; the server may hold another by
	// now, and is asked when a copy of its records decides the comparison.
	ownerSkipped
	// ownerUnsent: the run is not for the session.
	ownerUnsent
	// ownerUnstored: the run sent the session and the server did not store
	// it, for a reason the next upload or the session's own fix puts right,
	// or the run has not come to it yet.
	ownerUnstored
	// ownerRefused: the server refused the session's report for a reason
	// another upload meets again.
	ownerRefused
	// ownerRemoved: the session was removed from the server.
	ownerRemoved
)

// removedRecords is what a run withholds of the sessions removed from the
// server, and what other sessions take back of it.
type removedRecords struct {
	// withheld names, by tool and record identifier, the removed session a
	// withheld record is withheld for (SegmentInputs.Withheld).
	withheld map[domain.ProviderKind]map[string]string
	// fromServer names, by CollectorSessionKey of a session, the withheld
	// records it took back from the report the server holds of it, as this
	// run read it. Whatever becomes of that session's upload in the run, a
	// report of it holds them on the server once the run is done: the one it
	// is stored with, which holds them as its own, or else the one the server
	// keeps.
	fromServer map[string]map[string]bool
}

// recordOwnerKey names a record among the sessions of one run, by its
// SessionRecordRead.CopyKey.
type recordOwnerKey struct {
	provider domain.ProviderKind
	id       string
}

// recordOwners gives the session each record belongs to, by its place in
// records.
func recordOwners(records []domain.SessionRecordRanges) map[recordOwnerKey]int {
	owners := map[recordOwnerKey]int{}
	for owner, held := range records {
		for _, record := range held.Read {
			if !record.Copy {
				owners[recordOwnerKey{held.Provider, record.CopyKey()}] = owner
			}
		}
	}
	return owners
}

// recordGuard is what a run compares of one session with the report the
// server holds of it.
type recordGuard struct {
	// read lists the session's records, its own and the copies its files
	// hold, in the order of its files.
	read []domain.SessionRecordRead
	// kept says whether the record at a position of read is on the server
	// once the run is done; nil when every one of them is.
	kept func(position int) bool
	// owners names, by why, the sessions some of those copies belong to
	// whose report does not hold them on the server once the run is done.
	owners domain.CopyOwners
	// aside is what the reader set aside of the session's files.
	aside *domain.RecordedAside
	// shared says that another session of the tool read in the run has a
	// converted record of that name (SessionRecordRead.Key).
	shared func(id string) bool
	// fingerprint is the RecordsReadFingerprint of read and kept, in an
	// automatic run.
	fingerprint string
	// unconfirmed names the sessions whose copies kept counts as kept only
	// because an automatic run took their report as the one it last sent,
	// without asking the server (ownerSkipped). strict is kept without them.
	// confirm asks the server about one of them: when it no longer holds that
	// report, its copies are no longer kept, and confirm names it.
	unconfirmed []int
	strict      func(position int) bool
	confirm     func(owner int) (name string, ok bool)
}

// strictly is kept without the copies of sessions the run did not ask
// about (unconfirmed).
func (g recordGuard) strictly() func(position int) bool {
	if g.strict != nil {
		return g.strict
	}
	return g.kept
}

// orConverted is kept, or strict, with the withheld records of converted
// Codex threads (SessionRecordRead.Key) counted as kept.
func (g recordGuard) orConverted(kept func(position int) bool) func(position int) bool {
	if kept == nil {
		return nil
	}
	return func(position int) bool {
		return kept(position) || g.read[position].Withheld && g.read[position].Key != ""
	}
}

// storedLack is what the report the server holds of a session has that the
// records read now lack, and which report that is.
type storedLack struct {
	lacking  domain.RecordsLacking
	revision int64
	hash     domain.ContentHash
	// fingerprint names the records compared, in an automatic run.
	fingerprint string
	// newer says that another run of this computer logged the session after
	// this run read its records (WithSessionLocks): what the server's report
	// holds that this run lacks is most likely what that run read since.
	newer bool
}

// guardListingAfter is how many sessions a run compares with the server's
// report of each by reading that report, before it reads one listing of the
// caller's reports instead. A report is a few kilobytes; the listing names
// every session of the repository the caller may read, other members' too,
// and costs about as much as a hundred reports, so it pays off only for a
// run that compares many sessions, as a push of every session.
const guardListingAfter = 8

// serverReports is what one run knows of the reports the server holds of
// the caller's sessions: the reports it read, each read once, and, from the
// session after the first guardListingAfter it compares, one listing of the
// caller's reports with the server's hash of each instead of reading each.
type serverReports struct {
	remote   outbound.AnchoredStoredRemote
	repoID   string
	compared int
	read     bool
	hashes   map[domain.SessionUploadKey]domain.ContentHash
	// stale names the sessions another run sent after this run read the
	// records (forget): the listing says nothing of them.
	stale map[domain.SessionUploadKey]bool
	// bodies holds the reports read in the run; found is false for a
	// session the server holds no report of.
	bodies map[domain.SessionUploadKey]storedReport
}

// storedReport is one report the server answered in the run.
type storedReport struct {
	stored domain.AnchoredSessionStored
	found  bool
}

// answered gives a report the run has read already: ok is false when it
// has not.
func (r *serverReports) answered(key domain.SessionUploadKey) (stored domain.AnchoredSessionStored, found, ok bool) {
	report, ok := r.bodies[key]
	return report.stored, report.found, ok
}

// get reads the report the server holds of a session, once in a run. found
// is false when the server holds none (404); any other answer is an error,
// and is not kept.
func (r *serverReports) get(ctx context.Context, key domain.SessionUploadKey) (domain.AnchoredSessionStored, bool, error) {
	if stored, found, ok := r.answered(key); ok {
		return stored, found, nil
	}
	stored, err := r.remote.GetStoredAnchoredSession(ctx, r.repoID, key.Provider, key.SessionID)
	var status statusCodeError
	switch {
	case errors.As(err, &status) && status.StatusCode() == 404:
		stored = domain.AnchoredSessionStored{}
	case err != nil:
		return domain.AnchoredSessionStored{}, false, err
	}
	if r.bodies == nil {
		r.bodies = map[domain.SessionUploadKey]storedReport{}
	}
	r.bodies[key] = storedReport{stored: stored, found: err == nil}
	return stored, err == nil, nil
}

// forget drops what the run read of the report the server holds of a
// session: another run sent the session since (WithSessionLocks). The report
// is read again when it is next asked for.
func (r *serverReports) forget(key domain.SessionUploadKey) {
	delete(r.bodies, key)
	if r.stale == nil {
		r.stale = map[domain.SessionUploadKey]bool{}
	}
	r.stale[key] = true
}

// hash counts one more session compared and answers the server's hash of
// its report from the listing. ok is false while the run has no listing: it
// has compared too few sessions for one, or the listing could not be read,
// and each report is then read itself. listed is false when the listing
// names no report of the session: the server holds none.
func (r *serverReports) hash(ctx context.Context, key domain.SessionUploadKey) (hash domain.ContentHash, listed, ok bool) {
	r.compared++
	if !r.read && r.compared > guardListingAfter {
		r.read = true
		if sessions, err := r.remote.ListAnchoredSessions(ctx, r.repoID); err == nil {
			r.hashes = make(map[domain.SessionUploadKey]domain.ContentHash, len(sessions))
			for _, session := range sessions {
				if !session.Shared {
					r.hashes[domain.SessionUploadKey{Provider: session.Provider, SessionID: session.SessionID}] = session.BodyHash
				}
			}
		}
	}
	if r.hashes == nil || r.stale[key] {
		return "", false, false
	}
	hash, listed = r.hashes[key]
	return hash, listed, true
}

// withoutRemovedOwners builds the report again with the records of the
// sessions removed from the server withheld (SegmentInputs.Withheld): every
// record a removed session owns, and every record the last report this
// computer sent of it holds as far as it can be told, in its own files and
// in another session's, whoever started first; every record its files hold
// when that report is not known here. Such a record goes into no report and
// no conversation, so that removing a session never brings what it held back
// under another, as a fork's or a resumed session's file holds the earlier
// conversation. The one exception is a session whose report on the server
// holds the record already, as the history of the session a fork took over
// before the fork was removed: the record is then that session's
// (SegmentInputs.Reclaimed), so that its report keeps it on the server
// rather than dropping it.
//
// The removed sessions are asked for only when trigger names a session; it
// answers considered false when it names none, or when the list could not
// be read (err), and the report is then built as if no session were
// removed: the run asks again before it compares any session it may send.
// The report of each session that holds withheld records is read once
// (reports keeps it for the guard), for wanted sessions and, in an automatic
// run, for others; an automatic run does not read it when sentAs says the
// run that last sent the session left the server a report built with every
// withheld record it holds or with none of them. A report that names no
// conversation takes nothing. Within one that does, the ends of its ranges
// are records it holds, and a range whose two ends are read holds what lies
// between them when it counts as many records as StoredRecordsWithin counts
// there: when the report is the one this computer last sent and the server
// holds it, every record read but those its log line names as left out
// (SessionUploadRecord.LeftOutOf), and every record read otherwise. A record
// that log line names is never taken from it. A report that cannot be read
// takes nothing: the guard reads it again before the session is sent, and
// stops there, or holds the session back.
func (s *SegmentUploadService) withoutRemovedOwners(ctx context.Context, cwd string, inputs domain.SegmentInputs, report domain.SegmentReport, records []domain.SessionRecordRanges, wanted, trigger func(index int) bool,
	listRemoved func(context.Context) (map[string]domain.AnchoredSessionRemoval, error), reports *serverReports, sentAs func(held domain.SessionRecordRanges) bool) (domain.SegmentReport, []domain.SessionRecordRanges, removedRecords, bool, error) {
	if s.storedRemote == nil {
		return report, records, removedRecords{}, true, nil
	}
	triggered := false
	for index := range records {
		if trigger(index) {
			triggered = true
			break
		}
	}
	if !triggered {
		return report, records, removedRecords{}, false, nil
	}
	removed, err := listRemoved(ctx)
	if err != nil {
		return report, records, removedRecords{}, false, err
	}
	if len(removed) == 0 {
		return report, records, removedRecords{}, true, nil
	}
	gone := func(session domain.SessionRecordRanges) bool {
		_, isGone := removed[domain.CollectorSessionKey(session.Provider, session.ID)]
		return isGone
	}
	// The owner of each record, as if no session were removed.
	owners := recordOwners(records)
	withheld := map[domain.ProviderKind]map[string]string{}
	// counted names the records of a session that a report of it is built
	// from: its own, the copies of records whose owner was removed, and the
	// withheld records it may have taken back, but not the copies of a kept
	// session's records.
	counted := func(session domain.SessionRecordRanges) func(position int) bool {
		return func(position int) bool {
			record := session.Read[position]
			if !record.Copy {
				return true
			}
			if _, isWithheld := withheld[session.Provider][record.ID]; isWithheld {
				return true
			}
			owner, ok := owners[recordOwnerKey{session.Provider, record.CopyKey()}]
			return ok && gone(records[owner])
		}
	}
	withhold := func(provider domain.ProviderKind, id, session string) {
		if id == "" {
			return
		}
		if withheld[provider] == nil {
			withheld[provider] = map[string]string{}
		}
		if _, known := withheld[provider][id]; !known {
			withheld[provider][id] = session
		}
	}
	// The last report this computer sent of each removed session, as kept
	// under .cxt/sessions.
	keys := make([]string, 0, len(removed))
	for key := range removed {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	copies := map[string]domain.SessionUploadRecord{}
	if s.uploadRecords != nil {
		for _, key := range keys {
			removal := removed[key]
			if kept, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, domain.SessionUploadKey{Provider: removal.Provider, SessionID: removal.SessionID}, false); err == nil && kept.Report != nil {
				copies[key] = kept
			}
		}
	}
	// What a removed session's files hold: every record it owns, and the
	// records within the ranges of the report it last sent. Of the copies of
	// earlier sessions' records its files hold, that report names those it
	// held; the others stay their sessions', so that removing a session that
	// resumed or forked another takes nothing of the other's own. Only when
	// this computer does not know that report is every record of its files
	// withheld: no copy is kept here, or the copy is not the report the server
	// held when this computer last learned what it held, as when another
	// computer or clone sent the session since.
	for _, session := range records {
		if !gone(session) {
			continue
		}
		var within []bool
		if kept, has := copies[domain.CollectorSessionKey(session.Provider, session.ID)]; has && kept.LastKnownReport() {
			within = domain.StoredRangePositions(*kept.Report, session.Read)
		}
		for position, record := range session.Read {
			if within == nil || !record.Copy || within[position] {
				withhold(session.Provider, record.ID, session.ID)
			}
		}
	}
	// What the last report this computer sent of a removed session names in
	// another session's files, as after the removed session's file was begun
	// anew or deleted. The time of each record read places the records of a
	// copy of part of one of its ranges.
	times := map[recordOwnerKey]int64{}
	for _, recorded := range inputs.Sessions {
		for _, item := range recorded.Items {
			if item.ID != "" {
				times[recordOwnerKey{recorded.Provider, item.ID}] = item.AtMs
			}
		}
	}
	files := map[string]map[string]bool{}
	for _, session := range records {
		if gone(session) {
			key := domain.CollectorSessionKey(session.Provider, session.ID)
			files[key] = make(map[string]bool, len(session.Read))
			for _, record := range session.Read {
				files[key][record.ID] = true
			}
		}
	}
	// passedOver marks what the report last sent of a session left out though
	// the session went on after it.
	passed := map[string][]bool{}
	passedOver := func(session domain.SessionRecordRanges) []bool {
		key := domain.CollectorSessionKey(session.Provider, session.ID)
		if marks, known := passed[key]; known {
			return marks
		}
		marks := make([]bool, len(session.Read))
		if kept, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, domain.SessionUploadKey{Provider: session.Provider, SessionID: session.ID}, false); err == nil && kept.LastKnownReport() {
			line, _, _ := kept.TakenLine()
			marks = domain.PassedOver(*kept.Report, session.Read, line.LeftOut)
		}
		passed[key] = marks
		return marks
	}
	for _, key := range keys {
		kept, has := copies[key]
		if !has {
			continue
		}
		removal := removed[key]
		leftOut := 0
		if line, _, ok := kept.TakenLine(); ok {
			leftOut = len(line.LeftOut)
		}
		// The times of the conversation that report named, read once a
		// session holds a record within one of its ranges that it names by
		// nothing else: a copy keeps the time of its record, and only a copy
		// has the time of one of that conversation's events.
		var events map[int64]bool
		asked := false
		timed := func(ms int64) bool {
			if !asked {
				asked = true
				events = s.conversationTimes(ctx, cwd, domain.SessionUploadKey{Provider: removal.Provider, SessionID: removal.SessionID})
			}
			return events == nil || events[ms]
		}
		for _, session := range records {
			if session.Provider != removal.Provider || gone(session) {
				continue
			}
			at := func(position int) (int64, bool) {
				if record := session.Read[position]; record.Key != "" {
					return record.AtMs, true
				}
				ms, ok := times[recordOwnerKey{session.Provider, session.Read[position].ID}]
				return ms, ok
			}
			still := func(id string) bool { return files[key][id] }
			// A fork that Codex made of an old file gave what it copied a time
			// of its own, also the turns that are named. While the removed
			// session's file was there they were known for its records, and the
			// report last sent of the fork passed over them: they stay off once
			// that file is gone.
			passed := func(position int) bool { return passedOver(session)[position] }
			for id := range domain.StoredRecordsNamed(*kept.Report, session.Read, counted(session), at, still, timed, leftOut, passed) {
				withhold(session.Provider, id, removal.SessionID)
			}
		}
	}
	// What each session that is not removed holds of the withheld records,
	// by its key: of the sessions the run reads again, and, in an automatic
	// run, of every session, since one it does not read again is sent again
	// when its report changes.
	held := map[string][]string{}
	sessions := map[string]int{}
	holds := false
	for index, session := range records {
		if gone(session) {
			continue
		}
		key := domain.CollectorSessionKey(session.Provider, session.ID)
		for _, record := range session.Read {
			if _, isWithheld := withheld[session.Provider][record.ID]; !isWithheld {
				continue
			}
			holds = true
			if wanted(index) || sentAs != nil {
				held[key] = append(held[key], record.ID)
				sessions[key] = index
			}
		}
	}
	if !holds {
		// No session that may be sent holds any of them: the reports are
		// as they were.
		return report, records, removedRecords{withheld: withheld}, true, nil
	}
	build := func(take map[string][]string) (domain.SegmentReport, []domain.SessionRecordRanges) {
		inputs.Withheld = withheld
		inputs.Reclaimed = make(map[string]map[string]bool, len(take))
		for key, ids := range take {
			inputs.Reclaimed[key] = make(map[string]bool, len(ids))
			for _, id := range ids {
				inputs.Reclaimed[key][id] = true
			}
		}
		return domain.BuildSegmentReportWithRecords(inputs)
	}
	take := map[string][]string{}
	if sentAs != nil && len(held) > 0 {
		_, whole := build(held)
		_, none := build(nil)
		for index, session := range whole {
			key := domain.CollectorSessionKey(session.Provider, session.ID)
			ids, holder := held[key]
			if !holder {
				continue
			}
			switch {
			case sentAs(session):
				// What it owns so, and nothing that went to another that
				// holds it too.
				owned := map[string]bool{}
				for _, ranges := range session.Ranges {
					for _, id := range ranges {
						owned[id] = true
					}
				}
				take[key] = []string{}
				for _, id := range ids {
					if owned[id] {
						take[key] = append(take[key], id)
					}
				}
			case sentAs(none[index]):
				// The report sent last held none of them.
				take[key] = []string{}
			}
		}
	}
	holders := make([]string, 0, len(held))
	for key := range held {
		holders = append(holders, key)
	}
	sort.Strings(holders)
	fromServer := map[string]map[string]bool{}
	for _, key := range holders {
		if _, settled := take[key]; settled {
			continue
		}
		session := records[sessions[key]]
		sessionKey := domain.SessionUploadKey{Provider: session.Provider, SessionID: session.ID}
		stored, found, err := reports.get(ctx, sessionKey)
		if err != nil || !found || !stored.Body.NamesConversation() {
			// A report without its conversation holds none of the records
			// its ranges name on the server: what it names is not taken.
			continue
		}
		// Of a report this computer built, which the server still holds,
		// its log line names what it left out between the ends of its
		// ranges: every other record read between them was one of its own,
		// and a range whose count those fit holds them. Of any other report,
		// only a range whose count every record read between its ends fits
		// is taken as held, since nothing tells which of them it counted.
		var fit func(position int) bool
		leftOut := map[string]bool{}
		if s.uploadRecords != nil {
			if kept, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, sessionKey, false); err == nil {
				if ids, built := kept.LeftOutOf(stored.BodyHash); built {
					for _, id := range ids {
						leftOut[id] = true
					}
					read := session.Read
					fit = func(position int) bool { return !leftOut[read[position].ID] }
				}
			}
		}
		within := domain.StoredRecordsNamed(stored.Body, session.Read, fit, nil, nil, nil, 0, nil)
		for _, id := range held[key] {
			if within[id] && !leftOut[id] {
				take[key] = append(take[key], id)
				if fromServer[key] == nil {
					fromServer[key] = map[string]bool{}
				}
				fromServer[key][id] = true
			}
		}
	}
	report, records = build(take)
	return report, records, removedRecords{withheld: withheld, fromServer: fromServer}, true, nil
}

// conversationTimes gives the time of every event of the conversation kept
// under .cxt/sessions with the last report of a session sent from this
// computer, to the millisecond; nil when no conversation is kept with it, or
// its events give no time.
func (s *SegmentUploadService) conversationTimes(ctx context.Context, cwd string, key domain.SessionUploadKey) map[int64]bool {
	record, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, key, true)
	if err != nil || !record.ConversationKept {
		return nil
	}
	times := map[int64]bool{}
	for _, part := range record.Parts {
		for _, event := range part.Document.Events {
			if at, err := time.Parse(time.RFC3339Nano, event.Ts); err == nil {
				times[at.UnixMilli()] = true
			}
		}
	}
	if len(times) == 0 {
		return nil
	}
	return times
}

// lackOnServer compares the report the server holds of a session with the
// records this run read of it. It answers nothing lacking when the guard is
// not set up, when the server holds no report of the session, or when every
// record of that report is still read here and kept on the server.
//
// The server's own report is read and decides, but for three cases that
// settle it without reading it:
//
//   - An automatic run whose records read are those the run that last held
//     the session back read (heldBack) holds it back again as that run's
//     log line says. Nothing is sent, so nothing can be lost by it.
//   - Once the run has a listing of the caller's reports (see
//     serverReports), a session it does not name has no report there.
//   - With that listing, the copy under .cxt/sessions settles it when the
//     log says it is the report the server last took from here, the copy
//     lacks nothing of what the run read, and the listing gives it the hash
//     the server answered for that report then: the server holds the copy.
//
// The report is read in every other case: when there is no such copy (a
// fresh clone, a deleted .cxt, a copy that could not be written), when the
// server holds another report by now (uploaded from another computer or
// clone, or changed on the server), and when the copy itself names records
// this run lacks, since the server may hold none by now, as after a removal
// that was taken back. A server that answers anything but the report or
// 404, or cannot be reached, is an error: the run stops before anything more
// is sent, and the next run compares again.
func (s *SegmentUploadService) lackOnServer(ctx context.Context, cwd, repoID string, upload domain.AnchoredSessionUpload, held recordGuard, heldBack string, reports *serverReports) (storedLack, error) {
	if s.storedRemote == nil {
		return storedLack{}, nil
	}
	key := domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}
	if lack, again := s.heldBackAgain(ctx, cwd, upload, held, heldBack); again {
		return lack, nil
	}
	var record *domain.SessionUploadRecord
	if s.uploadRecords != nil {
		if kept, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, key, false); err == nil {
			record = &kept
		}
	}
	// read is held.read, but for the withheld records the report this
	// computer last sent leaves out, while the server holds that report.
	read := func(hash domain.ContentHash) []domain.SessionRecordRead {
		if record != nil {
			if ids, built := record.LeftOutOf(hash); built {
				return domain.LeftOut(held.read, ids)
			}
		}
		return held.read
	}
	stored, found, answered := reports.answered(key)
	if !answered {
		hash, listed, ok := reports.hash(ctx, key)
		if ok && !listed {
			// The listing names no report of the session: nothing is replaced.
			return storedLack{}, nil
		}
		if ok && record != nil {
			if taken, isCopy := record.TakenCopy(); isCopy && taken != "" && taken == hash && domain.StoredRecordsLacking(*record.Report, read(hash), held.strictly()).Records == 0 {
				return storedLack{}, nil
			}
		}
		var err error
		stored, found, err = reports.get(ctx, key)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return storedLack{}, ctxErr
		}
		if err != nil {
			return storedLack{}, fmt.Errorf("the report the server holds of %s %s could not be read to compare it with this computer's records: %w", upload.Provider, upload.SessionID, err)
		}
	}
	if !found {
		// The server holds no report of the session: nothing is replaced.
		return storedLack{}, nil
	}
	if held.read = read(stored.BodyHash); record == nil || !record.HoldsReport(stored.BodyHash) {
		held.read = domain.LeftOutByCount(stored.Body, held.read, held.shared)
	}
	if !stored.Body.NamesConversation() {
		// The server holds no text of the session, only the names of its
		// records, and other converted threads have the names of the withheld
		// ones with a Key too: the report goes on without them.
		held.kept, held.strict = held.orConverted(held.kept), held.orConverted(held.strict)
	}
	lacking := domain.StoredRecordsLacking(stored.Body, held.read, held.kept)
	if len(held.unconfirmed) > 0 && domain.StoredRecordsLacking(stored.Body, held.read, held.strict).Records > lacking.Records {
		// Copies of a session the run did not ask about decide it: the
		// server is asked whether it still holds that session's report, and
		// the copies of one it does not hold are not kept.
		withdrawn := false
		for _, owner := range held.unconfirmed {
			if name, ok := held.confirm(owner); !ok {
				held.owners.Unstored = append(held.owners.Unstored, name)
				withdrawn = true
			}
		}
		if withdrawn {
			lacking = domain.StoredRecordsLacking(stored.Body, held.read, held.kept)
			if held.fingerprint != "" {
				held.fingerprint = domain.RecordsReadFingerprint(held.read, held.kept)
			}
		}
	}
	lacking = domain.ExplainRecordsLacking(stored.Body, lacking, held.read, held.owners, held.aside)
	return storedLack{lacking: lacking, revision: stored.Revision, hash: stored.BodyHash, fingerprint: held.fingerprint}, nil
}

// heldBackAgain holds a session back again without reading the server's
// report, in an automatic run that reads the very records the run that last
// held the session back read (heldBack): it answers what that run's log line
// says. Nothing such a run could send is new, so nothing is lost by it.
func (s *SegmentUploadService) heldBackAgain(ctx context.Context, cwd string, upload domain.AnchoredSessionUpload, held recordGuard, heldBack string) (storedLack, bool) {
	if heldBack == "" || heldBack != held.fingerprint || s.uploadRecords == nil {
		return storedLack{}, false
	}
	record, err := s.uploadRecords.ReadSessionUpload(ctx, cwd, domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}, false)
	if err != nil {
		return storedLack{}, false
	}
	entry, ok := domain.LastHeldBack(record.Log)
	if !ok || entry.Lacking.Records == 0 {
		return storedLack{}, false
	}
	return storedLack{lacking: entry.Lacking, revision: entry.Revision, hash: entry.ServerHash, fingerprint: held.fingerprint}, true
}
