package selfupdate

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// manualOnly is UpdateSwitches.ManualOnly: a Windows cxt installs an update
// when a person runs cxt update, and never by itself yet. Between the two
// moves of its swap the program's path is empty, and a kill there leaves no
// cxt.exe until install.ps1 or the person puts it back (see swap.go).
const manualOnly = domain.WindowsManualOnly

// candidatePattern names the new program while it is written and tried,
// next to the program it replaces: it ends in .exe, so that Windows runs it,
// and it is tried where it will be installed, so that antivirus, Smart App
// Control and AppLocker decide before the swap rather than in a hook.
const candidatePattern = ".cxt-next-*.exe"

// systemPolicy reads the administrator's switch: the registry value
// SystemPolicyValue. /etc/cxt/update.json is not read on Windows, where it
// would be \etc\cxt\update.json on the current drive, which any user may
// create.
var systemPolicy = readSystemPolicy

// identityOf is unknown: a FileInfo of Windows holds no file ID.
func identityOf(os.FileInfo) Identity { return Identity{} }

// identityAt is the identity of the file at name: its volume serial number
// and its file ID, from a handle that does not follow a link. A file that
// cannot be opened has no known identity, which every check takes for
// another program.
func identityAt(name string, _ os.FileInfo) Identity {
	f, err := platform.OpenSharedNoFollow(name)
	if err != nil {
		return Identity{}
	}
	defer f.Close()
	id, err := platform.FileID(f)
	if err != nil {
		return Identity{}
	}
	return Identity{Dev: id.Volume, High: id.Index[0], Ino: id.Index[1], Known: true}
}

// ownerOf answers that it does not know the owner: the owner of a Windows
// file is a SID in its security descriptor, which ownsFile reads.
func ownerOf(os.FileInfo) (int, bool) { return 0, false }

// ownsFile reports whether the file or folder at name has the user SID of
// this process's token as its owner. A file that cannot be opened, or whose
// owner cannot be read, is taken for another user's.
func ownsFile(name string, _ os.FileInfo, _ int) bool {
	f, err := platform.OpenSharedNoFollow(name)
	if err != nil {
		return false
	}
	defer f.Close()
	return ownsOpen(f, 0)
}

// ownsOpen reports whether the file f is open on has the user SID of this
// process's token as its owner.
func ownsOpen(f *os.File, _ int) bool {
	mine, err := platform.IsOwner(f)
	return err == nil && mine
}

// access probes a write with a test file, since Windows has no access(2) and
// a folder's access control list, not mode bits, decides. Only W_OK is
// asked.
var access = func(dir string, _ uint32) error {
	f, err := os.CreateTemp(dir, ".cxt-write-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	err = f.Close()
	if rerr := os.Remove(name); err == nil {
		err = rerr
	}
	return err
}

// Well-known SIDs of service accounts, whose programs a person does not
// update.
var serviceAccounts = map[string]string{
	"S-1-5-18": "LocalSystem",
	"S-1-5-19": "LocalService",
	"S-1-5-20": "NetworkService",
}

// systemProblem says why this process may not replace a program, whatever
// the file: an administrator's (elevated) token, a service account's token,
// or a token that gives the files it creates to another owner than its user,
// such as the Administrators group. What such a process wrote could belong
// to another owner than the person's own cxt, and a cxt.exe an elevated
// process replaced is one an administrator then runs.
var systemProblem = func() string {
	elevated, err := platform.IsElevated()
	if err != nil {
		return "cxt cannot tell whether it runs as an administrator: " + err.Error()
	}
	if elevated {
		return "cxt does not replace itself in an administrator's (elevated) process; run cxt update in a terminal that is not elevated"
	}
	user, owner, err := tokenUserAndOwner()
	if err != nil {
		return "cxt cannot read this process's user: " + err.Error()
	}
	if account, ok := serviceAccounts[user]; ok {
		return "cxt does not replace itself as the " + account + " account"
	}
	if owner != user {
		return fmt.Sprintf("this process gives the files it creates to %s, not to its user %s, so cxt does not replace itself here", owner, user)
	}
	return ""
}

// tokenOwnerClass is TokenOwner of TOKEN_INFORMATION_CLASS.
const tokenOwnerClass = 4

// tokenUserAndOwner are the user SID of this process's token and the default
// owner SID of the objects it creates, as strings.
func tokenUserAndOwner() (user, owner string, err error) {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", "", err
	}
	defer token.Close()
	tokenUser, err := token.GetTokenUser()
	if err != nil {
		return "", "", err
	}
	if user, err = tokenUser.User.Sid.String(); err != nil {
		return "", "", err
	}
	// TOKEN_OWNER is a pointer to a SID that follows it in the buffer.
	size := uint32(64)
	for {
		buf := make([]byte, size)
		err = syscall.GetTokenInformation(token, tokenOwnerClass, &buf[0], size, &size)
		if errors.Is(err, syscall.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if err != nil {
			return "", "", err
		}
		sid := *(**syscall.SID)(unsafe.Pointer(&buf[0]))
		if owner, err = sid.String(); err != nil {
			return "", "", err
		}
		return user, owner, nil
	}
}

// systemLocation says why path is in a folder of the system or of a package
// manager on Windows: as path names it, and as its final path names it, with
// junctions and links of its folders and of the system's folders resolved.
func (in *Installer) systemLocation(path string) string {
	if why := windowsLocation(path, in.opt.Getenv); why != "" {
		return why
	}
	final := finalPath(path)
	if final == "" {
		return ""
	}
	return windowsLocation(final, func(name string) string {
		value := in.opt.Getenv(name)
		if resolved := finalPath(value); resolved != "" {
			return resolved
		}
		return value
	})
}

// replaceProgram puts next at real by the swap: a running program's file can
// be moved aside on Windows, but not replaced. A test replaces it.
var replaceProgram = func(next, real string, expect Identity, backup string) error {
	return swapReplace(windowsSwap{}, real, next, expect, backup)
}

// fillEmpty puts next at real, where no file is (an antivirus program
// removed it), by a move that never replaces a file put there meanwhile.
func fillEmpty(next, real string) error {
	fsys := windowsSwap{}
	return retryHeld(fsys, swapPutBackRetry, func() error { return fsys.Move(next, real) })
}

// leftoverPatterns are what removeLeftovers removes next to the program, an
// hour after an attempt that was killed made them: candidates, also ready to
// move in, and the test files of access, .cxt-write-check-*. The programs
// moved aside, .cxt-old-*.exe, are removed once they were moved there more
// than leftoverOldAge ago (see removeLeftovers).
var leftoverPatterns = []string{".cxt-next-*.exe", ".cxt-write-check-*"}

// ownFix says how to give a folder back to its user.
func ownFix(dir string) string {
	return "fix: make yourself its owner (Properties, Security, Advanced), or remove " + dir
}

// finalPath is the path Windows resolves name to, with every junction and
// link resolved (GetFinalPathNameByHandleW), without the \\?\ prefix; empty
// when name cannot be opened.
func finalPath(name string) string {
	if name == "" {
		return ""
	}
	f, err := platform.OpenShared(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]uint16, 512)
	for {
		n, _, _ := procGetFinalPathNameByHandleW.Call(f.Fd(), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		switch {
		case n == 0:
			return ""
		case int(n) >= len(buf):
			buf = make([]uint16, n+1)
			continue
		}
		path := syscall.UTF16ToString(buf[:n])
		switch {
		case strings.HasPrefix(path, `\\?\UNC\`):
			return `\\` + path[len(`\\?\UNC\`):]
		case strings.HasPrefix(path, `\\?\`):
			return path[len(`\\?\`):]
		}
		return path
	}
}

// fileBasicInfo is FILE_BASIC_INFO: four LARGE_INTEGER times and the
// attributes, padded to 40 bytes.
type fileBasicInfo struct {
	CreationTime, LastAccessTime, LastWriteTime, ChangeTime int64
	FileAttributes                                          uint32
	_                                                       uint32
}

// changedBefore reports whether the file at name was last changed before t:
// its ChangeTime, which a rename sets, unlike its modification time. So a
// program another process (install.ps1) has just moved aside, and may still
// move back, is not taken for a leftover. A file whose time cannot be read
// was not changed before t.
func changedBefore(name string, _ os.FileInfo, t time.Time) bool {
	f, err := platform.OpenSharedNoFollow(name)
	if err != nil {
		return false
	}
	defer f.Close()
	var info fileBasicInfo
	if r1, _, _ := procGetFileInformationByHandleEx.Call(f.Fd(), 0 /* FileBasicInfo */, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); r1 == 0 {
		return false
	}
	// ChangeTime counts 100-nanosecond intervals since 1601-01-01 UTC.
	changed := time.Unix(0, (info.ChangeTime-116444736000000000)*100)
	return changed.Before(t)
}
