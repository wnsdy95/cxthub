//go:build unix

package platform

import (
	"fmt"
	"path/filepath"
	"syscall"
	"testing"
)

// EINTR is the interrupted attempt the callers try again, also wrapped.
func TestInterruptedIsEINTR(t *testing.T) {
	if !Interrupted(syscall.EINTR) || !Interrupted(fmt.Errorf("lock: %w", syscall.EINTR)) {
		t.Fatal("EINTR is not taken for an interrupted attempt")
	}
	for _, errno := range []syscall.Errno{syscall.EWOULDBLOCK, syscall.ENOLCK, syscall.EBADF} {
		if Interrupted(errno) {
			t.Errorf("%v is taken for an interrupted attempt", errno)
		}
	}
}

// A descriptor flock(2) refuses is an error, not a busy lock.
func TestALockThatFailsIsAnError(t *testing.T) {
	f := openLockFile(t, filepath.Join(t.TempDir(), "x.lock"))
	_ = f.Close()
	if busy, err := TryLock(f, Exclusive); busy || err == nil {
		t.Fatalf("a closed file: busy %v, %v", busy, err)
	}
}
