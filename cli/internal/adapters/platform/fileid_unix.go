//go:build unix

package platform

import (
	"errors"
	"os"
	"syscall"
)

// fileID is fstat(2)'s device and inode number.
func fileID(f *os.File) (FileIdentity, error) {
	info, err := f.Stat()
	if err != nil {
		return FileIdentity{}, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return FileIdentity{}, errors.New("platform: " + f.Name() + " has no device and inode number")
	}
	return FileIdentity{Volume: uint64(st.Dev), Index: [2]uint64{0, uint64(st.Ino)}}, nil
}
