package platform

import "os"

// OpenNoFollow is os.OpenFile that refuses a symbolic link at the last
// component of name, as O_NOFOLLOW refuses it with ELOOP; on Windows it also
// refuses the other reparse points that are not plain files, such as a
// junction or a cloud placeholder. Links in the folders above name are
// followed, as O_NOFOLLOW follows them.
func OpenNoFollow(name string, flag int, perm os.FileMode) (*os.File, error) {
	return openNoFollow(name, flag, perm)
}

// OpenShared opens the file name for reading, as os.Open does, in a way
// that lets other processes rename or delete it while it is open, as on
// Unix. On Windows a file that os.Open holds can be neither renamed nor
// deleted, so an agent that moves its record aside, or another cxt that
// renames a file this one reads, would fail meanwhile.
func OpenShared(name string) (*os.File, error) { return openShared(name) }

// OpenSharedNoFollow is OpenShared that refuses what OpenNoFollow refuses:
// a symbolic link at the last component of name, and on Windows any other
// reparse point that is not a plain file.
func OpenSharedNoFollow(name string) (*os.File, error) { return openSharedNoFollow(name) }
