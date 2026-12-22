//go:build unix

package platform

import (
	"os"
	"syscall"
)

// openNoFollow adds O_NOFOLLOW: open(2) fails with ELOOP on a symbolic link.
func openNoFollow(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag|syscall.O_NOFOLLOW, perm)
}

// openShared is os.Open: on Unix an open file never keeps another process
// from renaming or removing it.
func openShared(name string) (*os.File, error) { return os.Open(name) }

// readFile is os.ReadFile: a rename over the file never keeps it from being
// read.
func readFile(name string) ([]byte, error) { return os.ReadFile(name) }

// openSharedNoFollow is openNoFollow for reading.
func openSharedNoFollow(name string) (*os.File, error) {
	return openNoFollow(name, os.O_RDONLY, 0)
}
