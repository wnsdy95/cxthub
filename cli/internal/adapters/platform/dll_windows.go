package platform

import (
	"syscall"
)

// The functions the syscall package does not export. kernel32.dll and
// advapi32.dll are names the syscall package registers as system DLLs
// (sysdll.Add in its zsyscall_windows.go), so LoadDLL loads them with
// LOAD_LIBRARY_SEARCH_SYSTEM32 from the system folder only; both are also
// KnownDLLs. A name added here must be such a name too, or be loaded from the
// system folder by other means.
var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	procLockFileEx                   = kernel32.NewProc("LockFileEx")
	procUnlockFileEx                 = kernel32.NewProc("UnlockFileEx")
	procGetFileInformationByHandleEx = kernel32.NewProc("GetFileInformationByHandleEx")
	procGetSecurityInfo              = advapi32.NewProc("GetSecurityInfo")
)

// Error codes of WinError.h that the syscall package does not name.
const (
	errorInvalidFunction  syscall.Errno = 1   // ERROR_INVALID_FUNCTION
	errorWriteProtect     syscall.Errno = 19  // ERROR_WRITE_PROTECT
	errorSharingViolation syscall.Errno = 32  // ERROR_SHARING_VIOLATION
	errorLockViolation    syscall.Errno = 33  // ERROR_LOCK_VIOLATION
	errorHandleDiskFull   syscall.Errno = 39  // ERROR_HANDLE_DISK_FULL
	errorInvalidParameter syscall.Errno = 87  // ERROR_INVALID_PARAMETER
	errorDiskFull         syscall.Errno = 112 // ERROR_DISK_FULL
)

// lastError is the error a failed call of a BOOL function left. LazyProc.Call
// returns GetLastError as an error, which is Errno(0) when the function set
// none; that is not success, so it becomes ERROR_INVALID_FUNCTION.
func lastError(e error) error {
	if errno, ok := e.(syscall.Errno); ok && errno != 0 {
		return errno
	}
	return errorInvalidFunction
}
