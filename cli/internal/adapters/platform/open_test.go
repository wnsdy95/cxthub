package platform

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// symlinkOrSkip makes a symbolic link, or skips the test where this user may
// not make one (Windows without Developer Mode or the privilege).
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic link here: %v", err)
	}
}

// A regular file is opened, created when asked, with the flags given.
func TestOpenNoFollowOpensAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	f, err := OpenNoFollow(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("one\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if f, err = OpenNoFollow(path, os.O_WRONLY|os.O_APPEND, 0); err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("two\n")
	_ = f.Close()
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "one\ntwo\n" {
		t.Fatalf("%q, %v", raw, err)
	}
	if _, err := OpenNoFollow(filepath.Join(t.TempDir(), "missing"), os.O_RDONLY, 0); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing file: %v", err)
	}
}

// A link at the last component is refused with ELOOP, as O_NOFOLLOW refuses
// it, and its target is left as it is, also a target that does not exist.
func TestOpenNoFollowRefusesALink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	symlinkOrSkip(t, target, link)
	for _, flag := range []int{os.O_RDONLY, os.O_RDWR, os.O_CREATE | os.O_RDWR, os.O_APPEND | os.O_CREATE | os.O_WRONLY} {
		if f, err := OpenNoFollow(link, flag, 0o600); !errors.Is(err, syscall.ELOOP) {
			if f != nil {
				_ = f.Close()
			}
			t.Errorf("flag %#x: a symbolic link was opened, or refused otherwise: %v", flag, err)
		}
	}
	if raw, _ := os.ReadFile(target); string(raw) != "x" {
		t.Fatalf("the target was changed: %q", raw)
	}
	dangling := filepath.Join(dir, "dangling")
	symlinkOrSkip(t, filepath.Join(dir, "nothing"), dangling)
	if f, err := OpenNoFollow(dangling, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		_ = f.Close()
		t.Fatal("a link to nothing was opened")
	}
	if _, err := os.Lstat(filepath.Join(dir, "nothing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the link's target was created: %v", err)
	}
}

// A link in a folder above the last component is followed.
func TestOpenNoFollowFollowsLinkedFolders(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(dir, "linked")
	symlinkOrSkip(t, real, linked)
	f, err := OpenNoFollow(filepath.Join(linked, "file"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := os.Stat(filepath.Join(real, "file")); err != nil {
		t.Fatal(err)
	}
}

// OpenShared reads a file that can be renamed away and removed while it is
// open, with a new file put at its name meanwhile; the open file still reads
// what it opened.
func TestOpenSharedLetsOthersRenameAndRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(path, []byte("line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	moved := filepath.Join(dir, "moved.jsonl")
	if err := os.Rename(path, moved); err != nil {
		t.Fatalf("a file open with OpenShared could not be renamed: %v", err)
	}
	if err := os.WriteFile(path, []byte("new\n"), 0o600); err != nil {
		t.Fatalf("a file could not be put at its name: %v", err)
	}
	buf := make([]byte, 16)
	if n, err := f.Read(buf); err != nil || string(buf[:n]) != "line\n" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}
	if err := os.Remove(moved); err != nil {
		t.Fatalf("a file open with OpenShared could not be removed: %v", err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "new\n" {
		t.Fatalf("the new file: %q, %v", raw, err)
	}
	if _, err := OpenShared(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing file: %v", err)
	}
	if _, err := OpenShared(""); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no name: %v", err)
	}
}

// ReadFile reads a file that is replaced again and again meanwhile: whole, one
// content or the other, and never refused.
func TestReadFileWhileTheFileIsReplaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	bodies := []string{strings.Repeat("a", 5000), strings.Repeat("b", 9000)}
	if err := os.WriteFile(path, []byte(bodies[0]), 0o600); err != nil {
		t.Fatal(err)
	}
	replaced := make(chan error, 1)
	go func() {
		for n := range 200 {
			next := filepath.Join(dir, "next")
			if err := os.WriteFile(next, []byte(bodies[n%2]), 0o600); err != nil {
				replaced <- err
				return
			}
			if err := Rename(next, path); err != nil {
				replaced <- err
				return
			}
		}
		replaced <- nil
	}()
	for reads := 0; ; reads++ {
		raw, err := ReadFile(path)
		if err != nil || string(raw) != bodies[0] && string(raw) != bodies[1] {
			t.Fatalf("read %d: %d bytes, %v", reads, len(raw), err)
		}
		select {
		case err := <-replaced:
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ReadFile(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a missing file: %v", err)
			}
			return
		case <-time.After(time.Millisecond): // the file is not held all the time
		}
	}
}

// OpenSharedNoFollow reads a file others may rename while it is open, as
// OpenShared does, and refuses a link at the last component with ELOOP, as
// OpenNoFollow does.
func TestOpenSharedNoFollow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "update.json")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenSharedNoFollow(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Rename(path, filepath.Join(dir, "moved.json")); err != nil {
		t.Fatalf("a file open with OpenSharedNoFollow could not be renamed: %v", err)
	}
	buf := make([]byte, 8)
	if n, err := f.Read(buf); err != nil || string(buf[:n]) != "{}\n" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}
	if _, err := OpenSharedNoFollow(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing file: %v", err)
	}
	link := filepath.Join(dir, "link")
	symlinkOrSkip(t, filepath.Join(dir, "moved.json"), link)
	if f, err := OpenSharedNoFollow(link); !errors.Is(err, syscall.ELOOP) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("a symbolic link was opened, or refused otherwise: %v", err)
	}
}
