//go:build unix

package platform

import (
	"fmt"
	"path/filepath"
	"syscall"
	"testing"
)

// The errors selfupdate classified itself before this package, wrapped as
// os wraps them.
func TestUnixWriteErrors(t *testing.T) {
	for errno, want := range map[syscall.Errno][2]bool{
		syscall.EROFS: {true, false}, syscall.EPERM: {true, false}, syscall.EACCES: {true, false},
		syscall.ENOSPC: {false, true}, syscall.EIO: {false, false}, syscall.EDQUOT: {false, false},
	} {
		err := fmt.Errorf("write x: %w", errno)
		if got := [2]bool{IsWriteRefused(err), IsDiskFull(err)}; got != want {
			t.Errorf("%v: refused, full %v; want %v", errno, got, want)
		}
	}
}

// SyncDir of a folder that is not there fails, as fsync of it would.
func TestSyncDirOfNoFolder(t *testing.T) {
	if err := SyncDir(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a folder that is not there was synced")
	}
}
