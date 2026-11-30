//go:build unix

package platform

import (
	"errors"
	"os"
	"syscall"
)

// tryLock is one flock(2) with LOCK_NB. EWOULDBLOCK, which is EAGAIN on
// Linux and macOS, is a lock that another open file holds.
func tryLock(f *os.File, mode LockMode) (bool, error) {
	how := syscall.LOCK_SH
	if mode == Exclusive {
		how = syscall.LOCK_EX
	}
	err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
	switch {
	case err == nil:
		return false, nil
	case errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EAGAIN):
		return true, nil
	}
	return false, err
}

func interrupted(err error) bool { return errors.Is(err, syscall.EINTR) }

func unlock(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
