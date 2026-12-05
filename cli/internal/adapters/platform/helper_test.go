package platform

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary serve as the other process of a test, as
// CXT_PLATFORM_HELPER says:
//   - "report": write this process's number and working folder to
//     CXT_PLATFORM_MARKER, then wait CXT_PLATFORM_SLEEP and exit;
//   - "lock": take an exclusive lock of CXT_PLATFORM_LOCK, write the marker,
//     and wait CXT_PLATFORM_SLEEP holding it.
func TestMain(m *testing.M) {
	switch os.Getenv("CXT_PLATFORM_HELPER") {
	case "":
		os.Exit(m.Run())
	case "report":
		cwd, _ := os.Getwd()
		writeMarker(fmt.Sprintf("%d\n%s\n", os.Getpid(), cwd))
	case "lock":
		f, err := OpenNoFollow(os.Getenv("CXT_PLATFORM_LOCK"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		if busy, err := TryLock(f, Exclusive); busy || err != nil {
			fmt.Fprintln(os.Stderr, "lock:", busy, err)
			os.Exit(3)
		}
		writeMarker("locked\n")
	default:
		// Helpers of tests built only for some systems or tags.
		if run := moreHelpers[os.Getenv("CXT_PLATFORM_HELPER")]; run != nil {
			run()
		}
	}
	if wait, err := time.ParseDuration(os.Getenv("CXT_PLATFORM_SLEEP")); err == nil {
		time.Sleep(wait)
	}
	os.Exit(0)
}

// moreHelpers are helper modes that test files built only for some systems
// or tags add in their init functions.
var moreHelpers = map[string]func(){}

// writeMarker writes text to CXT_PLATFORM_MARKER at once: through a
// temporary file and a rename, so that the test reads all of it or nothing.
func writeMarker(text string) {
	marker := os.Getenv("CXT_PLATFORM_MARKER")
	if os.WriteFile(marker+".tmp", []byte(text), 0o600) == nil {
		_ = os.Rename(marker+".tmp", marker)
	}
}

// helper is a command that runs this test binary as the helper of mode.
func helper(t *testing.T, mode, marker, sleep string, env ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append(os.Environ(), append([]string{"CXT_PLATFORM_HELPER=" + mode, "CXT_PLATFORM_MARKER=" + marker, "CXT_PLATFORM_SLEEP=" + sleep}, env...)...)
	return cmd
}

// readMarker waits up to ten seconds for marker and returns its lines.
func readMarker(t *testing.T, marker string) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if raw, err := os.ReadFile(marker); err == nil {
			return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		}
		if time.Now().After(deadline) {
			t.Fatalf("the helper did not write %s", marker)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// markerPID is the process number a "report" helper wrote.
func markerPID(t *testing.T, lines []string) int {
	t.Helper()
	pid, err := strconv.Atoi(lines[0])
	if err != nil || len(lines) != 2 {
		t.Fatalf("marker %q", lines)
	}
	return pid
}
