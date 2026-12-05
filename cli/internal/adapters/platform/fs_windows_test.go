package platform

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The Windows errors, and the invented Unix values of Windows' syscall
// package, which no Windows call returns, are not taken for a full disk.
func TestWindowsWriteErrors(t *testing.T) {
	for errno, want := range map[syscall.Errno][2]bool{
		syscall.ERROR_ACCESS_DENIED: {true, false}, errorWriteProtect: {true, false},
		errorDiskFull: {false, true}, errorHandleDiskFull: {false, true},
		errorSharingViolation: {false, false}, syscall.ENOSPC: {false, false}, syscall.EROFS: {false, false},
	} {
		err := &os.PathError{Op: "write", Path: "x", Err: errno}
		if got := [2]bool{IsWriteRefused(err), IsDiskFull(err)}; got != want {
			t.Errorf("%d %v: refused, full %v; want %v", uint32(errno), errno, got, want)
		}
	}
}

// SyncDir does nothing on Windows, also for a folder that is not there.
func TestSyncDirDoesNothing(t *testing.T) {
	if err := SyncDir(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Fatal(err)
	}
}

// Rename waits for a target that another handle holds without
// FILE_SHARE_DELETE, as os.Open holds it, and replaces it once that handle
// is closed; a target held for longer than two seconds fails.
func TestRenameWaitsForAHeldFile(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(from, "new")
	write(to, "old")
	held, err := os.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err == nil {
		t.Fatal("os.Rename replaced a held file at once; the retry may not be needed any more")
	}
	released := make(chan error, 1)
	go func() { time.Sleep(200 * time.Millisecond); released <- held.Close() }()
	start := time.Now()
	if err := Rename(from, to); err != nil {
		t.Fatalf("after the holder let go: %v", err)
	}
	if took := time.Since(start); took < 100*time.Millisecond {
		t.Errorf("Rename took %v, before the holder let go", took)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(to); err != nil || string(raw) != "new" {
		t.Fatalf("%q, %v", raw, err)
	}

	write(from, "newer")
	held, err = os.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	start = time.Now()
	err = Rename(from, to)
	took := time.Since(start)
	if err == nil || !heldForAMoment(err) {
		t.Fatalf("a file held for good: %v", err)
	}
	if took < time.Second || took > 5*time.Second {
		t.Errorf("Rename gave up after %v", took)
	}
	t.Logf("gave up after %v: %v", took, err)
}

// RenameNoReplace leaves a file at the new name as it is, and a rename whose
// source is not there fails at once instead of waiting for one to appear.
func TestRenameNoReplaceKeepsWhatIsThere(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "post-commit"), filepath.Join(dir, "post-commit.pre-cxt")
	for name, body := range map[string]string{from: "cxt's hook", to: "the user's hook"} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := RenameNoReplace(from, to); !errors.Is(err, os.ErrExist) {
		t.Fatalf("a taken name: %v", err)
	}
	if raw, err := os.ReadFile(to); err != nil || string(raw) != "the user's hook" {
		t.Fatalf("%q, %v", raw, err)
	}
	start := time.Now()
	if err := Rename(filepath.Join(dir, "missing"), to); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a source that is not there: %v", err)
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("a rename of a source that is not there took %v", took)
	}
}
