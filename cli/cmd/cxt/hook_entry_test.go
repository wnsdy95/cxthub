package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestMain lets a test run this package's main as cxt itself, in a process
// of its own, to see its exit status: CXT_TEST_RUN_MAIN=1 runs main with the
// test binary's arguments. A copy of the test binary also stands in for git.
func TestMain(m *testing.M) {
	// CXT_TEST_GIT_CALLS set makes a copy of the test binary stand in for git:
	// it adds a line with its arguments to that file and fails.
	if calls := os.Getenv("CXT_TEST_GIT_CALLS"); calls != "" {
		f, err := os.OpenFile(calls, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.WriteString(strings.Join(os.Args[1:], " ") + "\n")
			_ = f.Close()
		}
		os.Exit(1)
	}
	if os.Getenv("CXT_TEST_RUN_MAIN") == "1" {
		if os.Getenv("CXT_TEST_HOOK_PANIC") == "1" {
			hookEntry = func([]string) error { panic("synthetic hook panic\nsecond line") }
		}
		main()
		os.Exit(0)
	}
	// A test that wakes the collector starts this binary as cxt, detached: without this it would run
	// the whole suite once more, and that one the next.
	if len(os.Args) > 1 && os.Args[1] == "git-hook" {
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type cxtRun struct {
	stdout, stderr string
	code           int
	took           time.Duration
}

func runCxtProcess(t *testing.T, home string, env []string, stdin string, args ...string) cxtRun {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = t.TempDir()
	// HOME is the home folder on Unix, USERPROFILE on Windows.
	cmd.Env = append(os.Environ(), append([]string{"CXT_TEST_RUN_MAIN=1", "HOME=" + home, "USERPROFILE=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CEILING_DIRECTORIES=" + filepath.Dir(cmd.Dir), "CXT_AUTO_UPDATE=off"}, env...)...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	started := time.Now()
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return cxtRun{stdout: stdout.String(), stderr: stderr.String(), code: code, took: time.Since(started)}
}

// Claude Code reads exit 2 from a prompt hook as "block this prompt" and from
// a Stop hook as "do not stop". The hook entry exits 0 for every command line
// setup writes, for arguments it does not know, and for a panic, with at most
// one line on standard error and nothing on standard output.
func TestHookAlwaysExitsZero(t *testing.T) {
	home := t.TempDir()
	var lines [][]string
	for _, provider := range []string{"claude", "codex"} {
		for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd", "PreCompact"} {
			lines = append(lines, []string{"hook", "--provider", provider, "--event", event})
		}
	}
	lines = append(lines,
		[]string{"hook", "--provider", "claude", "--event", "Stop", "--unknown-flag"},
		[]string{"hook", "--provider", "claude", "--event", "Stop", "extra"},
		[]string{"hook", "--provider", "claude"},
		[]string{"hook", "--event"},
		[]string{"hook"},
		[]string{"hook", "--provider=claude", "--event=UserPromptSubmit"},
	)
	for _, args := range lines {
		for _, stdin := range []string{`{}`, `{"cwd":"/nonexistent","session_id":"x"}`, "not json"} {
			run := runCxtProcess(t, home, nil, stdin, args...)
			if run.code != 0 || run.stdout != "" || strings.Count(run.stderr, "\n") > 1 || run.took > 10*time.Second {
				t.Errorf("cxt %s <<%q: exit %d after %s, stdout %q, stderr %q", strings.Join(args, " "), stdin, run.code, run.took, run.stdout, run.stderr)
			}
		}
	}
	// A panic in the handler: exit 0, one line, and a note of the crash.
	run := runCxtProcess(t, home, []string{"CXT_TEST_HOOK_PANIC=1"}, "{}", "hook", "--provider", "claude", "--event", "UserPromptSubmit")
	if run.code != 0 || run.stdout != "" || run.stderr != "cxt hook: recovered from a panic: synthetic hook panic\n" {
		t.Fatalf("panic: exit %d, stdout %q, stderr %q", run.code, run.stdout, run.stderr)
	}
	// The crash note is update state, which cxt keeps nowhere on Windows yet
	// (selfupdate's TestWindowsFailsClosed).
	crashes, err := os.ReadFile(filepath.Join(home, ".cxt", "update", "crashes"))
	if runtime.GOOS != "windows" && (err != nil || !strings.HasPrefix(string(crashes), "hook dev ")) {
		t.Fatalf("crash note: %q %v", crashes, err)
	}
	// A home folder cxt cannot write to changes nothing of that.
	readOnly := t.TempDir()
	if err := os.Chmod(readOnly, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o755) })
	run = runCxtProcess(t, readOnly, []string{"CXT_TEST_HOOK_PANIC=1"}, "{}", "hook", "--provider", "claude", "--event", "Stop")
	if run.code != 0 || run.stdout != "" {
		t.Fatalf("read-only HOME: exit %d, stdout %q", run.code, run.stdout)
	}
	// Other commands keep their exit statuses.
	if run := runCxtProcess(t, home, nil, "", "push", "--unknown"); run.code != 2 {
		t.Errorf("a usage error of push: exit %d", run.code)
	}
	if run := runCxtProcess(t, home, nil, "", "version"); run.code != 0 || run.stdout != "cxt dev\n" || run.stderr != "" {
		t.Errorf("version: %+v", run)
	}
}

// The agent hook builds no updater and opens no update file: nothing under
// ~/.cxt/update appears when a hook runs, even with a newer release and a
// notice pending.
func TestHookNeverOpensUpdateFiles(t *testing.T) {
	home := t.TempDir()
	for _, args := range [][]string{{"hook", "--provider", "claude", "--event", "Stop"}, {"hook", "--provider", "codex", "--event", "UserPromptSubmit"},
		{"git-hook", "wake", "post-commit", "1"}, {"git-hook", "post-checkout"}, {"version"}} {
		if run := runCxtProcess(t, home, nil, "{}", args...); run.code != 0 {
			t.Fatalf("%v: %+v", args, run)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".cxt")); !os.IsNotExist(err) {
		t.Fatalf("a hook wrote under ~/.cxt: %v", err)
	}
}

// The entry cxt setup writes to ~/.claude/settings.json is a command cxt
// takes, and `cxt hooks uninstall --user` takes cxt's entries out again.
func TestTheUserLevelHookCommandRuns(t *testing.T) {
	home := t.TempDir()
	run := runCxtProcess(t, home, nil, "{}", "hook", "--provider", "claude", "--event", "Stop@user")
	if run.code != 0 || run.stdout != "" || run.stderr != "" {
		t.Fatalf("user-level hook: %+v", run)
	}
	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"cxt hook --provider claude --event Stop@user"},{"type":"command","command":"mine"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if run = runCxtProcess(t, home, nil, "", "hooks", "uninstall", "--user"); run.code != 0 {
		t.Fatalf("uninstall --user: %+v", run)
	}
	data, _ := os.ReadFile(settings)
	if strings.Contains(string(data), "cxt hook") || !strings.Contains(string(data), "mine") {
		t.Fatalf("settings after uninstall: %q %+v", data, run)
	}
}
