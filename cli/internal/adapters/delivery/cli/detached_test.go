package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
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
	os.Exit(m.Run())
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
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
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

// A detached program keeps no descriptor of its caller open: a pipe handed
// to cxt without close-on-exec, as a shell's `3>&1` or a tool runner's extra
// pipe is, reaches its end when cxt is done with it, not when the detached
// program ends.
func TestADetachedProgramKeepsNoPipeOfTheCaller(t *testing.T) {
	var p [2]int
	// syscall.Pipe makes descriptors without close-on-exec.
	if err := syscall.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	read, write := p[0], p[1]
	if read <= 2 || write <= 2 {
		t.Fatalf("pipe %v", p)
	}
	defer syscall.Close(read)
	marker := filepath.Join(t.TempDir(), "child")
	t.Setenv("CXT_TEST_DETACHED_CHILD", marker)
	t.Setenv("CXT_TEST_DETACHED_SLEEP", "10s")
	spawnDetached(t.TempDir(), "git-hook", "detached-child")
	waitForDetachedChild(t, marker)
	if err := syscall.Close(write); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		var b [1]byte
		n, err := syscall.Read(read, b[:])
		if err == nil && n != 0 {
			err = fmt.Errorf("read %d bytes", n)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the pipe did not reach its end: the detached program keeps the caller's descriptor open")
	}
}
