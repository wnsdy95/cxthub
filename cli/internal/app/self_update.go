package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// SelfUpdateService updates the cxt program itself. A release build checks
// once a day from the collector, or from `cxt git-hook update-check`, which a
// command a person ran starts when a check is due early or none has run for
// two days, and installs a newer release only when the
// owner's signature of its statement verifies, its auto-after has passed,
// both checksums match and the new program starts; `cxt update` does the same
// at once. A build from go install is only told about newer versions, and a
// development build is never checked.
type SelfUpdateService struct {
	kind      domain.BuildKind
	running   domain.ReleaseVersion
	source    outbound.ReleaseSource
	verifier  outbound.ReleaseVerifier
	installer outbound.ProgramInstaller
	store     outbound.UpdateStateStore
	now       func() time.Time
	// jitter is between zero and two hours; it spreads computers apart.
	jitter func() time.Duration
}

// NewSelfUpdateService creates the service for the running build.
func NewSelfUpdateService(kind domain.BuildKind, running domain.ReleaseVersion, source outbound.ReleaseSource, verifier outbound.ReleaseVerifier,
	installer outbound.ProgramInstaller, store outbound.UpdateStateStore, now func() time.Time, jitter func() time.Duration) *SelfUpdateService {
	return &SelfUpdateService{kind: kind, running: running, source: source, verifier: verifier, installer: installer, store: store, now: now, jitter: jitter}
}

// Kind is how this cxt was built.
func (s *SelfUpdateService) Kind() domain.BuildKind { return s.kind }

// Running is this cxt's version, or "dev".
func (s *SelfUpdateService) Running() string {
	if s.kind == domain.BuildDev {
		return "dev"
	}
	return s.running.String()
}

func (s *SelfUpdateService) switches() domain.UpdateSwitches {
	sw := s.store.Switches()
	sw.Kind = s.kind
	return sw
}

// Consent is the person's answer.
func (s *SelfUpdateService) Consent() (domain.UpdateConsent, bool) {
	sw := s.store.Switches()
	return sw.Consent, sw.ConsentDamaged
}

// consentLockWait is how long SetConsent waits for a lock another cxt holds.
const consentLockWait = time.Second

// SetConsent stores the person's answer. A yes makes the collector's next
// run check, rather than a day after it last only looked. A no is answered
// with the decline warning right away (by the question or by
// `cxt update auto off`), so it counts as shown today. Both are kept in the
// state when the update lock is free within a second, and both are also
// read from when the answer was given (see domain.YesSinceLastCheck and
// noticeFor), so that a lock another cxt holds longer, as a check that is
// running, loses neither.
func (s *SelfUpdateService) SetConsent(ctx context.Context, consent domain.UpdateConsent) error {
	if problem := s.store.HomeProblem(); problem != "" {
		return errors.New(problem)
	}
	now := s.now()
	if err := s.store.SetConsent(consent, now); err != nil {
		return err
	}
	// The question's context can be over by the time a person answered.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), consentLockWait)
	defer cancel()
	_ = s.store.Update(ctx, true, func(state *domain.UpdateState) error {
		switch consent {
		case domain.ConsentOn:
			state.NextCheck = ""
		case domain.ConsentOff:
			if state.Noticed == nil {
				state.Noticed = map[string]string{}
			}
			state.Noticed["decline"] = now.UTC().Format(time.RFC3339)
		}
		return nil
	})
	return nil
}

// ShouldAsk reports whether the question whether cxt may install updates
// by itself is worth asking now. It is not asked while cxt cannot write
// where it keeps the answer and the state (see WriteCheck), such as on a
// full disk or with a ~/.cxt that cannot be written: the answer would be
// lost and the question come back after every command, or nothing it
// allows could be kept.
func (s *SelfUpdateService) ShouldAsk() bool {
	sw := s.switches()
	if s.kind != domain.BuildRelease || sw.Consent != domain.ConsentUnanswered || sw.ConsentDamaged || s.store.HomeProblem() != "" {
		return false
	}
	sw.Consent = domain.ConsentOn
	mode, _ := domain.AutomaticUpdateMode(sw)
	return mode == domain.UpdateInstall && s.store.WriteCheck() == nil
}

// Facts reads what doctor and `cxt update --check` show, without the network.
func (s *SelfUpdateService) Facts(ctx context.Context) domain.UpdateFacts {
	sw := s.switches()
	mode, off := domain.AutomaticUpdateMode(sw)
	target := s.installer.Inspect(ctx, true)
	state := s.store.Load()
	facts := domain.UpdateFacts{Running: s.Running(), Kind: s.kind, GOOS: domain.PlatformGOOS(target.Platform), Path: target.Path, Mode: mode, Off: off,
		CannotInstall: target.Problem, State: state, Rosetta: target.Rosetta, SystemNote: sw.SystemNote, SystemSwitch: sw.SystemSwitch}
	now := s.now()
	if s.kind != domain.BuildDev && s.store.HomeProblem() == "" {
		if err := s.store.WriteCheck(); err != nil {
			if saved, ok := s.savedRecently(state, now); ok && errors.Is(err, outbound.ErrUpdateWriteRefused) {
				facts.WriteRefused, facts.LastSaved = err.Error(), saved.UTC().Format(time.RFC3339)
				if target.Refused {
					// The same sandbox keeps this process from replacing
					// the program; the person's commands may.
					facts.InstallRefused, facts.CannotInstall = target.Problem, ""
				}
			} else {
				facts.WriteProblem, facts.WriteNoLocks = err.Error(), errors.Is(err, outbound.ErrUpdateNoLocks)
			}
		}
	}
	facts.Crashed = s.crashedWhileOff(mode, state, now)
	if since, reason, ok := domain.ChecksNotCompleted(state, now); ok && mode != domain.UpdateNever {
		facts.NotCompletedSince, facts.NotCompletedReason = since.UTC().Format("2006-01-02"), reason
	}
	return facts
}

// savedRecentlyWithin is how recently cxt must have saved its state for a
// write this process cannot make to count as this process's alone.
const savedRecentlyWithin = 48 * time.Hour

// savedRecently is when cxt last saved its state (the last check, or the
// file's modification time), when that was in the last two days: a process
// whose writes the system refuses, as in a coding agent's sandbox, while
// cxt saved its state that recently, is kept from writing on its own, and
// the person's commands keep the answer and the checks.
func (s *SelfUpdateService) savedRecently(state domain.UpdateState, now time.Time) (time.Time, bool) {
	saved := s.store.SavedAt()
	if last, ok := parseUpdateTime(state.LastCheck); ok && last.After(saved) {
		saved = last
	}
	if saved.IsZero() || saved.After(now.Add(time.Minute)) || now.Sub(saved) > savedRecentlyWithin {
		return time.Time{}, false
	}
	return saved, true
}

// crashed reports whether the version cxt installed crashed twice since.
func (s *SelfUpdateService) crashed(state domain.UpdateState, now time.Time) bool {
	return s.kind == domain.BuildRelease && state.Installed != nil && state.Installed.To == s.Running() &&
		domain.RollBackAfterCrashes(state, s.Running(), s.store.Crashes(), now)
}

// rollbackDue reports whether the rollback after crashes is due: only while
// automatic updates are on, and a day after one that failed.
func (s *SelfUpdateService) rollbackDue(mode domain.UpdateMode, state domain.UpdateState, now time.Time) bool {
	return mode == domain.UpdateInstall && s.crashed(state, now) && domain.RollbackRetryDue(state, s.Running(), now)
}

// crashedWhileOff reports whether the version cxt installed crashed twice
// while automatic updates are off, so that cxt changes nothing by itself.
// A rollback cxt tried and could not do, while they were on, is said by its
// own notice and finding instead.
func (s *SelfUpdateService) crashedWhileOff(mode domain.UpdateMode, state domain.UpdateState, now time.Time) bool {
	if failed := state.RollbackFailed; failed != nil && failed.Version == s.Running() {
		return false
	}
	return mode != domain.UpdateInstall && state.Previous != nil && s.crashed(state, now)
}

// CheckOverdue reports whether a command a person ran should start the
// update check in the background: automatic updates may at least look, the
// check is due early (a yes, the server asked for a newer cxt, the retry of a
// check that could not be completed) or no check has run for two days, as
// where no collector runs, or the rollback after crashes is due; and the
// check could keep what it finds (not on a full disk, where it would only
// start again).
func (s *SelfUpdateService) CheckOverdue() bool {
	if s.kind == domain.BuildDev {
		return false
	}
	sw := s.switches()
	mode, _ := domain.AutomaticUpdateMode(sw)
	if mode == domain.UpdateNever {
		return false
	}
	state, now := s.store.Load(), s.now()
	if !domain.UpdateOverdue(state, now) && !domain.YesSinceLastCheck(sw, state, now) && !s.rollbackDue(mode, state, now) {
		return false
	}
	return s.store.WriteCheck() == nil
}

// checkDue reports whether the daily check is due: domain.UpdateDue, or a yes
// given since the last check began, which that check could not act on.
func checkDue(sw domain.UpdateSwitches, state domain.UpdateState, now time.Time) bool {
	return domain.UpdateDue(state, now) || domain.YesSinceLastCheck(sw, state, now)
}

// attemptKind is what an attempt may do.
type attemptKind int

const (
	attemptCheck attemptKind = iota
	attemptManual
	// attemptAutomatic installs; attemptAutomaticLook only looks, because
	// the person has not agreed to automatic installs.
	attemptAutomatic
	attemptAutomaticLook
)

func (k attemptKind) automatic() bool { return k == attemptAutomatic || k == attemptAutomaticLook }

// Check looks for the newest release and verifies its statement.
func (s *SelfUpdateService) Check(ctx context.Context) (domain.UpdateReport, error) {
	return s.attempt(ctx, attemptCheck)
}

// Install installs the newest signed release now.
func (s *SelfUpdateService) Install(ctx context.Context) (domain.UpdateReport, error) {
	if problem := s.store.HomeProblem(); problem != "" {
		return domain.UpdateReport{Kind: s.kind, Running: s.Running()}, errors.New(problem)
	}
	return s.attempt(ctx, attemptManual)
}

// errNothingDue ends the step when another cxt did what was due first.
var errNothingDue = errors.New("nothing is due")

// Automatic is the collector's update step: the rollback after crashes, then
// the daily check when it is due. It never fails; how it ended is kept. A
// rollback that cannot be done is kept too, tried again a day later, and
// never stops the check: a fixed release must still arrive.
//
// cxt replaces its program by itself, also to put the previous one back
// after crashes, only while automatic updates are on. When they are off, a
// version that crashed twice is only said once, with `cxt update --undo`, by
// the notice after a command (see noticeFor), which needs no check.
//
// What is due is kept before it is done: the check is saved as started
// first (see markCheckStarted), so that a check that dies every time, by a
// crash or by being stopped, is said after a week like one that fails.
// When that cannot be saved (a full disk, a ~/.cxt/update that cannot be
// written), nothing is done, rather than the whole check, GitHub and the
// download included, on every collector run.
func (s *SelfUpdateService) Automatic(ctx context.Context) bool {
	if s.kind == domain.BuildDev {
		return false
	}
	sw := s.switches()
	mode, _ := domain.AutomaticUpdateMode(sw)
	if mode == domain.UpdateNever {
		return false
	}
	now := s.now()
	if state := s.store.Load(); !s.rollbackDue(mode, state, now) && !checkDue(sw, state, now) {
		return false
	}
	var rollback, check bool
	var before *domain.UpdateState
	err := s.store.Update(ctx, false, func(state *domain.UpdateState) error {
		rollback, check = s.rollbackDue(mode, *state, now), checkDue(sw, *state, now)
		if !rollback && !check {
			return errNothingDue
		}
		state.Version = domain.UpdateStateVersion
		before = nil
		if check {
			kept := *state
			before = &kept
			markCheckStarted(state, now)
		}
		return nil
	})
	if err != nil {
		return false
	}
	if rollback && s.rollBack(ctx, before) {
		return true
	}
	if !check {
		return false
	}
	kind := attemptAutomaticLook
	if mode == domain.UpdateInstall {
		kind = attemptAutomatic
	}
	report, _ := s.attempt(ctx, kind)
	return report.Outcome == domain.OutcomeInstalled
}

// attempt is one check, and an install when kind allows one. The state
// records how it ended and when the next check is due.
func (s *SelfUpdateService) attempt(ctx context.Context, kind attemptKind) (domain.UpdateReport, error) {
	report := domain.UpdateReport{Kind: s.kind, Running: s.Running()}
	switch s.kind {
	case domain.BuildDev:
		return report, fmt.Errorf("this is a development build of cxt, which cxt does not update; install a release with: %s", domain.InstallLine(runtime.GOOS))
	case domain.BuildGoInstall:
		return s.moduleCheck(ctx, kind, report)
	}
	target := s.installer.Inspect(ctx, kind.automatic())
	report.Path = target.Path
	// A check that only looks, because automatic installs were not on when
	// it began, must not keep the next check a day away from a yes given
	// while it ran: the next check is then due at once.
	looked := kind == attemptAutomaticLook
	if kind == attemptCheck {
		mode, _ := domain.AutomaticUpdateMode(s.switches())
		looked = mode != domain.UpdateInstall
	}
	var failure error
	err := s.store.Update(ctx, !kind.automatic(), func(state *domain.UpdateState) error {
		now := s.now()
		if kind == attemptManual {
			state.Skip = ""
		}
		report, failure = s.attemptLocked(ctx, kind, target, state, report, now)
		s.record(state, &report, failure, now)
		if looked {
			if mode, _ := domain.AutomaticUpdateMode(s.switches()); mode == domain.UpdateInstall {
				state.NextCheck = ""
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, outbound.ErrUpdateBusy) {
			return report, fmt.Errorf("another cxt is updating itself right now; try again in a minute")
		}
		return report, err
	}
	return report, failure
}

func (s *SelfUpdateService) attemptLocked(ctx context.Context, kind attemptKind, target domain.ProgramTarget, state *domain.UpdateState,
	report domain.UpdateReport, now time.Time) (domain.UpdateReport, error) {
	newest, found, err := s.source.Newest(ctx)
	if err != nil {
		return report, asFailure(err, domain.OutcomeTemporary, "looking for the newest release")
	}
	if !found || newest.Compare(s.running) <= 0 {
		report.Outcome = domain.OutcomeUpToDate
		report.Newest = s.Running()
		if found {
			report.Newest = newest.String()
		}
		return report, nil
	}
	report.Newest = newest.String()
	if kind.automatic() && state.Skip == newest.String() {
		report.Outcome, report.Reason = domain.OutcomeSkipped, fmt.Sprintf("%s is skipped on this computer", newest)
		return report, nil
	}
	files := domain.ReleaseStatementFilesFor(target.Platform)
	text, signatures, err := s.source.Statement(ctx, newest.Tag(), files)
	if err != nil {
		return report, asFailure(err, domain.OutcomeTemporary, "reading the release statement")
	}
	if text == nil || len(signatures) == 0 {
		return report, domain.UpdateFailed(domain.OutcomeUnsigned, "release statement", "release %s has no signed release statement", newest.Tag())
	}
	// A proxy or captive portal can answer with a page of its own; that is
	// no statement, and no reason for alarm.
	if !bytes.HasPrefix(text, []byte("cxt-release ")) {
		return report, domain.UpdateFailed(domain.OutcomeTemporary, "reading the release statement", "an unexpected answer instead of the release statement (a proxy's page?)")
	}
	fingerprint, err := s.verifier.Verify(text, signatures)
	if err != nil {
		return report, asFailure(err, domain.OutcomeVerification, "statement signature")
	}
	report.Fingerprint = fingerprint
	statement, err := readStatement(text, files.Format, target.Platform)
	if errors.Is(err, domain.ErrReleaseNeedsNewerCxt) {
		// Signed, but for a newer cxt than this one: no alarm.
		return report, domain.UpdateFailed(domain.OutcomeCannotInstallHere, "", "release %s cannot be installed by this cxt (%v); install it by hand with the install script", newest.Tag(), err)
	}
	if err != nil {
		return report, domain.UpdateFailed(domain.OutcomeVerification, "release statement", "%v", err)
	}
	if statement.Tag != newest.Tag() || statement.Version.Compare(newest) != 0 {
		return report, domain.UpdateFailed(domain.OutcomeVerification, "release statement", "the statement is for %s, not for %s", statement.Tag, newest.Tag())
	}
	report.AutoAfter = statement.AutoAfter
	report.NewestSHA256 = statement.Binary
	state.Newest, state.NewestAutoAfter, state.NewestSHA256 = newest.String(), statement.AutoAfter.UTC().Format(time.RFC3339), report.NewestSHA256
	switch {
	case kind == attemptCheck || kind == attemptAutomaticLook:
		report.Outcome = domain.OutcomeNewerAvailable
		return report, nil
	case kind == attemptAutomatic && now.Before(statement.AutoAfter):
		report.Outcome = domain.OutcomeWaiting
		report.Reason = "it may be installed automatically after " + statement.AutoAfter.UTC().Format(time.RFC3339)
		return report, nil
	case target.Problem != "":
		return report, domain.UpdateFailed(domain.OutcomeCannotInstallHere, "", "%s", target.Problem)
	case kind == attemptAutomatic && state.DoesNotStart == newest.String():
		report.Outcome, report.Reason = domain.OutcomeSkipped, fmt.Sprintf("%s did not start on this computer", newest)
		return report, nil
	}
	archive, binary, asset := statement.Archive, statement.Binary, statement.Asset
	if archive == "" || binary == "" {
		return report, domain.UpdateFailed(domain.OutcomeCannotInstallHere, "", "release %s has no build for %s", newest.Tag(), target.Platform)
	}
	plan := domain.InstallPlan{From: s.Running(), To: newest.String(), ArchiveSHA256: archive, BinarySHA256: binary,
		Archive: func(ctx context.Context, w io.Writer) error { return s.source.Archive(ctx, newest.Tag(), asset, w) }}
	receipt, err := s.installer.Install(ctx, target, plan)
	if err != nil {
		return report, asFailure(err, domain.OutcomeTemporary, "installing")
	}
	report.Outcome = domain.OutcomeInstalled
	report.ArchSwitched = target.Rosetta
	installed := domain.UpdateInstalled{From: s.Running(), To: newest.String(), At: now.UTC().Format(time.RFC3339), Path: target.Path,
		SHA256: receipt.SHA256, ArchSwitched: target.Rosetta, Automatic: kind == attemptAutomatic}
	previous := receipt.Previous
	state.Installed, state.Previous = &installed, &previous
	state.DoesNotStart, state.Skip, state.RollbackFailed = "", "", nil
	if kind == attemptAutomatic {
		state.Notice = &domain.UpdateNotice{Kind: "installed", Text: domain.InstalledNotice(installed)}
	}
	return report, nil
}

// verifiedStatement is what a verified release statement says to this
// computer: the release, and its platform's archive and the sha256 of the
// archive and of the program inside it, empty when the release has no build
// for the platform.
type verifiedStatement struct {
	Version         domain.ReleaseVersion
	Tag             string
	AutoAfter       time.Time
	Asset           string
	Archive, Binary string
}

// readStatement reads a statement of format (1 or 2) for platform. Format 1
// is what every cxt from 0.3.2 on reads; format 2 lists every platform.
func readStatement(text []byte, format int, platform string) (verifiedStatement, error) {
	if format == 1 {
		st, err := domain.ParseReleaseStatement(text)
		if err != nil {
			return verifiedStatement{}, err
		}
		return verifiedStatement{Version: st.Version, Tag: st.Tag, AutoAfter: st.AutoAfter, Asset: domain.ReleaseArchiveName(platform),
			Archive: st.Archives[platform], Binary: st.Binaries[platform]}, nil
	}
	st, err := domain.ParseReleaseStatementV2(text, platform)
	if err != nil {
		return verifiedStatement{}, err
	}
	return verifiedStatement{Version: st.Version, Tag: st.Tag, AutoAfter: st.AutoAfter, Asset: st.Archive,
		Archive: st.ArchiveSHA256, Binary: st.ProgramSHA256}, nil
}

// asFailure keeps an update failure as it is and makes any other error one
// of outcome.
func asFailure(err error, outcome domain.UpdateOutcome, step string) error {
	var failure *domain.UpdateFailure
	if errors.As(err, &failure) {
		return failure
	}
	return domain.UpdateFailed(outcome, step, "%v", err)
}

// record keeps how an attempt ended and when the next check is due.
func (s *SelfUpdateService) record(state *domain.UpdateState, report *domain.UpdateReport, failure error, now time.Time) {
	var f *domain.UpdateFailure
	if errors.As(failure, &f) {
		report.Outcome, report.Reason = f.Outcome, f.Error()
	}
	state.Version = domain.UpdateStateVersion
	state.LastCheck = now.UTC().Format(time.RFC3339)
	state.LastOutcome, state.LastReason, state.LastNewest = report.Outcome, report.Reason, report.Newest
	if report.Outcome == domain.OutcomeDoesNotStart && report.Newest != "" {
		state.DoesNotStart = report.Newest
	}
	next := domain.NextUpdateCheck(report.Outcome, now, s.jitter(), report.AutoAfter)
	if report.Outcome == domain.OutcomeTemporary {
		state.FailingSince = keptOrNow(state.FailingSince, now)
		next = domain.TemporaryRetry(state.FailingSince, now)
	} else {
		state.FailingSince = ""
	}
	state.NextCheck = next.UTC().Format(time.RFC3339)
	// This check said how it ended.
	state.UnfinishedSince = ""
	forgetFutureServerAsk(state, now)
}

// markCheckStarted saves a check as started, before it is made: the next
// check is an hour ahead, and the check counts as one that has not completed
// (FailingSince) and has not said how it ended (UnfinishedSince) until record
// says how it ended.
func markCheckStarted(state *domain.UpdateState, now time.Time) {
	state.LastCheck = now.UTC().Format(time.RFC3339)
	state.NextCheck = now.Add(time.Hour).UTC().Format(time.RFC3339)
	state.FailingSince = keptOrNow(state.FailingSince, now)
	state.UnfinishedSince = keptOrNow(state.UnfinishedSince, now)
	forgetFutureServerAsk(state, now)
}

// keptOrNow is the time kept, or now when there is none or it lies in the
// future, as after a clock that was ahead.
func keptOrNow(kept string, now time.Time) string {
	if at, ok := parseUpdateTime(kept); ok && !at.After(now) {
		return kept
	}
	return now.UTC().Format(time.RFC3339)
}

// forgetFutureServerAsk forgets when the server asked for a newer cxt when
// that lies in the future, which a clock that was ahead kept: it does not
// count (see domain.ServerAsked), and once the clock reached it, it would
// make a check come early, and say the server asked, long after it did. A
// server that still asks is noted again.
func forgetFutureServerAsk(state *domain.UpdateState, now time.Time) {
	if _, ok := domain.ServerAsked(*state, now); !ok {
		state.ServerAskedAt = ""
	}
}

// moduleCheck is the check of a go install build: the module proxy's newest
// version, never an install.
func (s *SelfUpdateService) moduleCheck(ctx context.Context, kind attemptKind, report domain.UpdateReport) (domain.UpdateReport, error) {
	var failure error
	err := s.store.Update(ctx, !kind.automatic(), func(state *domain.UpdateState) error {
		now := s.now()
		latest, err := s.source.ModuleLatest(ctx)
		switch {
		case err != nil:
			failure = asFailure(err, domain.OutcomeTemporary, "asking the Go module proxy")
		default:
			report.Outcome, report.Newest = domain.OutcomeUpToDate, s.Running()
			if v, ok := domain.StableReleaseTag(latest); ok {
				// Nothing verified it: a release build sharing this file
				// never reads it.
				state.ModuleNewest = v.String()
				if v.Compare(s.running) > 0 {
					report.Outcome, report.Newest = domain.OutcomeGoInstallNewer, v.String()
				}
			}
		}
		s.record(state, &report, failure, now)
		return nil
	})
	if errors.Is(err, outbound.ErrUpdateBusy) {
		return report, fmt.Errorf("another cxt is updating itself right now; try again in a minute")
	}
	if err != nil {
		return report, err
	}
	return report, failure
}

// Undo puts the previous program back and skips the version it replaced.
func (s *SelfUpdateService) Undo(ctx context.Context) (domain.UpdateReport, error) {
	report := domain.UpdateReport{Kind: s.kind, Running: s.Running()}
	if problem := s.store.HomeProblem(); problem != "" {
		return report, errors.New(problem)
	}
	target := s.installer.Inspect(ctx, false)
	report.Path = target.Path
	var failure error
	err := s.store.Update(ctx, true, func(state *domain.UpdateState) error {
		if state.Installed == nil || state.Previous == nil {
			failure = fmt.Errorf("there is no update to undo: cxt keeps the previous program only after it installed a release itself")
			return failure
		}
		installed, previous := *state.Installed, *state.Previous
		if err := s.installer.Restore(ctx, target, installed, previous); err != nil {
			failure = err
			return err
		}
		report.Outcome, report.Newest, report.Previous = domain.OutcomeRolledBack, installed.To, previous.Version
		state.Skip = installed.To
		state.Installed, state.Previous, state.Notice = nil, nil, nil
		return nil
	})
	if failure != nil {
		return report, failure
	}
	if errors.Is(err, outbound.ErrUpdateBusy) {
		return report, fmt.Errorf("another cxt is updating itself right now; try again in a minute")
	}
	return report, err
}

// rollBack puts the previous program back after crashes of the version cxt
// installed, and leaves a notice. A rollback that cannot be done is kept,
// with a notice the first time, and reports false. When the step also saved
// a check as started (before is the state until then), a rollback that is
// done stands for that check, which is not made, so what saving it as
// started counted is put back as it was.
func (s *SelfUpdateService) rollBack(ctx context.Context, before *domain.UpdateState) bool {
	target := s.installer.Inspect(ctx, true)
	done := false
	_ = s.store.Update(ctx, false, func(state *domain.UpdateState) error {
		if state.Installed == nil || state.Previous == nil || state.Installed.To != s.Running() {
			return errNothingDue
		}
		installed, previous := *state.Installed, *state.Previous
		now := s.now()
		if err := s.installer.Restore(ctx, target, installed, previous); err != nil {
			first := state.RollbackFailed == nil || state.RollbackFailed.Version != installed.To
			state.Version = domain.UpdateStateVersion
			state.RollbackFailed = &domain.UpdateRollbackFailure{Version: installed.To, Previous: previous.Version, Reason: err.Error(), At: now.UTC().Format(time.RFC3339)}
			if first {
				state.Notice = &domain.UpdateNotice{Kind: "rollback-failed", Text: domain.RollbackFailedNotice(installed.To, previous.Version, err.Error())}
			}
			return nil
		}
		state.RollbackFailed = nil
		state.Skip = installed.To
		state.Installed, state.Previous = nil, nil
		state.LastOutcome = domain.OutcomeRolledBack
		state.LastReason = fmt.Sprintf("%s crashed twice (in the background collector or an agent hook); %s is back", installed.To, previous.Version)
		state.LastCheck = now.UTC().Format(time.RFC3339)
		state.NextCheck = domain.NextUpdateCheck(domain.OutcomeRolledBack, now, s.jitter(), time.Time{}).UTC().Format(time.RFC3339)
		if before != nil {
			state.FailingSince, state.UnfinishedSince = before.FailingSince, before.UnfinishedSince
		}
		state.Notice = &domain.UpdateNotice{Kind: "rolled-back", Text: domain.RolledBackNotice(installed.To, previous.Version)}
		done = true
		return nil
	})
	return done
}

// noticeEvery is how often a repeated notice is shown at most.
const noticeEvery = 24 * time.Hour

// Notice is at most one line for an interactive command to print after
// itself. A once-only notice is forgotten when shown, and a daily one is
// marked. When the lock is busy or anything fails, it says nothing.
func (s *SelfUpdateService) Notice(ctx context.Context) string {
	if s.kind == domain.BuildDev {
		return ""
	}
	state := s.store.Load()
	now := s.now()
	kind, text, once := s.noticeFor(state, now)
	if text == "" {
		return ""
	}
	err := s.store.Update(ctx, false, func(state *domain.UpdateState) error {
		state.Version = domain.UpdateStateVersion
		if once && kind == "pending" {
			state.Notice = nil
			return nil
		}
		if state.Noticed == nil {
			state.Noticed = map[string]string{}
		}
		state.Noticed[kind] = now.UTC().Format(time.RFC3339)
		return nil
	})
	if err != nil {
		return ""
	}
	return text
}

// noticeFor picks the notice for state: a pending once-only notice first,
// then the crash of a version cxt installed while automatic updates are off,
// once for each version, then a newer release cxt refused because it is not
// signed by a cxt release key or did not pass its checks, however automatic
// updates are set, then what keeps failing while a newer release exists,
// then the warning of automatic updates being off. The crash is said here,
// after a command, and not by the update step, which does not run at all
// when automatic updates are off for the computer or by CXT_AUTO_UPDATE.
func (s *SelfUpdateService) noticeFor(state domain.UpdateState, now time.Time) (kind, text string, once bool) {
	if state.Notice != nil && state.Notice.Text != "" {
		return "pending", state.Notice.Text, true
	}
	sw := s.switches()
	mode, _ := domain.AutomaticUpdateMode(sw)
	if crashedKind := "crashed-" + s.Running(); state.Noticed[crashedKind] == "" && s.crashedWhileOff(mode, state, now) {
		return crashedKind, domain.CrashedNotice(s.Running(), state.Previous.Version), false
	}
	shownToday := func(kind string) bool {
		at, ok := parseUpdateTime(state.Noticed[kind])
		return ok && now.Sub(at) < noticeEvery && !at.After(now)
	}
	// Each kind of build reads only what its own checks found: a release
	// build never what a go install build's module check named.
	facts := domain.UpdateFacts{Running: s.Running(), Kind: s.kind, State: state}
	if refused, outcome, ok := facts.RefusedRelease(); ok && !shownToday(string(outcome)) {
		// Never an install command: nothing verified this release.
		return string(outcome), domain.FailureNotice("", outcome, refused, s.Running(), "", state.LastReason, ""), false
	}
	if asked, ok := domain.ServerAsked(state, now); ok && now.Sub(asked) < noticeEvery && !shownToday("server-asked") {
		// Until a check found the newest release, `cxt update` is the answer.
		_, newer := facts.NewerRelease()
		return "server-asked", domain.ServerAskedNotice(s.Running(), newer || facts.NewestFound() == ""), false
	}
	newest, newer := facts.NewerRelease()
	if newer {
		outcome := state.LastOutcome
		switch {
		case s.kind == domain.BuildGoInstall:
			outcome = domain.OutcomeGoInstallNewer
		case outcome == domain.OutcomeGoInstallNewer:
			// A go install build's check, which says nothing to this one.
			outcome = ""
		}
		switch outcome {
		case domain.OutcomeDoesNotStart:
			kind := "does-not-start-" + newest
			if _, shown := state.Noticed[kind]; !shown {
				return kind, domain.FailureNotice("", outcome, newest, s.Running(), "", state.LastReason, ""), false
			}
		case domain.OutcomeCannotInstallHere, domain.OutcomeGoInstallNewer:
			if !shownToday(string(outcome)) {
				// A failure names the release it was about, which may be one
				// that did not verify, not the newest verified one.
				version := newest
				if state.LastNewest != "" && outcome != domain.OutcomeGoInstallNewer {
					version = state.LastNewest
				}
				target := s.installer.Inspect(context.Background(), true)
				return string(outcome), domain.FailureNotice(domain.PlatformGOOS(target.Platform), outcome, version, s.Running(), target.Path, state.LastReason, state.NewestSHA256), false
			}
		}
		// The warning offers `cxt update auto on`, which turns nothing on
		// where cxt installs updates only when a person asks.
		if mode == domain.UpdateCheckOnly && s.kind == domain.BuildRelease && sw.ManualOnly == "" && (sw.Consent == domain.ConsentOff || sw.ConsentDamaged) &&
			!shownToday("decline") && !answeredNoToday(sw, now) {
			return "decline", domain.DeclineWarning, false
		}
	}
	// No check has completed for a week: GitHub was never reached, it
	// answered and its release assets could not be read, or the check died
	// before it ended. A newer version GitHub named is said, since nothing
	// else says it.
	if mode != domain.UpdateNever {
		if since, reason, ok := domain.ChecksNotCompleted(state, now); ok && !shownToday("not-reached") {
			seen := ""
			if v, err := domain.ParseReleaseVersion(state.LastNewest); err == nil && v.Compare(s.running) > 0 {
				seen = v.String()
			}
			return "not-reached", domain.NotReachedNotice(since.UTC().Format("2006-01-02"), reason, seen), false
		}
	}
	return "", "", false
}

// answeredNoToday reports whether the answer no, or `cxt update auto off`,
// was given less than a day ago. Both print the decline warning themselves,
// so it counts as shown, also when another cxt held the update lock then
// and nothing marked it.
func answeredNoToday(sw domain.UpdateSwitches, now time.Time) bool {
	at := sw.ConsentAt
	return sw.Consent == domain.ConsentOff && !sw.ConsentDamaged && !at.IsZero() && now.Sub(at) < noticeEvery && !at.After(now.Add(time.Minute))
}

func parseUpdateTime(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

// NoteCrash records a recovered panic.
func (s *SelfUpdateService) NoteCrash(where string) {
	s.store.NoteCrash(where, s.Running(), s.now())
}

// NoteServerCode records that the server asked for a newer cxt, which makes
// the next check come early. Other codes change nothing.
func (s *SelfUpdateService) NoteServerCode(code string) {
	if !domain.UpdateSignalCodes[code] || s.kind == domain.BuildDev {
		return
	}
	now := s.now()
	_ = s.store.Update(context.Background(), false, func(state *domain.UpdateState) error {
		state.Version = domain.UpdateStateVersion
		state.ServerAskedAt = now.UTC().Format(time.RFC3339)
		return nil
	})
}
