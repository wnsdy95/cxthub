// Package platform holds what cxt does differently on each operating system:
// advisory locks of whole files, opening a file without following a link at
// its last component, a file's identity and owner, whether this process has
// an administrator's rights, starting a program that outlives the one that
// started it, asking whether a process still runs, and the file system calls
// that behave differently on Windows (syncing a folder, a rename while
// another process holds the file, opening a file that others may rename
// meanwhile, and which errors are a refused write or a full disk).
//
// Other packages call these functions instead of the syscall package, so
// that what differs is written once, in the _unix.go and _windows.go files
// here. On Unix each function makes exactly the system calls that the code
// it replaced made, with the same handling of EINTR and the same errors.
//
// The Windows functions that the syscall package does not export are called
// in kernel32.dll and advapi32.dll by name. Both names are system DLLs that
// the syscall package registers for itself, so syscall.NewLazyDLL loads them
// from the system folder only, never a file of that name elsewhere.
package platform
