package domain

import (
	"reflect"
	"time"
)

// SessionUploadLogEntry is one line of the log kept on this computer for a
// session: what one run sent for it and what the server answered. A run in
// which nothing was sent and nothing failed leaves no line, and a failure
// that repeats is logged once.
type SessionUploadLogEntry struct {
	At string `json:"at"`
	// Automatic is true for a run of the collector and false for a run a
	// person asked for.
	Automatic bool `json:"automatic,omitempty"`
	// Report is what happened to the report: stored, unchanged, refused,
	// kept or protected.
	Report   SegmentPushState `json:"report,omitempty"`
	Revision int64            `json:"revision,omitempty"`
	// ReportHash is the fingerprint of the report that was sent. It is the
	// fingerprint of report.json as it was after this run.
	ReportHash string `json:"report_hash,omitempty"`
	// ServerHash is the hash the server answered for the report it stored,
	// which is what the server's session list shows. It is absent for a run
	// that sent no report.
	ServerHash ContentHash `json:"server_hash,omitempty"`
	Reason     string      `json:"reason,omitempty"`
	// Refusal is set when the server refused the report for a reason
	// another upload of the session meets again until a person acts: the
	// server's code for it (such as validation or conflict), or its HTTP
	// status when it gave none. It is RefusedOnTheWay when a firewall or a
	// proxy answered instead of the server. Cxt is the version of cxt that met
	// it. While
	// the line is the session's newest report line, the collector uploads
	// nothing of the session (PausedByRefusal), so that no conversation
	// document goes up that no report names.
	Refusal string `json:"refusal,omitempty"`
	Cxt     string `json:"cxt,omitempty"`
	// Content is what happened to the conversation. The report names Parts
	// documents for it, of which Doc is the last, the one that is another
	// when the session goes on; Events is how many events they hold.
	Content       SegmentContentState `json:"content,omitempty"`
	Doc           ContentHash         `json:"doc,omitempty"`
	Parts         int                 `json:"parts,omitempty"`
	Events        int                 `json:"events,omitempty"`
	ContentReason string              `json:"content_reason,omitempty"`
	Summaries     int                 `json:"summaries,omitempty"`
	SummaryReason string              `json:"summary_reason,omitempty"`
	// Action names something other than an upload that was done to the
	// session on the server, such as removed, archived or restored.
	Action string `json:"action,omitempty"`
	// CopyReason says why the copy under .cxt/sessions is not what this run
	// sent: it could not be written, and stays the copy kept before, or it
	// lacks a document its report names. The rest of the line still says
	// what the server answered.
	CopyReason string `json:"copy_reason,omitempty"`
	// Lacking is what the server's report holds that the tool's files on
	// this computer no longer have: why the report was not replaced
	// (report protected), or what a replacement the person asked for dropped.
	Lacking RecordsLacking `json:"lacking,omitzero"`
	// LeftOut names the records that lie between the ends of the report's
	// ranges in the session's files and that the report leaves out
	// (ReportLeavesOut): copies of other sessions' records, and records of
	// sessions removed from the server. Its ranges do not hold them, though
	// no count of the report tells so.
	LeftOut []string `json:"left_out,omitempty"`
}

// Eventful reports whether the entry says that something was sent, done or
// failed. An entry that is not eventful is not logged.
func (e SessionUploadLogEntry) Eventful() bool {
	return e.Report == SegmentPushStored || e.Report == SegmentPushRefused || e.Report == SegmentPushKept || e.Report == SegmentPushProtected || e.Summaries > 0 || e.Action != "" ||
		e.Reason != "" || e.ContentReason != "" || e.SummaryReason != "" || e.CopyReason != ""
}

// SameOutcome reports whether two entries say the same thing at different
// times.
func (e SessionUploadLogEntry) SameOutcome(other SessionUploadLogEntry) bool {
	e.At, other.At = "", ""
	return reflect.DeepEqual(e, other)
}

// LastHeldBack gives the newest line of a session's log that says what
// happened to its report, when that line says the report was held back
// (protected): the server's report holds records the upload did not have,
// and no later upload stored the session.
func LastHeldBack(log []SessionUploadLogEntry) (SessionUploadLogEntry, bool) {
	entry, ok := lastReportLine(log)
	return entry, ok && entry.Report == SegmentPushProtected
}

// RefusalRetryAfter is how long the collector uploads nothing of a session
// whose report the server refused for a reason another upload meets again,
// before it tries once more on its own: the server's limit or the session's
// owner may have changed without this computer knowing.
const RefusalRetryAfter = 7 * 24 * time.Hour

// RefusedOnTheWay is the Refusal of a report that a firewall or a proxy
// between this computer and the server refused: the server never saw it.
const RefusedOnTheWay = "refused_on_the_way"

// OnTheWayRetryAfter is RefusalRetryAfter for a report refused on the way.
// That is not the server's word on the session, and may be over soon.
const OnTheWayRetryAfter = time.Hour

func (e SessionUploadLogEntry) retryAfter() time.Duration {
	if e.Refusal == RefusedOnTheWay {
		return OnTheWayRetryAfter
	}
	return RefusalRetryAfter
}

// PausedByRefusal gives the newest line of a session's log that says what
// happened to its report, and until when the collector uploads nothing of the
// session, when that line says the server refused the report for a reason
// another upload meets again (Refusal), the refusal is less than
// RefusalRetryAfter old (OnTheWayRetryAfter for one met on the way), and it
// was met by this version of cxt. A run a
// person asks for is not paused; it tries again, and its own line starts the
// pause again when it is refused again.
func PausedByRefusal(log []SessionUploadLogEntry, now time.Time, version string) (SessionUploadLogEntry, time.Time, bool) {
	entry, until, ok := RefusalPause(log, now)
	return entry, until, ok && entry.Cxt == version
}

// RefusalPause is PausedByRefusal for any version of cxt: what the doctor
// says, as it cannot tell how the collector names its version.
func RefusalPause(log []SessionUploadLogEntry, now time.Time) (SessionUploadLogEntry, time.Time, bool) {
	entry, ok := lastReportLine(log)
	if !ok || entry.Report != SegmentPushRefused || entry.Refusal == "" {
		return entry, time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, entry.At)
	if err != nil {
		return entry, time.Time{}, false
	}
	until := at.Add(entry.retryAfter())
	return entry, until, now.Before(until)
}

// PausedReason says why the collector did not upload a session whose report
// the server refused, and what uploads it again.
func PausedReason(key SessionUploadKey, entry SessionUploadLogEntry, until time.Time) string {
	what, push := "the server refused this session's report on ", " once the cause is fixed"
	if entry.Refusal == RefusedOnTheWay {
		what, push = "this session's report did not reach the server on ", ""
	}
	return what + entry.At + ": " + entry.Reason +
		"; the collector uploads nothing of it, so that no conversation document goes up without a report, until " + until.UTC().Format(time.RFC3339) +
		", a newer cxt, or cxt segments push " + string(key.Provider) + " " + key.SessionID + push
}

// LastWithoutConversation gives the newest line of a session's log that says
// what happened to its report, when that line says the run could not upload
// the session's conversation, and why: the report went up without it, or the
// server kept its earlier report and conversation rather than take a report
// without it.
func LastWithoutConversation(log []SessionUploadLogEntry) (SessionUploadLogEntry, bool) {
	entry, ok := lastReportLine(log)
	if !ok || entry.ContentReason == "" {
		return entry, false
	}
	switch entry.Report {
	case SegmentPushKept:
		return entry, true
	case SegmentPushStored, SegmentPushUnchanged:
		return entry, entry.Content == SegmentContentNotUploaded
	}
	return entry, false
}

// The actions a session's log names when it is removed from the server,
// found removed by a run that then sent nothing of it, or allowed again.
const (
	SessionActionRemoved      = "removed from the server"
	SessionActionNotSent      = "not sent"
	SessionActionAllowedAgain = "allowed again on the server"
)

// RemovedSinceLastReport reports whether the log says the session was
// removed from the server after its last report line, and not allowed again
// since: a removal from this computer, or a run that found it removed and
// sent nothing of it.
func RemovedSinceLastReport(log []SessionUploadLogEntry) bool {
	for index := len(log) - 1; index >= 0; index-- {
		switch {
		case log[index].Report != "":
			return false
		case log[index].Action == SessionActionAllowedAgain:
			return false
		case log[index].Action == SessionActionRemoved || log[index].Action == SessionActionNotSent:
			return true
		}
	}
	return false
}

// EndsWithoutConversation reports whether entry says the session's report is
// on the server with its conversation again after the log said a run could
// not upload it. Such a line is kept although nothing else of it is new, so
// that the log, and the doctor that reads it, no longer say so.
func (e SessionUploadLogEntry) EndsWithoutConversation(log []SessionUploadLogEntry) bool {
	if (e.Report != SegmentPushStored && e.Report != SegmentPushUnchanged) || e.Content == SegmentContentNotUploaded {
		return false
	}
	_, without := LastWithoutConversation(log)
	return without
}

// EndsHoldingBack reports whether entry says the server holds the session's
// report again after the log said it was held back. Such a line is kept
// although nothing else of it is new, so that the log, and the doctor that
// reads it, no longer say the report is held back.
func (e SessionUploadLogEntry) EndsHoldingBack(log []SessionUploadLogEntry) bool {
	if e.Report != SegmentPushStored && e.Report != SegmentPushUnchanged {
		return false
	}
	_, held := LastHeldBack(log)
	return held
}

// SessionUploadRecord is what is kept on this computer for one session: the
// report and the conversation document as they were last sent, and the log.
// Conversation is nil when no copy of it is kept.
type SessionUploadRecord struct {
	Provider  ProviderKind
	SessionID string
	Report    *AnchoredSessionBody
	// ConversationKept says that a copy of the conversation is kept, whether
	// or not it was read into Conversation.
	ConversationKept bool
	// Parts holds the documents of the conversation in the order the report
	// names them, when they were asked for and every one of them is kept.
	Parts []SessionPartDocument
	Log   []SessionUploadLogEntry
}

// SessionUploadListing is what the records kept on this computer say about
// one session, without the conversation itself.
type SessionUploadListing struct {
	Provider  ProviderKind `json:"provider"`
	SessionID string       `json:"session_id"`
	// ReportKept and ConversationKept say which copies are there.
	ReportKept       bool `json:"report_kept"`
	ConversationKept bool `json:"conversation_kept"`
	// Segments, Records, Doc, Parts and Events are read from the report
	// copy. The conversation is kept in Parts documents; Doc is the last.
	Segments int         `json:"segments"`
	Records  int         `json:"records"`
	Doc      ContentHash `json:"doc,omitempty"`
	Parts    int         `json:"parts,omitempty"`
	Events   int         `json:"events,omitempty"`
	// RootParts counts the documents the report copy names in the earlier
	// manifest-root format (cxt-manifest-sha256-v1), each document once:
	// the server converts each such document once, into the format it reads.
	RootParts int `json:"root_parts,omitempty"`
	// ReportHash is the fingerprint of the report copy, to compare with the
	// log and with the server.
	ReportHash string `json:"report_hash,omitempty"`
	// Log holds every line when one session was asked for, and only the
	// last line in a list of all sessions.
	Log   []SessionUploadLogEntry `json:"log"`
	Lines int                     `json:"lines"`
}

// SessionUploadListingOf reads a record into a listing. lastOnly keeps only
// the last line of the log.
func SessionUploadListingOf(record SessionUploadRecord, lastOnly bool) SessionUploadListing {
	out := SessionUploadListing{Provider: record.Provider, SessionID: record.SessionID, ReportKept: record.Report != nil,
		ConversationKept: record.ConversationKept, Log: record.Log, Lines: len(record.Log)}
	if out.Log == nil {
		out.Log = []SessionUploadLogEntry{}
	}
	if lastOnly && len(out.Log) > 1 {
		out.Log = out.Log[len(out.Log)-1:]
	}
	if report := record.Report; report != nil {
		out.Segments, out.Records, out.ReportHash = len(report.Segments), report.Records, Fingerprint(*report)
		if report.Content != nil {
			out.Doc, out.Parts, out.Events = report.Content.Last(), len(report.Content.Parts), report.Content.Events
			roots := map[ContentHash]struct{}{}
			for _, part := range report.Content.Parts {
				if part.Identity == DocumentIdentityRootV1 {
					roots[part.Doc] = struct{}{}
				}
			}
			out.RootParts = len(roots)
		}
	}
	return out
}

// SessionUploadKey names a session whose record is kept.
type SessionUploadKey struct {
	Provider  ProviderKind `json:"provider"`
	SessionID string       `json:"session_id"`
}

// SegmentRemoveResult is what removing a session from the server removed:
// the session asked for first, then the sessions it spawned.
type SegmentRemoveResult struct {
	Version int                      `json:"version"`
	Removed []AnchoredSessionRemoval `json:"removed"`
}

// SegmentAllowResult is what allowing a removed session again did: the
// removal was taken back and the session was uploaded from the tool's
// records, as far as this computer still holds them.
type SegmentAllowResult struct {
	Version int              `json:"version"`
	Allowed SessionUploadKey `json:"allowed"`
	// Upload is the run that sent the session again. Its NotFound names the
	// session when the tool's records are no longer on this computer.
	Upload SegmentPushResult `json:"upload"`
}

// AnchoredContentPage is a page of a session's conversation as the server
// gives it to this reader: events as JSON, whole where they fit and in parts
// where one alone is larger. NextIndex is the event to go on with and
// NextOffset the byte within it; NextIndex is -1 at the end of what the
// reader may read.
type AnchoredContentPage struct {
	Fragments []struct {
		Index    int    `json:"event_index"`
		Offset   int    `json:"byte_offset"`
		Complete bool   `json:"event_complete"`
		JSON     string `json:"json_fragment"`
	} `json:"fragments"`
	Total      int      `json:"total_events"`
	Open       [][2]int `json:"open_events"`
	NextIndex  int      `json:"next_index"`
	NextOffset int      `json:"next_offset"`
}

// SessionForkResult says what a fork made: a Git branch at a commit, a new
// session of a tool that continues a conversation, or both.
type SessionForkResult struct {
	Version int `json:"version"`
	// Branch is the Git branch that was made at Commit; empty when none was.
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
	// Session is the session whose conversation the new one continues, Tool
	// the tool the new session is for, and ResumeCommand what starts it.
	Session       *SessionUploadKey `json:"session,omitempty"`
	Tool          ProviderKind      `json:"tool,omitempty"`
	ResumeCommand string            `json:"resume_command,omitempty"`
	SessionPath   string            `json:"session_path,omitempty"`
	// Events counts the events the new session holds of the conversation.
	// Omitted counts the events at its beginning that were left out to fit
	// the tool's context, and OmittedAs says what stands in for them:
	// "summary" for the summary the session has at the commit, "note" for a
	// line that says how many were left out. NotReadable counts events up to
	// the commit that this reader may not read.
	Events      int    `json:"events,omitempty"`
	Omitted     int    `json:"omitted_events,omitempty"`
	OmittedAs   string `json:"omitted_as,omitempty"`
	NotReadable int    `json:"not_readable_events,omitempty"`
	// SameTool is true when the new session is of the tool that recorded
	// the conversation, which keeps it as it was; another tool gets a
	// rebuilt conversation.
	SameTool bool `json:"same_tool,omitempty"`
}
