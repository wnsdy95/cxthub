// Package testenv points the folders cxt finds through the environment at a
// test's own folders, on every system: the home folder, the cache folder and
// the configuration folder have different variables on Unix and on Windows.
package testenv

import (
	"path/filepath"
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
