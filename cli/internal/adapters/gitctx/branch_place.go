package gitctx

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// BranchPlace reads from Git the branch a folder is on, that branch's newest
// commits, and whether a commit is in its history. It writes nothing.
type BranchPlace struct{}

// NewBranchPlace creates the adapter.
func NewBranchPlace() *BranchPlace { return &BranchPlace{} }

// BranchPlace returns the branch cwd is on and the newest commits of that
// branch, the newest first and at most limit. A folder that is on no branch,
// or in no repository, has neither.
func (*BranchPlace) BranchPlace(ctx context.Context, cwd string, limit int) (string, []string, error) {
	out, err := gitRead(ctx, cwd, nil, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return "", nil, ctx.Err()
	}
	branch := strings.TrimSpace(string(out))
	if branch == "" || limit < 1 {
		return branch, nil, nil
	}
	// A branch without a commit has nothing to list.
	listed, err := gitRead(ctx, cwd, nil, "rev-list", "--max-count="+strconv.Itoa(limit), "HEAD")
	if err != nil {
		return branch, nil, ctx.Err()
	}
	var newest []string
	for _, line := range strings.Split(string(listed), "\n") {
		if sha := strings.TrimSpace(line); fullCommitNumber(sha) {
			newest = append(newest, sha)
		}
	}
	return branch, newest, nil
}

// InHistory reports whether sha is HEAD or an ancestor of it. A commit that
// is not, one the folder does not have (Git answers 128, as it does past the
// depth of a shallow clone), and a sha that is no full commit number, are
// not in history. Any other failure of Git is returned.
//
// Git answers from the objects the folder has. A partial clone would
// otherwise fetch a commit it lacks from the remote it was cloned from: over
// the network within the hook's time, and into the repository, which this
// adapter does not write.
func (*BranchPlace) InHistory(ctx context.Context, cwd, sha string) (bool, error) {
	if !fullCommitNumber(sha) {
		return false, nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", cwd, "merge-base", "--is-ancestor", sha, "HEAD")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
	err := cmd.Run()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && (exit.ExitCode() == 1 || exit.ExitCode() == 128) {
		return false, nil
	}
	return false, err
}

// fullCommitNumber reports whether sha is a whole SHA-1 or SHA-256 commit
// number in lower case.
func fullCommitNumber(sha string) bool {
	if len(sha) != 40 && len(sha) != 64 {
		return false
	}
	for _, digit := range sha {
		if (digit < '0' || digit > '9') && (digit < 'a' || digit > 'f') {
			return false
		}
	}
	return true
}
