package selfupdate

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
)

var (
	kernel32                         = syscall.NewLazyDLL("kernel32.dll")
	procMoveFileExW                  = kernel32.NewProc("MoveFileExW")
	procGetFinalPathNameByHandleW    = kernel32.NewProc("GetFinalPathNameByHandleW")
	procGetFileInformationByHandleEx = kernel32.NewProc("GetFileInformationByHandleEx")
)

const (
	// moveFileWriteThrough is MOVEFILE_WRITE_THROUGH: MoveFileExW returns
	// once the move is on the disk.
	moveFileWriteThrough = 0x8
	fileAttributeHidden  = 0x2

	errorSharingViolation syscall.Errno = 32  // ERROR_SHARING_VIOLATION
	errorFileExists       syscall.Errno = 80  // ERROR_FILE_EXISTS
	errorAlreadyExists    syscall.Errno = 183 // ERROR_ALREADY_EXISTS
)

// windowsSwap is the swap's file system on Windows.
type windowsSwap struct{}

// Move is MoveFileExW with MOVEFILE_WRITE_THROUGH and without
// MOVEFILE_REPLACE_EXISTING, so it never replaces a file put at to.
func (windowsSwap) Move(from, to string) error {
	f, err := syscall.UTF16PtrFromString(longPath(from))
	if err != nil {
		return &os.LinkError{Op: "MoveFileEx", Old: from, New: to, Err: err}
	}
	t, err := syscall.UTF16PtrFromString(longPath(to))
	if err != nil {
		return &os.LinkError{Op: "MoveFileEx", Old: from, New: to, Err: err}
	}
	if r1, _, e := procMoveFileExW.Call(uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(t)), moveFileWriteThrough); r1 == 0 {
		return &os.LinkError{Op: "MoveFileEx", Old: from, New: to, Err: callError(e)}
	}
	return nil
}

func (windowsSwap) Identity(name string) (Identity, error) {
	f, err := platform.OpenSharedNoFollow(name)
	if err != nil {
		return Identity{}, err
	}
	defer f.Close()
	id, err := platform.FileID(f)
	if err != nil {
		return Identity{}, err
	}
	return Identity{Dev: id.Volume, High: id.Index[0], Ino: id.Index[1], Known: true}, nil
}

// CopyNew writes the copy to a candidate next to to, then moves it there
// without replacing a file: a copy that stops halfway never leaves a
// truncated program at to, where install.ps1 would take it for the program
// and put no program moved aside back.
func (s windowsSwap) CopyNew(from, to string) error {
	src, err := platform.OpenSharedNoFollow(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.CreateTemp(filepath.Dir(to), candidatePattern)
	if err != nil {
		return err
	}
	tmp := dst.Name()
	_, err = io.Copy(dst, src)
	if err == nil {
		err = dst.Sync()
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = s.Move(tmp, to)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func (windowsSwap) Hide(name string) error {
	p, err := syscall.UTF16PtrFromString(longPath(name))
	if err != nil {
		return err
	}
	attrs, err := syscall.GetFileAttributes(p)
	if err != nil {
		return err
	}
	return syscall.SetFileAttributes(p, attrs|fileAttributeHidden)
}

func (windowsSwap) Remove(name string) error { return os.Remove(name) }

// Held: ERROR_ACCESS_DENIED (a file open even with FILE_SHARE_DELETE, or
// being deleted) and ERROR_SHARING_VIOLATION (a file open without
// FILE_SHARE_DELETE), as a scanner or an indexer holds a file for a moment.
func (windowsSwap) Held(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, errorSharingViolation)
}

// Taken: ERROR_ALREADY_EXISTS, and ERROR_FILE_EXISTS, which some file
// systems give instead.
func (windowsSwap) Taken(err error) bool {
	return errors.Is(err, errorAlreadyExists) || errors.Is(err, errorFileExists)
}

func (windowsSwap) Sleep(d time.Duration) { time.Sleep(d) }
func (windowsSwap) Now() time.Time        { return time.Now() }

// callError is the error a failed call of a BOOL function left, never
// Errno(0).
func callError(e error) error {
	if errno, ok := e.(syscall.Errno); ok && errno != 0 {
		return errno
	}
	return syscall.Errno(1) // ERROR_INVALID_FUNCTION
}

// longPath is name as MoveFileExW can take it when it is longer than
// MAX_PATH: its full path with the \\?\ prefix, as package os prefixes the
// paths of its own calls. A short path is left as it is.
func longPath(name string) string {
	const short = 248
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
