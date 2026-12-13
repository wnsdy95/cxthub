package gitctx

import (
	"context"
	"strings"
)

// CommitsOnOrigin says which of the given commits a remote-tracking branch of
// origin holds in this clone. It reads Git's own records and asks no remote:
// it is what this computer knows was pushed or fetched. A commit that is not
// a full commit number, or that Git does not have, is not among the answer.
//
// It runs Git a fixed number of times whatever the number of commits: one
// command learns which of them Git has, and one lists those that no
// remote-tracking branch of origin holds. Asking Git once per commit made
// `cxt doctor` take more than a minute for a repository with many sessions,
// most of all on Windows, where starting a process is slow.
func CommitsOnOrigin(ctx context.Context, cwd string, commits []string) map[string]bool {
	held := map[string]bool{}
	var asked []string
	seen := map[string]bool{}
	for _, sha := range commits {
		if fullCommitNumber(sha) && !seen[sha] {
			seen[sha] = true
			asked = append(asked, sha)
		}
	}
	if len(asked) == 0 || ctx.Err() != nil {
		return held
	}
	branches, _ := followedBranches(ctx, cwd)
	if out, err := gitRead(ctx, cwd, nil, "for-each-ref", "--count=1", "--format=%(refname)", branches); err != nil || strings.TrimSpace(string(out)) == "" {
		// No remote-tracking branch of origin: nothing is known to be pushed.
		return held
	}
	// Only commits Git has can be walked: rev-list refuses an unknown one.
	out, err := gitRead(ctx, cwd, []byte(strings.Join(asked, "\n")+"\n"), "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return held
	}
	var known []string
	for _, line := range strings.Split(string(out), "\n") {
		if sha, kind, ok := strings.Cut(strings.TrimSpace(line), " "); ok && kind == "commit" && seen[sha] {
			known = append(known, sha)
		}
	}
	if len(known) == 0 || ctx.Err() != nil {
		return held
	}
	// The commits reachable from the known ones that no branch of origin
	// holds; every known commit not among them is held. --not before --stdin
	// excludes the branches and leaves the commits read from stdin included.
	out, err = gitRead(ctx, cwd, []byte(strings.Join(known, "\n")+"\n"), "rev-list", "--not", "--glob="+branches, "--stdin")
	if err != nil {
		return held
	}
	unpushed := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if sha := strings.TrimSpace(line); sha != "" {
			unpushed[sha] = true
		}
	}
	for _, sha := range known {
		if !unpushed[sha] {
			held[sha] = true
		}
	}
	return held
}
