package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReplacePrivateFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state")
	// What stood there with other rights is replaced, rights included.
	if err := os.WriteFile(path, []byte("old and longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ReplacePrivateFile(path, ".state-", []byte("new")); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
		t.Fatalf("the file holds %q, %v", got, err)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("the file: %v %v, want mode 0600", info, err)
	}
	if err := ReplacePrivateFile(filepath.Join(dir, "missing", "state"), ".state-", nil); !os.IsNotExist(err) {
		t.Fatalf("in a folder that does not exist: %v", err)
	}
	// A folder with something in it cannot be renamed over.
	taken := filepath.Join(dir, "taken")
	if err := os.MkdirAll(filepath.Join(taken, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ReplacePrivateFile(taken, ".state-", []byte("new")); err == nil {
		t.Fatal("a file that cannot be put in its place is no error")
	}
	if left, err := filepath.Glob(filepath.Join(dir, ".state-*")); err != nil || len(left) != 0 {
		t.Fatalf("unfinished files: %q %v", left, err)
	}
}
