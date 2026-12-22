package platform

import (
	"io"
	"os"
	"strings"
	"syscall"
)

// openNoFollow adds FILE_FLAG_OPEN_REPARSE_POINT, which makes CreateFile
// open a reparse point itself instead of what it points to. syscall.Open
// passes the high 12 bits of its flag to CreateFile as file flags (Go 1.26
// syscall_windows.go: "fileFlags contains the high 12 bits of flag"), and
// os.OpenFile hands its flag to syscall.Open. Windows has no ELOOP for this,
// so a handle of a reparse point that is not a plain file is closed and
// refused here, with ELOOP as on Unix: File.Stat reports a symbolic link as
// ModeSymlink, an AF_UNIX socket as ModeSocket, and every other reparse
// point (junctions, cloud placeholders, app execution aliases) as
// ModeIrregular, except a deduplicated file, which is a plain file.
func openNoFollow(name string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(name, flag|syscall.FILE_FLAG_OPEN_REPARSE_POINT, perm)
	if err != nil {
		return nil, err
	}
	return refuseReparsePoint(f, name)
}

// refuseReparsePoint closes f and fails with ELOOP when f, opened with
// FILE_FLAG_OPEN_REPARSE_POINT, is a reparse point that is not a plain file.
func refuseReparsePoint(f *os.File, name string) (*os.File, error) {
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if info.Mode()&(os.ModeSymlink|os.ModeSocket|os.ModeIrregular) != 0 {
		_ = f.Close()
		return nil, &os.PathError{Op: "open", Path: name, Err: syscall.ELOOP}
	}
	return f, nil
}

// openShared is CreateFile for reading with FILE_SHARE_DELETE besides the
// FILE_SHARE_READ and FILE_SHARE_WRITE that os.Open passes, so that another
// process may rename or delete the file meanwhile, as on Unix. The handle is
// not inheritable (no SECURITY_ATTRIBUTES), as os.Open's is not, and it is
// opened for synchronous I/O, as os.Open opens it. Like os.Open it passes
// FILE_FLAG_BACKUP_SEMANTICS, which a folder needs to be opened at all, so
// that a link to a folder reaches the reparse point check of
// openSharedNoFollow and is refused with ELOOP, not ERROR_ACCESS_DENIED.
func openShared(name string) (*os.File, error) { return createShared(name, 0) }

// readFile opens name as openShared does: a file that MoveFileEx is putting at
// its name is open with DELETE access, and an open without FILE_SHARE_DELETE,
// as os.ReadFile makes, then fails with ERROR_SHARING_VIOLATION. A file being
// replaced can refuse this open too, for a moment (heldForAMoment).
func readFile(name string) ([]byte, error) {
	var raw []byte
	err := retryWhileHeld(func() error {
		f, err := openShared(name)
		if err != nil {
			return err
		}
		defer f.Close()
		raw, err = io.ReadAll(f)
		return err
	})
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// openSharedNoFollow is openShared with FILE_FLAG_OPEN_REPARSE_POINT, and
// refuses what openNoFollow refuses, with ELOOP.
func openSharedNoFollow(name string) (*os.File, error) {
	f, err := createShared(name, syscall.FILE_FLAG_OPEN_REPARSE_POINT)
	if err != nil {
		return nil, err
	}
	return refuseReparsePoint(f, name)
}

// createShared opens name for reading with every share mode, and with the
// CreateFile flags given.
func createShared(name string, flags uint32) (*os.File, error) {
	if name == "" {
		return nil, &os.PathError{Op: "open", Path: name, Err: syscall.ERROR_FILE_NOT_FOUND}
	}
	path, err := syscall.UTF16PtrFromString(extendedPath(name))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	h, err := syscall.CreateFile(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_BACKUP_SEMANTICS|flags, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}

// extendedPath is name as CreateFile can open it when it is longer than
// MAX_PATH: its full path with the \\?\ prefix (\\?\UNC\ for a share), as
// package os prefixes the paths of its own calls. GetFullPathName has
// already applied what \\?\ turns off: '/' becomes '\', and "." and ".."
// are resolved. A short path, or one that cannot be resolved, is left as
// it is.
func extendedPath(name string) string {
	const short = 248 // MAX_PATH less the 12 characters of an 8.3 name, as package os counts
	full, err := syscall.FullPath(name)
	if err != nil || len(full) < short {
		return name
	}
	switch {
	case strings.HasPrefix(full, `\\?\`), strings.HasPrefix(full, `\\.\`):
		return full
	case strings.HasPrefix(full, `\\`):
		return `\\?\UNC\` + full[2:]
	case len(full) >= 3 && full[1] == ':' && full[2] == '\\':
		return `\\?\` + full
	}
	return name
}
