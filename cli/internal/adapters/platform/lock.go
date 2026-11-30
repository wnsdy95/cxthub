package platform

import (
	"context"
	"fmt"
	"os"
	"time"
)

// LockMode is a shared or an exclusive lock of a whole file.
type LockMode int

const (
	// Shared may be held through several open files at once.
	Shared LockMode = iota + 1
	// Exclusive is held through one open file, while no other open file
	// holds a lock of the file.
	Exclusive
)

// TryLock makes one attempt to lock f without waiting. busy is true, with a
// nil error, when another open file holds a lock that conflicts. Any other
// failure is an error: a file system that does not lock files, or, on Unix,
// an attempt that a signal interrupted, for which Interrupted is true and
// which the caller may make again.
//
// The lock belongs to this open file: another os.File of the same path, in
// this process or another, conflicts with it (flock(2) locks an open file
// description, LockFileEx a handle), and closing f or ending the process
// releases it. A lock file is never deleted, so that every process locks the
// same file. On Windows the lock is also mandatory: while an exclusive lock
// is held, no other open file can read or write the file, and while a shared
// one is, no open file, f included, can write it. That does not matter for a
// file that serves only as a lock, and nothing is written under one.
//
// Open a lock file O_RDWR (or O_RDONLY, or O_WRONLY without O_APPEND). On
// Windows a handle opened O_WRONLY|O_APPEND, without O_TRUNC, may append
// but neither read nor write data, and LockFileEx refuses it: TryLock
// returns an access-denied error there, not busy, while flock on Unix locks
// the same file.
func TryLock(f *os.File, mode LockMode) (busy bool, err error) {
	if mode != Shared && mode != Exclusive {
		return false, fmt.Errorf("platform: lock mode %d is neither shared nor exclusive", mode)
	}
	return tryLock(f, mode)
}

// Interrupted reports whether err, an error of TryLock, is an attempt that a
// signal interrupted (EINTR). Windows has no such error.
func Interrupted(err error) bool { return interrupted(err) }

// Unlock releases the lock that TryLock or Lock took of f.
func Unlock(f *os.File) error { return unlock(f) }

// Lock takes a lock of f. It tries at once and, while another open file
// holds a lock that conflicts, again every poll; it returns ctx.Err() when
// ctx ends first. Any other failure of an attempt, an interrupted one
// included, is returned as it is.
func Lock(ctx context.Context, f *os.File, mode LockMode, poll time.Duration) error {
	for {
		busy, err := TryLock(f, mode)
		if err != nil || !busy {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}
