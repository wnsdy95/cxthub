package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// SessionContentSource returns to where a tool keeps a session's records and
// reads the conversation of the named records. It applies the repository's
// masking policy exactly as capture does. It reads only.
type SessionContentSource interface {
	// ReadSessionParts converts the records named by ids, in order, into the
	// parts of the conversation that follow what from stands for. ids are
	// records of the session records names. The parts are cut by
	// domain.CutSessionParts, so reading only what follows a sealed part
	// gives the parts that reading everything gives.
	ReadSessionParts(ctx context.Context, repoRoot string, records domain.SessionRecordRanges, ids []string, from domain.SessionPartResume) (domain.SessionPartsRead, error)
}

// SessionContentRemote stores a session's content document on the server and
// returns the reference the server knows it by. Only chunks the server does
// not have yet are sent. It publishes no snapshot, ref or pending context.
type SessionContentRemote interface {
	PutSessionContent(ctx context.Context, repoID string, doc domain.CIRDocument) (domain.DocumentRef, error)
}

// PreparedSessionContent is a session's content document made ready to send:
// encoded, cut into chunks, hashed and compressed. It holds the chunks in
// memory until it is sent or dropped.
type PreparedSessionContent struct {
	Chunks DocumentChunks
}

// SessionContentPreparer is a SessionContentRemote that can prepare a
// document apart from sending it, so that a caller prepares the next document
// while the server takes this one. PutSessionContent is
// PrepareSessionContent followed by PutPreparedSessionContent.
type SessionContentPreparer interface {
	SessionContentRemote
	// PrepareSessionContent does all the work that needs no server. It may
	// run while another document is being sent.
	PrepareSessionContent(ctx context.Context, doc domain.CIRDocument) (PreparedSessionContent, error)
	// PutPreparedSessionContent sends a prepared document, with the same
	// answers and retries as PutSessionContent.
	PutPreparedSessionContent(ctx context.Context, repoID string, prepared PreparedSessionContent) (domain.DocumentRef, error)
}
