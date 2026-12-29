package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// SessionSummarizer writes down what a session did in the segments that end
// at its commits, by the rules a capture's memory is made by.
type SessionSummarizer interface {
	// Summarize returns one digest for each segment. conversation holds the
	// session's content events from the start, already masked; segments[i]
	// places segment i among them. A digest is written from its segment's
	// own events (domain.SegmentConversation), and is empty when nothing was
	// said in them. folder is where the session started; the tool's own
	// memory is read for it once, as it is now, and left out when it cannot
	// be read.
	Summarize(ctx context.Context, folder string, provider domain.ProviderKind, sessionID string, conversation domain.CIRDocument, segments []domain.EventSpan) ([]domain.MemoryDigest, error)
}

// AnchoredSummaryRemote stores the summary of a session at a commit a
// segment of its report ends at. The server takes the uploader from the
// signed-in account; the report must be stored first.
type AnchoredSummaryRemote interface {
	PutAnchoredSummary(ctx context.Context, repoID string, provider domain.ProviderKind, sessionID, commit string, body domain.AnchoredSummaryBody) error
}

// AnchoredMemoryRemote reads from the server the summaries along a branch,
// the summary of the newest commit first. local names the newest commits of
// the branch as this folder has it, the newest first; the server looks at
// them before what it read of the branch itself.
type AnchoredMemoryRemote interface {
	ReadAnchoredMemory(ctx context.Context, repoID, branch string, local []string, limit int) (domain.AnchoredMemory, error)
}

// BranchSummaryPlace reads from Git where a folder stands.
type BranchSummaryPlace interface {
	// BranchPlace returns the branch the folder is on, empty when it is on
	// none, and the newest commits of that branch, the newest first and at
	// most limit.
	BranchPlace(ctx context.Context, cwd string, limit int) (branch string, newest []string, err error)
	// BranchCommits returns the newest commits of the folder's HEAD, at most
	// limit and each merge as one, with their messages and, when Git can name
	// them from what the folder holds, their files.
	BranchCommits(ctx context.Context, cwd string, limit int) ([]domain.BranchCommit, error)
	// InHistory reports whether the commit sha is in the history of the
	// folder's HEAD. A commit the folder does not have is not; only a Git
	// that cannot answer is an error.
	InHistory(ctx context.Context, cwd, sha string) (bool, error)
}

// BranchSummaryGiven remembers for which branch a session was last told what
// its commits and their sessions did. commitsOnly says that the server did
// not answer then, so that the sessions are still to be given. It is a
// memory of what was given: losing it tells a session of its branch once
// more.
type BranchSummaryGiven interface {
	GivenBranch(ctx context.Context, cwd string, provider domain.ProviderKind, sessionID string) (branch string, commitsOnly bool, err error)
	SetGivenBranch(ctx context.Context, cwd string, provider domain.ProviderKind, sessionID, branch string, commitsOnly bool) error
}
