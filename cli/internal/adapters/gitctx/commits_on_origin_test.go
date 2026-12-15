package gitctx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitsOnOriginReadsWhatThisCloneKnowsWasPushed(t *testing.T) {
	base := t.TempDir()
	repo, origin := filepath.Join(base, "repo"), filepath.Join(base, "origin.git")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.test", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.test")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(base, "init", "-q", "--bare", "-b", "main", origin)
	git(base, "init", "-q", "-b", "main", repo)
	git(repo, "commit", "-q", "--allow-empty", "-m", "pushed")
	pushed := git(repo, "rev-parse", "HEAD")
	git(repo, "remote", "add", "origin", origin)
	git(repo, "push", "-q", "-u", "origin", "main")
	git(repo, "commit", "-q", "--allow-empty", "-m", "not pushed")
	local := git(repo, "rev-parse", "HEAD")
	// A commit that only another remote holds is not on origin.
	git(repo, "remote", "add", "elsewhere", origin)
	git(repo, "update-ref", "refs/remotes/elsewhere/main", local)

	unknown := strings.Repeat("f", 40)
	held := CommitsOnOrigin(context.Background(), repo, []string{pushed, local, pushed, unknown, "abc1234", ""})
	if len(held) != 1 || !held[pushed] {
		t.Fatalf("held: %v (pushed %s, local %s)", held, pushed, local)
	}
	// Once it is pushed, this clone knows.
	git(repo, "push", "-q", "origin", "main")
	if held := CommitsOnOrigin(context.Background(), repo, []string{local}); !held[local] {
		t.Fatalf("after the push: %v", held)
	}
	// A folder that is no repository holds nothing, and nothing fails.
	if held := CommitsOnOrigin(context.Background(), t.TempDir(), []string{pushed}); len(held) != 0 {
		t.Fatalf("no repository: %v", held)
	}
}

func TestCommitsOnOriginAnswersForManyCommitsAtOnce(t *testing.T) {
	base := t.TempDir()
	repo, origin := filepath.Join(base, "repo"), filepath.Join(base, "origin.git")
	git := func(dir string, stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.test", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.test")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(base, "", "init", "-q", "--bare", "-b", "main", origin)
	git(base, "", "init", "-q", "-b", "main", repo)
	git(repo, "", "remote", "add", "origin", origin)
	tree := git(repo, "", "mktree")
	// A line of commits; the first 150 go to a branch of origin whose name
	// has a slash, the other 150 stay on this computer.
	var commits []string
	parent := ""
	for i := 0; i < 300; i++ {
		args := []string{"commit-tree", tree, "-m", "c"}
		if parent != "" {
			args = append(args, "-p", parent)
		}
		parent = git(repo, "", args...)
		commits = append(commits, parent)
	}
	git(repo, "", "update-ref", "refs/heads/feature/many", commits[149])
	git(repo, "", "push", "-q", "origin", "feature/many")
	// A side commit on top of a pushed one is not pushed either.
	side := git(repo, "", "commit-tree", tree, "-m", "side", "-p", commits[10])

	held := CommitsOnOrigin(context.Background(), repo, append(append([]string{}, commits...), side))
	for i, sha := range commits {
		if held[sha] != (i < 150) {
			t.Fatalf("commit %d: held %v", i, held[sha])
		}
	}
	if held[side] || len(held) != 150 {
		t.Fatalf("side commit held %v, %d held", held[side], len(held))
	}
	// A repository whose origin has no branch yet holds nothing.
	empty := filepath.Join(base, "empty")
	git(base, "", "init", "-q", "-b", "main", empty)
	git(empty, "", "remote", "add", "origin", origin)
	git(empty, "", "commit", "-q", "--allow-empty", "-m", "first")
	first := git(empty, "", "rev-parse", "HEAD")
	if held := CommitsOnOrigin(context.Background(), empty, []string{first}); len(held) != 0 {
		t.Fatalf("no branch of origin: %v", held)
	}
}
