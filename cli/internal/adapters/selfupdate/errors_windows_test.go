package selfupdate

import "syscall"

// The errors with which Windows refuses a write, and says its disk is full:
// ERROR_ACCESS_DENIED and ERROR_WRITE_PROTECT (19); ERROR_DISK_FULL (112)
// and ERROR_HANDLE_DISK_FULL (39). The EACCES and ENOSPC of Windows' syscall
// package are values Go invented that no Windows call returns.
var (
	writeRefusedErrors = []error{syscall.ERROR_ACCESS_DENIED, syscall.Errno(19)}
	diskFullErrors     = []error{syscall.Errno(112), syscall.Errno(39)}
)
