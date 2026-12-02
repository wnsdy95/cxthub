package platform

import "os"

// FileIdentity tells a file apart from every other file of the system while
// it exists: the volume it is on, and its index on that volume. Two open
// files of the same file have the same identity; a file put at the same
// path in its place has another.
type FileIdentity struct {
	// Volume is the device number on Unix and the volume serial number on
	// Windows.
	Volume uint64
	// Index is the high and the low half of the file's index on its volume:
	// the inode number on Unix, which is the low half, and on Windows the
	// 128-bit file ID that ReFS and Dev Drive need (NTFS uses its low 64 bits).
	Index [2]uint64
}

// FileID is the identity of the file f is open on.
func FileID(f *os.File) (FileIdentity, error) { return fileID(f) }
