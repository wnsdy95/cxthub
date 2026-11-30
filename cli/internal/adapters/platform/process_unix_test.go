//go:build unix

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A detached program leads a session of its own, and with it a process
// group, which getpgid(2) shows (the syscall package has no getsid). It
// keeps no descriptor of its caller open: a pipe handed to this process
// without close-on-exec, as a shell's `3>&1` is, reaches its end when this
// process closes it, not when the detached program ends.
func TestSpawnDetachedLeadsASessionAndKeepsNoPipe(t *testing.T) {
	var p [2]int
	// syscall.Pipe makes descriptors without close-on-exec.
	if err := syscall.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	read, write := p[0], p[1]
	defer syscall.Close(read)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "marker")
	t.Setenv("CXT_PLATFORM_HELPER", "report")
	t.Setenv("CXT_PLATFORM_MARKER", marker)
	t.Setenv("CXT_PLATFORM_SLEEP", "10s")
	if err := SpawnDetached(t.TempDir(), exe, "-test.run=^$"); err != nil {
		t.Fatal(err)
	}
	pid := markerPID(t, readMarker(t, marker))
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if group, err := syscall.Getpgid(pid); err != nil || group != pid {
		t.Errorf("the detached program is in process group %d, not its own %d: %v", group, pid, err)
	}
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

// A process of another user exists: kill(pid, 0) is refused with EPERM.
func TestStateOfAnotherUsersProcess(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may signal every process")
	}
	if got := StateOf(1); got != ProcessRunning {
		t.Fatalf("process 1: %v", got)
	}
}
