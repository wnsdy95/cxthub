package platform

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// SyncDir of a folder that names a new file succeeds.
func TestSyncDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SyncDir(dir); err != nil {
		t.Fatal(err)
	}
}

// Rename replaces a file that nobody holds at once, and fails on a source
// that is not there.
func TestRename(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	for name, body := range map[string]string{from: "new", to: "old"} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(to); err != nil || string(raw) != "new" {
		t.Fatalf("%q, %v", raw, err)
	}
	if err := Rename(from, to); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a source that is not there: %v", err)
	}
}

// A write to a read-only file is a refused write, not a full disk.
func TestAReadOnlyFileRefusesTheWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("x"), 0o400); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err == nil {
		_ = f.Close()
		t.Skip("this user may write a read-only file (root)")
	}
	if !IsWriteRefused(err) || IsDiskFull(err) {
		t.Fatalf("refused %v, full %v: %v", IsWriteRefused(err), IsDiskFull(err), err)
	}
	if IsWriteRefused(errors.New("x")) || IsDiskFull(errors.New("x")) || IsWriteRefused(nil) || IsDiskFull(nil) {
		t.Fatal("an error of no system is classified")
	}
}

// RenameNoReplace moves a file to a name nobody has taken.
func TestRenameNoReplaceMovesAside(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "post-commit"), filepath.Join(dir, "post-commit.pre-cxt")
	if err := os.WriteFile(from, []byte("the user's hook"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RenameNoReplace(from, to); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(to); err != nil || string(raw) != "the user's hook" {
		t.Fatalf("%q, %v", raw, err)
	}
	if err := RenameNoReplace(from, to); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a source that is not there: %v", err)
	}
}
