package gitctx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The branch and its newest commits are read from Git as it is.
func TestBranchPlaceReadsTheBranchAndItsNewestCommits(t *testing.T) {
	repo := branchIDTestRepo(t)
	ctx := context.Background()
	place := NewBranchPlace()
	first := branchIDTestGit(t, repo, "rev-parse", "HEAD")

	branch, newest, err := place.BranchPlace(ctx, repo, 50)
	if err != nil || branch != "main" || !reflect.DeepEqual(newest, []string{first}) {
		t.Fatalf("one commit: %q %v %v", branch, newest, err)
	}
	// Two more commits on a branch whose name has a slash. Whether a remote
	// branch holds a commit makes no difference to what is listed.
	branchIDTestGit(t, repo, "update-ref", "refs/remotes/origin/main", first)
	branchIDTestGit(t, repo, "checkout", "-q", "-b", "topic/parser")
	branchIDTestGit(t, repo, "commit", "--allow-empty", "-m", "second")
	second := branchIDTestGit(t, repo, "rev-parse", "HEAD")
	branchIDTestGit(t, repo, "commit", "--allow-empty", "-m", "third")
	third := branchIDTestGit(t, repo, "rev-parse", "HEAD")
	branch, newest, err = place.BranchPlace(ctx, repo, 50)
	if err != nil || branch != "topic/parser" || !reflect.DeepEqual(newest, []string{third, second, first}) {
		t.Fatalf("three commits: %q %v %v", branch, newest, err)
	}
	if _, newest, err = place.BranchPlace(ctx, repo, 2); err != nil || !reflect.DeepEqual(newest, []string{third, second}) {
		t.Fatalf("the newest two: %v %v", newest, err)
	}
	if branch, newest, err = place.BranchPlace(ctx, repo, 0); err != nil || branch != "topic/parser" || newest != nil {
		t.Fatalf("the branch alone: %q %v %v", branch, newest, err)
	}

	// A linked worktree stands on its own branch.
	linked := filepath.Join(filepath.Dir(repo), "linked")
	branchIDTestGit(t, repo, "worktree", "add", "-q", "-b", "linked", linked, first)
	if branch, newest, err = place.BranchPlace(ctx, linked, 50); err != nil || branch != "linked" || !reflect.DeepEqual(newest, []string{first}) {
		t.Fatalf("a linked worktree: %q %v %v", branch, newest, err)
	}
	// On no branch, and outside a repository, there is no branch to read.
	branchIDTestGit(t, repo, "checkout", "-q", "--detach")
	if branch, newest, err = place.BranchPlace(ctx, repo, 50); err != nil || branch != "" || newest != nil {
		t.Fatalf("on no branch: %q %v %v", branch, newest, err)
	}
	if branch, newest, err = place.BranchPlace(ctx, t.TempDir(), 50); err != nil || branch != "" || newest != nil {
		t.Fatalf("outside a repository: %q %v %v", branch, newest, err)
	}
	// A branch without a commit has a name and nothing to list.
	empty := filepath.Join(filepath.Dir(repo), "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	branchIDTestGit(t, empty, "init", "-q", "-b", "start")
	if branch, newest, err = place.BranchPlace(ctx, empty, 50); err != nil || branch != "start" || len(newest) != 0 {
		t.Fatalf("a branch without a commit: %q %v %v", branch, newest, err)
	}
}

// A commit is in a folder's history when HEAD is it or descends from it. A
// commit elsewhere, one the folder does not have, and one past the depth of a
// shallow clone are not, and none of them is an error.
func TestInHistoryAsksGitWhetherHEADDescendsFromACommit(t *testing.T) {
	repo := branchIDTestRepo(t)
	ctx := context.Background()
	place := NewBranchPlace()
	first := branchIDTestGit(t, repo, "rev-parse", "HEAD")
	branchIDTestGit(t, repo, "checkout", "-q", "-b", "other")
	branchIDTestGit(t, repo, "commit", "--allow-empty", "-m", "elsewhere")
	elsewhere := branchIDTestGit(t, repo, "rev-parse", "HEAD")
	branchIDTestGit(t, repo, "checkout", "-q", "main")
	branchIDTestGit(t, repo, "commit", "--allow-empty", "-m", "second")
	second := branchIDTestGit(t, repo, "rev-parse", "HEAD")

	for name, c := range map[string]struct {
		sha  string
		want bool
	}{
		"HEAD itself":                  {second, true},
		"an ancestor":                  {first, true},
		"a commit on another branch":   {elsewhere, false},
		"a commit the folder lacks":    {strings.Repeat("d", 40), false},
		"a commit number in part":      {first[:12], false},
		"a commit number in uppercase": {strings.ToUpper(first), false},
	} {
		if got, err := place.InHistory(ctx, repo, c.sha); err != nil || got != c.want {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	// A folder that is not a repository has no history.
	if got, err := place.InHistory(ctx, t.TempDir(), first); err != nil || got {
		t.Fatalf("outside a repository: %v %v", got, err)
	}
	// A shallow clone lacks what is past its depth, which Git answers with 128.
	shallow := filepath.Join(filepath.Dir(repo), "shallow")
	branchIDTestGit(t, filepath.Dir(repo), "clone", "-q", "--depth", "1", "--branch", "main", "file://"+repo, shallow)
	if got, err := place.InHistory(ctx, shallow, second); err != nil || !got {
		t.Fatalf("the shallow clone's own commit: %v %v", got, err)
	}
	if got, err := place.InHistory(ctx, shallow, first); err != nil || got {
		t.Fatalf("past the depth of a shallow clone: %v %v", got, err)
	}
	// A Git that was stopped did not answer.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := place.InHistory(cancelled, repo, first); err == nil {
		t.Fatal("a cancelled read answered")
	}
}

// commitAs makes a commit of everything in the folder.
func commitAs(t *testing.T, repo string, message ...string) string {
	t.Helper()
	branchIDTestGit(t, repo, "add", "-A")
	args := []string{"commit", "-q", "--allow-empty"}
	for _, part := range message {
		args = append(args, "-m", part)
	}
	branchIDTestGit(t, repo, args...)
	return branchIDTestGit(t, repo, "rev-parse", "HEAD")
}

func writeIn(t *testing.T, folder string, files ...string) {
	t.Helper()
	for _, file := range files {
		file = filepath.Join(folder, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(file+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The newest commits come with their messages and files: a merge as one
// commit against the branch it was made on, and a file name as Git holds it.
func TestBranchPlaceReadsWhatTheNewestCommitsDid(t *testing.T) {
	repo := branchIDTestRepo(t)
	ctx := context.Background()
	place := NewBranchPlace()
	place.logWait = time.Minute
	first := branchIDTestGit(t, repo, "rev-parse", "HEAD")
	writeIn(t, repo, "parser.go", "docs/\uac00 name.md")
	second := commitAs(t, repo, "feat: read TOML", "The parser reads it.\n\n"+first, "Signed-off-by: Mina <mina@example.com>")
	branchIDTestGit(t, repo, "checkout", "-q", "-b", "topic")
	writeIn(t, repo, "topic/one.go")
	commitAs(t, repo, "wip")
	writeIn(t, repo, "topic/two.go")
	commitAs(t, repo, "wip 2")
	branchIDTestGit(t, repo, "checkout", "-q", "main")
	empty := commitAs(t, repo, "chore: nothing changed")
	branchIDTestGit(t, repo, "merge", "-q", "--no-ff", "-m", "Merge topic", "topic")
	merge := branchIDTestGit(t, repo, "rev-parse", "HEAD")
	day := branchIDTestGit(t, repo, "log", "-1", "--date=short", "--format=%cd")

	got, err := place.BranchCommits(ctx, repo, 8)
	if err != nil {
		t.Fatal(err)
	}
	for index := range got {
		got[index].Date, got[index].Body = strings.Replace(got[index].Date, day, "today", 1), strings.TrimSpace(got[index].Body)
	}
	want := []domain.BranchCommit{
		{SHA: merge, Date: "today", Subject: "Merge topic", Files: []string{"topic/one.go", "topic/two.go"}},
		{SHA: empty, Date: "today", Subject: "chore: nothing changed"},
		{SHA: second, Date: "today", Subject: "feat: read TOML", Body: "The parser reads it.\n\n" + first + "\n\nSigned-off-by: Mina <mina@example.com>", Files: []string{"docs/\uac00 name.md", "parser.go"}},
	}
	if len(got) != 4 || !reflect.DeepEqual(got[:3], want) || got[3].SHA != first || got[3].Files != nil {
		t.Fatalf("the commits:\n%+v\nwant:\n%+v", got, want)
	}
	// Whatever the person's own Git lists for a merge.
	for _, format := range []string{"combined", "off"} {
		branchIDTestGit(t, repo, "config", "log.diffMerges", format)
		if again, err := place.BranchCommits(ctx, repo, 1); err != nil || len(again) != 1 || !reflect.DeepEqual(again[0].Files, want[0].Files) {
			t.Fatalf("with log.diffMerges %s: %+v %v", format, again, err)
		}
	}
	if got, err := place.BranchCommits(ctx, repo, 2); err != nil || len(got) != 2 || got[1].SHA != empty {
		t.Fatalf("the newest two: %+v %v", got, err)
	}
	// A shallow clone ends at a commit whose parent it lacks: Git would list
	// all its files.
	shallow := filepath.Join(filepath.Dir(repo), "shallow")
	branchIDTestGit(t, filepath.Dir(repo), "clone", "-q", "--depth", "1", "file://"+repo, shallow)
	if got, err := place.BranchCommits(ctx, shallow, 8); err != nil || len(got) != 1 || got[0].Subject != "Merge topic" || got[0].Files != nil {
		t.Fatalf("a shallow clone: %+v %v", got, err)
	}
	// A branch without a commit, and a folder without a repository.
	branchIDTestGit(t, repo, "checkout", "-q", "--orphan", "fresh")
	for _, folder := range []string{repo, t.TempDir()} {
		if got, err := place.BranchCommits(ctx, folder, 8); err == nil {
			t.Fatalf("%s has commits: %+v", folder, got)
		}
	}
}

// A clone without the folders' contents tells the messages, and fetches
// nothing for the files.
func TestBranchPlaceFetchesNothingForTheFiles(t *testing.T) {
	repo := branchIDTestRepo(t)
	writeIn(t, repo, "parser.go")
	commitAs(t, repo, "feat: read TOML", "The parser reads it.")
	branchIDTestGit(t, repo, "config", "uploadpack.allowFilter", "true")
	partial := filepath.Join(filepath.Dir(repo), "partial")
	branchIDTestGit(t, filepath.Dir(repo), "clone", "-q", "--no-checkout", "--filter=tree:0", "file://"+repo, partial)
	before := branchIDTestGit(t, partial, "count-objects", "-v")
	place := NewBranchPlace()
	place.logWait = time.Minute
	got, err := place.BranchCommits(context.Background(), partial, 8)
	if err != nil || len(got) != 2 || got[0].Subject != "feat: read TOML" || strings.TrimSpace(got[0].Body) != "The parser reads it." || got[0].Files != nil {
		t.Fatalf("a partial clone: %+v %v", got, err)
	}
	if after := branchIDTestGit(t, partial, "count-objects", "-v"); after != before {
		t.Fatalf("objects were fetched:\n%s\nbefore:\n%s", after, before)
	}
}

// Only the commits may have been given: that is remembered under the branch.
// A file of an earlier cxt, the branch alone, reads as all given.
func TestBranchSummaryGivenRemembersThatOnlyTheCommitsWereGiven(t *testing.T) {
	repo := branchIDTestRepo(t)
	ctx := context.Background()
	given := NewBranchSummaryGiven()
	for _, only := range []bool{true, false} {
		if err := given.SetGivenBranch(ctx, repo, domain.ProviderClaude, "session-1", domain.BranchGiven{Branch: "topic", CommitsOnly: only}); err != nil {
			t.Fatal(err)
		}
		if told, err := given.GivenBranch(ctx, repo, domain.ProviderClaude, "session-1"); err != nil || told.Branch != "topic" || told.CommitsOnly != only {
			t.Fatalf("only the commits %v: %+v %v", only, told, err)
		}
	}
	file, err := branchSummaryGivenFile(ctx, repo, domain.ProviderClaude, "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != "topic\n" {
		t.Fatalf("all given is written as %q (%v)", raw, err)
	}
	// The parts not pushed yet it was told of stand under both.
	for _, only := range []bool{true, false} {
		want := domain.BranchGiven{Branch: "topic", CommitsOnly: only, Rests: []string{"codex/s-1 2031-01-02T03:04:05Z", "claude/s-2 2031-01-02T03:04:06Z"}}
		if err := given.SetGivenBranch(ctx, repo, domain.ProviderClaude, "session-1", want); err != nil {
			t.Fatal(err)
		}
		if told, err := given.GivenBranch(ctx, repo, domain.ProviderClaude, "session-1"); err != nil || !reflect.DeepEqual(told, want) {
			t.Fatalf("with parts not pushed yet: %+v %v", told, err)
		}
	}
	if err := given.SetGivenBranch(ctx, repo, domain.ProviderClaude, "session-1", domain.BranchGiven{Branch: "topic", Rests: []string{"two\nlines"}}); err == nil {
		t.Fatal("a part of two lines was accepted")
	}
}

// What a session was given is remembered beside Git's files, a file a session.
func TestBranchSummaryGivenRemembersABranchForEachSession(t *testing.T) {
	repo := branchIDTestRepo(t)
	ctx := context.Background()
	given := NewBranchSummaryGiven()
	if told, err := given.GivenBranch(ctx, repo, domain.ProviderClaude, "session-1"); err != nil || told.Branch != "" {
		t.Fatalf("nothing given yet: %q %v", told.Branch, err)
	}
	if err := given.SetGivenBranch(ctx, repo, domain.ProviderClaude, "session-1", domain.BranchGiven{Branch: "topic/parser"}); err != nil {
		t.Fatal(err)
	}
	if err := given.SetGivenBranch(ctx, repo, domain.ProviderCodex, "session-1", domain.BranchGiven{Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	if told, err := given.GivenBranch(ctx, repo, domain.ProviderClaude, "session-1"); err != nil || told.Branch != "topic/parser" {
		t.Fatalf("what was given: %q %v", told.Branch, err)
	}
	if told, err := given.GivenBranch(ctx, repo, domain.ProviderCodex, "session-1"); err != nil || told.Branch != "main" {
		t.Fatalf("the same ID of the other tool: %q %v", told.Branch, err)
	}
	if told, err := given.GivenBranch(ctx, repo, domain.ProviderClaude, "session-2"); err != nil || told.Branch != "" {
		t.Fatalf("another session: %q %v", told.Branch, err)
	}
	if err := given.SetGivenBranch(ctx, repo, domain.ProviderClaude, "session-1", domain.BranchGiven{Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	// Every worktree shares it, and none shows it.
	linked := filepath.Join(filepath.Dir(repo), "linked")
	branchIDTestGit(t, repo, "worktree", "add", "-q", "-b", "linked", linked)
	if told, err := given.GivenBranch(ctx, linked, domain.ProviderClaude, "session-1"); err != nil || told.Branch != "main" {
		t.Fatalf("from a linked worktree: %q %v", told.Branch, err)
	}
	if status := branchIDTestGit(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("the memory shows in the working tree: %s", status)
	}
	dir := filepath.Join(repo, ".git", "cxt", branchSummaryGivenDir)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("files: %v %v", entries, err)
	}

	// A session that was given nothing for a long time is forgotten the next
	// time anything is remembered.
	old := time.Now().Add(-branchSummaryGivenAge - time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "codex-session-1"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := given.SetGivenBranch(ctx, repo, domain.ProviderClaude, "session-3", domain.BranchGiven{Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	if told, err := given.GivenBranch(ctx, repo, domain.ProviderCodex, "session-1"); err != nil || told.Branch != "" {
		t.Fatalf("a session of long ago: %q %v", told.Branch, err)
	}
	if told, err := given.GivenBranch(ctx, repo, domain.ProviderClaude, "session-1"); err != nil || told.Branch != "main" {
		t.Fatalf("a recent session: %q %v", told.Branch, err)
	}

	// Only a session ID that can name a file, and a branch name of one line.
	for _, id := range []string{"", "..", "a/b", strings.Repeat("s", 129)} {
		if err := given.SetGivenBranch(ctx, repo, domain.ProviderClaude, id, domain.BranchGiven{Branch: "main"}); err == nil {
			t.Fatalf("session ID %q was accepted", id)
		}
		if _, err := given.GivenBranch(ctx, repo, domain.ProviderClaude, id); err == nil {
			t.Fatalf("session ID %q was read", id)
		}
	}
	for _, branch := range []string{"", "two\nlines"} {
		if err := given.SetGivenBranch(ctx, repo, domain.ProviderClaude, "session-1", domain.BranchGiven{Branch: branch}); err == nil {
			t.Fatalf("branch %q was accepted", branch)
		}
	}
	if err := given.SetGivenBranch(ctx, repo, domain.ProviderKind("other"), "session-1", domain.BranchGiven{Branch: "main"}); err == nil {
		t.Fatal("an unknown tool was accepted")
	}
	if _, err := given.GivenBranch(ctx, t.TempDir(), domain.ProviderClaude, "session-1"); err == nil {
		t.Fatal("a folder that is not a repository must fail")
	}
}

// A partial clone lacks objects it may fetch from its remote on demand. Asking
// whether the folder has a commit fetches nothing: the hook stays off the
// network and writes nothing into the repository, and a commit only the
// remote holds is not in the folder's history.
func TestInHistoryFetchesNothingIntoAPartialClone(t *testing.T) {
	repo := branchIDTestRepo(t)
	branchIDTestGit(t, repo, "config", "uploadpack.allowFilter", "true")
	branchIDTestGit(t, repo, "config", "uploadpack.allowAnySHA1InWant", "true")
	partial := filepath.Join(filepath.Dir(repo), "partial")
	branchIDTestGit(t, filepath.Dir(repo), "clone", "-q", "--filter=blob:none", "--no-local", "file://"+repo, partial)
	if promisor, err := exec.Command("git", "-C", partial, "config", "--get", "remote.origin.promisor").Output(); err != nil || strings.TrimSpace(string(promisor)) != "true" {
		t.Skip("this Git made no partial clone")
	}
	held := branchIDTestGit(t, partial, "rev-parse", "HEAD")
	branchIDTestGit(t, repo, "commit", "--allow-empty", "-m", "only on the remote")
	remoteOnly := branchIDTestGit(t, repo, "rev-parse", "HEAD")
	branchIDTestGit(t, repo, "commit", "--allow-empty", "-m", "the probe")
	probe := branchIDTestGit(t, repo, "rev-parse", "HEAD")
	// A Git that cannot be told not to fetch brings the probe in.
	lacks := func(sha string) bool {
		cmd := exec.Command("git", "-C", partial, "cat-file", "-e", sha)
		cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
		return cmd.Run() != nil
	}
	if !lacks(probe) {
		t.Skip("this Git fetches what a partial clone lacks whatever it is told")
	}

	place := NewBranchPlace()
	if got, err := place.InHistory(context.Background(), partial, remoteOnly); err != nil || got {
		t.Fatalf("a commit only the remote holds: %v %v", got, err)
	}
	if !lacks(remoteOnly) {
		t.Fatal("asking about a commit fetched it into the partial clone")
	}
	if got, err := place.InHistory(context.Background(), partial, held); err != nil || !got {
		t.Fatalf("the partial clone's own commit: %v %v", got, err)
	}
}
