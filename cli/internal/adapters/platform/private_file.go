package platform

import (
	"os"
	"path/filepath"
)

// ReplacePrivateFile writes data to a new file for this user only, named by
// pattern as os.CreateTemp names it, and renames it to path, so that who
// reads path meanwhile reads the old contents or the new. The folder must
// exist. When it fails, path is as it was and the new file is gone. It does
// not sync: after a power loss the write may be lost.
func ReplacePrivateFile(path, pattern string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return Rename(temp.Name(), path)
}
