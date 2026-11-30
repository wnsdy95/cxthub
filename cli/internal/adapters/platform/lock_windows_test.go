package platform

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Windows has no interrupted attempt.
func TestNothingIsInterruptedOnWindows(t *testing.T) {
	for _, err := range []error{syscall.EINTR, errorLockViolation, syscall.ERROR_ACCESS_DENIED} {
		if Interrupted(err) {
			t.Errorf("%v is taken for an interrupted attempt", err)
		}
	}
}

// A handle LockFileEx refuses is an error that names the call, not a busy
// lock; ERROR_LOCK_VIOLATION alone is busy.
func TestALockThatFailsIsAnError(t *testing.T) {
	f := openLockFile(t, filepath.Join(t.TempDir(), "x.lock"))
	_ = f.Close()
	busy, err := TryLock(f, Exclusive)
	var path *os.PathError
	if busy || !errors.As(err, &path) || path.Op != "LockFileEx" {
		t.Fatalf("a closed file: busy %v, %v", busy, err)
	}
}

// Unlocking a range that is not locked fails (ERROR_NOT_LOCKED), and a held
// lock is mandatory: another handle cannot read the file meanwhile.
func TestALockOnWindowsIsMandatory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := openLockFile(t, path)
	if err := Unlock(f); err == nil {
		t.Error("a lock that was not taken was released")
	}
	if isBusy(t, f, Exclusive) {
		t.Fatal("busy")
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Error("another handle read a file under an exclusive lock")
	}
	if err := Unlock(f); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "x" {
		t.Fatalf("after the release: %q, %v", raw, err)
	}
}
