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
// again with a growing pause on the errors that a file someone holds for a
// moment gives, as cmd/internal/robustio does: ERROR_ACCESS_DENIED (the
// target is open without FILE_SHARE_DELETE, or is being deleted),
// ERROR_SHARING_VIOLATION (the source is open without it), and
// ERROR_FILE_NOT_FOUND (a file another process is replacing at that
// moment). The last error is returned once the time is up.
func rename(oldpath, newpath string) error {
	deadline := time.Now().Add(renameRetryFor)
	pause := time.Millisecond
	for {
		err := os.Rename(oldpath, newpath)
		if err == nil || !heldForAMoment(err) || time.Now().Add(pause).After(deadline) {
			return err
		}
		time.Sleep(pause)
		pause = min(2*pause, 100*time.Millisecond)
	}
}

func heldForAMoment(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, errorSharingViolation) || errors.Is(err, syscall.ERROR_FILE_NOT_FOUND)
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
