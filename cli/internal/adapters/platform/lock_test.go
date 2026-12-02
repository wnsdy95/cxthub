package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openLockFile(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := OpenNoFollow(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func isBusy(t *testing.T, f *os.File, mode LockMode) bool {
	t.Helper()
	busy, err := TryLock(f, mode)
	if err != nil {
		t.Fatalf("TryLock: %v", err)
	}
	return busy
}

// Two open files of one path conflict as two processes do: flock(2) locks an
// open file description and LockFileEx a handle, so the same rules hold in
// one process on every system.
func TestLocksOfTwoOpenFilesConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	a, b := openLockFile(t, path), openLockFile(t, path)

	if isBusy(t, a, Exclusive) {
		t.Fatal("the first exclusive lock is busy")
	}
	if !isBusy(t, b, Exclusive) {
		t.Fatal("a second exclusive lock was taken while the first is held")
	}
	if !isBusy(t, b, Shared) {
		t.Fatal("a shared lock was taken while an exclusive one is held")
	}
	if err := Unlock(a); err != nil {
		t.Fatal(err)
	}
	if isBusy(t, b, Shared) {
		t.Fatal("a shared lock is busy after the exclusive one was released")
	}
	if isBusy(t, a, Shared) {
		t.Fatal("a second shared lock is busy")
	}
	if !isBusy(t, openLockFile(t, path), Exclusive) {
		t.Fatal("an exclusive lock was taken while two shared ones are held")
	}
	if err := Unlock(a); err != nil {
		t.Fatal(err)
	}
	if err := Unlock(b); err != nil {
		t.Fatal(err)
	}
	if isBusy(t, openLockFile(t, path), Exclusive) {
		t.Fatal("an exclusive lock is busy after both shared ones were released")
	}
}

// Closing the file releases its lock. Windows may take a moment to release
// the locks of a closed handle, so the lock is looked at for up to a second.
func TestClosingReleasesTheLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	a, err := OpenNoFollow(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if isBusy(t, a, Exclusive) {
		t.Fatal("busy")
	}
	_ = a.Close()
	b := openLockFile(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := Lock(ctx, b, Exclusive, 10*time.Millisecond); err != nil {
		t.Fatalf("the lock of a closed file was not released: %v", err)
	}
}

// A lock another process holds is busy, and it is released when that
// process ends, as when a cxt that holds it is killed.
func TestALockHeldByAnotherProcess(t *testing.T) {
	dir := t.TempDir()
	path, marker := filepath.Join(dir, "x.lock"), filepath.Join(dir, "marker")
	holder := helper(t, "lock", marker, "30s", "CXT_PLATFORM_LOCK="+path)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	if lines := readMarker(t, marker); len(lines) != 1 || lines[0] != "locked" {
		t.Fatalf("marker %q", lines)
	}
	f := openLockFile(t, path)
	if !isBusy(t, f, Exclusive) || !isBusy(t, f, Shared) {
		t.Fatal("a lock was taken while another process holds an exclusive one")
	}
	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := Lock(ctx, f, Exclusive, 10*time.Millisecond); err != nil {
		t.Fatalf("the lock of a killed process was not released: %v", err)
	}
}

// Lock waits for the holder, and gives up when ctx ends.
func TestLockWaitsAndGivesUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	a, b := openLockFile(t, path), openLockFile(t, path)
	if isBusy(t, a, Exclusive) {
		t.Fatal("busy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := Lock(ctx, b, Exclusive, 5*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a held lock: %v", err)
	}
	released := make(chan error, 1)
	go func() { time.Sleep(30 * time.Millisecond); released <- Unlock(a) }()
	if err := Lock(context.Background(), b, Exclusive, 5*time.Millisecond); err != nil {
		t.Fatalf("after the holder released it: %v", err)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	// A context that has ended does not keep Lock from taking a free lock:
	// it is looked at only while the lock is busy.
	if err := Unlock(b); err != nil {
		t.Fatal(err)
	}
	if err := Lock(ctx, b, Exclusive, 5*time.Millisecond); err != nil {
		t.Fatalf("a free lock with an ended context: %v", err)
	}
}

func TestTryLockRefusesAnUnknownMode(t *testing.T) {
	f := openLockFile(t, filepath.Join(t.TempDir(), "x.lock"))
	if _, err := TryLock(f, 0); err == nil {
		t.Fatal("mode 0 was taken for a lock")
	}
}

// What is not an interrupted attempt is not taken for one.
func TestInterruptedIsOnlyAnInterruption(t *testing.T) {
	for _, err := range []error{nil, errors.New("x"), context.Canceled} {
		if Interrupted(err) {
			t.Errorf("%v is taken for an interrupted attempt", err)
		}
	}
}
