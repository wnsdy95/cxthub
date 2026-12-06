package selfupdate

import (
	"errors"
	"os"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// notOnThisSystem says why cxt does not update itself on Windows yet. A
// Windows cxt replaces no program, keeps no update state and reads no system
// switch until replacing itself is built for Windows: Installer.Inspect
// gives this as the target's problem, Store.HomeProblem gives it as the
// problem of the state, and Store.Switches reads no /etc/cxt/update.json,
// which any user may create on Windows (C:\etc\cxt\update.json). Everything
// below fails closed as well, so that a path this misses refuses instead of
// replacing a file. It names the command that updates cxt on Windows.
const notOnThisSystem = "cxt does not replace itself on Windows yet; update it by running the install command again: " + domain.WindowsInstallScriptLine

// identityOf is unknown: Install refuses a program whose identity it does
// not know.
func identityOf(os.FileInfo) Identity { return Identity{} }

// ownerOf answers that it does not know the owner, which every caller takes
// for another user's file: the owner check of a Windows file needs its
// security descriptor, not a FileInfo.
func ownerOf(os.FileInfo) (int, bool) { return 0, false }

// access refuses every write: Windows has no access(2), and its folders'
// ACLs, not mode bits, decide.
var access = func(string, uint32) error { return errors.New(notOnThisSystem) }
