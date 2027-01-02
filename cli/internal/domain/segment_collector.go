package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// CollectorStateVersion is the layout of the collector's local state.
const CollectorStateVersion = 1

// CollectorState is what the automatic collector remembers between runs on
// this computer, so that a run uploads only what changed since the last one.
// It is a memory of what was sent, never a source of facts: every run still
// reads the tools' records and Git, and a missing or discarded state only
// makes the next run send more.
type CollectorState struct {
	Version int `json:"version"`
	// EnabledAt is when automatic reading began in this repository. Sessions
	// whose records all lie before it are uploaded only on request.
	EnabledAt string `json:"enabled_at"`
	// Target names the server repository the entries below were sent to.
	// Entries for another target are forgotten.
	Target   string                           `json:"target"`
	Sessions map[string]CollectorSessionState `json:"sessions"`
	// Branches is the fingerprint of the branch IDs last registered.
	Branches string `json:"branches,omitempty"`
	// Worktrees is the fingerprint of the worktree list last reported.
	Worktrees string `json:"worktrees,omitempty"`
	// OriginBranches is the fingerprint of origin's branches as this clone
	// held them when the server was last asked to read the remote.
	OriginBranches string `json:"origin_branches,omitempty"`
	// Reported is the fingerprint of what the collector last told the
	// server about itself, and of origin's branches as this clone held them
	// then.
	Reported string        `json:"reported,omitempty"`
	LastRun  *CollectorRun `json:"last_run,omitempty"`
	// FailingSince is when the runs began to fail: the first one after the
	// last that ended well. It is empty while the last one did.
	FailingSince string `json:"failing_since,omitempty"`
	// OriginRefusedAt is when the server last took a report only without
	// where it was worked (AnchoredSessionBody.WithoutOrigin): a server from
	// before those fields. Until OriginProbeAfter has passed since, reports
	// are sent and compared without them; empty once the server takes them.
	OriginRefusedAt string `json:"origin_refused_at,omitempty"`
	// HeldWorkRefusedAt is when the server last refused a report because it
	// names a commit linked by the files it holds (SegmentLinkHeldWork): a
	// server from before that rule. Until OriginProbeAfter has passed since,
	// reports are built without it; empty until a server refuses it.
	HeldWorkRefusedAt string `json:"held_work_refused_at,omitempty"`
	// TitleRefusedAt is when the server last took a report only without the
	// session's title (AnchoredSessionBody.WithoutTitle): a server from before
	// that field. Until OriginProbeAfter has passed since, reports are sent
	// and compared without it; empty once the server takes it.
	TitleRefusedAt string `json:"title_refused_at,omitempty"`
	// SaidRefusedAt is the same for the marks of what was said when
	// (AnchoredSessionBody.WithoutSaid).
	SaidRefusedAt string `json:"said_refused_at,omitempty"`
}

// CollectorFailingToldAfter is how long runs have failed, from the first to
// the last of them, before a session is told. A server that was away for a
// while, or one failed run before a night without any, is not worth a word.
const CollectorFailingToldAfter = 3 * time.Hour

// RunEnded takes in the run that ended just now: it becomes the last one.
func (s *CollectorState) RunEnded(run CollectorRun) {
	switch {
	case run.Error == "":
		s.FailingSince = ""
	case s.FailingSince == "":
		s.FailingSince = run.At
		// A cxt from before FailingSince said only that its last run failed.
		if s.LastRun != nil && s.LastRun.Error != "" {
			s.FailingSince = s.LastRun.At
		}
	}
	s.LastRun = &run
}

// FailingLong gives since when every run has failed, once that is long enough
// to tell a person.
func (s CollectorState) FailingLong() (since time.Time, long bool) {
	if s.LastRun == nil || s.LastRun.Error == "" {
		return time.Time{}, false
	}
	since, err := time.Parse(time.RFC3339Nano, s.FailingSince)
	last, lastErr := time.Parse(time.RFC3339Nano, s.LastRun.At)
	return since, err == nil && lastErr == nil && last.Sub(since) >= CollectorFailingToldAfter
}

// UploadsFailingLine is what an agent session is told when every run of its
// repository's collector has failed for long. A run that failed may still have
// stored some of it. The line does not repeat the error: the command it names
// says it, with what puts it right.
func UploadsFailingLine(since time.Time) string {
	return "cxt's automatic upload of this repository's sessions to CXTHub has failed at every try since " + since.UTC().Format("2006-01-02 15:04") + " UTC: what was said since then may be missing there, and commits made since then may show no session. When it does not interrupt the work, run `cxt segments doctor` in this repository and tell the person what it says is wrong and which command puts it right; run that one only when they say so. Nothing waits for it."
}

// OriginProbeAfter is how long reports go without where they were worked
// after a server refused it, before a run offers it again.
const OriginProbeAfter = 24 * time.Hour

// OriginRefusedSince reports whether the server refused where reports were
// worked less than OriginProbeAfter before now.
func (s CollectorState) OriginRefusedSince(now time.Time) bool {
	at, err := time.Parse(time.RFC3339Nano, s.OriginRefusedAt)
	return err == nil && now.Sub(at) < OriginProbeAfter
}

// HeldWorkRefusedSince reports whether the server refused a link by held
// work less than OriginProbeAfter before now.
func (s CollectorState) HeldWorkRefusedSince(now time.Time) bool {
	at, err := time.Parse(time.RFC3339Nano, s.HeldWorkRefusedAt)
	return err == nil && now.Sub(at) < OriginProbeAfter
}

// TitleRefusedSince reports whether the server refused a session's title less
// than OriginProbeAfter before now.
func (s CollectorState) TitleRefusedSince(now time.Time) bool {
	at, err := time.Parse(time.RFC3339Nano, s.TitleRefusedAt)
	return err == nil && now.Sub(at) < OriginProbeAfter
}

// SaidRefusedSince reports whether the server refused the marks of what was
// said when less than OriginProbeAfter before now.
func (s CollectorState) SaidRefusedSince(now time.Time) bool {
	at, err := time.Parse(time.RFC3339Nano, s.SaidRefusedAt)
	return err == nil && now.Sub(at) < OriginProbeAfter
}

// CollectorSessionState is what was last sent for one session.
type CollectorSessionState struct {
	// Sent is the fingerprint of the report the server last stored.
	Sent string `json:"sent,omitempty"`
	// ContentKey names the records and the masking the stored content was
	// built from. The same key means the same document.
	ContentKey string           `json:"content_key,omitempty"`
	Content    *AnchoredContent `json:"content,omitempty"`
	FirstEvent []int            `json:"first_event,omitempty"`
	Events     []int            `json:"events,omitempty"`
	// Said is where the marks of what was said when stand in that content. A
	// mark that is not among them has the conversation read once more.
	Said []AnchoredSaidMark `json:"said,omitempty"`
	// PartsEpoch and Parts remember the sealed parts of the conversation, so
	// that a session that went on is read from where they end. PartsEpoch is
	// the content epoch they were built in: in another epoch they are other
	// documents.
	PartsEpoch string             `json:"parts_epoch,omitempty"`
	Parts      []SessionPartState `json:"parts,omitempty"`
	// Summarized lists the session's commits whose summary the server
	// stored, so that a later run does not write them down again.
	Summarized []string `json:"summarized,omitempty"`
	// SummarizedFrom is, for these commits, how many events of the segment
	// the summary was written from. A commit summarized by an earlier cxt is
	// not in it and is not summarized again.
	SummarizedFrom map[string]int `json:"summarized_from,omitempty"`
	// SummaryNotTaken lists the commits whose summary the server would not
	// take: it is not offered again until the conversation is read again for
	// another reason.
	SummaryNotTaken []string `json:"summary_not_taken,omitempty"`
	// BodyHash is the server's hash of the report it last stored, the one
	// Sent names: token usage is sent pinned to it, also by a run that
	// sends the report no more.
	BodyHash ContentHash `json:"body_hash,omitempty"`
	// UsageSent is the fingerprint of the token usage the server last
	// stored, with the report it was pinned to.
	UsageSent string `json:"usage_sent,omitempty"`
	// UsageRefused is the fingerprint of token usage the server refused as
	// it was (400, 413 or 422), with the report it was pinned to. It is not
	// sent again until the session's records or its report change: the
	// server would refuse it again.
	UsageRefused string `json:"usage_refused,omitempty"`
	// HeldBack is the RecordsReadFingerprint of the records the run read
	// that last held the session's report back, because the server's report
	// holds records it did not have. A later run that reads the same records
	// holds it back again without reading the server's report: nothing it
	// could send is new.
	HeldBack string `json:"held_back,omitempty"`
}

// CollectorRun records how the last automatic run ended, so that a collector
// that does not work is visible.
type CollectorRun struct {
	At string `json:"at"`
	// Millis is how long the run took. The next run waits in proportion to
	// it, so that reading long sessions does not keep the computer busy.
	Millis    int64 `json:"millis,omitempty"`
	Stored    int   `json:"stored"`
	Unchanged int   `json:"unchanged"`
	Refused   int   `json:"refused"`
	// Kept counts sessions whose earlier report and conversation the
	// server kept, because the run could not upload the conversation.
	Kept int `json:"kept,omitempty"`
	// Protected counts sessions whose report on the server holds records
	// the tool's files on this computer no longer have; they were not sent.
	Protected int    `json:"protected,omitempty"`
	Error     string `json:"error,omitempty"`
	// UsageNotSent says why the run stopped sending token usage. It is no
	// error of the run: the reports were sent all the same.
	UsageNotSent string `json:"usage_not_sent,omitempty"`
	// UsageRefused counts the sessions whose token usage the server refused,
	// in this run or an earlier one, and that is not sent again until the
	// session or its report changes.
	UsageRefused int `json:"usage_refused,omitempty"`
	// Version and Path name the cxt that made the run, so that a run of
	// another program, or of a newer version, is told apart.
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
}

// CollectorSessionKey is the key of a session in CollectorState.Sessions.
func CollectorSessionKey(provider ProviderKind, id string) string {
	return string(provider) + "/" + id
}

// Fingerprint is the hash of a value's JSON form. Two values with the same
// fingerprint were the same when they were sent.
func Fingerprint(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// SessionContentKey names the records behind a session's ranges and the
// content epoch they would be converted in: the masking policy and the
// document identity. Records never change once written, so the same ranges in
// the same epoch give the same document and the same placement.
func SessionContentKey(records SessionRecordRanges, epoch string) string {
	return Fingerprint(struct {
		Provider ProviderKind `json:"provider"`
		ID       string       `json:"id"`
		Ranges   [][]string   `json:"ranges"`
		Epoch    string       `json:"epoch"`
	}{records.Provider, records.ID, records.Ranges, epoch})
}

// InAutomaticScope reports whether a session is read automatically: its last
// own record, or its recorded start when it has no record of its own, is at
// or after the time automatic reading began. An older session is uploaded
// only on request.
func InAutomaticScope(session SegmentedSession, enabledAt time.Time) bool {
	last := session.EndedAt
	if last == "" {
		last = session.StartedAt
	}
	if last == "" {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, last)
	if err != nil {
		return false
	}
	return !at.Before(enabledAt)
}
