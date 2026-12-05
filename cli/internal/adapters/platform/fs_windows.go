package platform

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"
)

func syncDir(string) error { return nil }

// renameRetryFor is how long rename tries again, as cmd/go's robustio does.
const renameRetryFor = 2 * time.Second

// rename is os.Rename (MoveFileEx with MOVEFILE_REPLACE_EXISTING), tried
// again with a growing pause while a file is held for a moment: on
// ERROR_ACCESS_DENIED (the target is open, even with FILE_SHARE_DELETE, or
// is being deleted) and ERROR_SHARING_VIOLATION (the source is open without
// FILE_SHARE_DELETE). The last error is returned once the time is up. A
// source that is not there fails at once: waiting for one that another
// process may put there could move a file that process just put, over
// whatever is at newpath by then.
func rename(oldpath, newpath string) error {
	return retryWhileHeld(func() error { return os.Rename(oldpath, newpath) })
}

// renameNoReplace is MoveFile, which fails with ERROR_ALREADY_EXISTS when
// newpath exists, tried again as rename is.
func renameNoReplace(oldpath, newpath string) error {
	return retryWhileHeld(func() error {
		from, err := syscall.UTF16PtrFromString(extendedPath(oldpath))
		if err != nil {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: err}
		}
		to, err := syscall.UTF16PtrFromString(extendedPath(newpath))
		if err != nil {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: err}
		}
		if err := syscall.MoveFile(from, to); err != nil {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: err}
		}
		return nil
	})
}

// retryWhileHeld runs move until it succeeds, fails otherwise than on a held
// file, or renameRetryFor has passed.
func retryWhileHeld(move func() error) error {
	deadline := time.Now().Add(renameRetryFor)
	pause := time.Millisecond
	for {
		err := move()
		if err == nil || !heldForAMoment(err) || time.Now().Add(pause).After(deadline) {
			return err
		}
		time.Sleep(pause)
		pause = min(2*pause, 100*time.Millisecond)
	}
}

func heldForAMoment(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, errorSharingViolation)
}

// isWriteRefused: ERROR_ACCESS_DENIED, which fs.ErrPermission matches, and
// ERROR_WRITE_PROTECT (read-only media). The EACCES, EPERM and EROFS of
// Windows' syscall package are values Go invented that no Windows call
// returns.
func isWriteRefused(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, errorWriteProtect)
}

// isDiskFull: ERROR_DISK_FULL, and ERROR_HANDLE_DISK_FULL, which some
// writes give instead. syscall.ENOSPC is invented, as EACCES is.
func isDiskFull(err error) bool {
	return errors.Is(err, errorDiskFull) || errors.Is(err, errorHandleDiskFull)
}
