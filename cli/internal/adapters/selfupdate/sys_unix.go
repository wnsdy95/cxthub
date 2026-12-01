//go:build unix

package selfupdate

import (
	"os"
	"syscall"
)

// notOnThisSystem says why cxt does not update itself here; on Unix it does.
const notOnThisSystem = ""

func identityOf(info os.FileInfo) Identity {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Identity{}
	}
	return Identity{Dev: uint64(st.Dev), Ino: uint64(st.Ino), Known: true}
}

func ownerOf(info os.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// access is syscall.Access; a test makes it fail as a sandbox does.
var access = syscall.Access
