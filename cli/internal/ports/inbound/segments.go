package inbound

import (
	"context"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// SegmentReporter reads the session records and Git records of the repository
// holding cwd and reports sessions cut at their commits. It writes nothing.
type SegmentReporter interface {
	SegmentReport(ctx context.Context, cwd string) (domain.SegmentReport, error)
}

// SegmentUploader computes the same report and uploads one report per session
// to the repository's server. On this computer it writes branch IDs into
// Git's configuration and, where cxt is set up, a copy of what it sent.
type SegmentUploader interface {
	PushSegments(ctx context.Context, cwd string) (domain.SegmentPushResult, error)
	// PushSegmentsOf uploads only the named sessions.
	PushSegmentsOf(ctx context.Context, cwd string, keys []domain.SessionUploadKey) (domain.SegmentPushResult, error)
	// PushSessionDroppingMissing uploads one named session as PushSegmentsOf
	// does, and replaces the server's report of it even when that report
	// holds records the tool's files on this computer no longer have; those
	// records are then no longer on the server. Only a person asks for it.
	PushSessionDroppingMissing(ctx context.Context, cwd string, key domain.SessionUploadKey) (domain.SegmentPushResult, error)
	// ResendSession sends the copy kept under .cxt for a session again, for
	// a session the tool no longer holds. Nothing is read from the tool.
	ResendSession(ctx context.Context, cwd string, key domain.SessionUploadKey) (domain.SegmentPushResult, error)
	// ResendSessionDroppingMissing sends the copy again as ResendSession
	// does, even over a report on the server that holds records the copy
	// does not have; those records are then no longer on the server. Only a
	// person asks for it.
	ResendSessionDroppingMissing(ctx context.Context, cwd string, key domain.SessionUploadKey) (domain.SegmentPushResult, error)
	// PushUsage sends only the token usage of sessions whose report the
	// server already holds: every session, or the ones keys names when it
	// is not nil. It uploads no report and no conversation.
	PushUsage(ctx context.Context, cwd string, keys []domain.SessionUploadKey) (domain.SegmentUsageResult, error)
}

// SegmentCollector is the upload nobody has to ask for. It reads the same
// records by the same rules whatever woke it, leaves out sessions from before
// automatic reading began in the repository, and sends only what changed
// since its last run.
type SegmentCollector interface {
	CollectSegments(ctx context.Context, cwd string) (domain.SegmentPushResult, error)
}

// SegmentCare is what a person, or the AI working for them, uses when the
// sessions on the server and on this computer do not agree: commands that
// find what is wrong and commands that put it right.
type SegmentCare interface {
	// UploadLog lists what is kept on this computer about the uploads of
	// every session, or of the one session key names.
	UploadLog(ctx context.Context, cwd string, key *domain.SessionUploadKey) ([]domain.SessionUploadListing, error)
	// RemoveSession removes a session, and the sessions it spawned, from the
	// server for every reader. The server remembers the removal: the session
	// is not uploaded again until it is allowed again.
	RemoveSession(ctx context.Context, cwd string, key domain.SessionUploadKey) (domain.SegmentRemoveResult, error)
	// AllowSession takes back the removal of a session and uploads the
	// session again from the tool's records.
	AllowSession(ctx context.Context, cwd string, key domain.SessionUploadKey) (domain.SegmentAllowResult, error)
	// Diagnose reads this computer and the server and says what does not
	// fit, each with the command that puts it right. It changes nothing.
	Diagnose(ctx context.Context, cwd string) (domain.SegmentDiagnosis, error)
	// RefreshRemote asks the server to read the repository from GitHub
	// again soon.
	RefreshRemote(ctx context.Context, cwd string) error
	// SetArchived archives a session on the server or restores it.
	SetArchived(ctx context.Context, cwd string, key domain.SessionUploadKey, archived bool) error
}

// SessionForker starts new work from a commit: a Git branch at it, a new
// session of a tool that continues a session's conversation up to it, or
// both.
type SessionForker interface {
	Fork(ctx context.Context, in SessionForkInput) (domain.SessionForkResult, error)
}

// SessionForkInput says what to fork. Session nil makes a branch only, which
// needs At and Branch. With a Session its conversation is continued: up to
// the commit At when one is given, else all of it the caller may read; To is
// the tool of the new session and is the session's own tool when empty; a
// Branch, which needs At, is made as well.
type SessionForkInput struct {
	Cwd     string
	Session *domain.SessionUploadKey
	At      string
	Branch  string
	To      domain.ProviderKind
}

// SuspectedCounter counts the strings that look like secrets in the
// conversations of the repository holding cwd. It writes and uploads nothing,
// and its result holds counts only.
type SuspectedCounter interface {
	CountSuspected(ctx context.Context, cwd string) (domain.SuspectedCount, error)
}

// SuspectedQuestions shows the questions about strings that look like secrets
// and records what a person says they are.
type SuspectedQuestions interface {
	// Suspected lists the open questions, or the one code names.
	Suspected(ctx context.Context, cwd, code string) (domain.SuspectedAskedList, error)
	// Reveal returns the strings of a question in full, by number, for a
	// person at a terminal only.
	Reveal(ctx context.Context, cwd, code string) (domain.SuspectedAsked, map[int]string, error)
	// Answer records an answer a person gave: about one string by its
	// number, or with zero about all that have none. Zero names the only
	// string of a question also when it was said to be no secret. It says how
	// many it answered, and for how many of them the conversations are
	// uploaded again.
	Answer(ctx context.Context, cwd, code string, number int, answer domain.SuspectedAnswer) (answered, again int, err error)
	// Give notes that cards were given to an agent session to ask a person,
	// and Take applies what the records of those sessions say was answered.
	Give(ctx context.Context, cwd, session string, cards []domain.SuspectedCard) error
	Take(ctx context.Context, cwd string) ([]domain.SuspectedRefusal, error)
	// ScanUploaded looks through the conversations uploaded before the
	// setting was turned on.
	ScanUploaded(ctx context.Context, cwd string) (domain.SuspectedScan, error)
}
