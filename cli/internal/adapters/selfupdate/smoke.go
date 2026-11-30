package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// smokeTimeout bounds each run of a candidate.
var smokeTimeout = 10 * time.Second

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
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(name, "CXT_"), strings.HasPrefix(name, "GIT_"), strings.HasPrefix(name, "XDG_"), name == "HOME", name == "CI":
			continue
		}
		env = append(env, kv)
	}
	return append(env, "HOME="+home, "CXT_AUTO_UPDATE=off", "GIT_CEILING_DIRECTORIES="+scratch, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "XDG_CACHE_HOME="+filepath.Join(home, ".cache"))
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
	for _, dir := range []string{home, work} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return writeFailure(err)
		}
	}
	env := smokeEnvironment(scratch, home)
	for _, command := range smokeCommands(version, post) {
		if err := runOne(ctx, program, work, env, command); err != nil {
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

func runOne(ctx context.Context, program, work string, env []string, command smokeCommand) error {
	line := "cxt " + strings.Join(command.args, " ")
	step := "hook check"
	if command.args[0] == "version" {
		step = "version check"
	}
	for attempt := 0; ; attempt++ {
		runCtx, cancel := context.WithTimeout(ctx, smokeTimeout)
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
		// A program just written can be busy for a moment on Linux.
		if errors.Is(err, syscall.ETXTBSY) && attempt < 3 {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var exit *exec.ExitError
		switch {
		case timedOut:
			return doesNotStart("`%s` did not finish within %s", line, smokeTimeout)
		case errors.As(err, &exit):
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				return doesNotStart("`%s` was stopped by %s", line, status.Signal())
			}
			return domain.UpdateFailed(domain.OutcomeVerification, step, "`%s` exited with status %d", line, exit.ExitCode())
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
