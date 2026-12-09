package store

import (
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// DocumentMoveOptions selects what a pass moves.
type DocumentMoveOptions struct {
	// ColdBefore: a session whose stored report was updated before it is
	// cold.
	ColdBefore time.Time
	// Limit bounds the bodies a pass moves (or, in a dry run, counts).
	Limit int
	// DryRun counts what would move and writes nothing anywhere.
	DryRun bool
	// Sessions bounds the sessions a pass looks at; zero means no bound.
	Sessions int
	// RepoID, when set, limits the pass to one context repository.
	RepoID domain.ContentHash
}

// DocumentMoveSession is what a pass found and did for one session.
type DocumentMoveSession struct {
	RepoID    domain.ContentHash  `json:"repo_id"`
	Provider  domain.ProviderKind `json:"provider"`
	SessionID string              `json:"session_id"`
	UpdatedAt time.Time           `json:"updated_at"`
	// Bodies and Bytes are the bodies that can move (stored bytes); in a
	// dry run nothing moves.
	Bodies int   `json:"bodies"`
	Bytes  int64 `json:"bytes"`
	// Moved and MovedBytes are what moved.
	Moved      int   `json:"moved"`
	MovedBytes int64 `json:"moved_bytes"`
	// Skipped bodies were in use, changed under the pass, or conflicted with
	// another object under their key.
	Skipped int `json:"skipped"`
}

// DocumentMoveReport sums a pass.
type DocumentMoveReport struct {
	DryRun     bool                  `json:"dry_run"`
	Sessions   []DocumentMoveSession `json:"sessions"`
	Bodies     int                   `json:"bodies"`
	Bytes      int64                 `json:"bytes"`
	Moved      int                   `json:"moved"`
	MovedBytes int64                 `json:"moved_bytes"`
	Skipped    int                   `json:"skipped"`
	// More says whether the pass stopped at its limit with more to look at.
	More bool `json:"more"`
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
