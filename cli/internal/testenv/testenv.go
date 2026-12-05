// Package testenv points the folders cxt finds through the environment at a
// test's own folders, on every system: the home folder, the cache folder and
// the configuration folder have different variables on Unix and on Windows.
package testenv

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// SetHome makes dir the home folder for the rest of the test: HOME, which
// os.UserHomeDir reads on Unix and Git reads everywhere, and USERPROFILE,
// which os.UserHomeDir reads on Windows. APPDATA and LOCALAPPDATA, where
// Windows keeps configuration and caches, move under dir as they are under
// a real profile. An empty dir leaves the test without a home folder.
func SetHome(t testing.TB, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if dir == "" {
		t.Setenv("APPDATA", "")
		t.Setenv("LOCALAPPDATA", "")
		return
	}
	t.Setenv("APPDATA", filepath.Join(dir, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "AppData", "Local"))
}

// SetCacheHome makes dir the folder os.UserCacheDir returns on Linux
// (XDG_CACHE_HOME) and on Windows (LOCALAPPDATA). macOS has no variable for
// it: there it stays under the home folder, in Library/Caches.
func SetCacheHome(t testing.TB, dir string) {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
}

// HasPermissionBits reports whether files keep the Unix permission bits cxt
// sets. Windows has none: Go reports 0666 (or 0444 when read-only) for every
// file and 0777 for every folder, and who may read a file is decided by its
// access control list, which a new file inherits from its folder.
func HasPermissionBits() bool { return runtime.GOOS != "windows" }

// SkipWithoutPermissionBits skips a test that is only about permission bits
// on a system without them.
func SkipWithoutPermissionBits(t testing.TB) {
	t.Helper()
	if !HasPermissionBits() {
		t.Skip("Windows has no Unix permission bits: who may read a file is decided by its access control list")
	}
}

// StandIn copies the running test binary into dir under name, with the
// suffix programs have on this system (.exe on Windows), and returns the
// copy's path. A test's TestMain makes the copy act as the program it stands
// in for, when a variable the test sets says so: unlike a shell script, a
// program starts on every system, and is found on PATH on Windows.
func StandIn(t testing.TB, dir, name string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	in, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
