package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// AnchoredSessionRemote stores one session's report on the server. The report
// replaces the session's earlier report as a whole; the server answers
// whether anything changed.
type AnchoredSessionRemote interface {
	PutAnchoredSession(ctx context.Context, repoID string, upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error)
}

// AnchoredStoredRemote reads the report the server holds of one of the
// caller's sessions, so that a run can see what replacing it would drop.
type AnchoredStoredRemote interface {
	// GetStoredAnchoredSession reads one of the caller's own reports as the
	// server holds it, with the server's hash of it. A session the server
	// holds no report of is a 404.
	GetStoredAnchoredSession(ctx context.Context, repoID string, provider domain.ProviderKind, sessionID string) (domain.AnchoredSessionStored, error)
	// ListAnchoredSessions lists the sessions the caller may read, each with
	// the server's hash of its report; the caller's own are those that are
	// not shared.
	ListAnchoredSessions(ctx context.Context, repoID string) ([]domain.AnchoredSessionListed, error)
}

// AnchoredUsageRemote stores the token usage of one session on the server,
// pinned to the report the server holds, and reads what a usage-only run
// pins the usage to.
type AnchoredUsageRemote interface {
	// PutAnchoredSessionUsage replaces the session's usage as a whole. The
	// server takes it only while it holds the report usage.BodyHash names.
	PutAnchoredSessionUsage(ctx context.Context, repoID string, provider domain.ProviderKind, sessionID string, usage domain.AnchoredSessionUsage) (domain.AnchoredUsageReceipt, error)
	// ListAnchoredSessions lists the sessions the caller may read; the
	// caller's own are those that are not shared.
	ListAnchoredSessions(ctx context.Context, repoID string) ([]domain.AnchoredSessionListed, error)
	// GetStoredAnchoredSession reads one of the caller's own reports as the
	// server holds it, with the server's hash of it.
	GetStoredAnchoredSession(ctx context.Context, repoID string, provider domain.ProviderKind, sessionID string) (domain.AnchoredSessionStored, error)
}

// AnchoredRemovalRemote reads and changes which of the caller's sessions are
// removed on the server.
type AnchoredRemovalRemote interface {
	// ListRemovedAnchoredSessions lists the caller's own removed sessions.
	// A server that has no such list answers none.
	ListRemovedAnchoredSessions(ctx context.Context, repoID string) ([]domain.AnchoredSessionRemoval, error)
	// RemoveAnchoredSession removes a session and the sessions it spawned
	// and answers what was removed, the session asked for first.
	RemoveAnchoredSession(ctx context.Context, repoID string, provider domain.ProviderKind, sessionID string) ([]domain.AnchoredSessionRemoval, error)
	// AllowAnchoredSession takes back the removal of one session.
	AllowAnchoredSession(ctx context.Context, repoID string, provider domain.ProviderKind, sessionID string) error
}

// SegmentCareRemote is what the commands that find and put right what is
// wrong ask of the server, beyond removals.
type SegmentCareRemote interface {
	AnchoredRemovalRemote
	// ListAnchoredSessions lists the sessions the caller may read; the
	// caller's own are those that are not shared.
	ListAnchoredSessions(ctx context.Context, repoID string) ([]domain.AnchoredSessionListed, error)
	// ListAnchoredCommitSummaries lists the summaries at one commit that the
	// caller may read.
	ListAnchoredCommitSummaries(ctx context.Context, repoID, commit string) ([]domain.AnchoredSummary, error)
	// ReadRemoteGitSyncedAt says when the server last finished reading the
	// repository from GitHub; empty when it never did.
	ReadRemoteGitSyncedAt(ctx context.Context, repoID string) (string, error)
	// ReadGitHubConnection says whether the server reads the repository on
	// GitHub through the GitHub App; a server that does not say answers with
	// an empty state.
	ReadGitHubConnection(ctx context.Context, repoID string) (domain.GitHubRepositoryConnection, error)
	// RequestRemoteGitRefresh asks the server to read GitHub again soon.
	RequestRemoteGitRefresh(ctx context.Context, repoID string) error
	// SetAnchoredSessionArchived archives a session or restores it.
	SetAnchoredSessionArchived(ctx context.Context, repoID string, provider domain.ProviderKind, sessionID string, archived bool) error
}

// SessionForkRemote is what continuing a conversation reads from the server:
// how the session is cut, its conversation as far as the caller may read it,
// and the summaries at a commit.
type SessionForkRemote interface {
	GetAnchoredSessionBody(ctx context.Context, repoID string, provider domain.ProviderKind, sessionID string) (domain.AnchoredSessionBody, error)
	ReadAnchoredSessionContent(ctx context.Context, repoID string, provider domain.ProviderKind, sessionID string, index, offset int) (domain.AnchoredContentPage, error)
	ListAnchoredCommitSummaries(ctx context.Context, repoID, commit string) ([]domain.AnchoredSummary, error)
}

// ForkBranches resolves a commit in this clone and makes a branch at it.
type ForkBranches interface {
	ResolveCommit(ctx context.Context, cwd, revision string) (string, error)
	CreateBranchAt(ctx context.Context, cwd, name, commit string) error
}
