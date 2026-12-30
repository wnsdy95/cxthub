package domain

import (
	"cmp"
	"path/filepath"
	"slices"
	"time"
	"unicode/utf8"
)

// AnchoredSessionRuleVersion names the rule set BuildSegmentReport applies.
// The server keeps it with every report so a report computed by older rules
// can be told apart and replaced.
const AnchoredSessionRuleVersion = 1

// AnchoredRange is a contiguous range of a session's own records. Ordinals
// count the session's own records from zero in the order the tool wrote them.
type AnchoredRange struct {
	First        string `json:"first"`
	Last         string `json:"last"`
	FirstOrdinal int    `json:"first_ordinal"`
	LastOrdinal  int    `json:"last_ordinal"`
	Commands     int    `json:"commands"`
	StartedAt    string `json:"started_at,omitempty"`
	EndedAt      string `json:"ended_at,omitempty"`
	// FirstEvent and Events place the range in the session's content
	// document. Both are zero when the report names no content.
	FirstEvent int `json:"first_event,omitempty"`
	Events     int `json:"events,omitempty"`
}

// AnchoredContent names the documents that hold the conversation of the
// session's own records, each stored once, in the order of the ranges. The
// conversation is the events of the parts one after another, and Events is
// how many that is.
type AnchoredContent struct {
	Events int                   `json:"events"`
	Parts  []AnchoredContentPart `json:"parts,omitempty"`
}

// AnchoredContentPart is one document of a session's conversation and how
// many events it holds.
type AnchoredContentPart struct {
	Doc      ContentHash      `json:"doc"`
	Identity DocumentIdentity `json:"identity,omitempty"`
	Events   int              `json:"events"`
}

// AnchoredCommit is a commit a segment ends at, with the three values a
// cherry-pick or rebase keeps: the server finds a copy of the commit by them.
type AnchoredCommit struct {
	SHA         string          `json:"sha"`
	Rule        SegmentLinkRule `json:"rule"`
	CreatedAt   string          `json:"created_at,omitempty"`
	AuthoredAt  string          `json:"authored_at,omitempty"`
	AuthorEmail string          `json:"author_email,omitempty"`
	Subject     string          `json:"subject,omitempty"`
	// Session is the cloud session the commit's Claude-Session trailer
	// names: the session that made it, wherever the segment was worked.
	Session string `json:"session,omitempty"`
}

type AnchoredSegment struct {
	AnchoredRange
	ClosesTurn bool             `json:"closes_turn"`
	Commits    []AnchoredCommit `json:"commits"`
	// Origin is where the segment was worked.
	Origin *AnchoredOrigin `json:"origin,omitempty"`
}

// AnchoredPlace names a worktree by its folder name only. The full path stays
// on this computer.
type AnchoredPlace struct {
	Worktree string           `json:"worktree"`
	Branch   string           `json:"branch,omitempty"`
	Removed  bool             `json:"removed,omitempty"`
	Rule     SessionPlaceRule `json:"rule"`
}

type AnchoredUncommitted struct {
	AnchoredRange
	// Turns says where each turn of the part begins among the session's own
	// records and in its content document.
	Turns    []AnchoredTurnMark `json:"turns,omitempty"`
	Places   []AnchoredPlace    `json:"places"`
	Unplaced bool               `json:"unplaced"`
	// Origin is where the part was worked.
	Origin *AnchoredOrigin `json:"origin,omitempty"`
}

// AnchoredTurnMark is where one turn of the uncommitted part begins. The
// server uses the marks to tell which turns had begun when a branch was
// pushed.
type AnchoredTurnMark struct {
	FirstOrdinal int    `json:"first_ordinal"`
	FirstEvent   int    `json:"first_event,omitempty"`
	StartedAt    string `json:"started_at,omitempty"`
}

// AnchoredSpawn says where in the parent a session was spawned: the parent's
// record and its position among the parent's own records. The position lets
// the server find the parent's segment whenever the parent is cut again.
type AnchoredSpawn struct {
	AtRecord  string         `json:"at_record"`
	AtOrdinal int            `json:"at_ordinal"`
	Rule      SpawnPointRule `json:"rule"`
	// CallID is the parent's tool call that spawned the session, as the
	// parent's conversation names it, so that the call can be linked to the
	// session. Only with rule tool-call.
	CallID string `json:"call_id,omitempty"`
}

// NamesConversation reports whether the report names a document of its
// conversation. A report the server took without its conversation holds the
// identifiers of its records, and none of what they say.
func (b AnchoredSessionBody) NamesConversation() bool {
	if b.Content == nil {
		return false
	}
	for _, part := range b.Content.Parts {
		if part.Doc != "" {
			return true
		}
	}
	return false
}

// WithoutSpawnCall is the body without the spawning call's identifier: what
// a server from before that field takes.
func (b AnchoredSessionBody) WithoutSpawnCall() AnchoredSessionBody {
	if b.Spawn != nil && b.Spawn.CallID != "" {
		spawn := *b.Spawn
		spawn.CallID = ""
		b.Spawn = &spawn
	}
	return b
}

// NamesOrigin reports whether the report says where any of it was worked or
// which session made a commit: what a server from before those fields
// refuses.
func (b AnchoredSessionBody) NamesOrigin() bool {
	if b.Uncommitted != nil && b.Uncommitted.Origin != nil {
		return true
	}
	for _, segment := range b.Segments {
		if segment.Origin != nil {
			return true
		}
		for _, commit := range segment.Commits {
			if commit.Session != "" {
				return true
			}
		}
	}
	return false
}

// NamesHeldWork reports whether a segment of the body ends at a commit linked
// by the files it holds (SegmentLinkHeldWork).
func (b AnchoredSessionBody) NamesHeldWork() bool {
	for _, segment := range b.Segments {
		for _, commit := range segment.Commits {
			if commit.Rule == SegmentLinkHeldWork {
				return true
			}
		}
	}
	return false
}

// WithoutOrigin is the body without where it was worked: what a server from
// before those fields takes.
func (b AnchoredSessionBody) WithoutOrigin() AnchoredSessionBody {
	if !b.NamesOrigin() {
		return b
	}
	segments := make([]AnchoredSegment, len(b.Segments))
	for index, segment := range b.Segments {
		segment.Origin = nil
		commits := make([]AnchoredCommit, len(segment.Commits))
		for at, commit := range segment.Commits {
			commit.Session = ""
			commits[at] = commit
		}
		segment.Commits = commits
		segments[index] = segment
	}
	b.Segments = segments
	if b.Uncommitted != nil {
		part := *b.Uncommitted
		part.Origin = nil
		b.Uncommitted = &part
	}
	return b
}

type AnchoredAgentCall struct {
	Tool   string   `json:"tool"`
	From   string   `json:"from"`
	To     []string `json:"to"`
	Status string   `json:"status,omitempty"`
	At     string   `json:"at,omitempty"`
	Record string   `json:"record,omitempty"`
}

// AnchoredSessionBody is what the server stores for one session. It replaces
// the session's earlier report as a whole.
type AnchoredSessionBody struct {
	RuleVersion int  `json:"rule_version"`
	Sub         bool `json:"sub"`
	// Title is the title the session has in its tool, when the tool's records
	// give one.
	Title         *SessionTitle        `json:"title,omitempty"`
	Parent        string               `json:"parent,omitempty"`
	Spawn         *AnchoredSpawn       `json:"spawn,omitempty"`
	Scope         SessionScopeRule     `json:"scope"`
	Machine       string               `json:"machine,omitempty"`
	StartedAt     string               `json:"started_at,omitempty"`
	EndedAt       string               `json:"ended_at,omitempty"`
	Records       int                  `json:"records"`
	Commands      int                  `json:"commands"`
	CopiedRecords int                  `json:"copied_records"`
	CopiedFrom    []string             `json:"copied_from,omitempty"`
	FileCopies    int                  `json:"file_copies,omitempty"`
	Segments      []AnchoredSegment    `json:"segments"`
	Uncommitted   *AnchoredUncommitted `json:"uncommitted,omitempty"`
	// Said says from where on what was said is known to be new.
	Said       []AnchoredSaidMark  `json:"said,omitempty"`
	AgentCalls []AnchoredAgentCall `json:"agent_calls,omitempty"`
	Content    *AnchoredContent    `json:"content,omitempty"`
}

// Last names the last document of the conversation, the one that is another
// when the session goes on.
func (c AnchoredContent) Last() ContentHash {
	if len(c.Parts) == 0 {
		return ""
	}
	return c.Parts[len(c.Parts)-1].Doc
}

// AttachContent names the documents of the conversation in the report, in
// order, and places every range in it. first and count give, for each range
// in order (the segments, then the uncommitted part turn by turn), where it
// starts in the conversation and how many events it holds. said gives the same
// for the marks of what was said when (PlaceSaid); each mark of the report has
// to be among them.
func (b *AnchoredSessionBody) AttachContent(parts []AnchoredContentPart, first, count []int, said []AnchoredSaidMark) bool {
	if len(parts) == 0 {
		return false
	}
	marks := slices.Clone(b.Said)
	for index, mark := range marks {
		at, placed := slices.BinarySearchFunc(said, mark.FirstOrdinal, func(mark AnchoredSaidMark, ordinal int) int { return mark.FirstOrdinal - ordinal })
		if !placed {
			return false
		}
		marks[index].FirstEvent = said[at].FirstEvent
	}
	segments, turns := len(b.Segments), 0
	if b.Uncommitted != nil {
		turns = len(b.Uncommitted.Turns)
		if turns == 0 {
			return false
		}
	}
	if len(first) != segments+turns || len(count) != segments+turns {
		return false
	}
	for index := range b.Segments {
		b.Segments[index].FirstEvent, b.Segments[index].Events = first[index], count[index]
	}
	if b.Uncommitted != nil {
		b.Uncommitted.FirstEvent, b.Uncommitted.Events = first[segments], 0
		for turn := range b.Uncommitted.Turns {
			b.Uncommitted.Turns[turn].FirstEvent = first[segments+turn]
			b.Uncommitted.Events += count[segments+turn]
		}
	}
	b.Said = marks
	content := &AnchoredContent{Parts: append([]AnchoredContentPart(nil), parts...)}
	for _, part := range parts {
		content.Events += part.Events
	}
	b.Content = content
	return true
}

// AnchoredSessionUpload is one session's report and the key it is stored under.
type AnchoredSessionUpload struct {
	Provider  ProviderKind
	SessionID string
	Body      AnchoredSessionBody
}

// AnchoredSessionReceipt is the server's answer to one upload. Changed is
// false when the server already held the same report.
type AnchoredSessionReceipt struct {
	Revision int64       `json:"revision"`
	BodyHash ContentHash `json:"body_hash"`
	Changed  bool        `json:"changed"`
	// SendAgain names the sessions spawned in this one whose spawn point the
	// server does not know any more with this report: nothing of them is open
	// by it until their reports are sent once more, unchanged or not.
	SendAgain []string `json:"send_again,omitempty"`
	// WithoutSpawnCall is set, by this computer and never by the server,
	// when the server took the report only without the spawning call's
	// identifier: what it stored is Body.WithoutSpawnCall().
	WithoutSpawnCall bool `json:"-"`
	// WithoutOrigin is set, by this computer and never by the server, when
	// the server took the report only without where it was worked: what it
	// stored is Body.WithoutOrigin().
	WithoutOrigin bool `json:"-"`
	// WithoutTitle is set, by this computer and never by the server, when the
	// server took the report only without the session's title: what it stored
	// is Body.WithoutTitle().
	WithoutTitle bool `json:"-"`
	// WithoutSaid is set, by this computer and never by the server, when the
	// server took the report only without the marks of what was said when: what
	// it stored is Body.WithoutSaid().
	WithoutSaid bool `json:"-"`
	// RestShown is true when the uploader shows teammates of the repository
	// what is not pushed yet. A server that knows no such choice says nothing.
	RestShown bool `json:"rest_shown,omitempty"`
}

// LeftOut reports whether the server took the report only without a field it
// does not know, so that what it stored is Sent.
func (r AnchoredSessionReceipt) LeftOut() bool {
	return r.WithoutSpawnCall || r.WithoutOrigin || r.WithoutTitle || r.WithoutSaid
}

// Sent is the body the server stored when it took upload with this receipt.
func (r AnchoredSessionReceipt) Sent(body AnchoredSessionBody) AnchoredSessionBody {
	if r.WithoutSpawnCall {
		body = body.WithoutSpawnCall()
	}
	if r.WithoutOrigin {
		body = body.WithoutOrigin()
	}
	if r.WithoutTitle {
		body = body.WithoutTitle()
	}
	if r.WithoutSaid {
		body = body.WithoutSaid()
	}
	return body
}

// AnchoredUploadPlan is everything one run uploads, and what it leaves out.
type AnchoredUploadPlan struct {
	Uploads []AnchoredSessionUpload
	// CallsWithoutSender counts agent calls whose sender is not a session of
	// this repository. A call is uploaded with the session that recorded it,
	// so these are not uploaded.
	CallsWithoutSender int
}

func anchoredCommitTime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).UTC().Format(time.RFC3339)
}

// BuildAnchoredUploadPlan turns a segment report into one upload per session.
// It adds nothing to the report: ranges get the ordinals their record counts
// imply, commits get the facts Git recorded for them, and worktrees are
// reduced to their folder names.
//
// maskSubject masks the secrets in a commit's subject. Without it, the
// subjects are left out.
//
// place is what the run knows of where it runs: each range is sent with where
// it was worked (anchoredOrigin).
func BuildAnchoredUploadPlan(report SegmentReport, commits []RecordedCommit, maskSubject func(string) string, machine string, place UploadingPlace) AnchoredUploadPlan {
	facts := make(map[string]RecordedCommit, len(commits))
	for _, commit := range commits {
		facts[commit.SHA] = commit
	}
	type key struct {
		provider ProviderKind
		id       string
	}
	spawns := make(map[key]SessionSpawn, len(report.Spawns))
	for _, spawn := range report.Spawns {
		spawns[key{spawn.Provider, spawn.Child}] = spawn
	}
	calls := map[key][]AnchoredAgentCall{}
	inReport := make(map[key]struct{}, len(report.Sessions))
	for _, session := range report.Sessions {
		inReport[key{session.Provider, session.ID}] = struct{}{}
	}
	plan := AnchoredUploadPlan{Uploads: make([]AnchoredSessionUpload, 0, len(report.Sessions))}
	for _, call := range report.AgentCalls {
		sender := key{call.Provider, call.From}
		if _, ok := inReport[sender]; !ok {
			plan.CallsWithoutSender++
			continue
		}
		calls[sender] = append(calls[sender], AnchoredAgentCall{Tool: call.Tool, From: call.From, To: append([]string{}, call.To...), Status: call.Status, At: call.At, Record: call.Record})
	}
	for _, session := range report.Sessions {
		body := AnchoredSessionBody{
			RuleVersion: AnchoredSessionRuleVersion, Sub: session.Sub, Parent: session.Parent, Scope: session.Scope, Machine: machine,
			StartedAt: session.StartedAt, EndedAt: session.EndedAt, Records: session.Records, Commands: session.Commands,
			CopiedRecords: session.CopiedRecords, CopiedFrom: append([]string(nil), session.CopiedFrom...), FileCopies: session.FileCopies,
			Segments: make([]AnchoredSegment, 0, len(session.Segments)), Said: session.Said, AgentCalls: calls[key{session.Provider, session.ID}],
		}
		if spawn, ok := spawns[key{session.Provider, session.ID}]; ok && spawn.AtRecord != "" && spawn.AtOrdinal != nil && spawn.Rule != "" {
			body.Spawn = &AnchoredSpawn{AtRecord: spawn.AtRecord, AtOrdinal: *spawn.AtOrdinal, Rule: spawn.Rule}
			if spawn.Rule == SpawnPointToolCall {
				body.Spawn.CallID = spawn.CallID
			}
		}
		next := 0
		span := func(r SegmentRange) AnchoredRange {
			out := AnchoredRange{First: r.First, Last: r.Last, FirstOrdinal: next, LastOrdinal: next + r.Records - 1, Commands: r.Commands, StartedAt: r.StartedAt, EndedAt: r.EndedAt}
			next += r.Records
			return out
		}
		for _, segment := range session.Segments {
			out := AnchoredSegment{AnchoredRange: span(segment.SegmentRange), ClosesTurn: segment.ClosesTurn, Commits: make([]AnchoredCommit, 0, len(segment.Commits)),
				Origin: anchoredOrigin(segment.Origin, session.ID, session.Parent, place)}
			for _, link := range segment.Commits {
				commit := AnchoredCommit{SHA: link.SHA, Rule: link.Rule}
				if fact, ok := facts[link.SHA]; ok {
					commit.CreatedAt, commit.AuthoredAt = anchoredCommitTime(fact.CreatedSec), anchoredCommitTime(fact.AuthoredSec)
					commit.AuthorEmail = fact.AuthorEmail
					if maskSubject != nil {
						// Before the cut, which could leave half a secret.
						commit.Subject = AnchoredCommitSubject(maskSubject(fact.Subject))
					}
					commit.Session = fact.Session
				}
				out.Commits = append(out.Commits, commit)
			}
			body.Segments = append(body.Segments, out)
		}
		if part := session.Uncommitted; part != nil {
			out := AnchoredUncommitted{AnchoredRange: span(part.SegmentRange), Places: make([]AnchoredPlace, 0, len(part.Places)), Unplaced: part.Unplaced,
				Origin: anchoredOrigin(part.Origin, session.ID, session.Parent, place)}
			for _, turn := range part.Turns {
				out.Turns = append(out.Turns, AnchoredTurnMark{FirstOrdinal: turn.Ordinal, StartedAt: turn.StartedAt})
			}
			seen := map[AnchoredPlace]struct{}{}
			for _, place := range part.Places {
				named := AnchoredPlace{Worktree: filepath.Base(place.Worktree), Branch: place.Branch, Removed: place.Removed, Rule: place.Rule}
				// Two worktrees with one folder name are one name on the server.
				if _, dup := seen[named]; dup {
					continue
				}
				seen[named] = struct{}{}
				out.Places = append(out.Places, named)
			}
			body.Uncommitted = &out
		}
		plan.Uploads = append(plan.Uploads, AnchoredSessionUpload{Provider: session.Provider, SessionID: session.ID, Body: body})
	}
	return plan
}

// HoldsPlace reports whether a position in next, the report built now of a
// session, names the same record in b, the one the server holds of it, as far
// as the two tell: next has no fewer records, and the range that holds the
// position in b begins with the same record at the same position in next. A
// segment, which others can read once it is pushed, has to be the same to its
// end too, and an uncommitted part has to have the same turns up to there.
func (b AnchoredSessionBody) HoldsPlace(next AnchoredSessionBody, ordinal int) bool {
	holding := func(body AnchoredSessionBody) (held AnchoredRange, turns []AnchoredTurnMark, segment, ok bool) {
		for _, segment := range body.Segments {
			if ordinal >= segment.FirstOrdinal && ordinal <= segment.LastOrdinal {
				return segment.AnchoredRange, nil, true, true
			}
		}
		if part := body.Uncommitted; part != nil && ordinal >= part.FirstOrdinal && ordinal <= part.LastOrdinal {
			for _, turn := range part.Turns {
				if turn.FirstOrdinal <= ordinal {
					turns = append(turns, turn)
				}
			}
			return part.AnchoredRange, turns, false, true
		}
		return AnchoredRange{}, nil, false, false
	}
	was, before, segment, held := holding(b)
	is, now, cut, holds := holding(next)
	if !held || !holds || next.Records < b.Records || was.First != is.First || was.FirstOrdinal != is.FirstOrdinal {
		return false
	}
	if segment {
		return was.Last == is.Last && was.LastOrdinal == is.LastOrdinal
	}
	return cut || slices.EqualFunc(before, now, func(a, b AnchoredTurnMark) bool {
		// The server writes a time without the zeros at its end.
		at, _ := time.Parse(time.RFC3339Nano, a.StartedAt)
		again, _ := time.Parse(time.RFC3339Nano, b.StartedAt)
		return a.FirstOrdinal == b.FirstOrdinal && at.Equal(again)
	})
}

// HeldAfterLastCommit reports whether what the session holds after its last
// commit, or all of it when it made none, is work its person may want to
// commit, as only they can read it until then. It goes by the limits of the web's On Hold list: a part whose last
// record is under an hour old is still being worked on, and one of 14 days or
// more was set aside. A sub-session opens with its parent, and a single turn
// that ran no command, such as a closing question, is not worth a word.
func (b AnchoredSessionBody) HeldAfterLastCommit(now time.Time) bool {
	part := b.Uncommitted
	if part == nil || b.Sub || len(part.Turns) < 2 && part.Commands == 0 {
		return false
	}
	ended, err := time.Parse(time.RFC3339Nano, cmp.Or(part.EndedAt, b.EndedAt))
	age := now.Sub(ended)
	return err == nil && age >= time.Hour && age < 14*24*time.Hour
}

// ValidAnchoredSessionID reports whether a tool's session identifier can be
// used as a key on the server. One that cannot is reported, never rewritten.
func ValidAnchoredSessionID(id string) bool {
	if id == "" || len(id) > 128 || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// SegmentPushState is what happened to one session's report.
type SegmentPushState string

const (
	SegmentPushStored    SegmentPushState = "stored"
	SegmentPushUnchanged SegmentPushState = "unchanged"
	SegmentPushRefused   SegmentPushState = "refused"
	// SegmentPushRemoved means the session was removed from the server and
	// not allowed again: nothing of it was read back or sent.
	SegmentPushRemoved SegmentPushState = "removed"
	// SegmentPushKept means this run could not upload the session's
	// conversation, and the server kept its earlier report and conversation
	// rather than take a report without it. The next run tries again.
	SegmentPushKept SegmentPushState = "kept"
	// SegmentPushProtected means the server holds a report of the session
	// with records the tool's files on this computer no longer have, and
	// this run did not replace it: nothing of the session was sent. Only a
	// person who names the session and asks for it replaces that report.
	SegmentPushProtected SegmentPushState = "protected"
)

// SegmentContentState is what happened to the conversation of one session.
type SegmentContentState string

const (
	// SegmentContentStored: the content document is on the server and the
	// report names it.
	SegmentContentStored SegmentContentState = "stored"
	// SegmentContentNone: the session's own records hold no conversation.
	SegmentContentNone SegmentContentState = "none"
	// SegmentContentNotUploaded: the report was uploaded without content.
	SegmentContentNotUploaded SegmentContentState = "not-uploaded"
)

type SegmentPushSession struct {
	Provider ProviderKind     `json:"provider"`
	ID       string           `json:"id"`
	State    SegmentPushState `json:"state"`
	Revision int64            `json:"revision,omitempty"`
	Reason   string           `json:"reason,omitempty"`
	// Content is empty when this run uploads no content at all.
	Content       SegmentContentState `json:"content,omitempty"`
	ContentReason string              `json:"content_reason,omitempty"`
	// Summaries counts the summaries this run stored for the session's
	// commits. SummaryReason says why one was not stored.
	Summaries     int    `json:"summaries,omitempty"`
	SummaryReason string `json:"summary_reason,omitempty"`
	// Usage is what happened to the session's token usage; empty when the
	// run sends none for it.
	Usage SegmentUsageState `json:"usage,omitempty"`
	// Lacking is what the server's report holds that the tool's files on
	// this computer no longer have: why a protected session was not sent,
	// or what a replacement a person asked for dropped from the server.
	Lacking *RecordsLacking `json:"lacking,omitempty"`
}

// SegmentPushResult lists every session of the report with what happened to
// it, and what the report itself could not cover.
type SegmentPushResult struct {
	Version int `json:"version"`
	// Automatic is true for a run nobody asked for. Such a run leaves out
	// BeforeAutomatic sessions: all their records lie before automatic
	// reading began in this repository.
	Automatic       bool `json:"automatic,omitempty"`
	BeforeAutomatic int  `json:"before_automatic,omitempty"`
	Stored          int  `json:"stored"`
	Unchanged       int  `json:"unchanged"`
	Refused         int  `json:"refused"`
	// Paused counts, among Refused, the sessions an automatic run did not
	// send at all because the server refused their report before for a
	// reason another upload meets again (PausedByRefusal). Nothing of them
	// was uploaded.
	Paused int `json:"paused,omitempty"`
	// Removed counts sessions that were removed from the server and are
	// therefore not sent. It is no failure.
	Removed int `json:"removed,omitempty"`
	// Kept counts sessions whose conversation could not be uploaded in this
	// run, so the server kept their earlier report and conversation. It is
	// no failure: the next run tries again.
	Kept int `json:"kept,omitempty"`
	// Busy counts, among Kept, the sessions a run a person started left
	// because another cxt on this computer was uploading them for longer
	// than the run waits. Nothing of them was sent: the run fails, so that
	// a script knows to run it again.
	Busy int `json:"busy,omitempty"`
	// Protected counts sessions whose report on the server holds records
	// the tool's files on this computer no longer have, and which were
	// therefore not sent. It is no failure, and stops no other session.
	Protected int `json:"protected,omitempty"`
	// ContentNotUploaded counts sessions whose report went up without their
	// conversation; each one says why.
	ContentNotUploaded int `json:"content_not_uploaded"`
	// AfterLastCommit counts, in a run a person asked for, the sessions
	// whose report is on the server and which hold conversation that waits to
	// be committed (HeldAfterLastCommit) and that no teammate may be shown
	// before. The run does not know which of them are archived on the server.
	// CommitToNote is set when one of them made a commit, where a note can be
	// written.
	AfterLastCommit int  `json:"after_last_commit,omitempty"`
	CommitToNote    bool `json:"-"`
	// RestShown is set when the server answered that the person shows
	// teammates here what is not pushed yet.
	RestShown bool `json:"rest_shown,omitempty"`
	// Summaries counts the summaries this run stored: one for a session at
	// each commit it made. It is absent when the run writes no summaries.
	Summaries int                  `json:"summaries,omitempty"`
	Sessions  []SegmentPushSession `json:"sessions"`
	// Unread records exist but were not read, so no report covers them.
	Unread []UnreadSessionRecord `json:"unread"`
	// AgentCallsWithoutSender were recorded by a session outside this
	// repository and are uploaded with no session.
	AgentCallsWithoutSender int `json:"agent_calls_without_sender"`
	// Branches is absent when this run does not handle branch IDs.
	Branches *SegmentPushBranches `json:"branches,omitempty"`
	// Worktrees is absent when this run does not report the worktree list.
	Worktrees *SegmentPushWorktrees `json:"worktrees,omitempty"`
	// LocalRecords is absent when this run keeps no copy of what it sends.
	LocalRecords *SegmentPushLocalRecords `json:"local_records,omitempty"`
	// Usage is absent when this run sends no token usage.
	Usage *SegmentPushUsage `json:"usage,omitempty"`
	// SendAgain names sessions the server asks for once more
	// (AnchoredSessionReceipt) that were not sent: only sending a copy again
	// leaves them.
	SendAgain []SessionUploadKey `json:"send_again,omitempty"`
	// NotFound names sessions the run was asked for that the tools' records
	// on this computer do not hold. It is set only by a run for named
	// sessions.
	NotFound []SessionUploadKey `json:"not_found,omitempty"`
}

// SegmentPushLocalRecords says what a run kept in the repository's .cxt
// folder: for each session the report and the conversation as they were sent
// and a log of the uploads. Keeping them never stops the run: a failure is
// said here and the next run tries again.
type SegmentPushLocalRecords struct {
	// Kept counts the sessions whose record is up to date after this run.
	Kept int `json:"kept"`
	// NotKept says why a record was not written.
	NotKept string `json:"not_kept,omitempty"`
}

// SegmentPushBranches says what a run did about branch IDs. They are handled
// before the sessions and never stop them: a failure is said here and the
// next run tries again.
type SegmentPushBranches struct {
	// WithID counts the repository's branches that have an ID after this run;
	// Assigned of them got theirs in this run.
	WithID   int `json:"with_id"`
	Assigned int `json:"assigned"`
	// OnOrigin counts those Git's records show on origin; Registered of them
	// the server now knows.
	OnOrigin   int `json:"on_origin"`
	Registered int `json:"registered"`
	// NotAssigned and NotRegistered say why a step did not happen.
	NotAssigned   string `json:"not_assigned,omitempty"`
	NotRegistered string `json:"not_registered,omitempty"`
}

// AnchoredCommitSubjectLimit bounds a commit subject in a report, in bytes.
// The server keeps the subjects it reads from the hosting provider to the
// same length, cut the same way, so that a copy of a commit is still found by
// its author time, author and subject.
const AnchoredCommitSubjectLimit = 1024

// AnchoredCommitSubject cuts a subject to the limit at the start of a
// character.
func AnchoredCommitSubject(subject string) string {
	if len(subject) <= AnchoredCommitSubjectLimit {
		return subject
	}
	cut := AnchoredCommitSubjectLimit
	for cut > 0 && !utf8.RuneStart(subject[cut]) {
		cut--
	}
	return subject[:cut]
}

// WithSubjects is the report with every commit's subject changed by mask, and
// whether that changed any. The report it is called on stays as it was.
func (b AnchoredSessionBody) WithSubjects(mask func(string) string) (AnchoredSessionBody, bool) {
	changed := false
	segments := append([]AnchoredSegment(nil), b.Segments...)
	for index := range segments {
		commits := append([]AnchoredCommit(nil), segments[index].Commits...)
		for at := range commits {
			if masked := AnchoredCommitSubject(mask(commits[at].Subject)); masked != commits[at].Subject {
				commits[at].Subject, changed = masked, true
			}
		}
		segments[index].Commits = commits
	}
	if !changed {
		return b, false
	}
	b.Segments = segments
	return b, true
}

// AnchoredSessionRemoval says that a session was removed from the server.
// While it stands the server takes no report for the session. ByYou is false
// when someone who manages the repository removed it.
type AnchoredSessionRemoval struct {
	Provider  ProviderKind `json:"provider"`
	SessionID string       `json:"session_id"`
	RemovedAt string       `json:"removed_at"`
	ByYou     bool         `json:"by_you"`
}
