// Package hostcheck reads what this computer says about the folder a
// repository is in and the programs cxt needs there, for cxt doctor: where
// the Git hooks run from and whether cxt's scripts there hold CRLF line
// endings, a OneDrive folder, a clone shared between Windows and WSL, and how
// to install the sqlite3 program. It reads and changes nothing else.
package hostcheck

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Facts reads the facts of the repository whose worktree is root. It is nil
// where none of them applies: on Linux outside WSL's view of a Windows drive,
// and on macOS.
func Facts(root string) *domain.HostFacts { return facts(root) }

// within reports whether path is folder or inside it. filepath.Rel compares
// names as the system does (without case on Windows).
func within(path, folder string) bool {
	if path == "" || folder == "" {
		return false
	}
	rel, err := filepath.Rel(folder, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// hooksFacts fills in where the hooks run from when the worktree tracks that
// folder, and cxt's scripts there that hold a carriage return. The Git
// directory's own hooks folder (.git/hooks) is inside the worktree's folder
// but is not checked out, and does not count.
func hooksFacts(root string, out *domain.HostFacts) {
	dir, err := githooks.HooksDir(root)
	if err != nil {
		return
	}
	if within(dir, root) {
		if rel, err := filepath.Rel(root, dir); err == nil && strings.Split(filepath.ToSlash(rel), "/")[0] != ".git" {
			out.HooksInWorktree = filepath.ToSlash(rel)
		}
	}
	for _, name := range githooks.HookNames {
		script, err := providerfs.ReadRegularFile(filepath.Join(dir, name))
		if err == nil && strings.Contains(string(script), githooks.Marker) && githooks.HasCarriageReturn(script) {
			out.CRLFHooks = append(out.CRLFHooks, name)
		}
	}
}

// oneDriveFolder is the folder of the variables OneDrive sets that holds
// root, or "".
func oneDriveFolder(root string, getenv func(string) string) string {
	for _, name := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if folder := getenv(name); folder != "" && within(root, folder) {
			return folder
		}
	}
	return ""
}

var getenv = os.Getenv
