package gitctx

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A commit that came onto a branch of origin a moment ago is told from one
// that was there before, by the times Git wrote beside origin's branches
// with this computer's clock.
func TestRecentlyOnOriginNamesWhatCameOntoOriginWithinTheTime(t *testing.T) {
	base := t.TempDir()
	repo, other, origin := filepath.Join(base, "repo"), filepath.Join(base, "other"), filepath.Join(base, "origin.git")
	const start = int64(1_700_000_000)
	git := func(dir string, second int64, args ...string) string {
		t.Helper()
		return gitAt(t, dir, second, "", args...)
	}
	recent := func(now int64, commits ...string) map[string]bool {
		t.Helper()
		return RecentlyOnOrigin(context.Background(), repo, commits, 2*time.Minute, time.Unix(now, 0))
	}
	git(base, start, "init", "-q", "--bare", "-b", "main", origin)
	git(base, start, "init", "-q", "-b", "main", repo)
	git(repo, start, "remote", "add", "origin", origin)
	git(repo, start, "commit", "-q", "--allow-empty", "-m", "old")
	old := git(repo, start, "rev-parse", "HEAD")
	git(repo, start+10, "push", "-q", "origin", "main")

	// An hour later, two commits are pushed.
	git(repo, start+3600, "commit", "-q", "--allow-empty", "-m", "new one")
	newOne := git(repo, start, "rev-parse", "HEAD")
	git(repo, start+3601, "commit", "-q", "--allow-empty", "-m", "new two")
	newTwo := git(repo, start, "rev-parse", "HEAD")
	git(repo, start+3610, "push", "-q", "origin", "main")
	now := start + 3660
	if got := recent(now, old, newOne, newTwo, newTwo, "abc1234"); !reflect.DeepEqual(got, map[string]bool{newOne: true, newTwo: true}) {
		t.Fatalf("a minute after the push: %v (old %s)", got, old)
	}
	// Past the time, nothing came recently.
	if got := recent(start+3610+121, newOne, newTwo); len(got) != 0 {
		t.Fatalf("after the time: %v", got)
	}

	// The same commit pushed to a new branch was on origin before: only
	// what no branch of origin held is new.
	git(repo, start+7200, "push", "-q", "origin", "main:feature/deep/name")
	if got := recent(start+7230, old, newOne, newTwo); len(got) != 0 {
		t.Fatalf("a new branch at a commit origin held: %v", got)
	}
	git(repo, start+7300, "checkout", "-q", "-b", "feature/x")
	git(repo, start+7300, "commit", "-q", "--allow-empty", "-m", "on a branch")
	onBranch := git(repo, start, "rev-parse", "HEAD")
	git(repo, start+7310, "push", "-q", "origin", "feature/x")
	if got := recent(start+7330, newTwo, onBranch); !reflect.DeepEqual(got, map[string]bool{onBranch: true}) {
		t.Fatalf("a new branch with a commit of its own: %v", got)
	}

	// What a fetch brought came onto origin here too.
	git(base, start+8000, "clone", "-q", origin, other)
	git(other, start+8010, "commit", "-q", "--allow-empty", "-m", "made elsewhere")
	elsewhere := git(other, start, "rev-parse", "HEAD")
	git(other, start+8020, "push", "-q", "origin", "main")
	git(repo, start+8100, "fetch", "-q", "origin")
	if got := recent(start+8130, elsewhere, onBranch); !reflect.DeepEqual(got, map[string]bool{elsewhere: true}) {
		t.Fatalf("after a fetch: %v", got)
	}

	// The branches cxt follows are those of the remote it was told.
	git(repo, start, "config", FollowedRemoteSetting, "upstream")
	if got := recent(start+8130, elsewhere); len(got) != 0 {
		t.Fatalf("another remote followed: %v", got)
	}
	git(repo, start, "config", "--unset", FollowedRemoteSetting)

	// Without records of origin's branches nothing is named, and nothing
	// fails; neither where there is no repository.
	git(repo, start, "reflog", "expire", "--expire=all", "--all")
	if got := recent(start+8130, elsewhere); len(got) != 0 {
		t.Fatalf("no records: %v", got)
	}
	if got := RecentlyOnOrigin(context.Background(), t.TempDir(), []string{elsewhere}, 2*time.Minute, time.Unix(start+8130, 0)); len(got) != 0 {
		t.Fatalf("no repository: %v", got)
	}
}

// The branches that moved, and what each held before, are read whatever
// order Git lists the records in.
func TestBranchesMovedSinceReadsTheRecordsInAnyOrder(t *testing.T) {
	a, b, c, d := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)
	listed := strings.Join([]string{
		a + "\trefs/remotes/origin/main@{100}",
		c + "\trefs/remotes/origin/main@{300}",
		b + "\trefs/remotes/origin/main@{200}",
		d + "\trefs/remotes/origin/new@{250}",
		a + "\trefs/remotes/origin/still@{50}",
		"not a record",
		"abc\trefs/remotes/origin/short@{260}",
		a + "\trefs/remotes/origin/no-time",
	}, "\n")
	moved, before := branchesMovedSince(listed, 220)
	if !reflect.DeepEqual(moved, []string{"refs/remotes/origin/main", "refs/remotes/origin/new"}) || !reflect.DeepEqual(before, []string{b}) {
		t.Fatalf("moved %v, before %v", moved, before)
	}
}
