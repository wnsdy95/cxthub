package gitctx

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// RepositoryRoots separates the checked-out worktree from the shared cxt
// storage root. Linked worktrees have their own --show-toplevel, while their
// --git-common-dir still points at the primary repository. Desktop coding
// agents commonly run sessions in such linked worktrees.
type RepositoryRoots struct {
	WorktreeRoot string
	SharedRoot   string
}

// ResolveRepositoryRoots returns the current worktree and the primary working
// tree that owns repository-wide cxt state. A normal checkout returns the same
// path for both fields.
func ResolveRepositoryRoots(ctx context.Context, cwd string) (RepositoryRoots, error) {
	dirs, err := repositoryGitDirs(ctx, cwd)
	if err != nil {
		return RepositoryRoots{}, err
	}
	shared := dirs.worktree
	if filepath.Base(dirs.common) == ".git" {
		shared = filepath.Dir(dirs.common)
	} else if dirs.bare {
		// Where cxt is set up can change during a run, so it is looked for
		// each time.
		if setUp := bareSetUpWorktree(ctx, cwd, dirs.worktree); setUp != "" {
			shared = setUp
		}
	}
	return RepositoryRoots{WorktreeRoot: dirs.worktree, SharedRoot: canonicalRoot(shared)}, nil
}

// gitDirs is what Git says of a folder in a repository: the worktree that
// holds it, the Git directory its worktrees share, and whether that
// directory is a bare repository's (asked only when it is not a .git).
type gitDirs struct {
	worktree, common string
	bare             bool
}

// knownGitDirs keeps, for the run of this process, what Git said of each
// folder it was asked about. One run asks it again and again of the same
// folder: through the copies under .cxt/sessions and the configuration, for
// every session, which ran Git hundreds of times in a repository with many
// sessions and took more than a minute on Windows, where starting a process
// is slow. Only answers are kept, never a failure: a folder that becomes a
// repository during the run is asked again.
var knownGitDirs sync.Map // absolute folder -> gitDirs

// repositoryGitDirs is what Git says of the folder cwd, from Git the first
// time and from knownGitDirs after, while the folder, its worktree with its
// .git and the shared Git directory are still there.
func repositoryGitDirs(ctx context.Context, cwd string) (gitDirs, error) {
	// A cancelled run gets its cancellation, as from Git, not what is known.
	if err := ctx.Err(); err != nil {
		return gitDirs{}, err
	}
	key := cwd
	if abs, err := filepath.Abs(cwd); err == nil {
		key = abs
	}
	if known, ok := knownGitDirs.Load(key); ok {
		dirs := known.(gitDirs)
		if folderThere(key) && worktreeThere(dirs.worktree) && folderThere(dirs.common) {
			return dirs, nil
		}
		knownGitDirs.Delete(key)
	}
	worktree, err := git(ctx, cwd, "rev-parse", "--show-toplevel")
	if ctx.Err() != nil {
		return gitDirs{}, ctx.Err()
	}
	if err != nil || worktree == "" {
		return gitDirs{}, notGitRepo(err)
	}
	worktree = canonicalRoot(worktree)

	common, err := git(ctx, cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if ctx.Err() != nil {
		return gitDirs{}, ctx.Err()
	}
	if err != nil || common == "" {
		// Older Git versions do not support --path-format. The ordinary form is
		// relative to the worktree when it is not already absolute.
		common, err = git(ctx, cwd, "rev-parse", "--git-common-dir")
		if ctx.Err() != nil {
			return gitDirs{}, ctx.Err()
		}
		if err != nil || common == "" {
			return gitDirs{}, notGitRepo(err)
		}
		if !filepath.IsAbs(common) {
			common = filepath.Join(worktree, common)
		}
	}
	dirs := gitDirs{worktree: worktree, common: canonicalRoot(common)}
	if filepath.Base(dirs.common) != ".git" {
		dirs.bare = bareRepository(ctx, dirs.common)
		if ctx.Err() != nil {
			return gitDirs{}, ctx.Err()
		}
	}
	knownGitDirs.Store(key, dirs)
	return dirs, nil
}

// folderThere says whether path is a folder now.
func folderThere(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// worktreeThere says whether root is a folder that still holds the .git of
// a worktree: a folder for the primary one, a file for a linked one. A
// worktree removed and a plain folder made in its place has none. A
// worktree Git was pointed at without a .git (GIT_DIR) is asked about each
// time.
func worktreeThere(root string) bool {
	if !folderThere(root) {
		return false
	}
	_, err := os.Lstat(filepath.Join(root, ".git"))
	return err == nil
}

// bareSetUpWorktree is, for a repository whose Git directory is bare (its
// worktrees are all linked ones, as `git clone --bare` and `git worktree add`
// make), the worktree where cxt was set up: the one holding .cxt/HEAD. The
// worktree cxt runs in comes first, then the others in Git's order. Such a
// repository has no primary worktree, so without this every other worktree
// would count as a repository that is not set up. Empty when none is.
func bareSetUpWorktree(ctx context.Context, cwd, worktree string) string {
	if setUpAt(worktree) {
		return ""
	}
	out, err := exec.CommandContext(ctx, "git", "-C", cwd, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		path, ok := strings.CutPrefix(line, "worktree ")
		if !ok || !filepath.IsAbs(path) {
			continue
		}
		// A worktree whose branch tracks a .cxt brought it with a clone:
		// it is not where cxt was set up.
		if path = canonicalRoot(path); path != worktree && setUpAt(path) {
			if tracked, err := TrackedMarker(ctx, path); err == nil && tracked == "" {
				return path
			}
		}
	}
	return ""
}

// bareRepository says whether the Git common directory is a bare
// repository's (core.bare), as `git clone --bare` makes it.
func bareRepository(ctx context.Context, common string) bool {
	out, err := exec.CommandContext(ctx, "git", "--git-dir="+common, "rev-parse", "--is-bare-repository").Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// setUpAt says whether root holds a .cxt folder with HEAD, as cxt setup and
// cxt init write it.
func setUpAt(root string) bool {
	return contextDirectory(root) && regularPath(filepath.Join(root, ".cxt", "HEAD"))
}

// contextRootCandidates returns the primary and linked-worktree locations that
// may own cxt state. The primary worktree is checked first so repository-wide
// state cannot silently split across linked worktrees.
func contextRootCandidates(ctx context.Context, cwd string) ([]string, bool, string) {
	candidates := []string{}
	if roots, err := ResolveRepositoryRoots(ctx, cwd); err == nil {
		candidates = append(candidates, roots.SharedRoot)
		if roots.WorktreeRoot != roots.SharedRoot {
			candidates = append(candidates, roots.WorktreeRoot)
		}
		return candidates, true, roots.WorktreeRoot
	} else {
		candidates = append(candidates, canonicalRoot(cwd))
	}
	return candidates, false, ""
}

func regularPath(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular()
}

func contextDirectory(root string) bool {
	info, err := os.Lstat(filepath.Join(root, ".cxt"))
	return err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir()
}

// ContextRootState separates harmless directory residue from an initialized
// context store without resolving Git roots more than once on hook hot paths.
type ContextRootState struct {
	Root          string
	WorktreeRoot  string
	Exists        bool
	Initialized   bool
	GitRepository bool
	// Tracked names a file of .cxt (.cxt/HEAD or .cxt/config) that Git
	// tracks: a clone brought it, so the folder counts as not set up.
	Tracked string
}

// TrackedMarker returns the first path Git tracks at .cxt in the repository
// at root, in any letter case (a case-insensitive file system checks
// .CXT/config out where cxt opens .cxt/config) and including .cxt itself as
// a symbolic link; empty when Git tracks none. A clone can commit them: they
// are then the repository's, not the user's choice, and the origin
// .cxt/config names is not to be trusted. err is Git's failure, which a
// caller that decides where a token goes takes as tracked.
func TrackedMarker(ctx context.Context, root string) (string, error) {
	full := []string{"-C", root, "ls-files", "-z", "--", ":(icase).cxt"}
	out, err := exec.CommandContext(ctx, "git", full...).Output()
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(string(out), "\x00")
	return first, nil
}

// InspectContextRoot resolves the preferred initialized store first, then a
// directory-only residue location for ignore migration. Outside Git, an
// existing directory retains the isolated-adapter opt-in behavior.
func InspectContextRoot(ctx context.Context, cwd string) ContextRootState {
	candidates, gitRepo, worktree := contextRootCandidates(ctx, cwd)
	if gitRepo {
		for _, root := range candidates {
			if contextDirectory(root) && regularPath(filepath.Join(root, ".cxt", "HEAD")) {
				if tracked, _ := TrackedMarker(ctx, root); tracked != "" {
					return ContextRootState{Root: root, WorktreeRoot: worktree, Exists: true, GitRepository: true, Tracked: tracked}
				}
				return ContextRootState{Root: root, WorktreeRoot: worktree, Exists: true, Initialized: true, GitRepository: true}
			}
		}
	}
	for _, root := range candidates {
		if contextDirectory(root) {
			return ContextRootState{
				Root: root, WorktreeRoot: worktree, Exists: true, Initialized: !gitRepo, GitRepository: gitRepo,
			}
		}
	}
	return ContextRootState{WorktreeRoot: worktree, GitRepository: gitRepo}
}

// ContextRoot returns the real directory that owns an initialized .cxt store.
// A directory alone is not initialization: global Codex/Claude hooks run in
// every repository, and legacy versions could leave capture sidecars behind.
// cxt init/setup always writes .cxt/HEAD before installing hooks, making HEAD
// the durable opt-in marker. Outside Git, the directory-only behavior remains
// for isolated adapter use; production capture is Git-repository scoped.
func ContextRoot(ctx context.Context, cwd string) (string, bool) {
	state := InspectContextRoot(ctx, cwd)
	if !state.Initialized {
		return "", false
	}
	return state.Root, true
}

func canonicalRoot(path string) string {
	path = strings.TrimSpace(path)
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return filepath.Clean(path)
}

// gitRefusal is a folder Git does not work in although it may be in a
// repository, with Git's own words. It is still domain.ErrNotGitRepo to
// the code that asks, which does what it does outside a repository, but
// what a person reads names the cause: most often Git's check that the
// repository belongs to the user running it ("dubious ownership"), which a
// repository made by another account, an administrator's shell or a drive
// from another computer trips, and whose message says how to trust it.
type gitRefusal struct{ reason string }

func (e *gitRefusal) Error() string {
	return "Git does not work in this folder: " + e.reason
}

func (e *gitRefusal) Unwrap() error { return domain.ErrNotGitRepo }

// notGitRepo is the error of a rev-parse that failed: domain.ErrNotGitRepo
// when Git says the folder is in no repository, and otherwise the reason
// Git gave, or that Git could not be run.
func notGitRepo(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return &gitRefusal{reason: "the git program was not found; install Git and make sure it is on PATH"}
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return domain.ErrNotGitRepo
	}
	said := strings.TrimSpace(string(exit.Stderr))
	if said == "" || strings.Contains(said, "not a git repository") {
		return domain.ErrNotGitRepo
	}
	if len(said) > 2000 {
		said = said[:2000] + "..."
	}
	return &gitRefusal{reason: said}
}
