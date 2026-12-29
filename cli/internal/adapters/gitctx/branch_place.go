package gitctx

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// BranchPlace reads from Git the branch a folder is on, that branch's newest
// commits, and whether a commit is in its history. It writes nothing.
type BranchPlace struct {
	// logWait bounds one read of the commits' messages and files.
	logWait time.Duration
}

// NewBranchPlace creates the adapter.
func NewBranchPlace() *BranchPlace { return &BranchPlace{logWait: time.Second} }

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

// BranchCommits returns the newest commits of cwd's HEAD along its first
// parents, the newest first and at most limit, with their messages and the
// files each changed against its first parent. A folder that lacks what the
// files are read from (a partial clone; nothing is fetched), or a Git too slow
// to tell them, gives the messages alone. So does a commit without a parent
// here, the first one or the last of a shallow clone, for which Git would list
// every file. A branch without a commit is an error.
func (p *BranchPlace) BranchCommits(ctx context.Context, cwd string, limit int) ([]domain.BranchCommit, error) {
	commits, err := p.commitLog(ctx, cwd, limit, "-m", "--name-only", "--find-renames=100%")
	if err != nil && ctx.Err() == nil {
		commits, err = p.commitLog(ctx, cwd, limit, "--no-patch")
	}
	return commits, err
}

func (p *BranchPlace) commitLog(ctx context.Context, cwd string, limit int, show ...string) ([]domain.BranchCommit, error) {
	ctx, cancel := context.WithTimeout(ctx, p.logWait)
	defer cancel()
	// log.diffMerges says what -m lists for a merge; an older Git knows only
	// the parents one by one, of which --first-parent leaves the first.
	args := append([]string{"-C", cwd, "-c", "log.diffMerges=first-parent", "log", "--max-count=" + strconv.Itoa(limit), "--first-parent", "--no-show-signature", "--encoding=UTF-8",
		"--date=short", "-z", "--format=%x00%x00%H%x00%P%x00%cd%x00%s%x00%b%x00"}, show...)
	cmd := exec.CommandContext(ctx, "git", append(args, "HEAD", "--")...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	// Every field ends with a zero byte, and empty ones part the commits from
	// each other and from their files, the first of which follows a line end.
	fields := strings.Split(string(out), "\x00")
	var commits []domain.BranchCommit
	parents := ""
	for at := 0; at < len(fields); at++ {
		file, files := strings.CutPrefix(fields[at], "\n")
		switch {
		case file == "":
		case files && len(commits) > 0:
			names := []string{file}
			for at++; at < len(fields) && fields[at] != ""; at++ {
				names = append(names, fields[at])
			}
			if parents != "" {
				commits[len(commits)-1].Files = names
			}
		case fullCommitNumber(fields[at]) && at+4 < len(fields):
			parents = fields[at+1]
			commits = append(commits, domain.BranchCommit{SHA: fields[at], Date: fields[at+2], Subject: fields[at+3], Body: fields[at+4]})
			at += 4
		default:
			return nil, errors.New("git log answered in another form")
		}
	}
	return commits, nil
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
