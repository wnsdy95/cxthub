package hostcheck

import (
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// sqliteInstall installs the sqlite3 program with the package manager that
// Windows 10 and 11 have.
const sqliteInstall = "winget install SQLite.SQLite"

func facts(root string) *domain.HostFacts {
	out := &domain.HostFacts{SQLiteInstall: sqliteInstall}
	hooksFacts(root, out)
	out.OneDrive = oneDriveFolder(root, getenv)
	out.WSLShared = inWSLShare(root)
	return out
}

// inWSLShare reports whether root is a folder of a WSL distribution opened
// from Windows.
func inWSLShare(root string) bool {
	lower := strings.ToLower(strings.ReplaceAll(root, "/", `\`))
	for _, prefix := range []string{`\\wsl$\`, `\\wsl.localhost\`, `\\?\unc\wsl$\`, `\\?\unc\wsl.localhost\`} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}
