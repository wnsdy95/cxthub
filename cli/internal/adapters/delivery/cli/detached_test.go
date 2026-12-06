package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets a test start this test binary as the detached program:
// with CXT_TEST_DETACHED_CHILD set, it writes its process number and its
// working folder to that file, waits CXT_TEST_DETACHED_SLEEP, and exits.
func TestMain(m *testing.M) {
	if marker := os.Getenv("CXT_TEST_DETACHED_CHILD"); marker != "" {
		cwd, _ := os.Getwd()
		tmp := marker + ".tmp"
		if os.WriteFile(tmp, []byte(fmt.Sprintf("%d\n%s\n", os.Getpid(), cwd)), 0o600) == nil {
			_ = os.Rename(tmp, marker)
		}
		if wait, err := time.ParseDuration(os.Getenv("CXT_TEST_DETACHED_SLEEP")); err == nil {
			time.Sleep(wait)
		}
		os.Exit(0)
	}
	// Commands and Git hooks under test list repositories in ~/.cxt: the
	// package runs with a home folder of its own, never the real one. A
	// test that needs another sets HOME itself.
	home, err := os.MkdirTemp("", "cxt-cli-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

// realStartUpdateCheck is startUpdateCheck as the program has it, before any
// test replaces it.
var realStartUpdateCheck = startUpdateCheck

// waitForDetachedChild waits for the detached test binary to write marker,
// and returns its process number and working folder. The process is
// stopped when the test ends.
func waitForDetachedChild(t *testing.T, marker string) (int, string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, err := os.ReadFile(marker)
		if err == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			pid, perr := strconv.Atoi(lines[0])
			if perr != nil || len(lines) != 2 {
				t.Fatalf("marker: %q", raw)
			}
			t.Cleanup(func() {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
				}
			})
			return pid, lines[1]
		}
		if time.Now().After(deadline) {
			t.Fatal("the detached program did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The update check a command starts runs in the root folder, so that a
// TMPDIR that no longer exists cannot keep it from starting.
func TestTheUpdateCheckStartsWithoutATempFolder(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child")
	t.Setenv("CXT_TEST_DETACHED_CHILD", marker)
	t.Setenv("TMPDIR", filepath.Join(filepath.Dir(marker), "gone"))
	realStartUpdateCheck()
	if _, cwd := waitForDetachedChild(t, marker); cwd != "/" {
		t.Fatalf("the check runs in %s", cwd)
	}
}
