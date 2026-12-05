//go:build unix

package platform

import (
	"errors"
	"os"
	"syscall"
)

// syncDir is fsync(2) of the folder.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

func rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

func renameNoReplace(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

func isWriteRefused(err error) bool {
	return errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)
}

func isDiskFull(err error) bool { return errors.Is(err, syscall.ENOSPC) }
