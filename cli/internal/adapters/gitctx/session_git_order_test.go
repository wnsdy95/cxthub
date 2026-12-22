package gitctx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// A commit made while Git is read is never half there: a commit a HEAD log
// names is listed, and one that is listed is known to be on its branch.
func TestReadGitRecordsKeepsACommitMadeMeanwhileWhole(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for git is a shell script")
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	repo, bin := t.TempDir(), t.TempDir()
	commit := `"$REAL_GIT" -C "$TEST_REPO" -c user.name=a -c user.email=a@example.invalid commit -q --allow-empty -m made`
	// A commit is made just before the worktrees are listed, and another just
	// before the objects are, each after a wait in which whatever does not
	// wait for that step has run.
	script := "#!/bin/sh\ncase \" $* \" in\n*' worktree list '*|*' --batch-all-objects '*) sleep 0.5; " + commit + ";;\nesac\nexec \"$REAL_GIT\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=a", "-c", "user.email=a@example.invalid", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command(real, append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	t.Setenv("REAL_GIT", real)
	t.Setenv("TEST_REPO", repo)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	records, _, err := NewSessionGitRecords().ReadGitRecords(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, commit := range records.Commits {
		listed[commit.SHA] = true
		if !commit.OnBranch {
			t.Errorf("commit %s is listed but not on its branch", commit.SHA)
		}
	}
	if len(listed) != 3 || len(records.Worktrees) != 1 || len(records.Worktrees[0].Made) != 2 {
		t.Fatalf("%d commits, worktrees %+v", len(listed), records.Worktrees)
	}
	for _, made := range records.Worktrees[0].Made {
		if !listed[made.SHA] {
			t.Errorf("a HEAD log names %s, which is not listed", made.SHA)
		}
	}
}
