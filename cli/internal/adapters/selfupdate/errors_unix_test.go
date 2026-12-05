//go:build unix

package selfupdate

import "syscall"

// The errors with which this system refuses a write, and says its disk is
// full.
var (
	writeRefusedErrors = []error{syscall.EACCES, syscall.EPERM, syscall.EROFS}
	diskFullErrors     = []error{syscall.ENOSPC}
)
