package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// SelfUpdateService updates the cxt program itself. A release build checks
// once a day from the collector, or from `cxt git-hook update-check`, which a
// command a person ran starts when no check has run for two days, and
// installs a newer release only when the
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

// SetConsent stores the person's answer. A yes makes the collector's next
// run check, rather than a day after it last only looked. A no is answered
// with the decline warning right away (by the question or by
// `cxt update auto off`), so it counts as shown today.
func (s *SelfUpdateService) SetConsent(ctx context.Context, consent domain.UpdateConsent) error {
	if problem := s.store.HomeProblem(); problem != "" {
		return errors.New(problem)
	}
	if err := s.store.SetConsent(consent); err != nil {
		return err
	}
	now := s.now()
	_ = s.store.Update(ctx, false, func(state *domain.UpdateState) error {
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
// by itself is worth asking now. It is not asked while its answer cannot be
// stored, such as on a full disk: it would come back after every command.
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
	facts := domain.UpdateFacts{Running: s.Running(), Kind: s.kind, Path: target.Path, Mode: mode, Off: off,
		CannotInstall: target.Problem, State: state, Rosetta: target.Rosetta, SystemNote: sw.SystemNote}
	if s.kind != domain.BuildDev && s.store.HomeProblem() == "" {
		if err := s.store.WriteCheck(); err != nil {
			facts.WriteProblem = err.Error()
		}
	}
	facts.Crashed = mode != domain.UpdateInstall && s.crashed(state, s.now())
	return facts
}

// crashed reports whether the version cxt installed crashed twice since.
func (s *SelfUpdateService) crashed(state domain.UpdateState, now time.Time) bool {
	return s.kind == domain.BuildRelease && state.Installed != nil && state.Installed.To == s.Running() &&
		domain.RollBackAfterCrashes(state, s.Running(), s.store.Crashes(), now)
}

// CheckOverdue reports whether a command a person ran should start the
// update check in the background: automatic updates may at least look, no
// check has run for two days, as where no collector runs, and the check could
// keep what it finds (not on a full disk, where it would only start again).
func (s *SelfUpdateService) CheckOverdue() bool {
	if s.kind == domain.BuildDev {
		return false
	}
	if mode, _ := domain.AutomaticUpdateMode(s.switches()); mode == domain.UpdateNever {
		return false
	}
	return domain.UpdateOverdue(s.store.Load(), s.now()) && s.store.WriteCheck() == nil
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
// version that crashed twice is only said once, with `cxt update --undo`.
//
// What is due is kept before it is done: the next check is set an hour ahead
// first. When that cannot be saved (a full disk, a ~/.cxt/update that cannot
// be written), nothing is done, rather than the whole check, GitHub and the
// download included, on every collector run.
func (s *SelfUpdateService) Automatic(ctx context.Context) bool {
	if s.kind == domain.BuildDev {
		return false
	}
	mode, _ := domain.AutomaticUpdateMode(s.switches())
	if mode == domain.UpdateNever {
		return false
	}
	now := s.now()
	running := s.Running()
	rollbackDue := func(state domain.UpdateState) bool {
		return mode == domain.UpdateInstall && s.crashed(state, now) && domain.RollbackRetryDue(state, running, now)
	}
	crashNoticeDue := func(state domain.UpdateState) bool {
		_, said := state.Noticed["crashed-"+running]
		return mode != domain.UpdateInstall && state.Previous != nil && !said && s.crashed(state, now)
	}
	if state := s.store.Load(); !rollbackDue(state) && !crashNoticeDue(state) && !domain.UpdateDue(state, now) {
		return false
	}
	var rollback, check bool
	err := s.store.Update(ctx, false, func(state *domain.UpdateState) error {
		rollback, check = rollbackDue(*state), domain.UpdateDue(*state, now)
		crashNotice := crashNoticeDue(*state)
		if !rollback && !check && !crashNotice {
			return errNothingDue
		}
		state.Version = domain.UpdateStateVersion
		if crashNotice {
			if state.Noticed == nil {
				state.Noticed = map[string]string{}
			}
			state.Noticed["crashed-"+running] = now.UTC().Format(time.RFC3339)
			state.Notice = &domain.UpdateNotice{Kind: "crashed", Text: domain.CrashedNotice(running, state.Previous.Version)}
		}
		if check {
			state.LastCheck = now.UTC().Format(time.RFC3339)
			state.NextCheck = now.Add(time.Hour).UTC().Format(time.RFC3339)
		}
		return nil
	})
	if err != nil {
		return false
	}
	if rollback && s.rollBack(ctx) {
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
		return report, fmt.Errorf("this is a development build of cxt, which cxt does not update; install a release with: %s", domain.InstallScriptLine)
	case domain.BuildGoInstall:
		return s.moduleCheck(ctx, kind, report)
	}
	target := s.installer.Inspect(ctx, kind.automatic())
	report.Path = target.Path
	var failure error
	err := s.store.Update(ctx, !kind.automatic(), func(state *domain.UpdateState) error {
		now := s.now()
		if kind == attemptManual {
			state.Skip = ""
		}
		report, failure = s.attemptLocked(ctx, kind, target, state, report, now)
		s.record(state, &report, failure, now)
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
	text, signatures, err := s.source.Statement(ctx, newest.Tag())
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
	statement, err := domain.ParseReleaseStatement(text)
	if err != nil {
		return report, domain.UpdateFailed(domain.OutcomeVerification, "release statement", "%v", err)
	}
	if err := statement.MatchesTag(newest.Tag()); err != nil || statement.Version.Compare(newest) != 0 {
		return report, domain.UpdateFailed(domain.OutcomeVerification, "release statement", "the statement is for %s, not for %s", statement.Tag, newest.Tag())
	}
	report.AutoAfter = statement.AutoAfter
	report.NewestSHA256 = statement.Binaries[target.Platform]
	state.Newest, state.NewestAutoAfter, state.NewestSHA256 = newest.String(), statement.AutoAfter.UTC().Format(time.RFC3339), report.NewestSHA256
	switch {
	case kind == attemptCheck || kind == attemptAutomaticLook:
		report.Outcome = domain.OutcomeNewerAvailable
		return report, nil
	case kind == attemptAutomatic && !statement.AutomaticInstallAllowed(now):
		report.Outcome = domain.OutcomeWaiting
		report.Reason = "it may be installed automatically after " + statement.AutoAfter.UTC().Format(time.RFC3339)
		return report, nil
	case target.Problem != "":
		return report, domain.UpdateFailed(domain.OutcomeCannotInstallHere, "", "%s", target.Problem)
	case kind == attemptAutomatic && state.DoesNotStart == newest.String():
		report.Outcome, report.Reason = domain.OutcomeSkipped, fmt.Sprintf("%s did not start on this computer", newest)
		return report, nil
	}
	archive, binary := statement.Archives[target.Platform], statement.Binaries[target.Platform]
	if archive == "" || binary == "" {
		return report, domain.UpdateFailed(domain.OutcomeCannotInstallHere, "", "release %s has no build for %s", newest.Tag(), target.Platform)
	}
	asset := domain.ReleaseArchiveName(target.Platform)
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
		if _, ok := parseUpdateTime(state.FailingSince); !ok {
			state.FailingSince = now.UTC().Format(time.RFC3339)
		}
		next = domain.TemporaryRetry(state.FailingSince, now)
	} else {
		state.FailingSince = ""
	}
	state.NextCheck = next.UTC().Format(time.RFC3339)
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
// with a notice the first time, and reports false.
func (s *SelfUpdateService) rollBack(ctx context.Context) bool {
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
// then what keeps failing while a newer release exists, then the warning of
// automatic updates being off.
func (s *SelfUpdateService) noticeFor(state domain.UpdateState, now time.Time) (kind, text string, once bool) {
	if state.Notice != nil && state.Notice.Text != "" {
		return "pending", state.Notice.Text, true
	}
	shownToday := func(kind string) bool {
		at, ok := parseUpdateTime(state.Noticed[kind])
		return ok && now.Sub(at) < noticeEvery && !at.After(now)
	}
	// Each kind of build reads only what its own checks found: a release
	// build never what a go install build's module check named.
	facts := domain.UpdateFacts{Running: s.Running(), Kind: s.kind, State: state}
	if asked, ok := parseUpdateTime(state.ServerAskedAt); ok && now.Sub(asked) < noticeEvery && !shownToday("server-asked") {
		// Until a check found the newest release, `cxt update` is the answer.
		_, newer := facts.NewerRelease()
		return "server-asked", domain.ServerAskedNotice(s.Running(), newer || facts.NewestFound() == ""), false
	}
	newest, newer := facts.NewerRelease()
	mode, _ := domain.AutomaticUpdateMode(s.switches())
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
				return kind, domain.FailureNotice(outcome, newest, s.Running(), "", state.LastReason, ""), false
			}
		case domain.OutcomeUnknownSigner, domain.OutcomeVerification, domain.OutcomeCannotInstallHere, domain.OutcomeGoInstallNewer:
			if !shownToday(string(outcome)) {
				// A failure names the release it was about, which may be one
				// that did not verify, not the newest verified one.
				version := newest
				if state.LastNewest != "" && outcome != domain.OutcomeGoInstallNewer {
					version = state.LastNewest
				}
				target := s.installer.Inspect(context.Background(), true)
				return string(outcome), domain.FailureNotice(outcome, version, s.Running(), target.Path, state.LastReason, state.NewestSHA256), false
			}
		}
		if mode == domain.UpdateCheckOnly && s.kind == domain.BuildRelease {
			if consent, damaged := s.Consent(); (consent == domain.ConsentOff || damaged) && !shownToday("decline") {
				return "decline", domain.DeclineWarning, false
			}
		}
	}
	// No check has completed for a week: GitHub was never reached, or it
	// answered and its release assets could not be read. A newer version it
	// named is said, since nothing else says it.
	if mode != domain.UpdateNever {
		if since, ok := parseUpdateTime(state.FailingSince); ok && now.Sub(since) > 7*24*time.Hour && !shownToday("not-reached") {
			seen := ""
			if v, err := domain.ParseReleaseVersion(state.LastNewest); err == nil && v.Compare(s.running) > 0 {
				seen = v.String()
			}
			return "not-reached", domain.NotReachedNotice(since.UTC().Format("2006-01-02"), state.LastReason, seen), false
		}
	}
	return "", "", false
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
