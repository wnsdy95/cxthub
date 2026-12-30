package inbound

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// AnchoredSessions stores and reads the session reports CLIs upload. A report
// is readable in full by the account that uploaded it; another member reads
// what is open of it: the parts whose commit, or branch, was pushed.
type AnchoredSessions interface {
	PutAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, body domain.AnchoredSessionBody) (domain.AnchoredSessionReceipt, error)
	GetAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredSession, error)
	ListAnchoredSessions(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSessionSummary, error)
	AnchoredCommitSegments(ctx context.Context, repo domain.ContentHash, commitSHA string) ([]domain.AnchoredCommitSegment, error)
	// AnchoredSessionCalls lists the recorded agent calls that name one of the
	// caller's sessions as sender or receiver.
	AnchoredSessionCalls(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) ([]domain.AnchoredAgentCall, error)
	// AnchoredSessionContentAccess says what the caller may read of a
	// session's conversation.
	AnchoredSessionContentAccess(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredContentAccess, error)
	// AnchoredSessionShownAccess says the same with what the session's author
	// shows teammates before it is pushed.
	AnchoredSessionShownAccess(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredContentAccess, error)
	// SetAnchoredSessionArchived archives a session or restores it: its
	// uploader may, and whoever manages the repository.
	SetAnchoredSessionArchived(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, archived bool) (domain.AnchoredSessionArchive, error)
	// RemoveAnchoredSession removes a session and the sessions it spawned
	// from the server and remembers the removal: its uploader may, and
	// whoever manages the repository.
	RemoveAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredSessionRemovalReceipt, error)
	// AllowAnchoredSession takes back a removal, so that the session is
	// taken again when a CLI uploads it.
	AllowAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) error
	// ListAnchoredSessionRemovals lists the caller's own removed sessions.
	ListAnchoredSessionRemovals(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSessionRemovalView, error)
	// ReadAnchoredSessionFragments reads a session's conversation from one
	// event on, as whole events within a byte budget, within what the
	// caller may read. A session is continued from it, so it never gives
	// what an author shows teammates before it is pushed.
	ReadAnchoredSessionFragments(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, index, offset, limit, budget int) (domain.AnchoredFragmentPage, error)
}

// RestShares is each person's own choice to show teammates, in a repository,
// what is said in the person's sessions from then on, before it is pushed.
type RestShares interface {
	GetRestShare(ctx context.Context, repo domain.ContentHash) (domain.RestShareState, error)
	// SetRestShare turns the caller's choice on or off.
	SetRestShare(ctx context.Context, repo domain.ContentHash, on bool) (domain.RestShareState, error)
}

// AnchoredUsage stores the token usage a member's CLI counted for one of that
// member's sessions, and reads one person's token activity.
type AnchoredUsage interface {
	// PutAnchoredSessionUsage replaces a session's usage. Only the session's
	// uploader may, and only against the stored report the usage names.
	PutAnchoredSessionUsage(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, usage domain.AnchoredSessionUsage) (domain.AnchoredUsageReceipt, error)
	// TokenActivity adds up the token activity of the person with that
	// handle per day of the viewer's zone, as the viewer may see it. viewer
	// is the signed-in account, or empty for a reader who is not signed in.
	TokenActivity(ctx context.Context, username, viewer string, request domain.TokenActivityRequest) (domain.TokenActivity, error)
}

// AnchoredSearch looks for a query in what the sessions tab shows: pull
// requests, branches, commits, conversations and notes, as far as the caller
// may read them.
type AnchoredSearch interface {
	SearchAnchored(ctx context.Context, repo domain.ContentHash, query string) (domain.AnchoredSearchResult, error)
}

// AnchoredSummaries stores and reads the summary of a session at a commit a
// segment of it ends at. A summary is read under the rule of that segment.
type AnchoredSummaries interface {
	PutAnchoredSummary(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID, commit string, body domain.AnchoredSummaryBody) (domain.AnchoredSummaryReceipt, error)
	ListAnchoredSummaries(ctx context.Context, repo domain.ContentHash, commits []string) ([]domain.AnchoredSummary, error)
	// ReadAnchoredMemory lists the summaries along a branch, the summary of
	// the newest commit first. local names the newest commits of the branch
	// as the caller's folder has it; they are looked at first.
	ReadAnchoredMemory(ctx context.Context, repo domain.ContentHash, branch string, local []string, limit int) (domain.AnchoredMemory, error)
}

// AnchoredQueries is the read side of the session structure, for a process
// that only reads: sessions, the segments at a commit, summaries at commits
// and along a branch, notes, the search, and a session's conversation in
// pieces a tool takes at once. Every read is answered under the rule of the reader in
// the context: all of a session to its uploader, the open parts to anyone
// else.
type AnchoredQueries interface {
	// ListRepos lists the repositories; the caller decides which of them its user may read.
	ListRepos(ctx context.Context, team string) ([]domain.Repo, error)
	GetAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredSession, error)
	ListAnchoredSessions(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSessionSummary, error)
	AnchoredCommitSegments(ctx context.Context, repo domain.ContentHash, commitSHA string) ([]domain.AnchoredCommitSegment, error)
	// ResolveAnchoredCommit finds the commit a number, or the beginning of one, names to the reader.
	ResolveAnchoredCommit(ctx context.Context, repo domain.ContentHash, given string) (domain.AnchoredCommitMatch, error)
	ListAnchoredSummaries(ctx context.Context, repo domain.ContentHash, commits []string) ([]domain.AnchoredSummary, error)
	// ListAnchoredNotes lists the caller's own notes, and those of others whose target is open to the caller.
	ListAnchoredNotes(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredNote, error)
	ReadAnchoredMemory(ctx context.Context, repo domain.ContentHash, branch string, local []string, limit int) (domain.AnchoredMemory, error)
	// PrepareAnchoredSearch says that a search of the repository may come. It returns at once and answers nothing.
	PrepareAnchoredSearch(repo domain.ContentHash)
	SearchAnchored(ctx context.Context, repo domain.ContentHash, query string) (domain.AnchoredSearchResult, error)
	// ReadShownSessionFragments reads a session's conversation from one
	// event on, within a byte budget and within what the caller may read,
	// what the author shows teammates before it is pushed included.
	ReadShownSessionFragments(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, index, offset, limit, budget int) (domain.AnchoredFragmentPage, error)
}
