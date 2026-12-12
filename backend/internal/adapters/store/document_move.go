package store

import (
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// DocumentMoveOptions selects what a pass moves.
type DocumentMoveOptions struct {
	// ColdBefore: a session whose stored report was updated at or before it
	// is cold. The chunks that the current report of a session that is not
	// cold names stay in PostgreSQL; every other body that only chunk grants
	// name can move, whether a cold report, an older document or nothing
	// names it.
	ColdBefore time.Time
	// Limit bounds the bodies a pass moves (or, in a dry run, counts).
	Limit int
	// DryRun counts what would move and writes nothing anywhere.
	DryRun bool
	// RepoID, when set, limits the pass to the bodies that one context
	// repository holds as chunks.
	RepoID domain.ContentHash
	// After resumes the scan of the bodies, in hash order, after this hash:
	// the Next of the pass before.
	After domain.ContentHash
	// Recent, when set, is the caller's record of the chunks recent sessions
	// name, kept from one pass to the next; when nil the pass builds its own.
	Recent *DocumentRecentChunks
}

// DocumentRecentChunks are the chunks that the current reports of sessions
// that are not cold name. The first pass that uses it reads every such
// session; each later pass reads only the sessions updated since the pass
// before (with an overlap for transactions that were still open), so a
// worker that keeps it reads each recent manifest once per cycle instead of
// every cold manifest on every pass. A session that turns cold during the
// cycle keeps its chunks until the next cycle starts with a new record. It is
// used by one goroutine at a time.
type DocumentRecentChunks struct {
	filled    bool
	refreshed time.Time
	sessions  map[documentRecentSession]time.Time
	docs      map[domain.ContentHash]struct{}
	chunks    map[domain.ContentHash]struct{}
}

type documentRecentSession struct {
	repo      domain.ContentHash
	provider  domain.ProviderKind
	sessionID string
}

// NewDocumentRecentChunks is an empty record; the first pass fills it.
func NewDocumentRecentChunks() *DocumentRecentChunks {
	return &DocumentRecentChunks{sessions: map[documentRecentSession]time.Time{},
		docs: map[domain.ContentHash]struct{}{}, chunks: map[domain.ContentHash]struct{}{}}
}

// DocumentMoveReport sums a pass.
type DocumentMoveReport struct {
	DryRun bool `json:"dry_run"`
	// RecentSessions and RecentChunks are the sessions that are not cold and
	// the chunks their reports name, which stay.
	RecentSessions int `json:"recent_sessions"`
	RecentChunks   int `json:"recent_chunks"`
	// Kept are the bodies the pass came to that could move but stay, because
	// a recent session names them.
	Kept int `json:"kept"`
	// Bodies and Bytes are the bodies that can move (stored bytes); in a dry
	// run nothing moves.
	Bodies int   `json:"bodies"`
	Bytes  int64 `json:"bytes"`
	// Moved and MovedBytes are what moved.
	Moved      int   `json:"moved"`
	MovedBytes int64 `json:"moved_bytes"`
	// Skipped bodies were in use, changed under the pass, or conflicted with
	// another object under their key.
	Skipped int `json:"skipped"`
	// More says whether the pass stopped at its limit with more to look at;
	// the next pass resumes after Next.
	More bool               `json:"more"`
	Next domain.ContentHash `json:"next,omitempty"`
}

// DocumentDeletionReport sums a pass of the deletion worker.
type DocumentDeletionReport struct {
	Deleted int `json:"deleted"`
	// Kept are queued deletions of a body that was moved again: the object
	// is named again and stays.
	Kept    int `json:"kept"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

// RemoteBodyRow is one row of blob_remote_bodies, for the orphan check.
type RemoteBodyRow struct {
	Hash        domain.ContentHash
	StoredBytes int64
}
