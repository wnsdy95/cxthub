package outbound

import (
	"context"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// AnchoredSessionStore keeps the reports CLIs upload for coding-agent
// sessions, and an index from each commit to the sessions cut at it. Putting a
// report replaces the session's earlier report and its index entries together,
// and leaves the session's archive mark as it is.
type AnchoredSessionStore interface {
	GetAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredSession, error)
	ListAnchoredSessions(ctx context.Context, repo domain.ContentHash, uploader string) ([]domain.AnchoredSession, error)
	// ListRepositoryAnchoredSessions lists the reports of every uploader, by
	// tool then identifier. A stored report that does not decode or validate,
	// such as one a newer server stored with a field this one does not know,
	// is left out and logged by its key, so that it hides no other report;
	// GetAnchoredSession still fails for it.
	ListRepositoryAnchoredSessions(ctx context.Context, repo domain.ContentHash) ([]domain.AnchoredSession, error)
	PutAnchoredSession(ctx context.Context, session domain.AnchoredSession) error
	// SetAnchoredSessionArchive archives the session at that time by that
	// account, or restores it when the time is nil. A session that is not
	// stored is ErrNotFound.
	SetAnchoredSessionArchive(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, at *time.Time, by string) error
	ListAnchoredCommitLinks(ctx context.Context, repo domain.ContentHash, commitSHA string) ([]domain.AnchoredCommitLink, error)
	// DeleteAnchoredSession removes a session's report together with its
	// commit index entries, its summaries and its open ranges. A session
	// that is not stored is ErrNotFound.
	DeleteAnchoredSession(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) error
	// AnchoredContentInUse reports whether the document is still needed in
	// the repository: a stored report names it as its content, or, in a store
	// that is an AnchoredReplacedReportStore, a replaced report it keeps does.
	AnchoredContentInUse(ctx context.Context, repo, doc domain.ContentHash) (bool, error)
}

// AnchoredReplacedReportStore keeps a session report that a report dropping
// records replaced, for an operator to recover the session from, with no
// time limit unless its repository has a retention period
// (domain.AnchoredReplacedReport). While a report is kept, the
// store's AnchoredContentInUse counts the documents it names as in use. A
// store without it keeps nothing, and a replacement deletes the documents
// the earlier report alone named at once.
type AnchoredReplacedReportStore interface {
	// KeepReplacedAnchoredReport keeps a replaced report. One kept already for
	// the same revision of the session is replaced.
	KeepReplacedAnchoredReport(ctx context.Context, kept domain.AnchoredReplacedReport) error
	// GetReplacedAnchoredReport returns the kept report of that revision of
	// the session, or ErrNotFound.
	GetReplacedAnchoredReport(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, revision int64) (domain.AnchoredReplacedReport, error)
	// ForgetReplacedAnchoredReports deletes every kept report of the session
	// and returns the documents they named, each once, for the caller to
	// delete when nothing else names them. A session that was removed from
	// the server keeps nothing.
	ForgetReplacedAnchoredReports(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) ([]domain.ContentHash, error)
}

// KeptStorageStore keeps what only kept replaced reports hold out of storage
// usage: a conversation document that only kept reports of the session name,
// and the chunks only such documents name. SettleKeptStorage runs in the
// repository's transaction after a session's report is stored; it leaves out
// what the session's kept reports alone hold and counts again what its stored
// report names. SettleNextKeptStorage does it for at most limit sessions
// whose kept reports were never looked at, and says how many it settled.
type KeptStorageStore interface {
	SettleKeptStorage(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) error
	SettleNextKeptStorage(ctx context.Context, limit int) (int, error)
}

// AnchoredRemovalStore remembers which sessions were removed from the server.
// A session has at most one removal.
type AnchoredRemovalStore interface {
	// PutAnchoredSessionRemoval records a removal. One that already stands
	// for the session is kept as it is.
	PutAnchoredSessionRemoval(ctx context.Context, removal domain.AnchoredSessionRemoval) error
	// GetAnchoredSessionRemoval answers ErrNotFound for a session that was
	// not removed.
	GetAnchoredSessionRemoval(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) (domain.AnchoredSessionRemoval, error)
	// DeleteAnchoredSessionRemoval lets the session be uploaded again. A
	// session that was not removed is ErrNotFound.
	DeleteAnchoredSessionRemoval(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string) error
	// ListAnchoredSessionRemovals lists the removals of sessions that
	// belonged to uploader, by tool then identifier.
	ListAnchoredSessionRemovals(ctx context.Context, repo domain.ContentHash, uploader string) ([]domain.AnchoredSessionRemoval, error)
}
