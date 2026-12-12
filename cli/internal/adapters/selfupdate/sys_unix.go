//go:build unix

package selfupdate

import (
	"os"
	"syscall"
	"time"
)

// manualOnly is UpdateSwitches.ManualOnly: on Unix cxt may install updates
// by itself.
const manualOnly = ""

// candidatePattern names the new program while it is written and tried,
// next to the program it replaces.
const candidatePattern = ".cxt-update-*"

// systemPolicy reads the administrator's switch where it is not a file; on
// Unix it is /etc/cxt/update.json.
var systemPolicy func() (value uint32, found bool, err error)

func identityOf(info os.FileInfo) Identity {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Identity{}
	}
	return Identity{Dev: uint64(st.Dev), Ino: uint64(st.Ino), Known: true}
}

// identityAt is the identity of the file at name, which info describes.
func identityAt(_ string, info os.FileInfo) Identity { return identityOf(info) }

func ownerOf(info os.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// ownsFile reports whether the file at name, which info describes, belongs
// to the user euid.
func ownsFile(_ string, info os.FileInfo, euid int) bool {
	uid, ok := ownerOf(info)
	return ok && uid == euid
}

// ownsOpen reports whether the file f is open on belongs to the user euid.
func ownsOpen(f *os.File, euid int) bool {
	info, err := f.Stat()
	return err == nil && ownsFile(f.Name(), info, euid)
}

// access is syscall.Access; a test makes it fail as a sandbox does.
var access = syscall.Access

// systemProblem says why this process may not replace a program on this
// system, whatever the file; on Unix the checks of the file decide.
var systemProblem = func() string { return "" }

// systemLocation says why path is in a folder of the system or of a package
// manager that the checks of the file do not see; on Unix managedBy does.
func (in *Installer) systemLocation(string) string { return "" }

// replaceProgram renames next over real, in one step: a running program's
// file may be replaced on Unix. A test replaces it.
var replaceProgram = func(next, real string, _ Identity, _ string) error { return os.Rename(next, real) }

// fillEmpty puts next at real, where no file is: as replaceProgram on Unix.
func fillEmpty(next, real string) error { return os.Rename(next, real) }

// changedBefore reports whether the file at name, which info describes, was
// last changed before t: its modification time on Unix.
func changedBefore(_ string, info os.FileInfo, t time.Time) bool { return info.ModTime().Before(t) }

// leftoverPatterns are what removeLeftovers removes next to the program:
// names only cxt gives its own files.
var leftoverPatterns = []string{".cxt-update-*"}

// ownFix says how to give a folder back to its user.
func ownFix(dir string) string { return "fix: sudo chown -R \"$(id -un)\" " + dir }
