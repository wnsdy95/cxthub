package platform

// SyncDir makes the names written in the folder dir durable, as fsync(2) of
// the folder does on Unix. On Windows it does nothing: NTFS keeps its
// folders consistent through its own journal, and FlushFileBuffers needs a
// handle with write access, which the os.Open of the Unix code does not give
// a folder, so that every write that syncs its folder would fail.
func SyncDir(dir string) error { return syncDir(dir) }

// Rename is os.Rename. On Windows it also tries again, for up to two
// seconds, while the file is held where Unix would not care: a rename fails
// while another process (an antivirus scanner, the search indexer, another
// cxt reading it) has one of the two files open without FILE_SHARE_DELETE.
func Rename(oldpath, newpath string) error { return rename(oldpath, newpath) }

// IsWriteRefused reports whether err is a write that the system refused (its
// permissions, a read-only file system or medium, a sandbox), not a full
// disk or a broken one.
func IsWriteRefused(err error) bool { return isWriteRefused(err) }

// IsDiskFull reports whether err is a write that failed because the disk is
// full.
func IsDiskFull(err error) bool { return isDiskFull(err) }
