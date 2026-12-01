package platform

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const (
	lockfileFailImmediately = 0x00000001 // LOCKFILE_FAIL_IMMEDIATELY
	lockfileExclusiveLock   = 0x00000002 // LOCKFILE_EXCLUSIVE_LOCK
	// allBytes, as both halves of the length, locks from offset 0 to the
	// largest offset there is, as cmd/go's lockedfile does: a range past the
	// end of a file may be locked, so the lock covers the whole file whatever
	// it holds.
	allBytes = 0xFFFFFFFF
)

// tryLock is LockFileEx with LOCKFILE_FAIL_IMMEDIATELY over the whole file.
// os.OpenFile opens files for synchronous I/O (without
// FILE_FLAG_OVERLAPPED), so the call returns at once and the OVERLAPPED only
// gives the offset of the range, zero. A range that another handle holds
// fails with ERROR_LOCK_VIOLATION, the busy answer that EWOULDBLOCK is for
// flock. The handle must have GENERIC_READ or GENERIC_WRITE access (the
// system checks for FILE_READ_DATA or FILE_WRITE_DATA, and fails the call
// with ERROR_ACCESS_DENIED without either). os.OpenFile gives one to every
// handle but a write-only append one: for O_WRONLY|O_APPEND without O_TRUNC,
// syscall.Open drops GENERIC_WRITE for FILE_APPEND_DATA, so such a handle
// cannot be locked here, though flock locks it on Unix. TryLock says so.
func tryLock(f *os.File, mode LockMode) (bool, error) {
	flags := uintptr(lockfileFailImmediately)
	if mode == Exclusive {
		flags |= lockfileExclusiveLock
	}
	ol := new(syscall.Overlapped)
	r1, _, e1 := procLockFileEx.Call(f.Fd(), flags, 0, allBytes, allBytes, uintptr(unsafe.Pointer(ol)))
	if r1 != 0 {
		return false, nil
	}
	err := lastError(e1)
	if errors.Is(err, errorLockViolation) {
		return true, nil
	}
	return false, &os.PathError{Op: "LockFileEx", Path: f.Name(), Err: err}
}

func interrupted(error) bool { return false }

// unlock is UnlockFileEx of the range tryLock locked. Closing the handle
// releases its locks too, but the system may take a moment to do so, which
// is why every lock is released explicitly first.
func unlock(f *os.File) error {
	ol := new(syscall.Overlapped)
	r1, _, e1 := procUnlockFileEx.Call(f.Fd(), 0, allBytes, allBytes, uintptr(unsafe.Pointer(ol)))
	if r1 != 0 {
		return nil
	}
	return &os.PathError{Op: "UnlockFileEx", Path: f.Name(), Err: lastError(e1)}
}
