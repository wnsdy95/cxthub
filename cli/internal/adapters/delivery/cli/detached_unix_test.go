//go:build unix

package cli

import (
	"fmt"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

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
