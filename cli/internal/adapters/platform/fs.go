package platform

// SyncDir makes the names written in the folder dir durable, as fsync(2) of
// the folder does on Unix. On Windows it does nothing: FlushFileBuffers needs
// a handle with write access, which the os.Open of the Unix code does not
// give a folder, so that every write that syncs its folder would fail. The
// guarantee is weaker there: NTFS journals its own metadata, so a folder
// survives a power loss intact, but a rename made shortly before may be
// lost, and a write cxt reported as done (a ref, .cxt/config) can come back
// as the file it replaced.
func SyncDir(dir string) error { return syncDir(dir) }

// Rename is os.Rename. On Windows it also tries again, for up to two
// seconds, while the file is held where Unix would not care: a rename fails
// while another process (an antivirus scanner, the search indexer, another
// cxt reading it) has one of the two files open without FILE_SHARE_DELETE.
func Rename(oldpath, newpath string) error { return rename(oldpath, newpath) }

// RenameNoReplace renames oldpath to newpath, for moving a file aside to a
// name that must not be taken. On Windows it fails when newpath exists, and
// tries again, as Rename does, while a file is held. On Unix it is
// os.Rename, which replaces newpath: a caller that must not replace checks
// first, and the check and the rename are not one step there.
func RenameNoReplace(oldpath, newpath string) error { return renameNoReplace(oldpath, newpath) }

// IsWriteRefused reports whether err is a write that the system refused (its
// permissions, a read-only file system or medium, a sandbox), not a full
// disk or a broken one.
func IsWriteRefused(err error) bool { return isWriteRefused(err) }

// IsDiskFull reports whether err is a write that failed because the disk is
// full.
func IsDiskFull(err error) bool { return isDiskFull(err) }
