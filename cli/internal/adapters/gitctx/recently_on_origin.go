package gitctx

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RecentlyOnOrigin names those of the given commits that came onto a branch
// of origin in this clone less than within before now: a push or a fetch
// moved a branch of origin since then, and before it no branch of origin held
// the commit. The commits are ones a branch of origin holds now
// (CommitsOnOrigin); a commit Git does not have makes it name none.
//
// It reads the record Git keeps beside each branch of origin and asks no
// remote. Only the clock of this computer is read, against the times Git
// wrote with that same clock: the server's clock is never compared with it,
// so a clock that is wrong here does not change the answer. A clone that
// keeps no records of origin's branches, or whose records cannot be read,
// names none.
//
// It runs Git at most twice whatever the number of commits, and once when
// no branch of origin moved in that time.
func RecentlyOnOrigin(ctx context.Context, cwd string, commits []string, within time.Duration, now time.Time) map[string]bool {
	recent := map[string]bool{}
	asked := map[string]bool{}
	var ordered []string
	for _, sha := range commits {
		if fullCommitNumber(sha) && !asked[sha] {
			asked[sha] = true
			ordered = append(ordered, sha)
		}
	}
	if len(ordered) == 0 || within <= 0 || ctx.Err() != nil {
		return recent
	}
	_, branches := followedBranches(ctx, cwd)
	out, err := gitRead(ctx, cwd, nil, "log", "--walk-reflogs", "--date=unix", "--format=%H%x09%gD", "--glob="+branches+"*")
	if err != nil {
		return recent
	}
	moved, before := branchesMovedSince(string(out), now.Add(-within).Unix())
	if len(moved) == 0 || ctx.Err() != nil {
		return recent
	}
	// What is reachable from the given commits and from no branch of origin
	// as it was then: the branches that did not move, as they are, and the
	// ones that moved, as they were. --not before --stdin leaves the commits
	// read from stdin included; the old tips are given on the command line,
	// since a Git older than 2.42 reads no --not on stdin.
	args := []string{"rev-list", "--not"}
	for _, ref := range moved {
		// A ref name holds none of the characters of a pattern, so each one
		// leaves out exactly that branch.
		args = append(args, "--exclude="+ref)
	}
	args = append(args, "--glob="+branches+"*")
	args = append(args, before...)
	args = append(args, "--stdin")
	out, err = gitRead(ctx, cwd, []byte(strings.Join(ordered, "\n")+"\n"), args...)
	if err != nil {
		return recent
	}
	for _, line := range strings.Split(string(out), "\n") {
		if sha := strings.TrimSpace(line); asked[sha] {
			recent[sha] = true
		}
	}
	return recent
}

// branchesMovedSince reads what Git listed of the records of origin's
// branches, one a line: commit, then the branch with the time of the record
// (name@{seconds}). It returns the branches with a record after since, and
// for each of them the commit it held at since, when it had one then: the
// commit of its newest record not after since. The order of what Git lists is
// not relied on.
func branchesMovedSince(listed string, since int64) ([]string, []string) {
	type record struct {
		at  int64
		sha string
	}
	records := map[string][]record{}
	for _, line := range strings.Split(listed, "\n") {
		sha, named, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || !fullCommitNumber(sha) {
			continue
		}
		at := strings.LastIndex(named, "@{")
		if at <= 0 || !strings.HasSuffix(named, "}") {
			continue
		}
		seconds, err := strconv.ParseInt(named[at+2:len(named)-1], 10, 64)
		if err != nil || seconds <= 0 {
			continue
		}
		records[named[:at]] = append(records[named[:at]], record{at: seconds, sha: sha})
	}
	var moved, before []string
	for ref, list := range records {
		sort.SliceStable(list, func(left, right int) bool { return list[left].at > list[right].at })
		if list[0].at <= since {
			continue
		}
		moved = append(moved, ref)
		for _, entry := range list {
			if entry.at <= since {
				before = append(before, entry.sha)
				break
			}
		}
	}
	sort.Strings(moved)
	sort.Strings(before)
	return moved, before
}
