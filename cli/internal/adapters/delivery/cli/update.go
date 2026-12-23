package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// UpdateIO is what `cxt update` reads and writes besides the updater.
type UpdateIO struct {
	In  io.Reader
	Out io.Writer
	// Err is where the question of `cxt update auto ask` goes: standard
	// error, which must be a terminal for it to be asked.
	Err io.Writer
	// Terminal is true when standard input and standard error are terminals.
	Terminal bool
	// HookScript is the program this repository's Git hooks run; empty
	// outside a repository with cxt's hooks.
	HookScript string
}

// IsTerminal reports whether f is a terminal; see platform.IsTerminal.
func IsTerminal(f *os.File) bool { return platform.IsTerminal(f) }

// RunUpdate is `cxt update`, `cxt update --check`, `cxt update --undo` and
// `cxt update auto [on|off|ask]`. It needs no repository.
func RunUpdate(ctx context.Context, u inbound.SelfUpdater, rest []string, uio UpdateIO) error {
	if u == nil {
		return fmt.Errorf("updating is unavailable")
	}
	parsed, _, err := parseCommand("update", rest)
	if err != nil {
		return err
	}
	w := uio.Out
	switch {
	case parsed.first() == "auto":
		return runUpdateAuto(ctx, u, parsed.positionals[1:], uio)
	case parsed.has("--check"):
		report, checkErr := u.Check(ctx)
		writeUpdateStatus(w, u.Facts(ctx), report, checkErr, uio.HookScript)
		return nil
	case parsed.has("--undo"):
		report, err := u.Undo(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "Put back cxt %s (it replaced %s). Automatic updates skip %s and install the next release after it.\n", report.Previous, report.Newest, report.Newest)
		return nil
	}
	report, err := u.Install(ctx)
	if err != nil {
		return updateFailure(report, err)
	}
	switch report.Outcome {
	case domain.OutcomeInstalled:
		fmt.Fprintf(w, "Installed cxt %s over %s at %s. Checked: the release statement's signature (key %s), the archive's and the program's checksums, "+
			"and that the new program starts, says %s and runs its hooks. The earlier program is kept; undo with `cxt update --undo`. What changed: %s\n",
			report.Newest, report.Running, report.Path, report.Fingerprint, report.Newest, domain.ReleasesURL+"v"+report.Newest)
		if report.ArchSwitched {
			fmt.Fprintln(w, "It now runs as the Apple silicon build instead of under Rosetta.")
		}
	case domain.OutcomeGoInstallNewer:
		fmt.Fprintln(w, domain.FailureNotice(runtime.GOOS, report.Outcome, report.Newest, report.Running, "", "", ""))
	default:
		fmt.Fprintf(w, "cxt %s is the newest release and is installed.\n", report.Running)
	}
	// The agent hooks in the home folder are repaired by the cxt that runs
	// from now on: after an install, the new program's collector does it
	// (at once when it changed HooksVersion); otherwise this one does now.
	if report.Outcome != domain.OutcomeInstalled {
		for _, result := range agenthooks.EnsureUserHooks(agentHookProgram()) {
			if result.Changed() || result.Err != nil {
				fmt.Fprintln(w, result.Describe())
			}
		}
	}
	return nil
}

// updateFailure is one sentence naming the step that failed, and that
// nothing was changed.
func updateFailure(report domain.UpdateReport, err error) error {
	var f *domain.UpdateFailure
	if !errors.As(err, &f) {
		return err
	}
	newest := report.Newest
	switch f.Outcome {
	case domain.OutcomeTemporary:
		return fmt.Errorf("cxt could not reach the newest release (%s). Nothing was changed; try again later", f.Error())
	case domain.OutcomeUnknownSigner, domain.OutcomeUnsigned, domain.OutcomeVerification, domain.OutcomeDoesNotStart:
		return errors.New(strings.TrimSuffix(domain.FailureNotice(runtime.GOOS, f.Outcome, newest, report.Running, report.Path, f.Error(), ""), "."))
	case domain.OutcomeCannotInstallHere:
		if report.NewestSHA256 == "" {
			// No statement verified: there is no release to point at.
			return fmt.Errorf("this cxt cannot replace %s: %s. Nothing was changed", report.Path, f.Error())
		}
		return fmt.Errorf("this cxt cannot replace %s: %s. Nothing was changed. Install v%s, whose signed statement cxt verified, with: %s",
			report.Path, f.Error(), newest, domain.PinnedInstallLine(runtime.GOOS, newest, report.NewestSHA256))
	}
	return fmt.Errorf("%s", strings.TrimSuffix(f.Error(), "."))
}

func runUpdateAuto(ctx context.Context, u inbound.SelfUpdater, args []string, uio UpdateIO) error {
	w := uio.Out
	value := ""
	if len(args) > 0 {
		value = args[0]
	}
	switch value {
	case "on":
		if err := u.SetConsent(ctx, domain.ConsentOn); err != nil {
			return err
		}
		fmt.Fprintln(w, "Automatic updates are on: cxt checks once a day and installs signed releases.")
	case "off":
		if err := u.SetConsent(ctx, domain.ConsentOff); err != nil {
			return err
		}
		fmt.Fprintln(w, "Automatic updates are off.")
		fmt.Fprintln(w, domain.DeclineWarning)
	case "ask":
		// The install script runs this. Without a terminal there is nobody
		// to answer, and a person who answered is not asked again.
		if !uio.Terminal || u.Kind() != domain.BuildRelease {
			return nil
		}
		ask := uio.Err
		if ask == nil {
			ask = w
		}
		if consent, damaged := u.Consent(); consent != domain.ConsentUnanswered && !damaged {
			fmt.Fprintf(ask, "Automatic updates are %s (change: cxt update auto %s).\n", consent, otherConsent(consent))
			return nil
		}
		if u.ShouldAsk() {
			AskUpdateConsent(ctx, u, uio.In, ask)
		}
	default:
		consent, damaged := u.Consent()
		switch {
		case damaged:
			fmt.Fprintln(w, "Automatic updates are off: ~/.cxt/update-auto cannot be read (set it again: cxt update auto on|off).")
		case consent == domain.ConsentUnanswered && u.Facts(ctx).Mode == domain.UpdateInstall:
			fmt.Fprintln(w, "Automatic updates are not set yet, and CXT_AUTO_UPDATE=on installs signed releases automatically until you answer (cxt update auto on|off).")
		case consent == domain.ConsentUnanswered:
			fmt.Fprintln(w, "Automatic updates are not set yet: nothing is installed automatically until you answer (cxt update auto on|off).")
		default:
			fmt.Fprintf(w, "Automatic updates are %s (change: cxt update auto %s).\n", consent, otherConsent(consent))
		}
	}
	return nil
}

func otherConsent(c domain.UpdateConsent) string {
	if c == domain.ConsentOn {
		return "off"
	}
	return "on"
}

// AskUpdateConsent asks once whether cxt may install updates automatically,
// and stores the answer; the default is yes. It reports whether it got an
// answer. An end of input leaves the question unanswered.
func AskUpdateConsent(ctx context.Context, u inbound.SelfUpdater, in io.Reader, w io.Writer) bool {
	reader := bufio.NewReader(in)
	fmt.Fprint(w, domain.ConsentQuestion)
	for tries := 0; tries < 3; tries++ {
		line, err := reader.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		if err != nil && answer == "" {
			fmt.Fprintln(w)
			return false
		}
		switch answer {
		case "", "y", "yes":
			if serr := u.SetConsent(ctx, domain.ConsentOn); serr != nil {
				fmt.Fprintf(w, "cxt could not store the answer: %v\n", serr)
				return false
			}
			fmt.Fprintln(w, "Automatic updates are on. Turn them off with `cxt update auto off`.")
			return true
		case "n", "no":
			if serr := u.SetConsent(ctx, domain.ConsentOff); serr != nil {
				fmt.Fprintf(w, "cxt could not store the answer: %v\n", serr)
				return false
			}
			fmt.Fprintln(w, domain.DeclineWarning)
			return true
		}
		if err != nil {
			fmt.Fprintln(w)
			return false
		}
		fmt.Fprint(w, "Please answer y or n. "+domain.ConsentQuestion)
	}
	return false
}

// InteractiveCommand reports whether args are a command a person runs, after
// which cxt may ask its question or print an update notice: never the hooks,
// version, help, update itself, --json, or no command at all.
func InteractiveCommand(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch args[1] {
	case "hook", "git-hook", "version", "--version", "help", "-h", "--help", "update":
		return false
	}
	for _, arg := range args[2:] {
		if arg == "--json" || arg == "-h" || arg == "--help" {
			return false
		}
	}
	return true
}

// UpdateCheckHook is the entry point of the update check a command starts in
// the background: `cxt git-hook update-check`.
const UpdateCheckHook = "update-check"

// updateCheckDir is where the update check a command starts runs: the root
// folder of the system's volume ("/" on Unix, C:\ on Windows), which always
// exists and holds no mount open. The check needs no folder of its own; it
// keeps what it downloads under ~/.cxt/update.
var updateCheckDir = platform.RootFolder()

// startUpdateCheck starts `cxt git-hook update-check` detached, in a session
// of its own, and does not wait for it; a test replaces it.
var startUpdateCheck = func() { spawnDetached(updateCheckDir, "git-hook", UpdateCheckHook) }

// AfterCommand runs after an interactive command: the first one in a
// terminal asks whether cxt may update itself; otherwise at most one update
// notice is printed. serverCodes are the error codes the server answered
// with during the command.
//
// The command never checks for updates itself. When a check is due early (a
// yes, the server asked for a newer cxt, the retry of a check that could not
// be completed, a rollback after crashes) or none has run for two days, as
// where no collector runs (the automatic upload is off, or no server is
// configured), it starts the check in the background and does not wait.
func AfterCommand(ctx context.Context, args []string, u inbound.SelfUpdater, in io.Reader, w io.Writer, terminal bool, serverCodes []string) {
	if u == nil || !InteractiveCommand(args) {
		return
	}
	// After the question too: a yes is answered by a check right away.
	defer func() {
		if u.CheckOverdue() {
			startUpdateCheck()
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for _, code := range serverCodes {
		if domain.TwoWayCodes[code] {
			fmt.Fprintln(w, domain.TwoWayNotice(u.Running()))
			break
		}
	}
	if terminal && u.ShouldAsk() {
		AskUpdateConsent(ctx, u, in, w)
		return
	}
	if notice := u.Notice(ctx); notice != "" {
		fmt.Fprintln(w, notice)
	}
}

// writeUpdateStatus is `cxt update --check`.
func writeUpdateStatus(w io.Writer, facts domain.UpdateFacts, report domain.UpdateReport, checkErr error, hookScript string) {
	when := func(s string) string {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return "never"
		}
		return t.Local().Format("2006-01-02 15:04")
	}
	switch facts.Kind {
	case domain.BuildDev:
		fmt.Fprintf(w, "cxt %s at %s (a development build, which cxt never updates; install a release with: %s)\n", facts.Running, facts.Path, domain.InstallLine(runtime.GOOS))
		return
	case domain.BuildGoInstall:
		fmt.Fprintf(w, "cxt %s at %s (built with go install, which cxt does not replace; update it with: %s)\n", facts.Running, facts.Path, domain.GoInstallLine)
	default:
		can := "this cxt can replace it"
		switch {
		case facts.CannotInstall != "":
			can = "this cxt cannot replace it: " + facts.CannotInstall
		case facts.InstallRefused != "":
			can = "this process cannot replace it: " + facts.InstallRefused
		}
		fmt.Fprintf(w, "cxt %s at %s (release archive; %s)\n", facts.Running, facts.Path, can)
	}
	var failure *domain.UpdateFailure
	switch {
	case errors.As(checkErr, &failure):
		fmt.Fprintf(w, "newest release: %s (checked just now: %s, %s)\n", orUnknown(report.Newest), failure.Outcome, failure.Error())
	case checkErr != nil:
		fmt.Fprintf(w, "newest release: unknown (%v)\n", checkErr)
	case report.Outcome == domain.OutcomeNewerAvailable:
		line := fmt.Sprintf("newest release: %s (checked just now; signed with key %s)", report.Newest, report.Fingerprint)
		switch {
		case report.AutoAfter.IsZero() || facts.CannotInstall != "" || facts.InstallRefused != "":
			// The first line says why this cxt does not install it.
		case facts.Mode != domain.UpdateInstall:
			line += "; install it with `cxt update`"
		default:
			line += fmt.Sprintf("; automatic install after %s, or now with `cxt update`", report.AutoAfter.Local().Format("2006-01-02 15:04"))
		}
		fmt.Fprintln(w, line)
	case report.Outcome == domain.OutcomeGoInstallNewer:
		fmt.Fprintf(w, "newest version: %s (checked just now)\n", report.Newest)
	default:
		fmt.Fprintf(w, "newest release: %s (checked just now; up to date)\n", orUnknown(report.Newest))
	}
	automatic := "on"
	switch facts.Mode {
	case domain.UpdateNever:
		automatic = "off: " + facts.Off
	case domain.UpdateCheckOnly:
		automatic = "off, only looking for newer releases: " + facts.Off
	}
	fmt.Fprintf(w, "automatic updates: %s; last check %s (%s); next after %s\n", automatic, when(facts.State.LastCheck), orUnknown(string(facts.State.LastOutcome)), when(facts.State.NextCheck))
	asked := "no"
	if facts.State.ServerAskedAt != "" {
		asked = "yes, at " + when(facts.State.ServerAskedAt)
	}
	fmt.Fprintf(w, "the server asked for a newer cxt: %s\n", asked)
	if facts.State.Skip != "" {
		fmt.Fprintf(w, "skipped version: %s (cxt update installs it anyway)\n", facts.State.Skip)
	}
	if facts.State.Previous != nil {
		fmt.Fprintf(w, "kept previous program: cxt %s (undo with cxt update --undo)\n", facts.State.Previous.Version)
	}
	if hookScript != "" && hookScript != "cxt" && facts.Path != "" && hookScript != facts.Path {
		fmt.Fprintf(w, "warning: Git hooks in this repository run %s, another file (cxt hooks install points them at this cxt)\n", hookScript)
	}
	if facts.Rosetta {
		fmt.Fprintln(w, "note: this is the Intel build running under Rosetta; its next update installs the Apple silicon build")
	}
	if facts.SystemNote != "" {
		fmt.Fprintf(w, "note: %s %s\n", domain.SystemSwitchName(facts.SystemSwitch), facts.SystemNote)
	}
	if failed := facts.State.RollbackFailed; failed != nil && failed.Version == facts.Running {
		fmt.Fprintf(w, "warning: %s crashed twice, and cxt could not put %s back: %s\n", failed.Version, failed.Previous, failed.Reason)
	}
	if facts.Crashed && facts.State.Previous != nil {
		fmt.Fprintf(w, "warning: %s crashed twice; automatic updates are off, so cxt did not put %s back (cxt update --undo does)\n", facts.Running, facts.State.Previous.Version)
	}
	if facts.NotCompletedSince != "" && facts.Kind != domain.BuildDev {
		fmt.Fprintf(w, "warning: no update check has completed since %s: %s\n", facts.NotCompletedSince, facts.NotCompletedReason)
	}
	if facts.WriteProblem != "" && facts.Kind != domain.BuildDev {
		fmt.Fprintf(w, "warning: %s; until it can, cxt does not ask whether it may update itself, and commands start no update check\n", facts.WriteProblem)
	}
	if facts.WriteRefused != "" && facts.WriteProblem == "" && facts.Kind != domain.BuildDev {
		fmt.Fprintf(w, "note: this process cannot write ~/.cxt (a sandbox?): %s; cxt last saved its update state at %s, so it keeps checking from where it can write\n",
			facts.WriteRefused, when(facts.LastSaved))
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
