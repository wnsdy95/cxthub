package app

import (
	"context"
	"fmt"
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
	// plan holds one upload per session of report, in the same order.
	plan domain.AnchoredUploadPlan
	// owners names the session of the report each record belongs to. It is
	// built only for a session whose files hold copies of other sessions'
	// records (ownerOf).
	owners map[recordOwnerKey]int
	// aside is what the files set aside of a session hold, by session.
	aside map[string]*domain.RecordedAside
	// usage goes up after each report, and never stops the run.
	usage *usageRun
	// refusedForGood names the sessions whose report the server refused in
	// this run for a reason another upload meets again: all but a report
	// naming a part the server no longer holds, which the next run uploads
	// again.
	refusedForGood map[string]bool
	// withoutOrigin is set once the server refused where reports were worked,
	// in this run or, for an automatic run, less than a day ago.
	withoutOrigin bool
	// skipped names the sessions an automatic run took as unchanged without
	// asking the server, as their report is the one it last sent. The server
	// may hold another report of such a session by now: one sent from
	// another computer or by a person's push, or none after a removal taken
	// back. confirmed says, once asked, whether it still holds the one sent.
	skipped   map[string]bool
	confirmed map[int]bool
	result    domain.SegmentPushResult
}

// wanted names the sessions the run reads again. An automatic run reads
// a session again only when its records changed since it was sent.
// Records a removed session held change the report of the session that
// holds them, so it is read again in every run while it holds them.
func (r *uploadRun) wanted(index int) bool {
	session := r.read.Sessions[index]
	key := domain.CollectorSessionKey(session.Provider, session.ID)
	if r.only != nil && !r.only[key] {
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
	r.plan = domain.BuildAnchoredUploadPlan(r.report, r.inputs.Git.Commits, r.maskSubject, r.service.machine, r.service.place)
	r.result.AgentCallsWithoutSender = r.plan.CallsWithoutSender
	r.owners = nil
	return true, nil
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

func (r *uploadRun) ownerOf(provider domain.ProviderKind, id string) (int, bool) {
	if r.owners == nil {
		r.owners = map[recordOwnerKey]int{}
		for owner, held := range r.records {
			for _, ids := range held.Ranges {
				for _, record := range ids {
					r.owners[recordOwnerKey{held.Provider, record}] = owner
				}
			}
		}
	}
	owner, ok := r.owners[recordOwnerKey{provider, id}]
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
	if r.only != nil && !r.only[key] || r.auto != nil && !domain.InAutomaticScope(r.report.Sessions[index], r.auto.enabledAt) {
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

// guarded is what the guard compares of the session at index: its
// records, which of them are on the server once the run is done, and the
// sessions its copies belong to whose report does not hold them there.
func (r *uploadRun) guarded(ctx context.Context, index int, ask bool) (recordGuard, error) {
	held := r.records[index]
	guard := recordGuard{read: held.Read, aside: r.aside[domain.CollectorSessionKey(held.Provider, held.ID)]}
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
		owner, ok := r.ownerOf(held.Provider, record.ID)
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
	session.Content, session.ContentReason = "", ""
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
	if session.Content == domain.SegmentContentNotUploaded {
		r.result.ContentNotUploaded--
	}
	session.Content, session.ContentReason = "", ""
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
