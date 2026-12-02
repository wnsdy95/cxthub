//go:build unix

package platform

import (
	"errors"
	"os"
	"syscall"
)

// isOwner compares fstat(2)'s owner with the effective user ID.
func isOwner(f *os.File) (bool, error) {
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false, errors.New("platform: " + f.Name() + " has no owner")
	}
	return int(st.Uid) == os.Geteuid(), nil
}

func isElevated() (bool, error) { return os.Geteuid() == 0, nil }
