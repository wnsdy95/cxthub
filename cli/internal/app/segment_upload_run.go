package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// uploadRun is one run of push: what it read, what it plans to send, and what
// it learned of the server so far.
type uploadRun struct {
	service *SegmentUploadService
	cwd     string
	repoID  string
	// auto is the collector's state in an automatic run, nil when a person
	// pushes. only names the sessions the person asked for, nil for all;
	// dropMissing says that their reports may lose records the server holds.
	auto        *collectorRun
	only        map[string]bool
	dropMissing bool
	locks       *runLocks
	inputs      domain.SegmentInputs
	// read and readRecords are the reports as the records were read; report
	// and records are what is sent, once the records of removed sessions
	// were looked for (ownedWithoutRemoved).
	read, report         domain.SegmentReport
	readRecords, records []domain.SessionRecordRanges
	removedHeld          removedRecords
	// considered says that the records of removed sessions were looked for
	// before the reports were built: the run asked which sessions are
	// removed. It did unless every session it reads again was held back, or
	// the list could not be read.
	considered bool
	// removed are the sessions removed from the server, nil until listed.
	// They are not sent. The server would refuse their report; asking first
	// keeps their conversation from being uploaded before that refusal. The
	// server is asked once, and only when the run is about to send
	// something, or to build the report of a session that holds copies of
	// another's records.
	removed map[string]domain.AnchoredSessionRemoval
	reports *serverReports
	// sentAs says that the server was left a report built from exactly these
	// records; nil unless the run is automatic.
	sentAs func(held domain.SessionRecordRanges) bool
	// folders names the folder each session started in: the tool's own
	// memory is read for it.
	folders     map[string]string
	maskSubject func(string) string
	maskTitle   func(string) string
	// plan holds one upload per session of report, in the same order.
	plan domain.AnchoredUploadPlan
	// order is the order they are sent in, by their place in plan. It is
	// made once: the sessions keep their places when the reports are built
	// again.
	order []int
	// owners names the session of the report each record belongs to. It is
	// built only for a session whose files hold copies of other sessions'
	// records (ownerOf).
	owners map[recordOwnerKey]int
	// converted counts the sessions that have a converted record of each name.
	// It is built only when the guard asks for one (sharedName).
	converted map[recordOwnerKey]int
	// aside is what the files set aside of a session hold, by session.
	aside map[string]*domain.RecordedAside
	// usage goes up after each report, and never stops the run.
	usage *usageRun
	// refusedForGood names the sessions whose report the server refused in
	// this run for a reason another upload meets again: all but a report
	// naming a part the server no longer holds, which the next run uploads
	// again, and one refused on the way.
	refusedForGood map[string]bool
	// again names the sessions the server asked for once more
	// (AnchoredSessionReceipt.SendAgain): they go up after the one it said so
	// of, also in a run that is not for them.
	again map[string]bool
	// taken names the sessions the run has come to.
	taken map[string]bool
	// withoutOrigin is set once the server refused where reports were worked,
	// in this run or, for an automatic run, less than a day ago.
	withoutOrigin bool
	// withoutTitle is set, in the same way, once it refused a session's title.
	withoutTitle bool
	// withoutSaid is set, in the same way, once it refused the marks of what
	// was said when.
	withoutSaid bool
	// fieldsWait names the sessions whose title and marks a later run sends. It
	// is made once, by the first session that asks (fieldsLeft).
	fieldsWait map[string]bool
	// skipped names the sessions an automatic run took as unchanged without
	// asking the server, as their report is the one it last sent. The server
	// may hold another report of such a session by now: one sent from
	// another computer or by a person's push, or none after a removal taken
	// back. confirmed says, once asked, whether it still holds the one sent.
	skipped   map[string]bool
	confirmed map[int]bool
	result    domain.SegmentPushResult
}

// uploadStep says how a run goes on after a step of one session. An error
// stops the run.
type uploadStep int

const (
	goOn uploadStep = iota
	// nextSession: the session is done, and said in the result.
	nextSession
	// takeAgain: the reports were built again, and the session is taken up
	// from its start with the new one.
	takeAgain
)

// sessionUpload is the upload of one session of a run.
type sessionUpload struct {
	index  int
	id     domain.SessionUploadKey
	key    string // CollectorSessionKey of id
	held   heldSession
	upload domain.AnchoredSessionUpload
	// session is what the run's result says of it.
	session domain.SegmentPushSession
	// remembered is what the collector keeps of it; heldBack names the
	// records it was held back with by the last run.
	remembered domain.CollectorSessionState
	heldBack   string
}

func (r *uploadRun) sessionUpload(index int) *sessionUpload {
	upload := r.plan.Uploads[index]
	return &sessionUpload{
		index: index, id: domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID}, key: domain.CollectorSessionKey(upload.Provider, upload.SessionID),
		upload: upload, session: domain.SegmentPushSession{Provider: upload.Provider, ID: upload.SessionID},
	}
}

// uploadSession takes one session through the steps of its upload. It alone
// acts on what a step answers. The session's lock is held until it returns.
func (r *uploadRun) uploadSession(ctx context.Context, u *sessionUpload) (uploadStep, error) {
	if err := ctx.Err(); err != nil {
		return goOn, err
	}
	r.taken[u.key] = true
	if next := r.choose(u); next != goOn {
		return next, nil
	}
	next, err := r.lock(ctx, u)
	defer u.held.unlock()
	if err != nil {
		return goOn, r.stopped(err)
	}
	if next != goOn {
		return next, nil
	}
	r.recall(u)
	attached, reused := r.sentConversation(u)
	if sent, left := r.fieldsLeft(u); left {
		attached, reused = sent, true
	}
	known := reused && r.serverHolds(u)
	if !known && !r.spawnPlaced(ctx, u) {
		// It names the point it was last sent with, and the server is asked
		// for the one it holds only when the report is sent.
		u.upload.Body.Spawn = r.spawnSent(ctx, u)
		if known = reused && r.serverHolds(u); !known {
			u.upload.Body.Spawn = r.spawnHeld(ctx, u)
		}
	}
	if !known {
		// The conversation or the report is about to be sent.
		if next, err := r.admit(ctx, u); err != nil {
			return goOn, r.stopped(err)
		} else if next != goOn {
			return next, nil
		}
	}
	if !reused {
		if attached, err = r.sendConversation(ctx, u); err != nil {
			return goOn, r.stopped(err)
		}
		known = r.serverHolds(u)
	}
	u.session.Content, u.session.ContentReason = attached.state, attached.reason
	if attached.state == domain.SegmentContentNotUploaded {
		r.result.ContentNotUploaded++
	}
	var receipt domain.AnchoredSessionReceipt
	if !known {
		receipt, err = r.sendReport(ctx, u)
	}
	refusal, err := r.settle(u, known, receipt, err)
	if err != nil {
		return goOn, r.stopped(err)
	}
	r.askedAgain(u.id.Provider, receipt.SendAgain)
	if !known && u.session.State == domain.SegmentPushUnchanged {
		r.answerMissed(u)
	}
	if err := r.sendExtras(ctx, u, attached, known, receipt); err != nil {
		return goOn, err
	}
	r.remember(u)
	r.keep(ctx, u, attached, receipt, refusal)
	onServer := u.session.State == domain.SegmentPushStored || u.session.State == domain.SegmentPushUnchanged
	r.result.RestShown = r.result.RestShown || receipt.RestShown
	// What teammates may read already is not said to wait for them.
	mayBeShown := receipt.RestShown && len(u.upload.Body.Said) > 0
	if r.auto == nil && onServer && !mayBeShown && u.upload.Body.HeldAfterLastCommit(r.service.timeNow()) {
		r.result.AfterLastCommit++
		r.result.CommitToNote = r.result.CommitToNote || len(u.upload.Body.Segments) > 0
	}
	r.result.Sessions = append(r.result.Sessions, u.session)
	return nextSession, nil
}

// isFor reports whether the run sends a session: it is for all of them, or
// for this one, or the server asked for it once more.
func (r *uploadRun) isFor(key string) bool {
	return r.only == nil || r.only[key] || r.again[key]
}

// askedAgain takes up the sessions the server asked for once more. This run
// sends them when it comes to them, as a sub-session goes up after its parent
// (domain.UploadOrder). The collector forgets that it sent them, so a run that
// ends before, or one that took them up already, leaves them to the next one.
func (r *uploadRun) askedAgain(provider domain.ProviderKind, ids []string) {
	for _, id := range ids {
		key := domain.CollectorSessionKey(provider, id)
		r.again[key] = true
		if r.auto == nil {
			continue
		}
		if remembered, ok := r.auto.state.Sessions[key]; ok {
			remembered.Sent, remembered.BodyHash = "", ""
			r.auto.state.Sessions[key] = remembered
		}
	}
	if r.only != nil && len(ids) > 0 {
		// They were not looked at when the reports were built.
		r.considered = false
	}
}

// answerMissed is for a report the collector did not know was on the server.
// The run that sent it, or a person's push, did not get the answer, or ended
// before it sent what the answer asked for, and the server names a session
// only with a report it did not hold: the sub-sessions that name a point in
// this one are sent once more, as if it had asked for them.
func (r *uploadRun) answerMissed(u *sessionUpload) {
	if r.auto == nil {
		return
	}
	var spawned []string
	for _, upload := range r.plan.Uploads {
		if upload.Provider == u.id.Provider && upload.Body.Parent == u.id.SessionID && upload.Body.Spawn != nil && !r.taken[domain.CollectorSessionKey(upload.Provider, upload.SessionID)] {
			spawned = append(spawned, upload.SessionID)
		}
	}
	r.askedAgain(u.id.Provider, spawned)
}

// choose passes over a session the run is not for, and one that the server
// cannot name.
func (r *uploadRun) choose(u *sessionUpload) uploadStep {
	if !r.isFor(u.key) {
		return nextSession
	}
	if r.auto != nil && !domain.InAutomaticScope(r.report.Sessions[u.index], r.auto.enabledAt) {
		r.result.BeforeAutomatic++
		return nextSession
	}
	if !domain.ValidAnchoredSessionID(u.id.SessionID) {
		u.session.State, u.session.Reason = domain.SegmentPushRefused, "the tool's session identifier cannot be used as a key on the server"
		r.result.Refused++
		r.refusedForGood[u.key] = true
		r.result.Sessions = append(r.result.Sessions, u.session)
		return nextSession
	}
	return goOn
}

// lock takes the session for this run. Nothing of it is compared, sent or
// kept while another run of this computer is on it. One that sent it after
// this run read the records makes all this run learned of it before stale:
// the server is asked again.
func (r *uploadRun) lock(ctx context.Context, u *sessionUpload) (uploadStep, error) {
	var err error
	if u.held, err = r.service.lockSession(ctx, r.locks, u.id, r.auto == nil); err != nil {
		return goOn, err
	}
	if u.held.waited {
		u.session.State, u.session.Reason = domain.SegmentPushKept, lockWaitReason()
		r.result.Kept++
		r.result.Busy++
		r.result.Sessions = append(r.result.Sessions, u.session)
		return nextSession, nil
	}
	if u.held.newer {
		// Reached by no test: here the run has not read the server's
		// report of the session it is about to compare.
		r.reports.forget(u.id)
	}
	return goOn, nil
}

// recall takes up what the collector remembers of the session.
func (r *uploadRun) recall(u *sessionUpload) {
	if r.auto != nil {
		u.remembered = r.auto.state.Sessions[u.key]
	}
	// A server that refused where reports were worked, a session's title or
	// the marks of what was said when is sent them without it, and they are
	// remembered so, until it is asked again.
	if r.withoutOrigin {
		u.upload.Body = u.upload.Body.WithoutOrigin()
	}
	if r.withoutTitle {
		u.upload.Body = u.upload.Body.WithoutTitle()
	}
	if r.withoutSaid {
		u.upload.Body = u.upload.Body.WithoutSaid()
	}
	// Whether the last run held the session back is for the guard only:
	// a run that does not hold it back forgets it. After another run sent
	// the session it says nothing.
	if !u.held.newer {
		u.heldBack = u.remembered.HeldBack
	}
	u.remembered.HeldBack = ""
}

// contentKey names, in an automatic run, the records of the session and the
// epoch their conversation is built in.
func (r *uploadRun) contentKey(u *sessionUpload) string {
	if r.auto == nil {
		return ""
	}
	return domain.SessionContentKey(r.records[u.index], r.auto.epoch)
}

// sentConversation takes the conversation the last run sent as it is, while
// its records and the epoch are the same. It says whether there is nothing to
// read. A commit made after the conversation was sent changes neither, but the
// segment that ends at it now is owed its summary, which is written from the
// conversation: it is read again. So it is for a mark of what was said when
// that the last run did not place.
func (r *uploadRun) sentConversation(u *sessionUpload) (attachedContent, bool) {
	if r.service.contentRemote == nil {
		return attachedContent{}, true
	}
	if r.auto != nil && u.remembered.ContentKey == r.contentKey(u) && !u.held.newer {
		switch {
		case u.remembered.Content == nil:
			return attachedContent{state: domain.SegmentContentNone}, true
		case u.upload.Body.AttachContent(u.remembered.Content.Parts, u.remembered.FirstEvent, u.remembered.Events, u.remembered.Said):
			settled := slices.Concat(u.remembered.Summarized, u.remembered.SummaryNotTaken)
			owed := r.service.writesSummaries() && domain.AnchoredSummaryOwed(u.upload.Body, settled, u.remembered.SummarizedFrom)
			return attachedContent{state: domain.SegmentContentStored}, !owed
		}
	}
	return attachedContent{}, false
}

// sendConversation reads the conversation back and sends what the server does
// not hold of it.
func (r *uploadRun) sendConversation(ctx context.Context, u *sessionUpload) (attachedContent, error) {
	// The parts sealed in an earlier run hold while the epoch is
	// the same: the masking and the document identity.
	var sealed []domain.SessionPartState
	if r.auto != nil && u.remembered.PartsEpoch == r.auto.epoch {
		sealed = u.remembered.Parts
	}
	attached, err := r.service.attachContent(ctx, r.repoID, r.inputs.Git.Root, r.records[u.index], &u.upload.Body, r.plan.Uploads[u.index].Body.Said, sealed)
	if err != nil {
		return attached, err
	}
	u.remembered.ContentKey, u.remembered.Content, u.remembered.FirstEvent, u.remembered.Events, u.remembered.Said = "", nil, nil, nil, nil
	switch attached.state {
	case domain.SegmentContentStored:
		u.remembered.ContentKey, u.remembered.Content, u.remembered.FirstEvent, u.remembered.Events = r.contentKey(u), u.upload.Body.Content, attached.first, attached.count
		u.remembered.Said = attached.said
		u.remembered.PartsEpoch, u.remembered.Parts = "", attached.sealed
		if r.auto != nil {
			u.remembered.PartsEpoch = r.auto.epoch
		}
	case domain.SegmentContentNone:
		u.remembered.ContentKey = r.contentKey(u)
	}
	if attached.whole != nil && r.service.writesSummaries() && domain.AnchoredSummaryOwed(u.upload.Body, u.remembered.Summarized, u.remembered.SummarizedFrom) {
		// Until its summaries are settled the conversation is one the
		// next run reads again, however this one ends: they are
		// written only by a run that reads it.
		attached.owedKey, u.remembered.ContentKey = u.remembered.ContentKey, ""
	}
	return attached, nil
}

// sentName is what an automatic run remembers of the report it sent.
func (r *uploadRun) sentName(u *sessionUpload) string {
	if r.auto == nil {
		return ""
	}
	return domain.Fingerprint(u.upload.Body)
}

// serverHolds reports whether the report is, as far as an automatic run
// remembers, the one the server stored last. The memory of what was sent says
// nothing once another run sent the session: the server may hold that run's
// report by now.
func (r *uploadRun) serverHolds(u *sessionUpload) bool {
	if r.auto == nil || u.held.newer {
		return false
	}
	if sent := r.sentName(u); sent == "" || u.remembered.Sent != sent {
		return false
	}
	// The usage is pinned to the server's hash of the report, which an
	// earlier cxt did not keep: the report is sent again, unchanged, and the
	// server names it.
	return u.remembered.BodyHash != "" || !r.usage.wants(r.records[u.index])
}

// lateReportsPerRun is how many reports an automatic run sends only for a field
// that later versions brought: the session's title, and the marks of what was
// said when. After a cxt that first makes one is installed, or once the server
// takes it, every session the collector sent before is one of these.
const lateReportsPerRun = 20

// fieldsLeft takes the title or the marks out of the session's report where they
// are left to a later run, and then says so, with the conversation the report
// was sent with. They are left when the report was sent without them, nothing
// else of it changed, and lateReportsPerRun newer sessions are in the same
// place. A session that takes no part in the run, or was held back by the last
// one, is not counted among those, so the others are not kept waiting for it.
func (r *uploadRun) fieldsLeft(u *sessionUpload) (attachedContent, bool) {
	sent, attached, late := r.sentWithout(u)
	if !late {
		return attachedContent{}, false
	}
	if r.fieldsWait == nil {
		r.fieldsWait = map[string]bool{}
		newer := 0
		for index := len(r.plan.Uploads) - 1; index >= 0; index-- {
			other := r.sessionUpload(index)
			if !r.isFor(other.key) || !domain.InAutomaticScope(r.report.Sessions[index], r.auto.enabledAt) {
				continue
			}
			r.recall(other)
			r.sentConversation(other)
			if _, _, late := r.sentWithout(other); !late || other.heldBack != "" {
				continue
			}
			r.fieldsWait[other.key] = newer >= lateReportsPerRun
			newer++
		}
	}
	if r.fieldsWait[u.key] {
		u.upload.Body = sent
		return attached, true
	}
	return attachedContent{}, false
}

// sentWithout is the report the server stored last, and the conversation it was
// sent with, when it is this one but for the title or the marks, which it had
// none of. An earlier cxt did not keep where the marks stand in the
// conversation, so this one can be without it yet.
func (r *uploadRun) sentWithout(u *sessionUpload) (domain.AnchoredSessionBody, attachedContent, bool) {
	body := u.upload.Body
	if r.auto == nil || body.Title == nil && len(body.Said) == 0 || r.serverHolds(u) {
		return body, attachedContent{}, false
	}
	for _, sent := range []domain.AnchoredSessionBody{body.WithoutSaid(), body.WithoutTitle(), body.WithoutTitle().WithoutSaid()} {
		without := *u
		without.upload.Body = sent
		if attached, reused := r.sentConversation(&without); reused && r.serverHolds(&without) {
			return without.upload.Body, attached, true
		}
	}
	return body, attachedContent{}, false
}

// spawnPlaced looks at the spawn point the report of a sub-session names
// before it is sent. The point is a position in the parent's report built in
// this run, and the server reads it in the parent's report it holds. Where
// that is another one, as while the parent is held back, the point can be
// another record's there, and the parent's file, which may have lost the one
// the session was spawned at, can give an earlier one or none: the sub-session
// would open with work of the parent it was not spawned at, or close. The
// report then names the point the server holds, or none, until a run in which
// the parent's report is on the server.
//
// Of a parent the run took up before, that is what became of its report. The
// server is asked for the report of one it did not take up, as when the run is
// for the sub-session alone: the point is named when that report has the
// position in the same place (HoldsPlace) and the server holds no point of the
// sub-session yet. One it holds is as good as what this run can tell without
// the parent, and an automatic run, which knows only what it sent itself, would
// not put a wrong one right. Without a report of the parent there is no place:
// the first one can still differ from the one built here.
func (r *uploadRun) spawnPlaced(ctx context.Context, u *sessionUpload) bool {
	if u.upload.Body.Parent == "" || r.service.storedRemote == nil {
		return true
	}
	parent, spawn := domain.SessionUploadKey{Provider: u.id.Provider, SessionID: u.upload.Body.Parent}, u.upload.Body.Spawn
	for _, done := range r.result.Sessions {
		if done.Provider == parent.Provider && done.ID == parent.SessionID {
			return done.State == domain.SegmentPushStored || done.State == domain.SegmentPushUnchanged
		}
	}
	if spawn == nil {
		return false
	}
	stored, found, err := r.reports.get(ctx, parent)
	if err != nil || !found {
		return false
	}
	for _, upload := range r.plan.Uploads {
		if upload.Provider == parent.Provider && upload.SessionID == parent.SessionID {
			return stored.Body.HoldsPlace(upload.Body, spawn.AtOrdinal) && r.spawnHeld(ctx, u) == nil
		}
	}
	return false
}

// spawnSent is the spawn point the report of the session was last sent with.
func (r *uploadRun) spawnSent(ctx context.Context, u *sessionUpload) *domain.AnchoredSpawn {
	if r.service.uploadRecords == nil {
		return nil
	}
	kept, err := r.service.uploadRecords.ReadSessionUpload(ctx, r.cwd, u.id, false)
	if err != nil || !kept.LastKnownReport() || kept.Report.Parent != u.upload.Body.Parent {
		return nil
	}
	return kept.Report.Spawn
}

// spawnHeld is the spawn point in the report the server holds of the session.
// It need not be the one it was sent with: the server moves it with the
// parent's records, and takes it out once it does not know where they are.
func (r *uploadRun) spawnHeld(ctx context.Context, u *sessionUpload) *domain.AnchoredSpawn {
	stored, found, err := r.reports.get(ctx, u.id)
	if err != nil || !found || stored.Body.Parent != u.upload.Body.Parent {
		return nil
	}
	return stored.Body.Spawn
}

// admit is asked once, before the first thing of the session is sent: its
// conversation, or else its report. It says whether the session may go up, and
// records in the result why not.
func (r *uploadRun) admit(ctx context.Context, u *sessionUpload) (uploadStep, error) {
	if r.paused(ctx, u) || r.heldAgain(ctx, u) {
		return nextSession, nil
	}
	if rebuilt, err := r.consider(ctx); err != nil {
		return goOn, err
	} else if rebuilt {
		return takeAgain, nil
	}
	removal, gone, err := r.removalOf(ctx, u.key)
	if err != nil {
		return goOn, err
	}
	if gone {
		r.notSent(ctx, u.session, u.key, removal)
		return nextSession, nil
	}
	guard, err := r.guarded(ctx, u.index, true)
	if err != nil {
		return goOn, err
	}
	lack, err := r.service.lackOnServer(ctx, r.cwd, r.repoID, u.upload, guard, u.heldBack, r.reports)
	if err != nil {
		return goOn, err
	}
	lack.newer = u.held.newer
	if lack.lacking.Records == 0 {
		return goOn, nil
	}
	if !r.replacing(u) {
		r.notReplaced(ctx, u.session, lack)
		return nextSession, nil
	}
	// The person named the session and asked for it: the report is replaced,
	// and what that drops is said.
	lacking := lack.lacking
	u.session.Lacking = &lacking
	return goOn, nil
}

func (r *uploadRun) replacing(u *sessionUpload) bool {
	return r.dropMissing && r.only != nil && r.only[u.key]
}

// paused holds the session back when the run is automatic and the session's
// log says the server refused its report for a reason another upload meets
// again: uploading its conversation again would only leave documents on the
// server that no report names (domain.PausedByRefusal).
//
// A run a person asked for sends a session all the same when it is for it. One
// that it only takes along, as the server asked for it with its parent, is
// left as it is, and is nothing the run did not do.
func (r *uploadRun) paused(ctx context.Context, u *sessionUpload) bool {
	takenAlong := r.only != nil && !r.only[u.key]
	if r.auto == nil && !takenAlong || r.service.uploadRecords == nil {
		return false
	}
	kept, err := r.service.uploadRecords.ReadSessionUpload(ctx, r.cwd, u.id, false)
	if err != nil {
		return false
	}
	entry, until, ok := domain.PausedByRefusal(kept.Log, r.service.timeNow(), r.service.version)
	if !ok {
		return false
	}
	if takenAlong {
		return true
	}
	u.session.State, u.session.Reason = domain.SegmentPushRefused, domain.PausedReason(u.id, entry, until)
	r.result.Refused++
	r.result.Paused++
	r.refusedForGood[u.key] = entry.Refusal != domain.RefusedOnTheWay
	r.result.Sessions = append(r.result.Sessions, u.session)
	return true
}

// heldAgain holds the session back again, before the server is asked
// anything, when the run is automatic and reads the very records the run that
// last held it back read, as its log line says: nothing it could send is new.
// Which sessions are removed is taken from a list this run already read, if
// any; a removal made since is found by the run that next finds the session
// changed.
func (r *uploadRun) heldAgain(ctx context.Context, u *sessionUpload) bool {
	if u.heldBack == "" || r.replacing(u) {
		return false
	}
	guard, err := r.guarded(ctx, u.index, false)
	if err != nil {
		return false
	}
	lack, again := r.service.heldBackAgain(ctx, r.cwd, u.upload, guard, u.heldBack)
	if again {
		r.notReplaced(ctx, u.session, lack)
	}
	return again
}

// sendReport sends the report of the session. What it answers is settled by
// settle, an error too.
func (r *uploadRun) sendReport(ctx context.Context, u *sessionUpload) (domain.AnchoredSessionReceipt, error) {
	r.service.sending(u.held, u.id)
	receipt, err := r.service.remote.PutAnchoredSession(ctx, r.repoID, u.upload)
	u.remembered.Sent, u.remembered.BodyHash = "", ""
	if err == nil && receipt.LeftOut() {
		// The server took the report only without the spawning
		// call's identifier, where it was worked, the session's title or
		// the marks of what was said when. What it holds is what was sent
		// and is remembered, so a later run offers them again.
		u.upload.Body = receipt.Sent(u.upload.Body)
	}
	switch {
	case err == nil && receipt.WithoutOrigin:
		r.withoutOrigin = true
		if r.auto != nil {
			r.auto.state.OriginRefusedAt = r.service.timeNow().UTC().Format(time.RFC3339Nano)
		}
	case err == nil && u.upload.Body.NamesOrigin() && r.auto != nil:
		r.auto.state.OriginRefusedAt = ""
	}
	switch {
	case err == nil && receipt.WithoutTitle:
		r.withoutTitle = true
		if r.auto != nil {
			r.auto.state.TitleRefusedAt = r.service.timeNow().UTC().Format(time.RFC3339Nano)
		}
	case err == nil && u.upload.Body.Title != nil && r.auto != nil:
		r.auto.state.TitleRefusedAt = ""
	}
	switch {
	case err == nil && receipt.WithoutSaid:
		r.withoutSaid = true
		if r.auto != nil {
			r.auto.state.SaidRefusedAt = r.service.timeNow().UTC().Format(time.RFC3339Nano)
		}
	case err == nil && len(u.upload.Body.Said) > 0 && r.auto != nil:
		r.auto.state.SaidRefusedAt = ""
	}
	return receipt, err
}

// settle says in the result, and in what the collector remembers, what became
// of the session's report: known when the server already held it, or what the
// server answered. refusal is the server's code for a refusal that another
// upload meets again, which the session's log keeps. An error stops the run.
func (r *uploadRun) settle(u *sessionUpload, known bool, receipt domain.AnchoredSessionReceipt, err error) (refusal string, stop error) {
	switch {
	case known:
		// The server already stored exactly this report.
		u.session.State = domain.SegmentPushUnchanged
		r.result.Unchanged++
		r.skipped[u.key] = true
	case err == nil && receipt.Changed:
		u.session.State, u.session.Revision = domain.SegmentPushStored, receipt.Revision
		r.result.Stored++
		u.remembered.Sent, u.remembered.BodyHash = r.sentName(u), receipt.BodyHash
	case err == nil:
		u.session.State, u.session.Revision = domain.SegmentPushUnchanged, receipt.Revision
		r.result.Unchanged++
		u.remembered.Sent, u.remembered.BodyHash = r.sentName(u), receipt.BodyHash
	case serverCode(err) == "conversation_kept":
		// This run could not upload the conversation, and the server
		// keeps the earlier report with its conversation rather than
		// take one without it. The next run reads the conversation again
		// and sends both.
		u.session.State = domain.SegmentPushKept
		u.session.Reason = "the server keeps the earlier report of this session and its conversation, because this run could not upload the conversation; the next run tries again"
		r.result.Kept++
		if u.session.Content == domain.SegmentContentNotUploaded {
			r.result.ContentNotUploaded--
		}
		if u.session.ContentReason == "" {
			u.session.ContentReason = "this run found no conversation in the session's records"
		}
		// Whatever this run made of the records, the next one reads
		// them again.
		u.remembered.ContentKey, u.remembered.Content, u.remembered.FirstEvent, u.remembered.Events, u.remembered.Said = "", nil, nil, nil, nil
	case refusesHeldWork(err, u.upload.Body):
		// A server from before the rule refuses the whole report. It is
		// not refused for good: runs build reports without the rule for
		// a while (CollectorState.HeldWorkRefusedAt) and send it again.
		u.session.State, u.session.Reason = domain.SegmentPushRefused, "the server does not take a commit linked by the files the session wrote yet (holds-written-files); it needs a newer server"
		r.result.Refused++
		if r.auto != nil {
			u.session.Reason = "the server does not take a commit linked by the files the session wrote yet (holds-written-files); the next automatic runs send the report without such links"
			r.auto.state.HeldWorkRefusedAt = r.service.timeNow().UTC().Format(time.RFC3339Nano)
		}
		if u.session.Content == domain.SegmentContentNotUploaded {
			r.result.ContentNotUploaded--
		}
	case refusedOnTheWay(err):
		// It is not the server's word on this session, and the others can
		// still go up. This one is held back for a while
		// (domain.OnTheWayRetryAfter).
		u.session.State, u.session.Reason = domain.SegmentPushRefused, err.Error()
		refusal = domain.RefusedOnTheWay
		r.result.Refused++
		if u.session.Content == domain.SegmentContentNotUploaded {
			r.result.ContentNotUploaded--
		}
	case refusedSessionReport(err):
		u.session.State, u.session.Reason = domain.SegmentPushRefused, err.Error()
		r.result.Refused++
		r.refusedForGood[u.key] = serverCode(err) != "content_not_held"
		if r.refusedForGood[u.key] {
			refusal = refusalCode(err)
		}
		// The report did not go up, so it is no report on the server
		// without its conversation.
		if u.session.Content == domain.SegmentContentNotUploaded {
			r.result.ContentNotUploaded--
		}
		if serverCode(err) == "content_not_held" {
			// The report named a part sealed in an earlier run, which
			// this run did not upload again, and the server no longer
			// holds it. The next run reads the whole conversation and
			// uploads every part.
			u.remembered.ContentKey, u.remembered.Content, u.remembered.FirstEvent, u.remembered.Events, u.remembered.Said = "", nil, nil, nil, nil
			u.remembered.PartsEpoch, u.remembered.Parts = "", nil
		}
	default:
		// Not signed in, not a member, or the server cannot be reached:
		// the remaining sessions would fail the same way.
		r.remember(u)
		return "", err
	}
	return refusal, nil
}

// remember keeps what the collector knows of the session for the next run.
func (r *uploadRun) remember(u *sessionUpload) {
	if r.auto != nil {
		r.auto.state.Sessions[u.key] = u.remembered
	}
}

// sendExtras sends what goes with a report: its token usage and the summaries
// at its commits. An error stops the run.
func (r *uploadRun) sendExtras(ctx context.Context, u *sessionUpload, attached attachedContent, known bool, receipt domain.AnchoredSessionReceipt) error {
	// The report is on the server: its token usage goes with it, pinned
	// to the report the server holds.
	if (u.session.State == domain.SegmentPushStored || u.session.State == domain.SegmentPushUnchanged) && r.usage.wants(r.records[u.index]) {
		bodyHash := receipt.BodyHash
		if known {
			bodyHash = u.remembered.BodyHash
		}
		if err := r.service.sendUsage(ctx, r.repoID, u.upload, r.records[u.index].Usage, bodyHash, &u.remembered, r.auto != nil, r.usage, &u.session); err != nil {
			r.remember(u)
			return err
		}
	}
	// The report is on the server: its summaries can be stored. They are
	// made from the conversation read in this run.
	if r.service.writesSummaries() && attached.whole != nil && u.session.State != domain.SegmentPushRefused {
		folder := r.folders[u.key]
		if folder == "" {
			folder = r.inputs.Git.Root
		}
		written, reason, again, err := r.service.pushSummaries(ctx, r.repoID, folder, u.upload, attached.whole, &u.remembered, r.auto != nil)
		u.session.Summaries, u.session.SummaryReason = written, reason
		r.result.Summaries += written
		if err != nil {
			r.remember(u)
			return r.stopped(err)
		}
		if attached.owedKey != "" && !again {
			u.remembered.ContentKey = attached.owedKey
		}
	}
	return nil
}

// keep writes the session's log line and its copy under .cxt/sessions.
func (r *uploadRun) keep(ctx context.Context, u *sessionUpload, attached attachedContent, receipt domain.AnchoredSessionReceipt, refusal string) {
	if r.service.uploadRecords == nil || r.service.clock == nil {
		return
	}
	entry := domain.SessionUploadLogEntry{
		At: r.service.clock().UTC().Format(time.RFC3339Nano), Automatic: r.auto != nil,
		Report: u.session.State, Revision: u.session.Revision, ReportHash: domain.Fingerprint(u.upload.Body), ServerHash: receipt.BodyHash, Reason: u.session.Reason,
		Content: u.session.Content, ContentReason: u.session.ContentReason, Summaries: u.session.Summaries, SummaryReason: u.session.SummaryReason,
	}
	if refusal != "" {
		entry.Refusal, entry.Cxt = refusal, r.service.version
	}
	if u.session.Lacking != nil && (u.session.State == domain.SegmentPushStored || u.session.State == domain.SegmentPushUnchanged) {
		// What replacing the report dropped from the server.
		entry.Lacking = *u.session.Lacking
	}
	if u.session.State == domain.SegmentPushStored || u.session.State == domain.SegmentPushUnchanged {
		// What the report leaves out between the ends of its ranges,
		// so that a later run does not take it for records the report
		// holds. No test reaches that a refused report's entry has none.
		entry.LeftOut = domain.ReportLeavesOut(u.upload.Body, r.records[u.index].Read)
	}
	if content := u.upload.Body.Content; content != nil {
		entry.Doc, entry.Parts, entry.Events = content.Last(), len(content.Parts), content.Events
	}
	if r.result.LocalRecords == nil {
		r.result.LocalRecords = &domain.SegmentPushLocalRecords{}
	}
	if err := r.service.uploadRecords.KeepSessionUpload(context.WithoutCancel(ctx), r.cwd, u.upload, attached.built, entry); err != nil {
		if r.result.LocalRecords.NotKept == "" {
			r.result.LocalRecords.NotKept = err.Error()
		}
		// The copy is not whole. An automatic run builds only what
		// follows the sealed parts, so they are forgotten: the next
		// run that reads this conversation builds all of it, and
		// with it the copy.
		if r.auto != nil {
			forgotten := r.auto.state.Sessions[u.key]
			forgotten.Parts = nil
			r.auto.state.Sessions[u.key] = forgotten
		}
	} else {
		r.result.LocalRecords.Kept++
	}
}

// wanted names the sessions the run reads again. An automatic run reads
// a session again only when its records changed since it was sent.
// Records a removed session held change the report of the session that
// holds them, so it is read again in every run while it holds them.
func (r *uploadRun) wanted(index int) bool {
	session := r.read.Sessions[index]
	key := domain.CollectorSessionKey(session.Provider, session.ID)
	if !r.isFor(key) {
		return false
	}
	return r.auto == nil || domain.InAutomaticScope(session, r.auto.enabledAt) && r.auto.state.Sessions[key].ContentKey != domain.SessionContentKey(r.readRecords[index], r.auto.epoch)
}

// heldBefore: a session the collector held back is held back again from its log
// line while it reads the same records, without asking the server
// anything: it alone does not make the run ask which sessions are
// removed. Should it not be held back again, the run asks before it
// compares it (consider).
func (r *uploadRun) heldBefore(index int) bool {
	session := r.read.Sessions[index]
	return r.auto != nil && r.auto.state.Sessions[domain.CollectorSessionKey(session.Provider, session.ID)].HeldBack != ""
}

func (r *uploadRun) ownedWithoutRemoved(ctx context.Context, ask bool) error {
	var err error
	r.report, r.records, r.removedHeld, r.considered, err = r.service.withoutRemovedOwners(ctx, r.cwd, r.inputs, r.read, r.readRecords, r.wanted, func(index int) bool {
		return ask || r.wanted(index) && !r.heldBefore(index)
	}, r.listRemoved, r.reports, r.sentAs)
	return err
}

// consider looks for the records of removed sessions before a session is
// compared and anything of it may be sent, when the reports were built
// without: every session the run read again was held back before. It
// says whether the reports were built again; the sessions keep their
// order, and the one about to be sent is taken up again from the start.
func (r *uploadRun) consider(ctx context.Context) (bool, error) {
	if r.considered {
		return false, nil
	}
	if err := r.ownedWithoutRemoved(ctx, true); err != nil {
		return false, err
	}
	r.makePlan()
	r.result.AgentCallsWithoutSender = r.plan.CallsWithoutSender
	r.owners = nil
	return true, nil
}

// makePlan makes the uploads of the reports.
func (r *uploadRun) makePlan() {
	r.plan = domain.BuildAnchoredUploadPlan(r.report, r.inputs.Git.Commits, r.maskSubject, r.service.machine, r.service.place)
	r.plan.AddTitles(r.report, r.maskTitle)
}

func (r *uploadRun) listRemoved(ctx context.Context) (map[string]domain.AnchoredSessionRemoval, error) {
	if r.service.removalRemote == nil {
		return nil, nil
	}
	if r.removed == nil {
		listed, err := r.service.removalRemote.ListRemovedAnchoredSessions(ctx, r.repoID)
		if err != nil {
			return nil, err
		}
		r.removed = make(map[string]domain.AnchoredSessionRemoval, len(listed))
		for _, removal := range listed {
			r.removed[domain.CollectorSessionKey(removal.Provider, removal.SessionID)] = removal
		}
	}
	return r.removed, nil
}

func (r *uploadRun) removalOf(ctx context.Context, key string) (domain.AnchoredSessionRemoval, bool, error) {
	listed, err := r.listRemoved(ctx)
	if err != nil {
		return domain.AnchoredSessionRemoval{}, false, err
	}
	removal, gone := listed[key]
	return removal, gone, nil
}

func (r *uploadRun) ownerOf(provider domain.ProviderKind, record domain.SessionRecordRead) (int, bool) {
	if r.owners == nil {
		r.owners = recordOwners(r.records)
	}
	owner, ok := r.owners[recordOwnerKey{provider, record.CopyKey()}]
	return owner, ok
}

// stores says what becomes, once this run is done, of the records that
// belong to the session at index: kept on the server when the run is for
// that session and the server stored its report in this run, or holds
// it unchanged, with its conversation. A record's owner comes before the
// other sessions that hold it, but for one that took it back from a
// removed session, so its upload is normally over by the time the guard
// of another session asks; one that has not been uploaded yet is not
// stored. A record taken back from the report the server holds of its
// owner is not asked about (removedRecords.fromServer). ask says
// whether the server may be asked which sessions are removed; without
// it, only a list this run already read says so. A removed session is
// said as such before anything else, whether or not the run is for it:
// no run sends it.
func (r *uploadRun) stores(ctx context.Context, index int, ask bool) (ownerOutcome, error) {
	upload := r.plan.Uploads[index]
	key := domain.CollectorSessionKey(upload.Provider, upload.SessionID)
	if ask || r.removed != nil {
		if _, gone, err := r.removalOf(ctx, key); err != nil {
			return ownerUnstored, err
		} else if gone {
			return ownerRemoved, nil
		}
	}
	if !r.isFor(key) || r.auto != nil && !domain.InAutomaticScope(r.report.Sessions[index], r.auto.enabledAt) {
		return ownerUnsent, nil
	}
	for _, done := range r.result.Sessions {
		if done.Provider == upload.Provider && done.ID == upload.SessionID {
			stored := done.State == domain.SegmentPushStored || done.State == domain.SegmentPushUnchanged
			switch {
			case stored && done.Content == domain.SegmentContentNotUploaded:
				// The server holds its report without its conversation:
				// the records are in no conversation there.
				return ownerUnstored, nil
			case done.State == domain.SegmentPushUnchanged && r.skipped[key]:
				return ownerSkipped, nil
			case stored:
				return ownerStored, nil
			case done.State == domain.SegmentPushRemoved:
				return ownerRemoved, nil
			case done.State == domain.SegmentPushRefused && r.refusedForGood[key]:
				return ownerRefused, nil
			}
			return ownerUnstored, nil
		}
	}
	return ownerUnstored, nil
}

// confirm asks the server whether it still holds the report the
// collector last sent of the session at index, which it skipped. When it
// does not, the collector forgets that it sent it, so that the next run
// compares and sends it.
func (r *uploadRun) confirm(ctx context.Context, index int) bool {
	if done, asked := r.confirmed[index]; asked {
		return done
	}
	upload := r.plan.Uploads[index]
	key := domain.CollectorSessionKey(upload.Provider, upload.SessionID)
	memory := r.auto.state.Sessions[key]
	stored, found, err := r.reports.get(ctx, domain.SessionUploadKey{Provider: upload.Provider, SessionID: upload.SessionID})
	done := err == nil && found && memory.BodyHash != "" && stored.BodyHash == memory.BodyHash
	if !done {
		memory.Sent, memory.BodyHash = "", ""
		r.auto.state.Sessions[key] = memory
	}
	r.confirmed[index] = done
	return done
}

// sharedName reports whether more than one session of the tool has a converted
// record of that name, whether it is sent, kept back or removed.
func (r *uploadRun) sharedName(provider domain.ProviderKind, id string) bool {
	if r.converted == nil {
		r.converted = map[recordOwnerKey]int{}
		for _, session := range r.records {
			for _, record := range session.Read {
				if record.Key != "" {
					r.converted[recordOwnerKey{session.Provider, record.ID}]++
				}
			}
		}
	}
	return r.converted[recordOwnerKey{provider, id}] > 1
}

// guarded is what the guard compares of the session at index: its
// records, which of them are on the server once the run is done, and the
// sessions its copies belong to whose report does not hold them there.
func (r *uploadRun) guarded(ctx context.Context, index int, ask bool) (recordGuard, error) {
	held := r.records[index]
	guard := recordGuard{read: held.Read, aside: r.aside[domain.CollectorSessionKey(held.Provider, held.ID)],
		shared: func(id string) bool { return r.sharedName(held.Provider, id) }}
	var copyOwner map[int]int
	sent := map[int]bool{}
	named := map[string]bool{}
	removedOwner := func(name string) {
		if !named[name] {
			named[name] = true
			guard.owners.Removed = append(guard.owners.Removed, name)
		}
	}
	for position, record := range held.Read {
		if !record.Copy {
			continue
		}
		if copyOwner == nil {
			copyOwner = map[int]int{}
		}
		owner, ok := r.ownerOf(held.Provider, record)
		if !ok {
			// A record a removed session held belongs to no session.
			copyOwner[position] = -1
			if session, isWithheld := r.removedHeld.withheld[held.Provider][record.ID]; isWithheld {
				removedOwner(string(held.Provider) + " " + session)
			}
			continue
		}
		if r.removedHeld.fromServer[domain.CollectorSessionKey(r.records[owner].Provider, r.records[owner].ID)][record.ID] {
			// Its owner took it back from the report the server holds of
			// that owner: whatever becomes of that owner's upload in this
			// run, a report of it holds the record once the run is done.
			continue
		}
		copyOwner[position] = owner
		if _, known := sent[owner]; known {
			continue
		}
		outcome, err := r.stores(ctx, owner, ask)
		if err != nil {
			return guard, err
		}
		sent[owner] = outcome == ownerStored || outcome == ownerSkipped
		name := string(r.records[owner].Provider) + " " + r.records[owner].ID
		switch outcome {
		case ownerSkipped:
			guard.unconfirmed = append(guard.unconfirmed, owner)
		case ownerUnsent:
			guard.owners.Unsent = append(guard.owners.Unsent, name)
		case ownerUnstored:
			guard.owners.Unstored = append(guard.owners.Unstored, name)
		case ownerRefused:
			guard.owners.Refused = append(guard.owners.Refused, name)
		case ownerRemoved:
			removedOwner(name)
		}
	}
	if copyOwner != nil {
		guard.kept = func(position int) bool {
			owner, copied := copyOwner[position]
			return !copied || owner >= 0 && sent[owner]
		}
	}
	if len(guard.unconfirmed) > 0 {
		skippedOwner := make(map[int]bool, len(guard.unconfirmed))
		for _, owner := range guard.unconfirmed {
			skippedOwner[owner] = true
		}
		guard.strict = func(position int) bool {
			owner, copied := copyOwner[position]
			return !copied || owner >= 0 && sent[owner] && !skippedOwner[owner]
		}
		guard.confirm = func(owner int) (string, bool) {
			if r.confirm(ctx, owner) {
				return "", true
			}
			sent[owner] = false
			return string(r.records[owner].Provider) + " " + r.records[owner].ID, false
		}
	}
	if r.auto != nil {
		guard.fingerprint = domain.RecordsReadFingerprint(guard.read, guard.kept)
	}
	return guard, nil
}

// notSent records a removed session in the result, in the collector's
// memory and in the session's log.
func (r *uploadRun) notSent(ctx context.Context, session domain.SegmentPushSession, key string, removal domain.AnchoredSessionRemoval) {
	session.State, session.Reason = domain.SegmentPushRemoved, removedSessionReason(removal)
	r.result.Removed++
	if r.auto != nil {
		// What was sent is no longer on the server.
		delete(r.auto.state.Sessions, key)
	}
	if r.service.uploadRecords != nil && r.service.clock != nil {
		_ = r.service.uploadRecords.LogSessionAction(context.WithoutCancel(ctx), r.cwd, domain.SessionUploadKey{Provider: session.Provider, SessionID: session.ID},
			domain.SessionUploadLogEntry{At: r.service.clock().UTC().Format(time.RFC3339Nano), Automatic: r.auto != nil, Action: domain.SessionActionNotSent, Reason: session.Reason})
	}
	r.result.Sessions = append(r.result.Sessions, session)
}

// notReplaced records a session whose report on the server holds records
// this computer no longer has: nothing of it is sent, the server keeps
// its report, and the run goes on with the other sessions. The
// collector's memory of what was sent stays as it was, so that the next
// run compares again; it only remembers which records this run read, so
// that a run that reads the same ones holds the session back without
// asking the server again.
func (r *uploadRun) notReplaced(ctx context.Context, session domain.SegmentPushSession, lack storedLack) {
	if r.auto != nil {
		key := domain.CollectorSessionKey(session.Provider, session.ID)
		memory := r.auto.state.Sessions[key]
		memory.HeldBack = lack.fingerprint
		r.auto.state.Sessions[key] = memory
	}
	lacking := lack.lacking
	session.State, session.Revision, session.Lacking = domain.SegmentPushProtected, lack.revision, &lacking
	session.Reason = domain.RecordsLackingReason(domain.SessionUploadKey{Provider: session.Provider, SessionID: session.ID}, lacking)
	if lack.newer {
		session.Reason = domain.NewerReportReason(lacking)
	}
	r.result.Protected++
	if r.service.uploadRecords != nil && r.service.clock != nil {
		_ = r.service.uploadRecords.LogSessionAction(context.WithoutCancel(ctx), r.cwd, domain.SessionUploadKey{Provider: session.Provider, SessionID: session.ID},
			domain.SessionUploadLogEntry{At: r.service.clock().UTC().Format(time.RFC3339Nano), Automatic: r.auto != nil, Report: domain.SegmentPushProtected,
				Revision: lack.revision, ServerHash: lack.hash, Reason: session.Reason, Lacking: lacking})
	}
	r.result.Sessions = append(r.result.Sessions, session)
}

func (r *uploadRun) stopped(err error) error {
	return fmt.Errorf("stopped after %d of %d session reports: %w", len(r.result.Sessions), len(r.plan.Uploads), err)
}
