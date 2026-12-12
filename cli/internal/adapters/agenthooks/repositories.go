// Package agenthooks keeps what cxt adds outside a repository so that the
// agent hooks act wherever a session starts:
//
//   - the list of repositories set up on this computer (~/.cxt/repositories.json),
//     which a hook in a folder that is not itself a set-up repository reads to
//     find the repositories under it;
//   - the cxt entries in the tools' hook settings (~/.claude/settings.json,
//     .claude/settings.json in a repository, ~/.codex/hooks.json): merging
//     them in, finding them and removing exactly them;
//   - the claim that lets one of two hooks run for the same event act, when
//     Claude Code runs the user-level and the project-level hook together.
package agenthooks

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

const (
	repositoriesFile    = "repositories.json"
	repositoriesLock    = "repositories.lock"
	repositoriesVersion = 1
	// MaxRepositories bounds the list: the most recently set up are kept.
	MaxRepositories = 256
	// MaxHookRepositories bounds how many repositories one hook acts for.
	MaxHookRepositories = 8
	// repositoriesMax bounds what is read of the file.
	repositoriesMax = 1 << 20
)

// Repository is a listed repository: the folder where cxt setup or cxt init
// ran, and the origin it was connected to then. A hook that runs in every
// folder acts only for a listed repository whose origin is still the one
// listed, so that a clone that brings a .cxt folder of its own, or another
// clone at a listed path, is not acted for.
//
// GitOrigin is the address of the Git remote the folder followed then,
// normalized as repository identities are: another checkout of the same Git
// origin on this computer is connected to the same origin without being set
// up again (cxt adopts it). Empty in an entry an earlier cxt wrote.
type Repository struct {
	Path      string `json:"path"`
	Origin    string `json:"origin,omitempty"`
	GitOrigin string `json:"git_origin,omitempty"`
}

// repositoriesDoc is the file's content.
type repositoriesDoc struct {
	Version      int          `json:"version"`
	Repositories []Repository `json:"repositories"`
}

// cxtDir is ~/.cxt.
func cxtDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cxt"), nil
}

// Canonical returns the absolute path with symbolic links resolved, so that
// a folder named through a link (/tmp and /private/tmp on macOS) compares
// equal to itself. A path that cannot be resolved is cleaned only.
func Canonical(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return filepath.Clean(path)
}

// Within says whether path is base or a folder under it. Both are canonical.
func Within(path, base string) bool {
	if path == base {
		return true
	}
	rel, err := filepath.Rel(base, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// readRepositories reads the list; a missing or unreadable file is empty.
func readRepositories(dir string) []Repository {
	f, err := providerfs.OpenRegularFile(filepath.Join(dir, repositoriesFile))
	if err != nil {
		return nil
	}
	defer f.Close()
	var doc repositoriesDoc
	if err := json.NewDecoder(io.LimitReader(f, repositoriesMax)).Decode(&doc); err != nil || doc.Version != repositoriesVersion {
		return nil
	}
	out := make([]Repository, 0, len(doc.Repositories))
	for _, repo := range doc.Repositories {
		if filepath.IsAbs(repo.Path) && filepath.Clean(repo.Path) == repo.Path {
			out = append(out, repo)
		}
	}
	return out
}

// Repositories returns the listed repositories, in the order they were
// listed. It writes nothing: a hook only reads the list.
func Repositories() []Repository {
	dir, err := cxtDir()
	if err != nil {
		return nil
	}
	return readRepositories(dir)
}

// Listed says whether one of paths is listed with this origin.
func Listed(origin string, paths ...string) bool {
	for _, repo := range Repositories() {
		for _, path := range paths {
			if path != "" && repo.Path == Canonical(path) && repo.Origin == origin {
				return true
			}
		}
	}
	return false
}

// gone says whether a listed folder is surely no longer a set-up
// repository: it does not exist, or it is the top of a clone (.git is a
// folder) without .cxt/HEAD. It runs no program and asks nothing that can
// hang for long; anything else it cannot tell keeps the entry.
func gone(path string) bool {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return true
	}
	info, err := os.Lstat(filepath.Join(path, ".git"))
	if err != nil || !info.IsDir() {
		return false
	}
	_, err = os.Lstat(filepath.Join(path, ".cxt", "HEAD"))
	return os.IsNotExist(err)
}

// AddRepository lists root, with its origin and Git origin, last, and drops
// every listed folder that is surely gone. Writers take a lock of their own,
// so two setups at once each keep the other's entry, and the file is
// replaced in one rename, readable only by its owner.
func AddRepository(ctx context.Context, root, origin string, gitOrigin ...string) error {
	root = Canonical(root)
	entry := Repository{Path: root, Origin: origin}
	if len(gitOrigin) > 0 {
		entry.GitOrigin = gitOrigin[0]
	}
	return updateRepositories(ctx, func(list []Repository) []Repository {
		out := make([]Repository, 0, len(list)+1)
		for _, repo := range list {
			if repo.Path == root || gone(repo.Path) {
				continue
			}
			out = append(out, repo)
		}
		out = append(out, entry)
		if len(out) > MaxRepositories {
			out = out[len(out)-MaxRepositories:]
		}
		return out
	})
}

// SetGitOrigins fills in the Git origin of listed entries an earlier cxt
// wrote without one: known maps a listed path to its Git origin. An entry
// that has one keeps it.
func SetGitOrigins(ctx context.Context, known map[string]string) error {
	if len(known) == 0 {
		return nil
	}
	return updateRepositories(ctx, func(list []Repository) []Repository {
		for i, repo := range list {
			if repo.GitOrigin == "" && known[repo.Path] != "" {
				list[i].GitOrigin = known[repo.Path]
			}
		}
		return list
	})
}

func updateRepositories(ctx context.Context, change func([]Repository) []Repository) error {
	dir, err := cxtDir()
	if err != nil {
		return err
	}
	if err := providerfs.EnsurePrivateDir(dir); err != nil {
		return err
	}
	lock, err := platform.OpenNoFollow(filepath.Join(dir, repositoriesLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := platform.Lock(wait, lock, platform.Exclusive, 10*time.Millisecond); err != nil {
		return err
	}
	defer platform.Unlock(lock)
	list := change(readRepositories(dir))
	if list == nil {
		list = []Repository{}
	}
	data, err := json.MarshalIndent(repositoriesDoc{Version: repositoriesVersion, Repositories: list}, "", "  ")
	if err != nil {
		return err
	}
	return providerfs.WriteRegularFileAtomic(filepath.Join(dir, repositoriesFile), append(data, '\n'), 0o600)
}

// Targets are the repositories a hook in cwd acts for when cwd is not
// itself in a set-up repository: under, each listed repository under cwd,
// at most limit of them, the nearest to cwd first; and holder, the listed
// one that holds cwd, if any (cwd is then in a Git repository of its own
// inside it). setUp is asked about each candidate, and not once ctx has
// ended.
func Targets(ctx context.Context, cwd string, limit int, setUp func(Repository) bool) (under []string, holder string) {
	dir, err := cxtDir()
	if err != nil || limit <= 0 {
		return nil, ""
	}
	cwd = Canonical(cwd)
	var candidates []Repository
	var holding Repository
	for _, repo := range readRepositories(dir) {
		switch {
		case Within(repo.Path, cwd):
			candidates = append(candidates, repo)
		case Within(cwd, repo.Path) && len(repo.Path) > len(holding.Path):
			holding = repo
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		di, dj := strings.Count(candidates[i].Path, string(filepath.Separator)), strings.Count(candidates[j].Path, string(filepath.Separator))
		if di != dj {
			return di < dj
		}
		return candidates[i].Path < candidates[j].Path
	})
	for _, repo := range candidates {
		if len(under) == limit || ctx.Err() != nil {
			break
		}
		if setUp == nil || setUp(repo) {
			under = append(under, repo.Path)
		}
	}
	if holding.Path != "" && ctx.Err() == nil && (setUp == nil || setUp(holding)) {
		holder = holding.Path
	}
	return under, holder
}

// scanDepth and scanFolders bound the look for other repositories under a
// folder: at least scanDepth folders down, and as deep as the listed
// repository sits; at most scanFolders folders.
const (
	scanDepth   = 3
	scanFolders = 20000
)

// OthersUnder says whether cwd holds a repository other than repo: a folder
// with .git, .hg or .svn, hidden folders included, and a symbolic link to
// such a folder (which is not followed further). It looks at least as deep
// as repo sits below cwd. A look that did not finish says yes: a session
// above a repository is given its summaries only when it is surely the one
// repository there, and a missed private clone would leak them.
func OthersUnder(ctx context.Context, cwd, repo string) bool {
	cwd, repo = Canonical(cwd), Canonical(repo)
	depth := scanDepth
	if rel, err := filepath.Rel(cwd, repo); err == nil && Within(repo, cwd) {
		if d := strings.Count(rel, string(filepath.Separator)) + 1; d > depth {
			depth = d
		}
	}
	type folder struct {
		path  string
		depth int
	}
	queue := []folder{{cwd, 0}}
	seen := 0
	for len(queue) > 0 {
		if ctx.Err() != nil {
			return true
		}
		next := queue[0]
		queue = queue[1:]
		entries, err := os.ReadDir(next.path)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			path := filepath.Join(next.path, entry.Name())
			linked := entry.Type()&os.ModeSymlink != 0
			if linked {
				info, err := os.Stat(path)
				if err != nil || !info.IsDir() {
					continue
				}
				if real := Canonical(path); Within(real, repo) || Within(repo, real) {
					continue // a link to the repository, or to a folder above it
				}
				if isRepository(path) {
					return true
				}
				continue // a linked folder is not looked into
			}
			if !entry.IsDir() || isRepositoryMeta(entry.Name()) {
				continue
			}
			if Within(path, repo) {
				continue // the repository itself, and what is in it
			}
			if isRepository(path) {
				return true
			}
			if seen++; seen > scanFolders {
				return true
			}
			if next.depth+1 < depth {
				queue = append(queue, folder{path, next.depth + 1})
			}
		}
	}
	return false
}

// isRepositoryMeta says whether name is the folder a version control system
// keeps its own data in.
func isRepositoryMeta(name string) bool {
	return name == ".git" || name == ".hg" || name == ".svn"
}

// isRepository says whether path is the top of a Git, Mercurial or
// Subversion checkout.
func isRepository(path string) bool {
	for _, meta := range []string{".git", ".hg", ".svn"} {
		if _, err := os.Lstat(filepath.Join(path, meta)); err == nil {
			return true
		}
	}
	return false
}
