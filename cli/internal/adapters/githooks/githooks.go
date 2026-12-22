// Package githooks installs the Git hooks of cxt.
//
// Every hook runs `cxt git-hook wake <its own name> <the process that runs
// it>`: it wakes the reading of the agent tools' own session records and of
// Git. A hook decides nothing and carries no data; what was committed, checked
// out or pushed is read from Git itself. The two words tell cxt one thing:
// pre-push runs before the push, and Git has no hook after it, so that wake
// is held until the Git process that pushes has ended.
//
// Design principles:
//   - a hook of cxt cannot stop a Git command; a pre-existing user hook's result is preserved.
//   - preserve existing hooks: user hooks are moved to <name>.pre-cxt and run first (chaining).
//   - idempotent: reinstalling is safe, overwriting with a marker for ownership verification.
package githooks

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

// Marker indicates that the hook is managed by cxt. Every version's marker begins with it.
const Marker = "# cxt-hook v"

// version is the marker of the scripts this version installs. A script with
// another version's marker is replaced the next time cxt runs in the repository.
const version = Marker + "4"

// HookNames lists the Git hooks installed by cxt. Each one only wakes the
// reading of the agent tools' own session records; none of them decides
// anything, and none of them can stop a Git command.
var HookNames = []string{"post-commit", "post-checkout", "post-merge", "post-rewrite", "pre-push"}

// executable names the program the hooks run. A test puts a stand-in here:
// the program a test runs in is the test itself, and a hook must never start it.
var executable = os.Executable

// earlierHookNames are hooks an earlier version installed and this one does not.
var earlierHookNames = []string{"reference-transaction"}

// hooksDir returns the git hooks directory of repoRoot (worktree/custom hooksPath handling).
func hooksDir(repoRoot string) (string, error) {
	dir, err := gitPath(repoRoot, "hooks")
	if err != nil {
		return "", fmt.Errorf("not a git repo (%s): initialize git first to install hooks", repoRoot)
	}
	return dir, nil
}

// gitPath returns where Git keeps name for the repository at repoRoot.
func gitPath(repoRoot, name string) (string, error) {
	out, err := exec.Command("git", "-C", repoRoot, "rev-parse", "--git-path", name).Output()
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(string(out))
	if !filepath.IsAbs(path) {
		path = filepath.Join(repoRoot, path)
	}
	return path, nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

// script generates the hook shell script. It embeds the absolute path to the cxt binary but
// falls back to PATH's cxt if not available (hooks run in restricted environments).
// A hook the user already had runs first, with the hook's own input, and its
// result is the result: cxt never changes whether Git goes on. Git runs the
// script itself, so the shell's parent, $PPID, is the Git process the hook
// belongs to: for pre-push, the one that pushes.
//
// The program is named as platform.HookProgramPath names it: on Unix its
// path unchanged, so that the scripts stay byte for byte what every earlier
// version of this marker wrote; on Windows with '/' separators, which Git
// for Windows' sh needs to see the name as a path.
func script(cxtBin string) string {
	return fmt.Sprintf(`#!/bin/sh
%s (managed by cxt — 'cxt hooks uninstall' to remove)
user_status=0
if [ -x "$0.pre-cxt" ]; then
  "$0.pre-cxt" "$@" || user_status=$?
fi
CXT=%s
[ -x "$CXT" ] || CXT=cxt
command -v "$CXT" >/dev/null 2>&1 || exit "$user_status"
"$CXT" git-hook wake "${0##*/}" "$PPID" </dev/null >/dev/null 2>&1 || true
exit "$user_status"
`, version, shellQuote(platform.HookProgramPath(cxtBin)))
}

// namesProgramAsHooksDo reports whether the program a script names on its
// CXT= line is written as platform.HookProgramPath writes it. On Unix that
// is the path unchanged, so every script does.
func namesProgramAsHooksDo(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		quoted, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "CXT='")
		if !ok || !strings.HasSuffix(quoted, "'") {
			continue
		}
		program := strings.ReplaceAll(strings.TrimSuffix(quoted, "'"), `'"'"'`, "'")
		return platform.HookProgramPath(program) == program
	}
	return true
}

// Install installs the Git hooks and returns a list of installed hook names.
// Existing user hooks are preserved as <name>.pre-cxt for chaining. Hooks of
// an earlier version that this one does not install are removed.
func Install(repoRoot string) ([]string, error) { return install(repoRoot, "") }

// ErrSharedHooks is the error of InstallLocal in a repository whose hooks
// folder Git tracks or that sits in the worktree (core.hooksPath set to a
// folder of the repository, as husky does): its scripts are the team's.
var ErrSharedHooks = errors.New("the repository's hooks folder is in its worktree or tracked by Git; cxt leaves the team's hook scripts alone")

// InstallLocal is Install for a checkout cxt connects without being asked
// (cxt adopting another clone): it keeps .cxt out of Git with
// .git/info/exclude only, never with the tracked .gitignore, and installs
// nothing when the hooks folder is the team's (ErrSharedHooks).
func InstallLocal(repoRoot string) ([]string, error) {
	dir, err := hooksDir(repoRoot)
	if err != nil {
		return nil, err
	}
	top, err := exec.Command("git", "-C", repoRoot, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, err
	}
	common, err := exec.Command("git", "-C", repoRoot, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return nil, err
	}
	worktree, gitDir, hooks := canonical(strings.TrimSpace(string(top))), canonical(strings.TrimSpace(string(common))), canonical(dir)
	if inside(hooks, worktree) && !inside(hooks, gitDir) {
		return nil, ErrSharedHooks
	}
	if tracked, err := exec.Command("git", "-C", repoRoot, "ls-files", "--", dir).Output(); err != nil || len(bytes.TrimSpace(tracked)) > 0 {
		return nil, ErrSharedHooks
	}
	if err := EnsureExcluded(repoRoot); err != nil {
		return nil, err
	}
	return installScripts(repoRoot, dir, "")
}

func canonical(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return filepath.Clean(path)
}

func inside(path, base string) bool {
	rel, err := filepath.Rel(base, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// runningHookStays says whether a hook script that is running cannot be
// replaced. On Windows the sh that runs it holds it open, and a file that is
// open cannot be renamed over; trying would only wait out platform.Rename's
// retry and fail, on every Git command that runs the hook. Unix replaces it.
var runningHookStays = runtime.GOOS == "windows"

// install is Install that leaves the script of the hook named running as it
// is where runningHookStays: a later hook's upgrade replaces it. A script
// that already is this version's, for this program, is not written again.
func install(repoRoot, running string) ([]string, error) {
	dir, err := hooksDir(repoRoot)
	if err != nil {
		return nil, err
	}
	if err := EnsureIgnored(repoRoot); err != nil {
		return nil, err
	}
	return installScripts(repoRoot, dir, running)
}

// installScripts writes this version's scripts into the hooks folder dir.
func installScripts(repoRoot, dir, running string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	cxtBin, err := executable()
	if err != nil {
		cxtBin = "cxt"
	}
	want := []byte(script(cxtBin))
	var installed []string
	for _, name := range HookNames {
		path := filepath.Join(dir, name)
		b, readErr := providerfs.ReadRegularFile(path)
		if readErr == nil && bytes.Equal(b, want) {
			installed = append(installed, name)
			continue
		}
		if readErr == nil && !strings.Contains(string(b), Marker) {
			// User hooks → moved to chaining target (preserving .pre-cxt if it
			// exists). The move never replaces a .pre-cxt that appeared
			// meanwhile, as another cxt installing at the same time puts one.
			if _, err := os.Stat(path + ".pre-cxt"); os.IsNotExist(err) {
				if err := platform.RenameNoReplace(path, path+".pre-cxt"); err != nil {
					return installed, err
				}
			}
		}
		if name == running && runningHookStays {
			continue
		}
		if err := providerfs.WriteRegularFileAtomic(path, want, 0o755); err != nil {
			return installed, err
		}
		installed = append(installed, name)
	}
	if err := remove(dir, earlierHookNames); err != nil {
		return installed, err
	}
	return installed, nil
}

// rewritesCRLF is whether a script of this version that holds a carriage
// return is written again: on Windows, where Git checks a hooks folder that
// is tracked in the repository out with CRLF line endings when
// core.autocrlf is true (the Git for Windows installer's default), and sh
// then fails on every line, which stops every push.
const rewritesCRLF = runtime.GOOS == "windows"

// HasCarriageReturn reports whether a hook script holds a carriage return.
func HasCarriageReturn(script []byte) bool { return bytes.IndexByte(script, '\r') >= 0 }

// Upgrade replaces hook scripts an earlier version installed, a script of
// this version that names the program otherwise than HookProgramPath does
// (on Windows, one a preview wrote with '\' before it named the program with
// '/'), and on Windows a script of cxt's that holds a carriage return. It
// does nothing in a repository where cxt installed no hook, and nothing when
// every script is already this version's. running is the hook whose
// script runs now, or empty: on Windows that script is left for a later
// hook's upgrade.
func Upgrade(repoRoot, running string) error {
	dir, err := hooksDir(repoRoot)
	if err != nil {
		return err
	}
	for _, name := range append(append([]string{}, HookNames...), earlierHookNames...) {
		b, err := providerfs.ReadRegularFile(filepath.Join(dir, name))
		if err == nil && strings.Contains(string(b), Marker) && (!strings.Contains(string(b), version+" ") || !namesProgramAsHooksDo(string(b)) || rewritesCRLF && HasCarriageReturn(b)) {
			_, err := install(repoRoot, running)
			return err
		}
	}
	return nil
}

// Uninstall removes cxt hooks and restores preserved user hooks (.pre-cxt).
func Uninstall(repoRoot string) error {
	dir, err := hooksDir(repoRoot)
	if err != nil {
		return err
	}
	return remove(dir, append(append([]string{}, HookNames...), earlierHookNames...))
}

// remove deletes the named hooks that cxt manages and puts back what the user had.
func remove(dir string, names []string) error {
	for _, name := range names {
		path := filepath.Join(dir, name)
		b, err := providerfs.ReadRegularFile(path)
		if err != nil || !strings.Contains(string(b), Marker) {
			continue // if not our hook, do not touch
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		if _, err := os.Stat(path + ".pre-cxt"); err == nil {
			if err := platform.Rename(path+".pre-cxt", path); err != nil {
				return err
			}
		}
	}
	return nil
}

// cxtIgnoreEntries must never be committed to git. It includes all local files/folders.
// Both .gitignore (team shared) and .git/info/exclude (local) should have the same list.
var cxtIgnoreEntries = []string{
	".cxt/",       // local context store (snapshots, objects, rewrite map, backup stack)
	".cxtsecrets", // list of secret values (plaintext) — forbidden in git and cxthub
}

// EnsureIgnored attempts both the repository-shared and local-only ignore
// defenses. One successful defense is sufficient to keep Git clean (a
// read-only or symlinked project .gitignore must not disable otherwise-safe
// hooks). Lifecycle hooks call this for initialized stores and legacy residue.
func EnsureIgnored(repoRoot string) error {
	_, gitignoreErr := EnsureGitignore(repoRoot)
	excludeErr := EnsureExcluded(repoRoot)
	if gitignoreErr != nil && excludeErr != nil {
		return fmt.Errorf("update .gitignore: %v; update git exclude: %w", gitignoreErr, excludeErr)
	}
	return nil
}

// EnsureGitignore appends the cxt commit prohibition list to the bottom of .gitignore.
// Creates the file if it doesn't exist. Skips existing items (idempotent, preserves user content).
// Returns: items added this time (nil if none).
func EnsureGitignore(repoRoot string) ([]string, error) {
	path := filepath.Join(repoRoot, ".gitignore")
	b, _ := providerfs.ReadRegularFile(path) // start with empty content if file does not exist
	existing := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		existing[strings.TrimSpace(line)] = true
	}
	var missing []string
	for _, e := range cxtIgnoreEntries {
		if !existing[e] {
			missing = append(missing, e)
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	content := string(b)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if content != "" {
		content += "\n"
	}
	content += "# cxt — local only (commit forbidden)\n" + strings.Join(missing, "\n") + "\n"
	if err := providerfs.WriteRepoFileAtomic(repoRoot, ".gitignore", []byte(content), 0o644); err != nil {
		return nil, err
	}
	return missing, nil
}

// EnsureExcluded registers .cxt/ in .git/info/exclude as well (.gitignore local augmentation —
// even if user deletes from .gitignore, this remains). Idempotent.
func EnsureExcluded(repoRoot string) error {
	path, err := gitPath(repoRoot, "info/exclude")
	if err != nil {
		return err
	}
	b, _ := providerfs.ReadRegularFile(path)
	if strings.Contains(string(b), ".cxt/") && strings.Contains(string(b), ".cxtsecrets") {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	content := string(b)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if !strings.Contains(content, ".cxt/") {
		content += ".cxt/\n"
	}
	if !strings.Contains(content, ".cxtsecrets") {
		content += ".cxtsecrets\n" // List of secret values — never commit
	}
	return providerfs.WriteRegularFileAtomic(path, []byte(content), 0o644)
}

// ScriptTarget reads the program the Git hook scripts cxt installed in the
// repository run: the CXT= line of its post-commit hook. found is false when
// cxt installed no hook there.
func ScriptTarget(repoRoot string) (program string, found bool) {
	dir, err := hooksDir(repoRoot)
	if err != nil {
		return "", false
	}
	b, err := providerfs.ReadRegularFile(filepath.Join(dir, "post-commit"))
	if err != nil || !strings.Contains(string(b), Marker) {
		return "", false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if value, ok := strings.CutPrefix(line, "CXT="); ok {
			return shellUnquote(value), true
		}
	}
	return "", false
}

// shellUnquote reverses shellQuote.
func shellUnquote(value string) string {
	if len(value) < 2 || value[0] != '\'' || value[len(value)-1] != '\'' {
		return value
	}
	return strings.ReplaceAll(value[1:len(value)-1], `'"'"'`, "'")
}

// HooksDir is the folder Git runs repoRoot's hooks from: core.hooksPath, or
// the hooks folder of the repository's Git directory.
func HooksDir(repoRoot string) (string, error) { return hooksDir(repoRoot) }
