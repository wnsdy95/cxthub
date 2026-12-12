package domain

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// BuildKind says how the running cxt was built, which decides what updating
// it means.
type BuildKind string

const (
	// BuildRelease is a release archive: main.version is X.Y.Z or X.Y.Z-rc.N.
	// It installs newer signed releases.
	BuildRelease BuildKind = "release"
	// BuildGoInstall is `go install ...@vX.Y.Z`. It is never replaced; cxt
	// only says when the module proxy has a newer version.
	BuildGoInstall BuildKind = "go-install"
	// BuildDev is everything else: a local build, a snapshot, a
	// pseudo-version or a changed checkout. It is never checked.
	BuildDev BuildKind = "dev"
)

// BuildKindOf classifies the running build from the version a release build
// sets (ldflag) and the module version Go recorded.
func BuildKindOf(ldflag, moduleVersion string) (BuildKind, ReleaseVersion) {
	if ldflag != "dev" {
		if v, err := ParseReleaseVersion(ldflag); err == nil && !strings.HasPrefix(ldflag, "v") {
			return BuildRelease, v
		}
		return BuildDev, ReleaseVersion{}
	}
	if v, ok := StableReleaseTag(moduleVersion); ok {
		return BuildGoInstall, v
	}
	return BuildDev, ReleaseVersion{}
}

// UpdateConsent is the person's answer to "Install cxt updates
// automatically?", kept in ~/.cxt/update-auto. Only the person's answer or
// `cxt update auto on|off` writes it.
type UpdateConsent string

const (
	ConsentUnanswered UpdateConsent = ""
	ConsentOn         UpdateConsent = "on"
	ConsentOff        UpdateConsent = "off"
)

// ParseUpdateConsent reads ~/.cxt/update-auto. A file that says neither on
// nor off counts as off, and damaged is true.
func ParseUpdateConsent(raw []byte) (consent UpdateConsent, damaged bool) {
	switch strings.TrimSpace(string(raw)) {
	case "on":
		return ConsentOn, false
	case "off":
		return ConsentOff, false
	}
	return ConsentOff, true
}

// UpdateSwitches is everything that decides whether automatic updates run,
// read without the network.
type UpdateSwitches struct {
	Kind BuildKind
	// SystemOff is true when /etc/cxt/update.json, owned by root, says
	// anything but {"auto":"on"}: it can only turn updates off, so a file
	// that does not read exactly counts as off.
	SystemOff bool
	// SystemNote says why /etc/cxt/update.json was ignored or counted as off
	// although it does not say {"auto":"off"}; empty when there is nothing
	// to say.
	SystemNote string
	// SystemSwitch names the switch SystemOff and SystemNote come from when
	// it is not /etc/cxt/update.json: on Windows, the registry value
	// SystemPolicyValue. Empty means SystemSwitchPath.
	SystemSwitch string
	// ManualOnly says why cxt installs updates only when a person runs
	// `cxt update` on this system, never by itself; empty where it may. It
	// keeps automatic updating to looking, and the consent question unasked.
	ManualOnly string
	// Consent is the person's answer; ConsentDamaged when the file could
	// not be read as one. ConsentAt is when the answer was given (the
	// file's modification time, which only an answer sets); zero when
	// nobody answered or the file is damaged.
	Consent        UpdateConsent
	ConsentDamaged bool
	ConsentAt      time.Time
	// Env is CXT_AUTO_UPDATE and CI the CI variable, as set.
	Env, CI string
	// Root is true when cxt runs with effective user id 0.
	Root bool
	// StateProblem says why ~/.cxt or ~/.cxt/update cannot be used, such as
	// being owned by another user; empty when they can.
	StateProblem string
}

// UpdateMode is what automatic updating may do.
type UpdateMode int

const (
	// UpdateNever: no check at all.
	UpdateNever UpdateMode = iota
	// UpdateCheckOnly: look once a day whether a newer release exists, so
	// that cxt can say so, and install nothing.
	UpdateCheckOnly
	// UpdateInstall: check once a day and install signed releases.
	UpdateInstall
)

func envSwitch(value string) (on, off bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "on", "1", "true", "yes":
		return true, false
	case "off", "0", "false", "no":
		return false, true
	}
	return false, false
}

// AutomaticUpdateMode decides what the collector's daily update step may do,
// and why not more. Every off switch wins. CXT_AUTO_UPDATE=on stands in only
// for an answer nobody gave, and overrides CI: the person's own answer, and a
// damaged answer file, which counts as off, always win over it.
func AutomaticUpdateMode(sw UpdateSwitches) (UpdateMode, string) {
	envOn, envOff := envSwitch(sw.Env)
	switch {
	case sw.Kind == BuildDev:
		return UpdateNever, "this is a development build of cxt, which is never updated"
	case sw.SystemOff:
		return UpdateNever, "automatic updates are turned off for this computer in " + SystemSwitchName(sw.SystemSwitch)
	case envOff:
		return UpdateNever, "CXT_AUTO_UPDATE turns automatic updates off"
	case !envOn && sw.CI != "" && !strings.EqualFold(sw.CI, "false"):
		return UpdateNever, "automatic updates are off in CI (CXT_AUTO_UPDATE=on turns them on)"
	case sw.Root:
		return UpdateNever, "cxt never updates itself automatically as root"
	case sw.StateProblem != "":
		return UpdateNever, sw.StateProblem
	case sw.Kind == BuildGoInstall:
		return UpdateCheckOnly, "this cxt was built with go install, which cxt does not replace"
	case sw.ManualOnly != "":
		return UpdateCheckOnly, sw.ManualOnly
	case sw.ConsentDamaged:
		return UpdateCheckOnly, "~/.cxt/update-auto cannot be read, so it counts as off (set it again: cxt update auto on|off)"
	case sw.Consent == ConsentOff:
		why := "automatic updates are turned off (cxt update auto on)"
		if envOn {
			why += "; CXT_AUTO_UPDATE=on does not override that answer"
		}
		return UpdateCheckOnly, why
	case sw.Consent == ConsentUnanswered && !envOn:
		return UpdateCheckOnly, "nobody has answered whether cxt may install updates automatically yet (cxt update auto on|off)"
	}
	return UpdateInstall, ""
}

// UpdateOutcome is how an update check ended.
type UpdateOutcome string

const (
	OutcomeUpToDate          UpdateOutcome = "up-to-date"
	OutcomeInstalled         UpdateOutcome = "installed"
	OutcomeNewerAvailable    UpdateOutcome = "newer-available"
	OutcomeWaiting           UpdateOutcome = "waiting-for-auto-after"
	OutcomeTemporary         UpdateOutcome = "temporary-failure"
	OutcomeUnsigned          UpdateOutcome = "unsigned"
	OutcomeUnknownSigner     UpdateOutcome = "unknown-signer"
	OutcomeVerification      UpdateOutcome = "verification-failed"
	OutcomeDoesNotStart      UpdateOutcome = "does-not-start-here"
	OutcomeCannotInstallHere UpdateOutcome = "cannot-install-here"
	OutcomeSkipped           UpdateOutcome = "skipped"
	OutcomeNotThisProgram    UpdateOutcome = "no-longer-this-program"
	OutcomeRolledBack        UpdateOutcome = "rolled-back"
	OutcomeGoInstallNewer    UpdateOutcome = "go-install-newer"
)

// UpdateFailure is a failed step of an update, with its outcome. Nothing
// was changed when it is returned.
type UpdateFailure struct {
	Outcome UpdateOutcome
	// Step names what failed, such as "archive checksum".
	Step   string
	Reason string
}

func (f *UpdateFailure) Error() string {
	if f.Step != "" && f.Reason != "" {
		return f.Step + ": " + f.Reason
	}
	return f.Step + f.Reason
}

// UpdateFailed makes an UpdateFailure.
func UpdateFailed(outcome UpdateOutcome, step, format string, args ...any) *UpdateFailure {
	return &UpdateFailure{Outcome: outcome, Step: step, Reason: fmt.Sprintf(format, args...)}
}

// UpdateStateVersion is the layout of ~/.cxt/update/update.json.
const UpdateStateVersion = 1

// UpdateState is what cxt remembers about updating on this computer, in
// ~/.cxt/update/update.json. It is written only under the update lock, as a
// whole file renamed into place. A damaged file counts as empty.
type UpdateState struct {
	Version int `json:"version"`
	// Skip is a version automatic updates do not install: one put back by
	// `cxt update --undo` or after crashes.
	Skip string `json:"skip,omitempty"`
	// LastCheck and NextCheck are RFC 3339 times; LastOutcome and LastReason
	// say how the last check ended.
	LastCheck   string        `json:"last_check,omitempty"`
	NextCheck   string        `json:"next_check,omitempty"`
	LastOutcome UpdateOutcome `json:"last_outcome,omitempty"`
	LastReason  string        `json:"last_reason,omitempty"`
	// LastNewest is the newest release the last check looked at, verified or
	// not: the one a failure names.
	LastNewest string `json:"last_newest,omitempty"`
	// FailingSince is when the checks began not to complete: the first one
	// since the last check that completed, whatever it found, that ended in
	// a temporary failure or never said how it ended. It is empty while the
	// checks complete. A check that reached GitHub but could not read the
	// release assets has not completed.
	FailingSince string `json:"failing_since,omitempty"`
	// UnfinishedSince is when the update step saved as started the first of
	// the checks since that have not said how they ended; a check that says
	// so clears it. One older than any check runs is a check that crashed
	// or was stopped.
	UnfinishedSince string `json:"unfinished_since,omitempty"`
	// Newest is the newest release a release build's check found and
	// verified, NewestAutoAfter when it may be installed automatically, and
	// NewestSHA256 the sha256 its signed statement gives for this
	// computer's program.
	Newest          string `json:"newest,omitempty"`
	NewestAutoAfter string `json:"newest_auto_after,omitempty"`
	NewestSHA256    string `json:"newest_sha256,omitempty"`
	// ModuleNewest is the newest version the Go module proxy named to a
	// go install build. Nothing verified it, so a release build never reads
	// it: both kinds of cxt can share this file.
	ModuleNewest string `json:"module_newest,omitempty"`
	// ServerAskedAt is when the server last said it needs a newer cxt. A
	// check forgets one dated in the future (see ServerAsked).
	ServerAskedAt string `json:"server_asked_at,omitempty"`
	// DoesNotStart is a version that did not start on this computer; it is
	// tried again at the next release or by `cxt update`.
	DoesNotStart string            `json:"does_not_start,omitempty"`
	Installed    *UpdateInstalled  `json:"installed,omitempty"`
	Previous     *UpdatePrevious   `json:"previous,omitempty"`
	Notice       *UpdateNotice     `json:"notice,omitempty"`
	Noticed      map[string]string `json:"noticed,omitempty"`
	// RollbackFailed is the last rollback after crashes that could not be
	// done; it is tried again a day later at the earliest.
	RollbackFailed *UpdateRollbackFailure `json:"rollback_failed,omitempty"`
}

// UpdateRollbackFailure is a rollback after crashes that could not be done.
type UpdateRollbackFailure struct {
	// Version is the version that crashed, and Previous the one that could
	// not be put back.
	Version  string `json:"version"`
	Previous string `json:"previous"`
	Reason   string `json:"reason"`
	At       string `json:"at"`
}

// rollbackRetryEvery is how often a rollback that failed is tried again.
const rollbackRetryEvery = 24 * time.Hour

// RollbackRetryDue reports whether a rollback of running may be tried at now:
// none failed for it yet, or the last failure is a day old.
func RollbackRetryDue(st UpdateState, running string, now time.Time) bool {
	failed := st.RollbackFailed
	if failed == nil || failed.Version != running {
		return true
	}
	at, ok := parseTime(failed.At)
	return !ok || at.After(now) || now.Sub(at) >= rollbackRetryEvery
}

// UpdateInstalled is the last install cxt made by itself or by `cxt update`.
type UpdateInstalled struct {
	From   string `json:"from"`
	To     string `json:"to"`
	At     string `json:"at"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	// ArchSwitched is true when an amd64 cxt under Rosetta was replaced
	// with the Apple silicon build.
	ArchSwitched bool `json:"arch_switched,omitempty"`
	// Automatic is true when the collector installed it.
	Automatic bool `json:"automatic,omitempty"`
}

// UpdatePrevious is the program an install replaced, kept for
// `cxt update --undo` and the rollback after crashes.
type UpdatePrevious struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Path    string `json:"path"`
}

// UpdateNotice is a message shown once, after the next interactive command.
type UpdateNotice struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

func parseTime(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

// UpdateDue reports whether the daily check is due at now. A check is due
// when its time has come, when the server asked for a newer cxt after the
// last check and that check is at least an hour old, and when the clock
// moved: a last check in the future, or a next check more than three days
// ahead.
func UpdateDue(st UpdateState, now time.Time) bool {
	due, _ := updateDue(st, now)
	return due
}

// updateDue is UpdateDue, and whether the check is due early: for a reason
// other than the time of the ordinary daily check having come. It is early
// when no check ever ran, when nothing says when the next one is (a yes
// clears it), when the clock moved, when the server asked for a newer cxt
// after the last check, and when the check due is the retry of one that
// could not be completed.
func updateDue(st UpdateState, now time.Time) (due, early bool) {
	last, hasLast := parseTime(st.LastCheck)
	next, hasNext := parseTime(st.NextCheck)
	switch {
	case !hasLast || !hasNext:
		return true, true
	case last.After(now.Add(time.Minute)) || next.After(now.Add(72*time.Hour)):
		return true, true
	case serverAskedSince(st, last, now):
		return true, true
	case !now.Before(next):
		return true, st.LastOutcome == OutcomeTemporary
	}
	return false, false
}

// YesSinceLastCheck reports whether the person turned automatic updates on
// (a yes to the question, or `cxt update auto on`) after the last check
// began. That check could not install, and a yes that could not clear the
// next check, while another cxt held the update lock, is still answered by
// a check right away: the check is due early. An answer dated after now, as
// by a clock that was ahead, does not count until now reaches it. Times are
// compared to the second, as the state keeps them.
func YesSinceLastCheck(sw UpdateSwitches, st UpdateState, now time.Time) bool {
	if sw.Consent != ConsentOn || sw.ConsentDamaged || sw.ConsentAt.IsZero() || sw.ConsentAt.After(now) {
		return false
	}
	last, ok := parseTime(st.LastCheck)
	return !ok || sw.ConsentAt.Truncate(time.Second).After(last)
}

// serverAskedSince reports whether the server asked for a newer cxt after
// the last check, and that check is at least an hour old.
func serverAskedSince(st UpdateState, last, now time.Time) bool {
	asked, ok := ServerAsked(st, now)
	return ok && asked.After(last) && now.Sub(last) >= time.Hour
}

// ServerAsked is when the server last asked for a newer cxt. A time more
// than a minute after now does not count: a clock that was ahead kept it,
// and it would make every check come early, and repeat the server's notice,
// until the clock reached it.
func ServerAsked(st UpdateState, now time.Time) (time.Time, bool) {
	asked, ok := parseTime(st.ServerAskedAt)
	return asked, ok && !asked.After(now.Add(time.Minute))
}

// TemporaryRetry is when the check after a temporary failure is due: an hour
// later, and six hours later once the failures have lasted a day, so that a
// network that never lets cxt reach the releases is not asked every hour for
// ever. failingSince is UpdateState.FailingSince.
func TemporaryRetry(failingSince string, now time.Time) time.Time {
	if since, ok := parseTime(failingSince); ok && !since.After(now) && now.Sub(since) >= 24*time.Hour {
		return now.Add(6 * time.Hour)
	}
	return now.Add(time.Hour)
}

// updateOverdueAfter is how old the last check must be before a command a
// person runs starts the ordinary daily one: the collector checks once a day
// where it runs.
const updateOverdueAfter = 48 * time.Hour

// UpdateOverdue reports whether a command a person runs should start the
// check in the background: it is due early (none ever ran, a yes, the server
// asked for a newer cxt, the retry of a check that could not be completed,
// or the clock moved), or the ordinary daily check is due and no check has
// run for two days. That is what keeps the checks going where no collector
// runs: the automatic upload is off (segments.auto), no server is
// configured, or no repository is set up. Where a collector runs, it makes
// the ordinary daily check itself; the update lock keeps two checks from
// running at once.
func UpdateOverdue(st UpdateState, now time.Time) bool {
	due, early := updateDue(st, now)
	if !due || early {
		return due
	}
	last, _ := parseTime(st.LastCheck)
	return now.Sub(last) >= updateOverdueAfter
}

// UpdateNotCompletedFor is how long no check has completed before cxt says
// so, in a notice and in doctor.
const UpdateNotCompletedFor = 7 * 24 * time.Hour

// updateCheckRunsAtMost is longer than any update check runs: the
// collector and `cxt git-hook update-check` stop theirs after five minutes.
const updateCheckRunsAtMost = 15 * time.Minute

// ChecksNotCompleted is since when no update check has completed, and why,
// once that has lasted UpdateNotCompletedFor at now; ok is false otherwise.
// The reason is that the checks stopped before they ended (they crashed or
// were stopped) when one started longer ago than any check runs and none
// has said how it ended since; otherwise it is the reason of the last
// check, which failed. A check that is running is not taken for one that
// stopped.
func ChecksNotCompleted(st UpdateState, now time.Time) (since time.Time, reason string, ok bool) {
	since, ok = parseTime(st.FailingSince)
	if !ok || now.Sub(since) <= UpdateNotCompletedFor {
		return time.Time{}, "", false
	}
	started, unfinished := parseTime(st.UnfinishedSince)
	stopped := unfinished && (now.Sub(started) >= updateCheckRunsAtMost || started.After(now.Add(time.Minute)))
	if !stopped && st.LastOutcome == OutcomeTemporary && st.LastReason != "" {
		return since, st.LastReason, true
	}
	return since, "the check stopped before it ended (it crashed or was stopped)", true
}

// NextUpdateCheck is when the check after one that ended with outcome is
// due. jitter, between zero and two hours, spreads computers apart. A
// release waiting for its auto-after is looked at again soon after that
// time, and at the latest after a day.
func NextUpdateCheck(outcome UpdateOutcome, now time.Time, jitter time.Duration, autoAfter time.Time) time.Time {
	day := now.Add(24*time.Hour + jitter)
	switch outcome {
	case OutcomeTemporary:
		return now.Add(time.Hour)
	case OutcomeWaiting:
		if at := autoAfter.Add(jitter); at.Before(day) && at.After(now) {
			return at
		}
		if !autoAfter.After(now) {
			return now.Add(time.Hour)
		}
	}
	return day
}

// UpdateCrash is one recovered panic, as ~/.cxt/update/crashes keeps it: a
// line "<where> <version> <RFC 3339 time>".
type UpdateCrash struct {
	Where   string
	Version string
	At      time.Time
}

// ParseUpdateCrashes reads the crash log; lines it cannot read are skipped.
func ParseUpdateCrashes(raw []byte) []UpdateCrash {
	var out []UpdateCrash
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		at, ok := parseTime(fields[2])
		if !ok {
			continue
		}
		out = append(out, UpdateCrash{Where: fields[0], Version: fields[1], At: at})
	}
	return out
}

// UpdateCrashLine is the line the crash log keeps for one crash.
func UpdateCrashLine(where, version string, at time.Time) string {
	return fmt.Sprintf("%s %s %s\n", where, version, at.UTC().Format(time.RFC3339))
}

// crashRollbackWindow and crashRollbackCount: two recovered panics, of the
// collector or of an agent hook, within seven days of a version cxt
// installed put the previous program back.
const (
	crashRollbackWindow = 7 * 24 * time.Hour
	crashRollbackCount  = 2
	// crashKeepPerPlace is how many lines the crash log keeps for each
	// place when it is pruned.
	crashKeepPerPlace = 64
)

// crashCounts reports whether a crash of where counts toward the rollback.
func crashCounts(where string) bool { return where == "collector" || where == "hook" }

// PruneUpdateCrashes keeps what the rollback can still use: the crashes of
// the last seven days, at most the newest 64 of each place, in their order.
func PruneUpdateCrashes(crashes []UpdateCrash, now time.Time) []UpdateCrash {
	perPlace := map[string]int{}
	keep := make([]bool, len(crashes))
	for i := len(crashes) - 1; i >= 0; i-- {
		c := crashes[i]
		if now.Sub(c.At) > crashRollbackWindow || c.At.After(now.Add(time.Hour)) || perPlace[c.Where] >= crashKeepPerPlace {
			continue
		}
		perPlace[c.Where]++
		keep[i] = true
	}
	var out []UpdateCrash
	for i, c := range crashes {
		if keep[i] {
			out = append(out, c)
		}
	}
	return out
}

// RollBackAfterCrashes reports whether the running version should be
// replaced by the previous program: cxt installed it within the last seven
// days, the previous program is kept, and its collector or its agent hooks
// panicked at least twice since then. A version installed by hand is never
// rolled back.
func RollBackAfterCrashes(st UpdateState, running string, crashes []UpdateCrash, now time.Time) bool {
	if st.Installed == nil || st.Previous == nil || st.Installed.To != running {
		return false
	}
	at, ok := parseTime(st.Installed.At)
	if !ok || now.Sub(at) > crashRollbackWindow {
		return false
	}
	n := 0
	for _, c := range crashes {
		if crashCounts(c.Where) && c.Version == running && !c.At.Before(at) && now.Sub(c.At) <= crashRollbackWindow {
			n++
		}
	}
	return n >= crashRollbackCount
}

// Server error codes that mean the server needs a newer cxt. Only these two
// make cxt check early: unsupported_document_identity and
// unsupported_cir_version can also mean the server is older than this cxt.
var (
	UpdateSignalCodes = map[string]bool{"document_identity_upgrade_required": true, "cxt_upgrade_required": true}
	TwoWayCodes       = map[string]bool{"unsupported_document_identity": true, "unsupported_cir_version": true}
)

// UpdateFacts is what doctor reads about updating on this computer, with no
// network.
type UpdateFacts struct {
	Running string
	Kind    BuildKind
	// GOOS is the system the program runs on, which names the form of an
	// install command.
	GOOS string
	// Path is the running program; LastCollectorPath the program of the
	// collector's last run in this repository; HookScriptPath the program
	// this repository's Git hook scripts run.
	Path, LastCollectorPath, HookScriptPath string
	// Mode and Off are AutomaticUpdateMode's answer.
	Mode UpdateMode
	Off  string
	// CannotInstall says why this cxt cannot replace its program; empty when
	// it can.
	CannotInstall string
	State         UpdateState
	// Rosetta is true for an amd64 cxt running under Rosetta.
	Rosetta bool
	// SystemNote and SystemSwitch are UpdateSwitches'.
	SystemNote, SystemSwitch string
	// WriteProblem says why cxt cannot write under ~/.cxt now, such as a full
	// disk, a read-only home folder or a file system that does not lock
	// files; empty when it can. WriteNoLocks is true for the last.
	WriteProblem string
	WriteNoLocks bool
	// WriteRefused says why this process cannot write under ~/.cxt when the
	// system refused a write that the permissions allow (a read-only file
	// system, or a coding agent's sandbox) while the state shows that cxt
	// saved it in the last two days, at LastSaved (RFC 3339): only this
	// process is kept from writing, and WriteProblem is empty.
	WriteRefused, LastSaved string
	// InstallRefused says why this process cannot replace its program when
	// the system refuses it a write to the program's folder that the
	// folder's permissions allow, while WriteRefused is set: the same
	// sandbox keeps this process from both, and CannotInstall is empty, since
	// the person's own commands may replace it.
	InstallRefused string
	// Crashed is true when the version cxt installed crashed twice and
	// automatic updates are off, so cxt did not put the previous one back;
	// false when cxt tried and could not (RollbackFailed says that).
	Crashed bool
	// NotCompletedSince is the day (YYYY-MM-DD) since which no update check
	// has completed, once that has lasted a week, and NotCompletedReason
	// why; both are empty otherwise.
	NotCompletedSince, NotCompletedReason string
}

// RefusedRelease is the release the last check of a release build refused
// (LastNewest) because its statement is not signed by a key cxt trusts
// (unknown signer), because it has no signed statement at all (unsigned), or
// because it did not pass a check (verification failed), when that release
// is newer than the running version; ok is false otherwise. It is said
// whether or not a newer release ever verified, and however automatic
// updates are set: it may be a release someone published without a release
// key, or one that a release key this cxt does not know yet signed. Only
// releases before v0.3.2, which have no updater and are older than any cxt
// that reads this, were published unsigned: every later one is signed before
// it is published (docs/RELEASING.md).
func (f UpdateFacts) RefusedRelease() (version string, outcome UpdateOutcome, ok bool) {
	outcome = f.State.LastOutcome
	if f.Kind != BuildRelease || (outcome != OutcomeUnknownSigner && outcome != OutcomeUnsigned && outcome != OutcomeVerification) {
		return "", "", false
	}
	version = f.State.LastNewest
	if version == "" {
		version = f.State.Newest
	}
	refused, err := ParseReleaseVersion(version)
	if err != nil {
		return "", "", false
	}
	running, err := ParseReleaseVersion(f.Running)
	if err != nil || refused.Compare(running) <= 0 {
		return "", "", false
	}
	return refused.String(), outcome, true
}

// NewestFound is the newest version the checks of this kind of build found:
// a verified release for a release build, the module proxy's version for a
// go install build. A release build never reads what a go install build
// found, which nothing verified.
func (f UpdateFacts) NewestFound() string {
	if f.Kind == BuildGoInstall {
		return f.State.ModuleNewest
	}
	return f.State.Newest
}

// NewerRelease reports whether the newest version the checks of this kind of
// build found is newer than the running version.
func (f UpdateFacts) NewerRelease() (string, bool) {
	newest, err := ParseReleaseVersion(f.NewestFound())
	if err != nil {
		return "", false
	}
	running, err := ParseReleaseVersion(f.Running)
	if err != nil {
		return "", false
	}
	return newest.String(), newest.Compare(running) > 0
}

// UpdateFindings are what doctor says about updating cxt.
func UpdateFindings(f UpdateFacts) []SegmentFinding {
	var out []SegmentFinding
	newest, newer := f.NewerRelease()
	refused, refusedOutcome, isRefused := f.RefusedRelease()
	switch {
	case isRefused:
		// Before a verified newer release: automatic updates and
		// `cxt update` take the newest release, which is this one.
		out = append(out, SegmentFinding{Code: "cxt-update-failing", Problem: true, What: RefusedWhat(refusedOutcome, refused, f.State.LastReason),
			Why: refusedWhy(refusedOutcome), Fix: "cxt update --check"})
	case !newer:
	case f.Kind == BuildGoInstall:
		out = append(out, SegmentFinding{Code: "cxt-update-available", What: fmt.Sprintf("cxt %s is out; this cxt was built with go install (%s)", newest, f.Running),
			Fix: "go install github.com/wnsdy95/cxthub-cli/cmd/cxt@latest"})
	case f.State.LastOutcome == OutcomeCannotInstallHere || f.CannotInstall != "":
		reason := f.CannotInstall
		if reason == "" {
			reason = f.State.LastReason
		}
		fix := PinnedInstallLine(f.GOOS, newest, f.State.NewestSHA256)
		if fix == "" {
			fix = "cxt update --check"
		}
		out = append(out, SegmentFinding{Code: "cxt-update-failing", Problem: true, What: fmt.Sprintf("cxt %s is out, and this cxt cannot replace %s: %s", newest, f.Path, reason),
			Why: "without the latest cxt, uploads can stop when the server changes", Fix: fix})
	default:
		why := "it is installed automatically once its waiting time has passed"
		fix := "cxt update"
		switch {
		case f.Mode != UpdateInstall:
			why = f.Off
		case f.State.LastOutcome == OutcomeDoesNotStart:
			why = "it did not start on this computer: " + f.State.LastReason
		}
		out = append(out, SegmentFinding{Code: "cxt-update-available", What: fmt.Sprintf("cxt %s is out; this computer runs %s", newest, f.Running), Why: why, Fix: fix})
	}
	if f.State.LastOutcome == OutcomeRolledBack {
		out = append(out, SegmentFinding{Code: "cxt-update-failing", Problem: true, What: "cxt put the previous program back: " + f.State.LastReason,
			Why: "the version it installed crashed in the background collector or an agent hook", Fix: "cxt update --check"})
	}
	if failed := f.State.RollbackFailed; failed != nil && failed.Version == f.Running {
		why := "cxt keeps checking for a fixed release and installs it"
		if f.Mode != UpdateInstall {
			why = "automatic updates are off, so nothing installs a fixed release by itself; run cxt update once one is out"
		}
		out = append(out, SegmentFinding{Code: "cxt-update-failing", Problem: true,
			What: fmt.Sprintf("cxt %s crashed twice, and cxt could not put %s back: %s", failed.Version, failed.Previous, failed.Reason),
			Why:  why, Fix: "cxt update"})
	}
	if f.Crashed && f.State.Previous != nil {
		out = append(out, SegmentFinding{Code: "cxt-update-failing", Problem: true,
			What: fmt.Sprintf("cxt %s crashed twice on this computer (in the background collector or an agent hook)", f.Running),
			Why:  fmt.Sprintf("automatic updates are off, so cxt did not put %s back by itself", f.State.Previous.Version), Fix: "cxt update --undo"})
	}
	if f.NotCompletedSince != "" && f.Kind != BuildDev {
		out = append(out, SegmentFinding{Code: "cxt-update-failing", Problem: true,
			What: fmt.Sprintf("no update check has completed since %s: %s", f.NotCompletedSince, f.NotCompletedReason),
			Why:  "cxt can neither install a fixed release nor say that a newer one is out", Fix: "cxt update --check"})
	}
	if f.WriteProblem != "" && f.Kind != BuildDev {
		fix := "free disk space, or make ~/.cxt and ~/.cxt/update writable"
		if f.WriteNoLocks {
			fix = "make file locks work in ~/.cxt (for a home folder on NFS: run its lock manager, or mount it with local locks)"
		}
		out = append(out, SegmentFinding{Code: "cxt-update-failing", Problem: true, What: f.WriteProblem,
			Why: "until cxt can keep its answer to whether it may update itself and when it last checked, it does not ask, and commands start no update check",
			Fix: fix})
	}
	if f.WriteRefused != "" && f.WriteProblem == "" && f.Kind != BuildDev {
		what := fmt.Sprintf("this process cannot write ~/.cxt (a sandbox?): %s; cxt last saved its update state at %s", f.WriteRefused, f.LastSaved)
		if f.InstallRefused != "" {
			what += fmt.Sprintf("; nor can it replace %s: %s", f.Path, f.InstallRefused)
		}
		out = append(out, SegmentFinding{Code: "cxt-update-sandboxed", What: what,
			Why: "cxt keeps its answer and its update checks, and installs updates, from where it can write, such as your terminal; " +
				"this process does not ask and starts no update check"})
	}
	if f.SystemNote != "" {
		fix := `make it a file root owns that says {"auto":"off"} or {"auto":"on"}`
		if f.SystemSwitch != "" {
			fix = "make it a DWORD: 0 turns automatic updates off, 1 leaves them on"
		}
		out = append(out, SegmentFinding{Code: "cxt-update-switch", Problem: true, What: SystemSwitchName(f.SystemSwitch) + ": " + f.SystemNote,
			Why: "it is the switch that turns automatic updates off for every user of this computer", Fix: fix})
	}
	paths := map[string]bool{}
	var listed []string
	for _, p := range []struct{ what, path string }{{"this cxt", f.Path}, {"the last collector", f.LastCollectorPath}, {"the Git hooks", f.HookScriptPath}} {
		if p.path == "" || p.path == "cxt" {
			continue
		}
		if !paths[p.path] {
			paths[p.path] = true
		}
		listed = append(listed, p.what+" "+p.path)
	}
	if len(paths) > 1 {
		out = append(out, SegmentFinding{Code: "cxt-several-binaries", Problem: true, What: "more than one cxt program works in this repository: " + strings.Join(listed, ", "),
			Why: "each updates only its own file, so an older one can keep running", Fix: "remove the cxt you do not use, then run: cxt hooks install"})
	}
	if f.Rosetta {
		out = append(out, SegmentFinding{Code: "cxt-rosetta", What: "this cxt is the Intel build running under Rosetta",
			Why: "its next update installs the Apple silicon build", Fix: "cxt update"})
	}
	return out
}

// ProgramTarget is the file of the running cxt and whether this process may
// replace it.
type ProgramTarget struct {
	// Path is the file itself, symbolic links resolved.
	Path string
	// Problem says why this process cannot replace the file; empty when it
	// can. Refused is true when the system refuses this process a write to
	// the file's folder that the folder's permissions allow (a read-only
	// file system, or a coding agent's sandbox).
	Problem string
	Refused bool
	// Platform is the release platform to install, <os>_<arch>; an amd64
	// cxt under Rosetta gets darwin_arm64.
	Platform string
	// Rosetta is true for an amd64 cxt running under Rosetta.
	Rosetta bool
}

// InstallPlan is a verified release, ready to be fetched and installed.
type InstallPlan struct {
	From, To string
	// Archive copies the platform's archive to w.
	Archive func(ctx context.Context, w io.Writer) error
	// ArchiveSHA256 and BinarySHA256 are the statement's lines for the
	// platform.
	ArchiveSHA256, BinarySHA256 string
}

// InstallReceipt is what an install did.
type InstallReceipt struct {
	// SHA256 is the installed program's.
	SHA256   string
	Previous UpdatePrevious
}

// UpdateReport is what one update command, or the collector's update step,
// found and did.
type UpdateReport struct {
	Outcome UpdateOutcome
	Kind    BuildKind
	Running string
	// Newest is the newest release found; empty when none was read.
	Newest string
	Path   string
	// Fingerprint is the key whose signature verified.
	Fingerprint string
	AutoAfter   time.Time
	// NewestSHA256 is the verified statement's sha256 of this computer's
	// program; empty when no statement verified.
	NewestSHA256 string
	// Reason says why for every outcome but installed and up to date.
	Reason string
	// ArchSwitched is true when the Apple silicon build replaced the Intel one.
	ArchSwitched bool
	// Previous is the version an undo put back.
	Previous string
}

// SystemSwitchName names the switch that turns automatic updates off for
// every user of a computer: switch, or SystemSwitchPath when it is empty.
func SystemSwitchName(switchName string) string {
	if switchName == "" {
		return SystemSwitchPath
	}
	return switchName
}

// Texts the update messages share.
const (
	// SystemSwitchPath turns automatic updates off for every user.
	SystemSwitchPath = "/etc/cxt/update.json"
	// SystemPolicyValue does on Windows: a DWORD that only an administrator
	// can set, where 0 turns automatic updates off.
	SystemPolicyValue = `HKLM\SOFTWARE\Policies\cxt\AutoUpdate`
	// WindowsManualOnly is UpdateSwitches.ManualOnly on Windows.
	WindowsManualOnly = "cxt does not install updates by itself on Windows yet; run cxt update to install one"
	ReleasesURL       = "https://github.com/wnsdy95/cxthub/releases/tag/"
	IssuesURL         = "https://github.com/wnsdy95/cxthub/issues"
	// ReleaseKeysURL is the table of release key fingerprints, and
	// CheckFailsURL what to do when a check of a release fails.
	ReleaseKeysURL   = "https://github.com/wnsdy95/cxthub/blob/main/SECURITY.md#release-keys"
	CheckFailsURL    = "https://github.com/wnsdy95/cxthub/blob/main/SECURITY.md#when-a-check-fails"
	InstallScriptURL = "https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install"
	// WindowsInstallScriptURL is install.ps1, the install script of Windows,
	// which PowerShell runs.
	WindowsInstallScriptURL = "https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install.ps1"
	InstallScriptLine       = "curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sh"
	InstallScriptSudoLine   = "curl -fsSL https://raw.githubusercontent.com/wnsdy95/cxthub/main/distrib/install | sudo sh"
	GoInstallLine           = "go install github.com/wnsdy95/cxthub-cli/cmd/cxt@latest"
	// WindowsInstallScriptLine installs the newest release on Windows, in
	// PowerShell.
	WindowsInstallScriptLine = "irm " + WindowsInstallScriptURL + " | iex"
	// ConsentQuestion is asked once, in a terminal; the answer defaults to yes.
	ConsentQuestion = "Install cxt updates automatically? cxt checks once a day and installs signed releases. [Y/n] "
	// DeclineWarning is shown when automatic updates are off, and again at
	// most once a day while a newer release exists.
	DeclineWarning = "Without the latest cxt, your cxthub repository can run into problems: session uploads can stop when the server changes. " +
		"Turn automatic updates on with `cxt update auto on`, or update now with `cxt update`."
)

// InstalledNotice is shown once after the collector installed a release.
func InstalledNotice(in UpdateInstalled) string {
	text := fmt.Sprintf("cxt updated itself from %s to %s at %s (signature checked). What changed: %s%s - undo with `cxt update --undo`.", in.From, in.To, in.Path, ReleasesURL, "v"+in.To)
	if in.ArchSwitched {
		text += " It now runs as the Apple silicon build instead of under Rosetta."
	}
	return text
}

// RolledBackNotice is shown once after crashes put the previous program back.
func RolledBackNotice(bad, previous string) string {
	return fmt.Sprintf("cxt %s crashed twice on this computer (in the background collector or an agent hook), so cxt put %s back and skips %s. Please report it: %s.", bad, previous, bad, IssuesURL)
}

// RollbackFailedNotice is shown once when crashes made a rollback due that
// could not be done. A rollback is made only while automatic updates are on,
// which also install the fixed release.
func RollbackFailedNotice(bad, previous, reason string) string {
	return fmt.Sprintf("cxt %s crashed twice on this computer, but cxt could not put %s back (%s). It installs a fixed release as soon as one is out. Please report it: %s.", bad, previous, reason, IssuesURL)
}

// CrashedNotice is shown once when the version cxt installed crashed twice
// while automatic updates are off: cxt then changes nothing by itself.
func CrashedNotice(bad, previous string) string {
	return fmt.Sprintf("cxt %s crashed twice on this computer (in the background collector or an agent hook). Automatic updates are off, so cxt did not put %s back by itself; `cxt update --undo` does. Please report it: %s.",
		bad, previous, IssuesURL)
}

// PlatformGOOS is the system of a release platform: windows of
// windows_amd64.
func PlatformGOOS(platform string) string {
	goos, _, _ := strings.Cut(platform, "_")
	return goos
}

// InstallLine is the command that installs the newest release on the system
// goos: install.ps1 through PowerShell on Windows, the install script through
// sh elsewhere.
func InstallLine(goos string) string {
	if goos == "windows" {
		return WindowsInstallScriptLine
	}
	return InstallScriptLine
}

// PinnedInstallLine is the install script command, on the system goos, for
// one release whose statement cxt verified: it installs exactly that tag,
// and the script refuses a program whose sha256 is not the one the signed
// statement gives. On Windows it is one line of PowerShell that sets the
// variables install.ps1 reads, as docs/INSTALLATION.md pins a release.
// Without a verified sha256 there is no command: empty.
func PinnedInstallLine(goos, version, programSHA256 string) string {
	if !lowerHexSHA256(programSHA256) {
		return ""
	}
	if goos == "windows" {
		return fmt.Sprintf("$env:CXT_VERSION = 'v%s'; $env:CXT_SHA256 = '%s'; irm %s | iex", version, programSHA256, WindowsInstallScriptURL)
	}
	return fmt.Sprintf("curl -fsSL %s | CXT_VERSION=v%s CXT_SHA256=%s sh", InstallScriptURL, version, programSHA256)
}

// RefusedWhat says which release cxt did not install, and why: the release on
// GitHub is not signed by a cxt release key (reason names the key it is
// signed by), it has no signed release statement at all, or it did not pass
// cxt's checks (reason names the check).
func RefusedWhat(outcome UpdateOutcome, version, reason string) string {
	switch outcome {
	case OutcomeUnknownSigner:
		return fmt.Sprintf("cxt did not install %s: the release on GitHub is not signed by a cxt release key (%s)", version, reason)
	case OutcomeUnsigned:
		return fmt.Sprintf("cxt did not install %s: the release on GitHub is not signed by a cxt release key (it has no signed release statement)", version)
	}
	return fmt.Sprintf("cxt did not install %s: the release on GitHub did not pass cxt's checks (%s)", version, reason)
}

// refusedWhy is doctor's Why for a release cxt refused.
func refusedWhy(outcome UpdateOutcome) string {
	switch outcome {
	case OutcomeUnknownSigner:
		return "nothing was changed, and a release no cxt release key signed must not be installed with the install script: compare the key with " +
			"the release keys in SECURITY.md, and if it is not listed there, report it privately to the cxthub owner as SECURITY.md describes"
	case OutcomeUnsigned:
		return "nothing was changed, and a release no cxt release key signed must not be installed with the install script: every cxt release " +
			"from v0.3.2 on is signed before it is published, so report it privately to the cxthub owner as SECURITY.md describes"
	}
	return "nothing was changed, and a release that does not pass the checks must not be installed, also not with the install script: " +
		"report it privately to the cxthub owner as SECURITY.md describes"
}

// FailureNotice is the daily line for an update that keeps failing while a
// newer release exists; empty for outcomes that say nothing. programSHA256
// is the verified statement's sha256 of this computer's program, which the
// install command of a release cxt cannot install itself pins, in the form
// of the system goos. A release that did not verify is never pointed at an
// install command.
func FailureNotice(goos string, outcome UpdateOutcome, newest, running, path, reason, programSHA256 string) string {
	switch outcome {
	case OutcomeUnknownSigner:
		return RefusedWhat(outcome, newest, reason) + ". Nothing was changed. Do not run the install script for it: compare the key with the release keys in " +
			"SECURITY.md (" + ReleaseKeysURL + "), and if it is not listed there, report it privately to the cxthub owner as SECURITY.md describes."
	case OutcomeUnsigned:
		return RefusedWhat(outcome, newest, reason) + ". Nothing was changed. Do not run the install script for it: every cxt release from v0.3.2 on " +
			"is signed before it is published; report it privately to the cxthub owner as SECURITY.md describes (" + CheckFailsURL + ")."
	case OutcomeVerification:
		return RefusedWhat(outcome, newest, reason) + ". Nothing was changed. Do not install it, also not with the install script; " +
			"report it privately to the cxthub owner as SECURITY.md describes (" + CheckFailsURL + ")."
	case OutcomeCannotInstallHere:
		line := PinnedInstallLine(goos, newest, programSHA256)
		if line == "" {
			return fmt.Sprintf("cxt %s is out, but this cxt cannot replace %s: %s. Nothing was changed.", newest, path, reason)
		}
		return fmt.Sprintf("cxt %s is out, but this cxt cannot replace %s: %s. Install that release with: %s", newest, path, reason, line)
	case OutcomeDoesNotStart:
		return fmt.Sprintf("cxt %s does not start on this computer (%s). Nothing was changed; cxt tries again at the next release.", newest, reason)
	case OutcomeGoInstallNewer:
		return fmt.Sprintf("cxt v%s is out; this cxt was built with go install (v%s). Update it: %s", newest, running, GoInstallLine)
	}
	return ""
}

// ServerAskedNotice is the line for a server that said it needs a newer cxt.
func ServerAskedNotice(running string, newer bool) string {
	if newer {
		return fmt.Sprintf("The server needs a newer cxt than %s for this; `cxt update` installs the newest release.", running)
	}
	return fmt.Sprintf("cxt %s is the newest release; the server may need a cxt that is not released yet.", running)
}

// TwoWayNotice is the line for a server that does not read what this cxt sent.
func TwoWayNotice(running string) string {
	return fmt.Sprintf("The server does not read the format this cxt (%s) sent. If `cxt update` finds nothing newer, the server may be older than this cxt; ask its operator to update it.", running)
}

// NotReachedNotice is the line for a cxt whose checks have not completed for
// a week. seen is a newer version GitHub named meanwhile, which nothing
// verified; empty when there is none.
func NotReachedNotice(since, reason, seen string) string {
	text := fmt.Sprintf("cxt has not been able to check for updates since %s: %s.", since, reason)
	if seen != "" {
		text += fmt.Sprintf(" GitHub names %s as the newest release.", seen)
	}
	return text + " Check now: cxt update --check"
}
