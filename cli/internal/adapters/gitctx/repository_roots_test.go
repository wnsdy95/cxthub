package gitctx

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func TestRepositoryRootsPreservesCancellation(t *testing.T) {
	for _, expired := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		want := context.Canceled
		if expired {
			cancel()
			ctx, cancel = context.WithDeadline(context.Background(), time.Unix(1, 0))
			want = context.DeadlineExceeded
		}
		cancel()
		_, err := ResolveRepositoryRoots(ctx, t.TempDir())
		if !errors.Is(err, want) || errors.Is(err, domain.ErrNotGitRepo) {
			t.Fatalf("cancellation became repository error: %v", err)
		}
	}
	if _, err := ResolveRepositoryRoots(context.Background(), t.TempDir()); !errors.Is(err, domain.ErrNotGitRepo) {
		t.Fatalf("non-repository: %v", err)
	}
}

func gitTestRun(t *testing.T, cwd string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", cwd}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestResolveRepositoryRootsSharesPrimaryContextWithLinkedWorktree(t *testing.T) {
	primary := filepath.Join(t.TempDir(), "primary")
	linked := filepath.Join(t.TempDir(), "app-worktree")
	if err := os.MkdirAll(primary, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, primary, "init", "-b", "main")
	gitTestRun(t, primary, "config", "user.name", "cxt test")
	gitTestRun(t, primary, "config", "user.email", "cxt@example.test")
	hooks := filepath.Join(t.TempDir(), "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, primary, "config", "core.hooksPath", hooks)
	gitTestRun(t, primary, "config", "gc.auto", "0")
	if err := os.WriteFile(filepath.Join(primary, "README.md"), []byte("test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, primary, "add", "README.md")
	gitTestRun(t, primary, "commit", "-m", "initial")
	if err := os.Mkdir(filepath.Join(primary, ".cxt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primary, ".cxt", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, primary, "worktree", "add", "-b", "app/session", linked)
	primary = canonicalRoot(primary)
	linked = canonicalRoot(linked)

	subdir := filepath.Join(linked, "nested")
	if err := os.Mkdir(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	roots, err := ResolveRepositoryRoots(context.Background(), subdir)
	if err != nil {
		t.Fatal(err)
	}
	if roots.WorktreeRoot != linked || roots.SharedRoot != primary {
		t.Fatalf("roots=%+v, want worktree=%q shared=%q", roots, linked, primary)
	}
	if root, ok := ContextRoot(context.Background(), subdir); !ok || root != primary {
		t.Fatalf("context root=%q ok=%v, want primary %q", root, ok, primary)
	}
	state := InspectContextRoot(context.Background(), subdir)
	if !state.Initialized || !state.GitRepository || state.Root != primary || state.WorktreeRoot != linked {
		t.Fatalf("context inspection lost the paired shared/worktree roots: %+v", state)
	}

	repo, err := NewGitContextAdapter().CurrentRepo(context.Background(), subdir)
	if err != nil {
		t.Fatal(err)
	}
	if repo.LocalPath != primary {
		t.Fatalf("repo local path=%q, want shared root %q", repo.LocalPath, primary)
	}
}

func TestContextRootRequiresInitializedHeadInGitRepository(t *testing.T) {
	repo := t.TempDir()
	gitTestRun(t, repo, "init", "-b", "main")
	if err := os.Mkdir(filepath.Join(repo, ".cxt"), 0o755); err != nil {
		t.Fatal(err)
	}

	if state := InspectContextRoot(context.Background(), repo); !state.Exists || state.Root != canonicalRoot(repo) {
		t.Fatalf("existing root=%q exists=%v, want residue root %q", state.Root, state.Exists, canonicalRoot(repo))
	}
	if root, ok := ContextRoot(context.Background(), repo); ok || root != "" {
		t.Fatalf("directory-only residue enabled capture: root=%q ok=%v", root, ok)
	}

	if err := os.WriteFile(filepath.Join(repo, ".cxt", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if root, ok := ContextRoot(context.Background(), repo); !ok || root != canonicalRoot(repo) {
		t.Fatalf("initialized root=%q ok=%v, want %q", root, ok, canonicalRoot(repo))
	}
}

func TestContextRootRejectsSymlinkedStore(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".cxt")); err != nil {
		t.Fatal(err)
	}
	if got, ok := ContextRoot(context.Background(), root); ok || got != "" {
		t.Fatalf("symlinked store accepted: root=%q ok=%v", got, ok)
	}
}

// A bare repository has no primary worktree: the worktree where cxt was set
// up holds .cxt, and every other worktree shares it.
func TestResolveRepositoryRootsSharesSetUpWorktreeOfBareRepository(t *testing.T) {
	base := t.TempDir()
	seed := filepath.Join(base, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, seed, "init", "-b", "main")
	gitTestRun(t, seed, "-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "--allow-empty", "-m", "first")
	bare := filepath.Join(base, "app.git")
	gitTestRun(t, base, "clone", "--bare", seed, bare)
	first, second := filepath.Join(base, "main"), filepath.Join(base, "topic")
	gitTestRun(t, bare, "worktree", "add", first, "main")
	gitTestRun(t, bare, "worktree", "add", "-b", "topic", second)
	ctx := context.Background()

	if roots, err := ResolveRepositoryRoots(ctx, second); err != nil || roots.SharedRoot != canonicalRoot(second) {
		t.Fatalf("before setup: %+v %v", roots, err)
	}
	if err := os.MkdirAll(filepath.Join(first, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first, ".cxt", "HEAD"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, worktree := range []string{first, second} {
		roots, err := ResolveRepositoryRoots(ctx, worktree)
		if err != nil || roots.SharedRoot != canonicalRoot(first) || roots.WorktreeRoot != canonicalRoot(worktree) {
			t.Fatalf("%s: %+v %v", worktree, roots, err)
		}
	}
	if state := InspectContextRoot(ctx, second); !state.Initialized || state.Root != canonicalRoot(first) {
		t.Fatalf("the other worktree is not set up: %+v", state)
	}
	// A sibling whose branch tracks a .cxt is not where cxt was set up.
	third := filepath.Join(base, "tracked")
	gitTestRun(t, bare, "worktree", "add", "-b", "tracked", third)
	if err := os.RemoveAll(filepath.Join(first, ".cxt")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(third, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(third, ".cxt", "HEAD"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, third, "add", "-f", ".cxt/HEAD")
	gitTestRun(t, third, "-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "-m", "tracked cxt")
	if roots, err := ResolveRepositoryRoots(ctx, second); err != nil || roots.SharedRoot != canonicalRoot(second) {
		t.Fatalf("a tracked .cxt in a sibling was shared: %+v %v", roots, err)
	}
}

// A repository Git refuses to work in, because another user owns it, is
// said with Git's own reason and the way to trust it, not as no repository;
// to the code that asks it is still no repository.
func TestRepositoryRootsSayWhyGitRefusesAFolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() != 0 {
		t.Skip("needs to make a folder another user owns")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("SUDO_UID", "")
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := filepath.Walk(repo, func(path string, _ os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(path, 65534, 65534)
	}); err != nil {
		t.Fatal(err)
	}
	_, err := ResolveRepositoryRoots(context.Background(), repo)
	if !errors.Is(err, domain.ErrNotGitRepo) {
		t.Fatalf("not taken as no repository by the code that asks: %v", err)
	}
	if !strings.Contains(err.Error(), "dubious ownership") || !strings.Contains(err.Error(), "safe.directory") {
		t.Fatalf("the reason is not said: %v", err)
	}
	// A folder in no repository is said as before.
	if _, err := ResolveRepositoryRoots(context.Background(), t.TempDir()); err != domain.ErrNotGitRepo {
		t.Fatalf("no repository: %v", err)
	}
}

// What Git says of a folder is asked once in a run: the answer is kept while
// the folder, its worktree and the Git directory are there, and a folder
// that was never answered, or whose worktree is gone, is asked again. With no
// git program to ask, only what was answered before is known.
func TestResolveRepositoryRootsAsksGitOncePerFolder(t *testing.T) {
	base := t.TempDir()
	primary, linked := filepath.Join(base, "primary"), filepath.Join(base, "linked")
	if err := os.MkdirAll(filepath.Join(primary, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitTestRun(t, primary, "init", "-q", "-b", "main")
	gitTestRun(t, primary, "-c", "user.name=cxt test", "-c", "user.email=cxt@example.test", "commit", "-q", "--allow-empty", "-m", "first")
	gitTestRun(t, primary, "worktree", "add", "-q", linked)
	ctx := context.Background()
	first, err := ResolveRepositoryRoots(ctx, primary)
	if err != nil {
		t.Fatal(err)
	}
	fromLinked, err := ResolveRepositoryRoots(ctx, linked)
	if err != nil || fromLinked.SharedRoot != first.SharedRoot || fromLinked.WorktreeRoot == first.WorktreeRoot {
		t.Fatalf("linked worktree: %+v %v (primary %+v)", fromLinked, err, first)
	}

	t.Setenv("PATH", t.TempDir())
	for _, folder := range []string{primary, linked} {
		again, err := ResolveRepositoryRoots(ctx, folder)
		if err != nil {
			t.Fatalf("%s was asked of Git again: %v", folder, err)
		}
		if folder == primary && again != first || folder == linked && again != fromLinked {
			t.Fatalf("%s: %+v", folder, again)
		}
	}
	// A folder never asked about is asked, and without Git that fails.
	if _, err := ResolveRepositoryRoots(ctx, filepath.Join(primary, "sub")); err == nil {
		t.Fatal("a folder never asked about was answered without Git")
	}
	// A cancelled run gets its cancellation, not what is known.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := ResolveRepositoryRoots(cancelled, primary); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	// A worktree that is gone is asked about again.
	if err := os.RemoveAll(linked); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(linked, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveRepositoryRoots(ctx, linked); err == nil {
		t.Fatal("a removed worktree was answered from what was known")
	}
}
