package agenthooks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"
)

// clone makes parent/parts as the top of a clone (.git a folder) with the
// mark cxt setup writes.
func clone(t *testing.T, parent string, setUp bool, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{parent}, parts...)...)
	if err := os.MkdirAll(filepath.Join(path, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if setUp {
		if err := os.MkdirAll(filepath.Join(path, ".cxt"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, ".cxt", "HEAD"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Canonical(path)
}

func paths(list []Repository) []string {
	var out []string
	for _, repo := range list {
		out = append(out, repo.Path)
	}
	return out
}

func TestTheRepositoryListUnderConcurrentSetups(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	projects := t.TempDir()
	const n = 24
	repos := make([]string, n)
	for i := range repos {
		repos[i] = clone(t, projects, true, fmt.Sprintf("repo-%02d", i))
	}
	var wg sync.WaitGroup
	errs := make(chan error, n*2)
	for i := range repos {
		for j := 0; j < 2; j++ {
			wg.Add(1)
			go func(path string) {
				defer wg.Done()
				errs <- AddRepository(context.Background(), path, "https://example.test/o/"+filepath.Base(path))
			}(repos[i])
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	listed := Repositories()
	if len(listed) != n {
		t.Fatalf("listed %d of %d: %v", len(listed), n, listed)
	}
	for _, repo := range repos {
		if !Listed("https://example.test/o/"+filepath.Base(repo), repo) {
			t.Fatalf("%s lost", repo)
		}
		if Listed("https://evil.test/o/x", repo) {
			t.Fatalf("%s listed under another origin", repo)
		}
	}
	file := filepath.Join(home, ".cxt", "repositories.json")
	if info, err := os.Stat(file); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("file: %v %v", info, err)
	}
	// A clone whose mark is gone, and a folder that is gone, are dropped at
	// the next addition; a folder cxt cannot tell about stays.
	if err := os.Remove(filepath.Join(repos[3], ".cxt", "HEAD")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(repos[4]); err != nil {
		t.Fatal(err)
	}
	// Named once the folder exists: Canonical resolves symbolic links only in
	// a path that exists, and on macOS t.TempDir is under /var, a link to
	// /private/var, which is how the list names the folder.
	worktree := filepath.Join(projects, "linked")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	worktree = Canonical(worktree)
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: /elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AddRepository(context.Background(), worktree, ""); err != nil {
		t.Fatal(err)
	}
	if err := AddRepository(context.Background(), repos[0], "https://example.test/o/repo-00"); err != nil {
		t.Fatal(err)
	}
	got := paths(Repositories())
	if len(got) != n-1 || got[len(got)-1] != repos[0] || got[len(got)-2] != worktree {
		t.Fatalf("after dropping: %v", got)
	}
	for _, path := range got {
		if path == repos[3] || path == repos[4] {
			t.Fatalf("%s stayed", path)
		}
	}
}

func TestTargetsAreTheRepositoriesUnderAFolderAndTheOneHoldingIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	a := clone(t, root, true, "code", "a")
	b := clone(t, root, true, "code", "group", "b")
	other := clone(t, root, true, "elsewhere", "c")
	for _, path := range []string{b, other, a} {
		if err := AddRepository(context.Background(), path, ""); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	all := func(Repository) bool { return true }
	code := filepath.Join(root, "code")
	if under, holder := Targets(ctx, code, 8, all); !reflect.DeepEqual(under, []string{a, b}) || holder != "" {
		t.Fatalf("under code: %v %q", under, holder)
	}
	if under, _ := Targets(ctx, code, 1, all); !reflect.DeepEqual(under, []string{a}) {
		t.Fatalf("limited: %v", under)
	}
	nested := clone(t, a, false, "vendor", "lib")
	if under, holder := Targets(ctx, nested, 8, all); len(under) != 0 || holder != a {
		t.Fatalf("in a clone inside a: %v %q", under, holder)
	}
	if under, holder := Targets(ctx, filepath.Join(root, "codex"), 8, all); len(under) != 0 || holder != "" {
		t.Fatalf("a sibling with a common prefix: %v %q", under, holder)
	}
	// A repository the check refuses (no longer set up, another origin) is
	// not a target.
	if under, _ := Targets(ctx, code, 8, func(r Repository) bool { return r.Path != a }); !reflect.DeepEqual(under, []string{b}) {
		t.Fatalf("refused: %v", under)
	}
	done, cancel := context.WithTimeout(ctx, -time.Second)
	defer cancel()
	if under, holder := Targets(done, code, 8, all); len(under) != 0 || holder != "" {
		t.Fatalf("after the deadline: %v %q", under, holder)
	}
}

func TestOthersUnderFindsOtherClones(t *testing.T) {
	ctx := context.Background()
	fresh := func() (string, string) {
		home := t.TempDir()
		return home, clone(t, home, true, "src", "github.com", "me", "private")
	}
	// Plain folders, files and the repository's own folders are not other
	// repositories.
	home, repo := fresh()
	_ = os.MkdirAll(filepath.Join(repo, "vendor", "lib", ".git"), 0o755)
	_ = os.MkdirAll(filepath.Join(home, "notes", "2026"), 0o755)
	_ = os.WriteFile(filepath.Join(home, "todo.txt"), nil, 0o644)
	if OthersUnder(ctx, home, repo) {
		t.Fatal("found another repository where there is none")
	}
	// A link to the repository itself is not another one.
	if runtime.GOOS != "windows" {
		_ = os.Symlink(repo, filepath.Join(home, "shortcut"))
		if OthersUnder(ctx, home, repo) {
			t.Fatal("a link to the repository counted as another")
		}
	}
	for name, make := range map[string]func(home string){
		"a clone as deep as the listed one": func(home string) { clone(t, home, false, "src", "github.com", "org", "other") },
		"a clone in a hidden folder":        func(home string) { clone(t, home, false, ".dotfiles") },
		"a Mercurial checkout": func(home string) {
			_ = os.MkdirAll(filepath.Join(home, "work", "hgrepo", ".hg"), 0o755)
		},
		"a Subversion checkout": func(home string) {
			_ = os.MkdirAll(filepath.Join(home, "work", "svnrepo", ".svn"), 0o755)
		},
		"a linked clone": func(home string) {
			elsewhere := clone(t, t.TempDir(), false, "elsewhere")
			if err := os.Symlink(elsewhere, filepath.Join(home, "linked")); err != nil {
				t.Skip("no symbolic links here")
			}
		},
	} {
		home, repo := fresh()
		make(home)
		if !OthersUnder(ctx, home, repo) {
			t.Fatalf("missed %s", name)
		}
	}
	done, cancel := context.WithTimeout(ctx, -time.Second)
	defer cancel()
	if !OthersUnder(done, t.TempDir(), repo) {
		t.Fatal("a look that did not finish must say yes")
	}
}

func TestClaimLetsTheFirstAct(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx := context.Background()
	input := []byte(`{"session_id":"s","cwd":"/x"}`)
	if !Claim(ctx, "claude", "UserPromptSubmit", input) {
		t.Fatal("the first did not get the claim")
	}
	if Claim(ctx, "claude", "UserPromptSubmit", input) {
		t.Fatal("the second got the claim")
	}
	if !Claim(ctx, "claude", "SessionStart", input) || !Claim(ctx, "claude", "UserPromptSubmit", []byte(`{"session_id":"t"}`)) || !Claim(ctx, "codex", "UserPromptSubmit", input) {
		t.Fatal("another event, input or tool was refused")
	}
	// Concurrent hooks: exactly one acts.
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := 0
	other := []byte(`{"session_id":"u"}`)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if Claim(ctx, "claude", "UserPromptSubmit", other) {
				mu.Lock()
				got++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if got != 1 {
		t.Fatalf("%d acted", got)
	}
	// However many claims are taken, the claim files stay within their
	// buckets.
	for i := 0; i < 2000; i++ {
		Claim(ctx, "claude", "UserPromptSubmit", []byte(fmt.Sprint(i)))
	}
	dir := filepath.Join(home, ".cxt", "agent-hooks", "claims")
	entries, _ := os.ReadDir(dir)
	if len(entries) > claimBuckets {
		t.Fatalf("%d claim files", len(entries))
	}
	// After the window the same input is acted on again.
	for _, entry := range entries {
		data, _ := os.ReadFile(filepath.Join(dir, entry.Name()))
		var key string
		fmt.Sscan(string(data), &key)
		old := fmt.Sprintf("%s %d", key, time.Now().Add(-2*ClaimWindow).UnixNano())
		if err := os.WriteFile(filepath.Join(dir, entry.Name()), []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !Claim(ctx, "claude", "UserPromptSubmit", other) {
		t.Fatal("an old claim still stood")
	}
}
