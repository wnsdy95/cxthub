package platform

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// A junction, which any user may make, is refused as a link is.
func TestOpenNoFollowRefusesAJunction(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(dir, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, real).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	if info, err := os.Lstat(junction); err != nil || info.Mode()&(os.ModeIrregular|os.ModeSymlink) == 0 {
		t.Fatalf("the junction is %v, %v", info.Mode(), err)
	}
	for _, flag := range []int{os.O_RDONLY, os.O_RDWR, os.O_CREATE | os.O_RDWR} {
		if f, err := OpenNoFollow(junction, flag, 0o600); err == nil {
			_ = f.Close()
			t.Errorf("flag %#x: a junction was opened", flag)
		}
	}
	// What is in the junction's folder is reached through it, as through a
	// linked folder on Unix.
	f, err := OpenNoFollow(filepath.Join(junction, "file"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := os.Stat(filepath.Join(real, "file")); err != nil {
		t.Fatal(err)
	}
}

// os.Open, unlike OpenShared, keeps others from renaming the file: the
// reason OpenShared exists.
func TestOsOpenKeepsOthersFromRenaming(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "update.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Rename(path, filepath.Join(dir, "moved")); err == nil {
		t.Fatal("a file os.Open holds was renamed; OpenShared may not be needed any more")
	}
}

// A path longer than MAX_PATH is opened through \\?\, as os opens it.
func TestOpenSharedOpensALongPath(t *testing.T) {
	dir := t.TempDir()
	for len(dir) < 300 {
		dir = filepath.Join(dir, strings.Repeat("d", 50))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(path, []byte("long\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 8)
	if n, err := f.Read(buf); err != nil || string(buf[:n]) != "long\n" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}
	if got := extendedPath(path); !strings.HasPrefix(got, `\\?\`) {
		t.Fatalf("extendedPath(%s) = %s", path, got)
	}
	if got := extendedPath(`C:\short\name`); got != `C:\short\name` {
		t.Fatalf("a short path became %s", got)
	}
	share := `\\server\share\` + strings.Repeat("s", 260)
	if got := extendedPath(share); got != `\\?\UNC\server\share\`+strings.Repeat("s", 260) {
		t.Fatalf("a long share path became %s", got)
	}
}

// The handle OpenShared returns is not inherited by programs this process
// starts, as os.Open's is not.
func TestOpenSharedIsNotInherited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var flags uint32
	r1, _, e1 := kernel32.NewProc("GetHandleInformation").Call(f.Fd(), uintptr(unsafe.Pointer(&flags)))
	if r1 == 0 {
		t.Fatal(lastError(e1))
	}
	if flags&syscall.HANDLE_FLAG_INHERIT != 0 {
		t.Fatal("the handle is inheritable")
	}
}

// Whether a rename may replace a file that OpenShared holds is recorded, not
// required: MoveFileEx does so only with POSIX rename semantics, which
// depends on the Windows release and the file system; platform.Rename tries
// again meanwhile either way.
func TestReplacingAFileOpenShared(t *testing.T) {
	dir := t.TempDir()
	path, next := filepath.Join(dir, "update.json"), filepath.Join(dir, "update.json.new")
	for name, body := range map[string]string{path: "old", next: "new"} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f, err := OpenShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	t.Logf("os.Rename onto a file OpenShared holds: %v", os.Rename(next, path))
}

// ReadFile waits for a file that is held open without any sharing, which
// os.ReadFile is refused at once, and does not wait for one that is not there.
func TestReadFileWaitsForAHeldFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("state"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	held, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); !errors.Is(err, errorSharingViolation) {
		t.Fatalf("os.ReadFile of a held file: %v", err)
	}
	released := make(chan error, 1)
	go func() { time.Sleep(200 * time.Millisecond); released <- syscall.CloseHandle(held) }()
	start := time.Now()
	raw, err := ReadFile(path)
	if err != nil || string(raw) != "state" {
		t.Fatalf("%q, %v", raw, err)
	}
	if took := time.Since(start); took < 100*time.Millisecond {
		t.Errorf("ReadFile took %v, before the holder let go", took)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if _, err := ReadFile(path + ".missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing file: %v", err)
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("a file that is not there took %v", took)
	}
}

// OpenSharedNoFollow refuses a junction, a link to a folder, with ELOOP, as
// it refuses a link to a file.
func TestOpenSharedNoFollowRefusesAJunction(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(dir, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, real).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	if f, err := OpenSharedNoFollow(junction); !errors.Is(err, syscall.ELOOP) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("a junction was opened, or refused otherwise: %v", err)
	}
}
