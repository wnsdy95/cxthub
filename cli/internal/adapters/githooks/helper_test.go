package githooks

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
)

// TestMain lets a copy of the test binary stand in for cxt, where a hook
// script calls it: with REVIEW_STANDIN=cxt it does what these variables say,
// each only when set, and exits with REVIEW_CXT_STATUS (0 when unset):
//   - REVIEW_CXT_INPUT: write what it was given on its standard input there;
//   - REVIEW_CXT_ARGS: write its arguments there, each ended by a NUL byte;
//   - REVIEW_CXT_CALLS: add the line "called" there;
//   - REVIEW_CXT_PUSHING: write "runs" or "ended" there, as the system says
//     of the process its fourth argument names, the one a pre-push hook says
//     pushes.
//
// A program, unlike a shell script, starts on every system, and it asks the
// system itself whether a process runs: a shell's kill -0 on Windows knows
// only the shell's own processes.
func TestMain(m *testing.M) {
	if os.Getenv("REVIEW_STANDIN") == "cxt" {
		os.Exit(standInCxt(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func standInCxt(args []string) int {
	write := func(variable, text string, flag int) {
		if path := os.Getenv(variable); path != "" {
			f, err := os.OpenFile(path, flag|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				os.Exit(3)
			}
			if _, err := f.WriteString(text); err != nil {
				os.Exit(3)
			}
			if err := f.Close(); err != nil {
				os.Exit(3)
			}
		}
	}
	if os.Getenv("REVIEW_CXT_INPUT") != "" {
		input, err := io.ReadAll(os.Stdin)
		if err != nil {
			return 3
		}
		write("REVIEW_CXT_INPUT", string(input), os.O_TRUNC)
	}
	var listed strings.Builder
	for _, arg := range args {
		listed.WriteString(arg + "\x00")
	}
	write("REVIEW_CXT_ARGS", listed.String(), os.O_TRUNC)
	write("REVIEW_CXT_CALLS", "called\n", os.O_APPEND)
	state := "ended\n"
	if len(args) >= 4 {
		if pid, err := strconv.Atoi(args[3]); err == nil && platform.StateOf(pid) == platform.ProcessRunning {
			state = "runs\n"
		}
	}
	write("REVIEW_CXT_PUSHING", state, os.O_TRUNC)
	status, _ := strconv.Atoi(os.Getenv("REVIEW_CXT_STATUS"))
	return status
}

// hookCommand runs the hook script at path with args, as Git runs a hook. On
// Unix the system starts the script itself. Windows does not start a shell
// script: Git for Windows hands it to its own sh, with a path written with
// forward slashes, and so does this.
func hookCommand(t *testing.T, path string, args ...string) *exec.Cmd {
	t.Helper()
	if runtime.GOOS != "windows" {
		return exec.Command(path, args...)
	}
	return exec.Command(shellProgram(t), append([]string{filepath.ToSlash(path)}, args...)...)
}

// shellProgram is the POSIX shell Git runs hooks with: /bin/sh on Unix, and
// on Windows the sh of Git for Windows, found on PATH.
func shellProgram(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		return "/bin/sh"
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatalf("no sh on PATH to run hook scripts with, as Git for Windows has: %v", err)
	}
	return sh
}

// ppidIsTheHooksCaller reports whether a hook script's $PPID is the number
// of the process that ran it, as on Unix. Git for Windows' sh numbers its own
// processes, and a shell a Windows program started says 1, so there cxt
// finds the pushing git another way and the fourth argument says nothing.
func ppidIsTheHooksCaller() bool { return runtime.GOOS != "windows" }
