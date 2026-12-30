package gitctx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// BranchSummaryGiven keeps, beside the collector's files in Git's own
// directory, one small file for each session: the branch the session was last
// told of, and under it branchSummaryGivenCommits while only the commits were
// given, and a line for each part not pushed yet it was told of. The worktrees
// of a repository share it. A cxt from before the lines under the branch reads
// all of them as another branch's name and gives its text once more.
type BranchSummaryGiven struct{}

// NewBranchSummaryGiven creates the adapter.
func NewBranchSummaryGiven() *BranchSummaryGiven { return &BranchSummaryGiven{} }

const (
	branchSummaryGivenDir = "summary-given-v1"
	// A session that was not given anything for this long is over.
	branchSummaryGivenAge = 60 * 24 * time.Hour
	branchSummaryGivenMax = 4 << 10
	// branchSummaryGivenCommits is the second line of a file whose session
	// was given the commits and not yet the sessions.
	branchSummaryGivenCommits = "commits"
	branchSummaryGivenRest    = "rest "
)

func branchSummaryGivenFile(ctx context.Context, cwd string, provider domain.ProviderKind, sessionID string) (string, error) {
	if (provider != domain.ProviderClaude && provider != domain.ProviderCodex) || !domain.ValidAnchoredSessionID(sessionID) {
		return "", domain.ErrInvalidRef
	}
	dir, err := collectorDir(ctx, cwd)
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, branchSummaryGivenDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, string(provider)+"-"+sessionID), nil
}

// GivenBranch returns what the session was last told, no branch when nothing.
func (*BranchSummaryGiven) GivenBranch(ctx context.Context, cwd string, provider domain.ProviderKind, sessionID string) (domain.BranchGiven, error) {
	file, err := branchSummaryGivenFile(ctx, cwd, provider, sessionID)
	if err != nil {
		return domain.BranchGiven{}, err
	}
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) || len(raw) > branchSummaryGivenMax {
		return domain.BranchGiven{}, nil
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	given := domain.BranchGiven{Branch: lines[0]}
	for _, line := range lines[1:] {
		if line == branchSummaryGivenCommits {
			given.CommitsOnly = true
		} else if rest, ok := strings.CutPrefix(line, branchSummaryGivenRest); ok {
			given.Rests = append(given.Rests, rest)
		}
	}
	return given, err
}

// SetGivenBranch remembers what the session was told, and forgets the sessions
// that were given nothing for a long time.
func (*BranchSummaryGiven) SetGivenBranch(ctx context.Context, cwd string, provider domain.ProviderKind, sessionID string, given domain.BranchGiven) error {
	file, err := branchSummaryGivenFile(ctx, cwd, provider, sessionID)
	if err != nil {
		return err
	}
	if given.Branch == "" || strings.ContainsAny(given.Branch+strings.Join(given.Rests, ""), "\n\x00") {
		return domain.ErrInvalidRef
	}
	text := given.Branch + "\n"
	if given.CommitsOnly {
		text += branchSummaryGivenCommits + "\n"
	}
	for _, rest := range given.Rests {
		text += branchSummaryGivenRest + rest + "\n"
	}
	if len(text) > branchSummaryGivenMax {
		return domain.ErrInvalidRef
	}
	if err := platform.ReplacePrivateFile(file, ".pending-*", []byte(text)); err != nil {
		return err
	}
	if entries, listErr := os.ReadDir(filepath.Dir(file)); listErr == nil {
		for _, entry := range entries {
			if info, infoErr := entry.Info(); infoErr == nil && !info.IsDir() && time.Since(info.ModTime()) > branchSummaryGivenAge {
				_ = os.Remove(filepath.Join(filepath.Dir(file), entry.Name()))
			}
		}
	}
	return nil
}
