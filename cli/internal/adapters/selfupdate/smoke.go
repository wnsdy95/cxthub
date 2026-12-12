package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// smokeTimeout bounds each run of a candidate.
var smokeTimeout = 10 * time.Second

// smokeFirstTimeout bounds the first run of a candidate on Windows, where an
// antivirus scan or Smart App Control may hold a new program's first start
// for long: running out of it says nothing about the program, and is a
// temporary failure.
var smokeFirstTimeout = 60 * time.Second

// smokeGOOS is the system the smoke test runs on; a test sets it.
var smokeGOOS = runtime.GOOS

// Errors with which Windows refuses to start a program: ERROR_VIRUS_INFECTED
// (225) and ERROR_VIRUS_DELETED (226) from an antivirus,
// ERROR_ACCESS_DISABLED_BY_POLICY (1260) from AppLocker or a software
// restriction policy, and ERROR_SYSTEM_INTEGRITY_POLICY_VIOLATION (4551)
// from Smart App Control or WDAC. The program does not start on this
// computer.
var windowsStartRefusals = map[syscall.Errno]string{
	225:  "an antivirus program found a virus in it",
	226:  "an antivirus program deleted it",
	1260: "a policy of this computer (AppLocker or a software restriction policy) blocks it",
	4551: "a code integrity policy of this computer (Smart App Control or App Control for Business) blocks it",
}

// errorSharingViolationStart is ERROR_SHARING_VIOLATION (32): a program just
// written can be held for a moment on Windows, by an antivirus scan, as it
// can be busy (ETXTBSY) on Linux.
const errorSharingViolationStart syscall.Errno = 32

// startBusy reports a start that failed because the program was busy for a
// moment.
func startBusy(err error) bool {
	return errors.Is(err, syscall.ETXTBSY) || (smokeGOOS == "windows" && errors.Is(err, errorSharingViolationStart))
}

// startRefused says why Windows refused to start a program; empty for any
// other error.
func startRefused(err error) string {
	var errno syscall.Errno
	if smokeGOOS != "windows" || !errors.As(err, &errno) {
		return ""
	}
	return windowsStartRefusals[errno]
}

// smokeCommand is one entry point of a candidate and what it must print.
type smokeCommand struct {
	args []string
	// stdout is what it must print; every command but version prints nothing.
	stdout string
}

// smokeCommands are the entry points a new program must pass before it
// replaces the old one: its version, the agent hooks a prompt and the end of
// a turn run, and the Git hook entry points. The hooks must exit 0 and print
// nothing, whatever they find: Claude Code treats exit 2 as a blocking error.
func smokeCommands(version string, post bool) []smokeCommand {
	commands := []smokeCommand{
		{args: []string{"version"}, stdout: "cxt " + version + "\n"},
		{args: []string{"hook", "--provider", "claude", "--event", "Stop"}},
	}
	if !post {
		commands = append(commands,
			smokeCommand{args: []string{"hook", "--provider", "claude", "--event", "UserPromptSubmit"}},
			smokeCommand{args: []string{"git-hook", "wake", "post-commit", "1"}},
			smokeCommand{args: []string{"git-hook", "segment-collect"}})
	}
	return commands
}

// smokeEnvironment is the environment a candidate runs in: a scratch HOME,
// no CXT_ or GIT_ variable of the person's, automatic updates off, and Git
// kept from looking above the scratch folder.
func smokeEnvironment(scratch, home string) []string {
	return smokeEnvironmentFor(smokeGOOS, os.Environ(), scratch, home)
}

// smokeEnvironmentFor is smokeEnvironment on the system goos, from the
// variables environ. On Windows the home folder is USERPROFILE, and APPDATA
// and LOCALAPPDATA are under it, as under a real profile; HOMEDRIVE and
// HOMEPATH, which name the person's home folder too, are dropped; HOME stays,
// set to the scratch home, for Git. Windows' variable names do not depend on
// case (Path and PATH are one), so they are matched without regard to case
// there.
func smokeEnvironmentFor(goos string, environ []string, scratch, home string) []string {
	windows := goos == "windows"
	fold := func(name string) string { return name }
	if windows {
		fold = strings.ToUpper
	}
	var env []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		name = fold(name)
		switch {
		case strings.HasPrefix(name, "CXT_"), strings.HasPrefix(name, "GIT_"), strings.HasPrefix(name, "XDG_"), name == "HOME", name == "CI":
			continue
		case windows && (name == "USERPROFILE" || name == "APPDATA" || name == "LOCALAPPDATA" || name == "HOMEDRIVE" || name == "HOMEPATH"):
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "HOME="+home, "CXT_AUTO_UPDATE=off", "GIT_CEILING_DIRECTORIES="+scratch, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "XDG_CACHE_HOME="+filepath.Join(home, ".cache"))
	if windows {
		env = append(env, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData", "Roaming"),
			"LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"))
	}
	return env
}

// runSmoke runs the entry points of program in a scratch HOME and working
// folder under stateDir. A program that cannot start, is killed or hangs
// does not start here; one that starts and answers wrongly fails
// verification. A hook always exits 0, so a hook that rejects its arguments
// or panics is told by what it prints on standard error, and by a crash it
// noted in the scratch HOME. With post, it is the shorter check of the
// installed file. When ctx ends first, which says nothing about the program,
// the failure is temporary.
func runSmoke(ctx context.Context, program, version, stateDir string, post bool) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return writeFailure(err)
	}
	scratch, err := os.MkdirTemp(stateDir, "smoke-*")
	if err != nil {
		return writeFailure(err)
	}
	defer os.RemoveAll(scratch)
	home, work := filepath.Join(scratch, "home"), filepath.Join(scratch, "work")
	dirs := []string{home, work}
	if smokeGOOS == "windows" {
		dirs = append(dirs, filepath.Join(home, "AppData"), filepath.Join(home, "AppData", "Roaming"), filepath.Join(home, "AppData", "Local"))
	}
	for _, dir := range dirs {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return writeFailure(err)
		}
	}
	env := smokeEnvironment(scratch, home)
	for i, command := range smokeCommands(version, post) {
		limit, slowFirst := smokeTimeout, false
		if i == 0 && smokeGOOS == "windows" {
			limit, slowFirst = smokeFirstTimeout, true
		}
		if err := runOne(ctx, program, work, env, command, limit, slowFirst); err != nil {
			return err
		}
		if crashes, err := os.ReadFile(filepath.Join(home, ".cxt", stateDirName, crashFile)); err == nil && len(bytes.TrimSpace(crashes)) > 0 {
			return domain.UpdateFailed(domain.OutcomeVerification, "hook check", "`cxt %s` noted a crash: %s", strings.Join(command.args, " "),
				truncate(strings.TrimSpace(string(crashes)), 120))
		}
	}
	return nil
}

// hookComplaint is the line of stderr with which a hook entry point says it
// failed, or a recovered panic of any command; empty when there is none.
func hookComplaint(command smokeCommand, stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.Contains(line, "recovered from a panic"), strings.HasPrefix(line, "panic:"):
			return line
		case command.args[0] == "hook" && strings.HasPrefix(line, "cxt hook:"):
			return line
		}
	}
	return ""
}

// runOne runs one command of the smoke test for at most limit. With
// slowFirst, running out of time is a temporary failure, not a program that
// does not start.
func runOne(ctx context.Context, program, work string, env []string, command smokeCommand, limit time.Duration, slowFirst bool) error {
	line := "cxt " + strings.Join(command.args, " ")
	step := "hook check"
	if command.args[0] == "version" {
		step = "version check"
	}
	for attempt := 0; ; attempt++ {
		runCtx, cancel := context.WithTimeout(ctx, limit)
		cmd := exec.CommandContext(runCtx, program, command.args...)
		cmd.Dir, cmd.Env = work, env
		cmd.Stdin = strings.NewReader("{}")
		var stdout bytes.Buffer
		stderr := &limitedBuffer{limit: 64 << 10}
		cmd.Stdout, cmd.Stderr = &stdout, stderr
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		timedOut := runCtx.Err() != nil
		cancel()
		if ctx.Err() != nil {
			// The caller's time ran out, not this command's.
			return domain.UpdateFailed(domain.OutcomeTemporary, step, "the update ran out of time while `%s` ran; cxt tries again later", line)
		}
		// A program just written can be busy for a moment on Linux, and
		// held by a scan on Windows.
		if startBusy(err) && attempt < 3 {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var exit *exec.ExitError
		switch {
		case timedOut && slowFirst:
			return domain.UpdateFailed(domain.OutcomeTemporary, step, "`%s` did not finish within %s, as when a scan holds a new program; cxt tries again later", line, limit)
		case timedOut:
			return doesNotStart("`%s` did not finish within %s", line, limit)
		case errors.As(err, &exit):
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				return doesNotStart("`%s` was stopped by %s", line, status.Signal())
			}
			return domain.UpdateFailed(domain.OutcomeVerification, step, "`%s` exited with status %d", line, exit.ExitCode())
		case err != nil && startRefused(err) != "":
			return doesNotStart("`%s` cannot be started: %s (%v)", line, startRefused(err), err)
		case err != nil:
			return doesNotStart("`%s` cannot be started: %v", line, err)
		case stdout.String() != command.stdout:
			if command.stdout == "" {
				return domain.UpdateFailed(domain.OutcomeVerification, step, "`%s` printed to standard output, which a hook must not", line)
			}
			return domain.UpdateFailed(domain.OutcomeVerification, step, "`%s` printed %q, not %q", line, truncate(stdout.String(), 80), command.stdout)
		}
		if complaint := hookComplaint(command, stderr.String()); complaint != "" {
			return domain.UpdateFailed(domain.OutcomeVerification, step, "`%s` failed: %s", line, truncate(complaint, 120))
		}
		return nil
	}
}

// limitedBuffer keeps the first limit bytes written to it and drops the rest.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

// doesNotStart is a candidate this computer cannot run, which is no security
// matter: the message names the system.
func doesNotStart(format string, args ...any) error {
	return domain.UpdateFailed(domain.OutcomeDoesNotStart, "", "%s, on %s", fmt.Sprintf(format, args...), systemName())
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
