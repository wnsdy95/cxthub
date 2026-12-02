package platform

import "os"

// IsOwner reports whether the user this process runs as owns the file f is
// open on: on Unix, whether the file's owner is the effective user ID; on
// Windows, whether the file's owner SID is the user SID of this process's
// token. On Windows a file that an elevated process created belongs, as a
// rule, to the Administrators group and not to the user, so it is not this
// user's either.
func IsOwner(f *os.File) (bool, error) { return isOwner(f) }

// IsElevated reports whether this process runs with an administrator's
// rights: as root (effective user ID 0) on Unix, and on Windows with a token
// that the system says is elevated (TokenElevation), as the token of an
// administrator's process that UAC elevated is.
func IsElevated() (bool, error) { return isElevated() }
