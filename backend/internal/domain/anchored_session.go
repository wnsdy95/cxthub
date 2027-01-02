package domain

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// An anchored session is one coding-agent session as its uploader's CLI read it
// from the records the tools and Git left behind: where the session is cut at
// the commits it made, which rule linked each commit, where the uncommitted
// part was worked on, and which session spawned it.
//
// The CLI computes the cut points, because only it can read the session
// records and the local repository. The server stores them as reported and
// replaces a session's report as a whole when the CLI reads again. Whatever
// depends on the hosting provider is derived on the server from this report;
// the report itself never claims it.

const (
	// AnchoredSessionRuleVersion is the version of the linking and cutting
	// rules this server understands.
	AnchoredSessionRuleVersion = 1

	AnchoredLinkPrintedNumber = "printed-number"
	AnchoredLinkFolderAndTime = "same-folder-and-time"
	// AnchoredLinkHeldWork links a commit no session made to the turns of a
	// session whose writing calls named only files the commit changed: the
	// work was committed later, by hand or by another tool.
	AnchoredLinkHeldWork = "holds-written-files"

	AnchoredScopeFolder    = "working-folder"
	AnchoredScopeOriginURL = "origin-url"

	AnchoredSpawnToolCall  = "tool-call"
	AnchoredSpawnStartTime = "start-time"

	AnchoredPlaceRecorded      = "recorded-by-tool"
	AnchoredPlaceHeadLog       = "head-log"
	AnchoredPlaceCurrentBranch = "current-branch"
	AnchoredPlaceRemovedFolder = "folder-no-longer-a-worktree"

	// AnchoredSessionBodyLimit bounds one uploaded report.
	AnchoredSessionBodyLimit = 4 << 20

	anchoredSegmentLimit   = 20000
	anchoredCommitLimit    = 256
	anchoredPlaceLimit     = 256
	anchoredAgentCallLimit = 50000
	anchoredCopiedLimit    = 256
	anchoredNameLimit      = 256
	anchoredEventLimit     = 100_000_000
	// anchoredContentPartLimit bounds the documents of one conversation.
	anchoredContentPartLimit = 4096
	anchoredTurnLimit        = 20000
)

var (
	anchoredSessionID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	anchoredCommitSHA = regexp.MustCompile(`^[0-9a-f]{40}(?:[0-9a-f]{24})?$`)
)

// AnchoredRange names a part of one session by the tool's own first and last
// record identifiers and by their positions among the session's own records.
type AnchoredRange struct {
	First        string     `json:"first"`
	Last         string     `json:"last"`
	FirstOrdinal int        `json:"first_ordinal"`
	LastOrdinal  int        `json:"last_ordinal"`
	Commands     int        `json:"commands"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	// FirstEvent and Events place the range in the session's content
	// document. Both are zero when the report names no content.
	FirstEvent int `json:"first_event,omitempty"`
	Events     int `json:"events,omitempty"`
}

// AnchoredContent names the documents that hold the conversation of the
// session's own records, each stored once, in the order of the ranges. The
// conversation is the events of the parts one after another, and Events is
// how many that is. A session that goes on gets a further part, or another
// last part; the parts before it stay the documents they were.
type AnchoredContent struct {
	Events int                   `json:"events"`
	Parts  []AnchoredContentPart `json:"parts,omitempty"`
}

// AnchoredContentPart is one document of a session's conversation and how
// many events it holds. It is an ordinary repository document, so its bytes
// are verified, counted and read the way every document is.
type AnchoredContentPart struct {
	Doc      ContentHash      `json:"doc"`
	Identity DocumentIdentity `json:"identity,omitempty"`
	Events   int              `json:"events"`
}

// Docs lists the documents of the parts, in order.
func (c *AnchoredContent) Docs() []ContentHash {
	if c == nil {
		return nil
	}
	docs := make([]ContentHash, len(c.Parts))
	for index, part := range c.Parts {
		docs[index] = part.Doc
	}
	return docs
}

// AnchoredCommit is a commit a segment ends at. The author time, author and
// subject are what a rebase or cherry-pick keeps, so the server can find the
// commit's copies without the uploader's repository.
type AnchoredCommit struct {
	SHA         string     `json:"sha"`
	Rule        string     `json:"rule"`
	CreatedAt   *time.Time `json:"created_at,omitempty"`
	AuthoredAt  *time.Time `json:"authored_at,omitempty"`
	AuthorEmail string     `json:"author_email,omitempty"`
	Subject     string     `json:"subject,omitempty"`
	// Session is the cloud session the commit's Claude-Session trailer
	// names: the session that made the commit, wherever the segment was
	// worked. The trailer is in the commit message, so it says nothing the
	// commit does not.
	Session string `json:"session,omitempty"`
}

// AnchoredSegment is the part of a session that ends at one or more commits.
type AnchoredSegment struct {
	AnchoredRange
	ClosesTurn bool             `json:"closes_turn"`
	Commits    []AnchoredCommit `json:"commits"`
	// Origin is where the segment was worked, as the uploader's CLI read it;
	// absent in a report from before it was read.
	Origin *AnchoredOrigin `json:"origin,omitempty"`
	// Hidden is set only in what another account reads: the segment keeps its
	// place, so segment numbers mean the same to everyone, and says nothing
	// else. A report never carries it.
	Hidden bool `json:"hidden,omitempty"`
	// MembersOnly and BeforeHidden are set only in what a teammate of the
	// uploader reads (TeammateView): the segment is read, or its end is, only
	// because its author shows what is not pushed yet, and its beginning is
	// not shown. A report never carries them.
	MembersOnly  bool `json:"members_only,omitempty"`
	BeforeHidden bool `json:"before_hidden,omitempty"`
}

// AnchoredPlace is a worktree and branch an uncommitted part passed through.
// Only the worktree's name is reported, never its path.
type AnchoredPlace struct {
	Worktree string `json:"worktree"`
	Branch   string `json:"branch,omitempty"`
	Removed  bool   `json:"removed,omitempty"`
	Rule     string `json:"rule"`
}

// AnchoredUncommitted is the part of a session after its last commit.
type AnchoredUncommitted struct {
	AnchoredRange
	// Turns says where each turn of the part begins, in order. The part is
	// not cut at them, and no turn opens by its mark: the uploader's own
	// summary counts by them the turns after what is open of the part. A
	// report may leave them out.
	Turns    []AnchoredTurnMark `json:"turns,omitempty"`
	Places   []AnchoredPlace    `json:"places"`
	Unplaced bool               `json:"unplaced"`
	// Origin is where the part was worked, as for a segment.
	Origin *AnchoredOrigin `json:"origin,omitempty"`
	// Partial is set only in what another account reads: the part is open up
	// to here and goes on. A report never carries it.
	Partial bool `json:"partial,omitempty"`
	// MembersOnly and BeforeHidden are as for a segment. With Partial,
	// MembersOnly says that a later end of the part is shown as well, where
	// Shown says.
	MembersOnly  bool `json:"members_only,omitempty"`
	BeforeHidden bool `json:"before_hidden,omitempty"`
}

// Where a segment was worked: a cloud session (Claude Code on the web), Claude
// Code on a computer of the user's, Codex, or a place its records do not
// name.
const (
	AnchoredOriginCloud   = "cloud"
	AnchoredOriginLocal   = "local"
	AnchoredOriginCodex   = "codex"
	AnchoredOriginUnknown = "unknown"
)

// anchoredCloudSession is the address of a Claude Code session on the web,
// the only link a report may carry.
var anchoredCloudSession = regexp.MustCompile(`^https://claude\.ai/code/session_[A-Za-z0-9]{1,64}$`)

// ValidAnchoredCloudSession reports whether link is the address of a Claude
// Code session on the web.
func ValidAnchoredCloudSession(link string) bool { return anchoredCloudSession.MatchString(link) }

// AnchoredOrigin is where a segment, or the part after the last commit, was
// worked. Session is the cloud session's address, given only for a cloud
// part whose session uploaded it. Computer is the name of the computer, given
// only for a local or Codex part, and only when its user chose to share it;
// like the machine label it is the uploader's alone.
type AnchoredOrigin struct {
	Kind     string `json:"kind"`
	Session  string `json:"session,omitempty"`
	Computer string `json:"computer,omitempty"`
}

func (o *AnchoredOrigin) validate(what string) error {
	if o == nil {
		return nil
	}
	if !anchoredOneOf(o.Kind, AnchoredOriginCloud, AnchoredOriginLocal, AnchoredOriginCodex, AnchoredOriginUnknown) {
		return anchoredInvalid("%s was worked in an unknown kind of place", what)
	}
	if o.Session != "" && (o.Kind != AnchoredOriginCloud || !ValidAnchoredCloudSession(o.Session)) {
		return anchoredInvalid("%s names a session that is not a cloud session's address", what)
	}
	if o.Computer != "" && (o.Kind == AnchoredOriginCloud || o.Kind == AnchoredOriginUnknown || !anchoredText(o.Computer, anchoredNameLimit, true)) {
		return anchoredInvalid("%s names a computer only as plain text, and only for a part worked on one", what)
	}
	return nil
}

// shared is the origin as another account reads it, anonymous readers too:
// never the computer's name, which is the uploader's alone, and the cloud
// session's address only when one of commits, the part's own, already names
// it in its Claude-Session trailer. The commit message says that much to
// whoever reads the commit; otherwise the address is the uploader's alone.
func (o *AnchoredOrigin) shared(commits []AnchoredCommit) *AnchoredOrigin {
	if o == nil {
		return nil
	}
	out := &AnchoredOrigin{Kind: o.Kind}
	for _, commit := range commits {
		if o.Session != "" && commit.Session == o.Session {
			out.Session = o.Session
		}
	}
	return out
}

func (o *AnchoredOrigin) clone() *AnchoredOrigin {
	if o == nil {
		return nil
	}
	out := *o
	return &out
}

// AnchoredTurnMark is where one turn begins: the position of its first record
// among the session's own records, where that is in the content document, and
// the record's time.
type AnchoredTurnMark struct {
	FirstOrdinal int        `json:"first_ordinal"`
	FirstEvent   int        `json:"first_event,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
}

// AnchoredSpawn says where in the parent session this session was spawned:
// the parent's record and its position among the parent's own records. The
// position, not a segment number, is reported, so the parent's segment can be
// found again whenever the parent is cut differently.
type AnchoredSpawn struct {
	AtRecord  string `json:"at_record"`
	AtOrdinal int    `json:"at_ordinal"`
	Rule      string `json:"rule"`
	// CallID is the parent's tool call that spawned this session, as the
	// parent's conversation names it, when the spawn point is that call. It
	// is an identifier the coding tool gave the call, as the record is one it
	// gave the record, and says nothing of what the call asked.
	CallID string `json:"call_id,omitempty"`
}

// AnchoredAgentCall is one agent-to-agent call the session's tool recorded.
type AnchoredAgentCall struct {
	Tool   string     `json:"tool"`
	From   string     `json:"from"`
	To     []string   `json:"to"`
	Status string     `json:"status,omitempty"`
	At     *time.Time `json:"at,omitempty"`
	Record string     `json:"record,omitempty"`
}

// AnchoredSessionBody is the report a CLI uploads for one session.
type AnchoredSessionBody struct {
	RuleVersion int  `json:"rule_version"`
	Sub         bool `json:"sub"`
	// Title is the title the session has in its tool, when its records give
	// one.
	Title         *AnchoredSessionTitle `json:"title,omitempty"`
	Parent        string                `json:"parent,omitempty"`
	Spawn         *AnchoredSpawn        `json:"spawn,omitempty"`
	Scope         string                `json:"scope"`
	Machine       string                `json:"machine,omitempty"`
	StartedAt     *time.Time            `json:"started_at,omitempty"`
	EndedAt       *time.Time            `json:"ended_at,omitempty"`
	Records       int                   `json:"records"`
	Commands      int                   `json:"commands"`
	CopiedRecords int                   `json:"copied_records"`
	CopiedFrom    []string              `json:"copied_from,omitempty"`
	FileCopies    int                   `json:"file_copies,omitempty"`
	Segments      []AnchoredSegment     `json:"segments"`
	Uncommitted   *AnchoredUncommitted  `json:"uncommitted,omitempty"`
	// Said tells from which places on the session is known to be new.
	Said       []AnchoredSaidMark  `json:"said,omitempty"`
	AgentCalls []AnchoredAgentCall `json:"agent_calls,omitempty"`
	Content    *AnchoredContent    `json:"content,omitempty"`
	// Shown is set only in what the server answers: the end of the session
	// that teammates read before it is pushed. A report never carries it.
	Shown *AnchoredShown `json:"shown,omitempty"`
}

// AnchoredSession is a stored report with what the server attached to it.
type AnchoredSession struct {
	RepoID    ContentHash         `json:"repo_id"`
	Provider  ProviderKind        `json:"provider"`
	SessionID string              `json:"session_id"`
	Uploader  string              `json:"uploader"`
	Revision  int64               `json:"revision"`
	BodyHash  ContentHash         `json:"body_hash"`
	CreatedAt time.Time           `json:"created_at"`
	UpdatedAt time.Time           `json:"updated_at"`
	Body      AnchoredSessionBody `json:"body"`
	// ClockAhead is the most the earlier reports of the session seemed to end
	// after they arrived (SeenAhead). Only the server keeps it.
	ClockAhead time.Duration `json:"-"`
	// ArchivedAt is set while the session is archived. An archived session
	// is left out of every list, search and read along a branch, and is
	// opened only from the list of archived sessions. ArchivedBy is the
	// account that archived it; another account is not told which.
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	ArchivedBy string     `json:"archived_by,omitempty"`
}

// Archived reports whether the session is archived.
func (s AnchoredSession) Archived() bool { return s.ArchivedAt != nil }

// AnchoredSessionArchive answers a request to archive or restore a session.
type AnchoredSessionArchive struct {
	Archived   bool       `json:"archived"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
}

// AnchoredSessionSummary lists a stored report without its ranges: what a
// list of sessions, commits, worktrees and branches is drawn from. The ranges
// and the agent calls stay in the report itself.
type AnchoredSessionSummary struct {
	Provider    ProviderKind                `json:"provider"`
	SessionID   string                      `json:"session_id"`
	Title       *AnchoredSessionTitle       `json:"title,omitempty"`
	Parent      string                      `json:"parent,omitempty"`
	Sub         bool                        `json:"sub"`
	Revision    int64                       `json:"revision"`
	BodyHash    ContentHash                 `json:"body_hash"`
	Records     int                         `json:"records"`
	Commands    int                         `json:"commands"`
	Segments    int                         `json:"segments"`
	Machine     string                      `json:"machine,omitempty"`
	StartedAt   *time.Time                  `json:"started_at,omitempty"`
	EndedAt     *time.Time                  `json:"ended_at,omitempty"`
	Content     bool                        `json:"content"`
	Commits     []AnchoredSummaryCommit     `json:"commits"`
	Uncommitted *AnchoredSummaryUncommitted `json:"uncommitted,omitempty"`
	SpawnedIn   *AnchoredSummarySpawn       `json:"spawned_in,omitempty"`
	// Uploader is the account the session belongs to. Shared is true when
	// that is not the caller: the summary then holds only what is open.
	Uploader string `json:"uploader"`
	Shared   bool   `json:"shared,omitempty"`
	// UploaderName is the uploader's public handle, given with a session that
	// is not the caller's: not every reader may read the member list.
	UploaderName string `json:"uploader_name,omitempty"`
	// UploaderDisplayName is the name the uploader's profile shows, given
	// with UploaderName.
	UploaderDisplayName string    `json:"uploader_display_name,omitempty"`
	UpdatedAt           time.Time `json:"updated_at"`
	// ArchivedAt is set for an archived session. A list holds archived
	// sessions too, so that the list of archived sessions can be shown;
	// every other view leaves them out.
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	// Shown is the end of the session that teammates read before it is
	// pushed, to a teammate and to the uploader, without its spans.
	Shown *AnchoredShown `json:"shown,omitempty"`
}

// AnchoredSummarySpawn places a spawned session in its parent as the parent is
// cut now: in one of its segments, or in the part after its last commit.
type AnchoredSummarySpawn struct {
	SegmentNo   int    `json:"segment_no,omitempty"`
	Uncommitted bool   `json:"uncommitted,omitempty"`
	Rule        string `json:"rule"`
	// CallID is the parent's tool call that spawned the session, when the
	// report names it: the parent's conversation links that call to this
	// session.
	CallID string `json:"call_id,omitempty"`
	// Open is set only in the uploader's own summaries: whether the parent's
	// record at the spawn point is open to the team, as stored. The session
	// opens as a whole with it.
	Open *bool `json:"open,omitempty"`
}

// AnchoredSummaryCommit is a commit one of the session's segments ends at.
type AnchoredSummaryCommit struct {
	SHA        string     `json:"sha"`
	SegmentNo  int        `json:"segment_no"`
	Rule       string     `json:"rule"`
	Subject    string     `json:"subject,omitempty"`
	CreatedAt  *time.Time `json:"created_at,omitempty"`
	AuthoredAt *time.Time `json:"authored_at,omitempty"`
	// OnRemote and Copies say where the commit is now, from the server's own
	// read of the hosting provider: on the remote itself, or as copies with
	// the same author time, author and subject. OnRemote is absent until the
	// provider was read: nothing is then known to be there, or missing.
	OnRemote *bool    `json:"on_remote,omitempty"`
	Copies   []string `json:"copies,omitempty"`
	// Session is the cloud session the commit's Claude-Session trailer
	// names, and Origin where the segment the commit ends was worked.
	Session string          `json:"session,omitempty"`
	Origin  *AnchoredOrigin `json:"origin,omitempty"`
	// Open, OpenPart and OpensUnstored are set only in the uploader's own
	// summaries. Open says whether the segment the commit ends is open to the
	// team, as what counts of the stored publication says. OpenPart is true
	// when it is not, but some of its records are: a range stored while the
	// session was cut another way covers them, and the team reads that much
	// of the conversation. OpensUnstored is true when the publication rule
	// opens that segment with what the server knows now, but no stored
	// publication does yet: the server failed to store it, or has not run
	// since.
	Open          *bool `json:"open,omitempty"`
	OpenPart      bool  `json:"open_part,omitempty"`
	OpensUnstored bool  `json:"opens_unstored,omitempty"`
	// MembersOnly is set only for a teammate of the uploader: the segment is
	// read only because its author shows what is not pushed yet.
	MembersOnly bool `json:"members_only,omitempty"`
}

// How far the part after the last commit is open, in its uploader's own
// summary: all of it, its beginning up to a record, or none of it.
const (
	AnchoredOpenWhole   = "whole"
	AnchoredOpenPartial = "partial"
	AnchoredOpenNone    = "none"
)

// AnchoredSummaryUncommitted is where the part after the last commit was
// worked on.
type AnchoredSummaryUncommitted struct {
	Commands  int             `json:"commands"`
	StartedAt *time.Time      `json:"started_at,omitempty"`
	EndedAt   *time.Time      `json:"ended_at,omitempty"`
	Places    []AnchoredPlace `json:"places"`
	Unplaced  bool            `json:"unplaced"`
	// Origin is where the part was worked.
	Origin *AnchoredOrigin `json:"origin,omitempty"`
	// The fields below are set only in the uploader's own summaries. Open
	// is AnchoredOpenWhole, AnchoredOpenPartial or AnchoredOpenNone, as what
	// counts of the stored publication says; OpenBy is what opened its
	// beginning, never a range that does not count. The part does not open by
	// a push of a branch it passed through: it opens as a whole with the
	// session, when its parent's spawn point opens, and otherwise only once
	// its work is committed and that commit is pushed. Its beginning can be
	// open while the rest is not when a range stored while the session was
	// cut another way covers it. OpensUnstored is set when the publication
	// rule opens more of the part with what the server knows now than is
	// stored: AnchoredOpenWhole when it opens all of it, AnchoredOpenPartial
	// when only more of its beginning. Of a part open in part, stored or not,
	// HeldTurns counts the turns that begin after what is open, which open
	// once their work is committed and pushed, and HeldFrom is when the first
	// of them began.
	Open          string                     `json:"open,omitempty"`
	OpenBy        *AnchoredPublicationReason `json:"open_by,omitempty"`
	HeldTurns     int                        `json:"held_turns,omitempty"`
	HeldFrom      *time.Time                 `json:"held_from,omitempty"`
	OpensUnstored string                     `json:"opens_unstored,omitempty"`
	// MembersOnly is set only for a teammate of the uploader, as for a commit.
	MembersOnly bool `json:"members_only,omitempty"`
}

// AnchoredCommitSegment is one session's segment that ends at a commit.
type AnchoredCommitSegment struct {
	Provider  ProviderKind `json:"provider"`
	SessionID string       `json:"session_id"`
	// Title is the session's title as the caller may see it.
	Title     *AnchoredSessionTitle `json:"title,omitempty"`
	SegmentNo int                   `json:"segment_no"`
	Rule      string                `json:"rule"`
	Segment   AnchoredSegment       `json:"segment"`
	// Shown says what of the session its uploader shows teammates before it is
	// pushed, and AfterLastCommit where that goes on after this commit. Only a
	// teammate is given them, and nobody when there is none.
	Shown           *AnchoredShown       `json:"shown,omitempty"`
	AfterLastCommit *AnchoredAfterCommit `json:"after_last_commit,omitempty"`
}

// AnchoredAfterCommit is what of a session a teammate reads after one of its
// commits before it is pushed: the events from From up to Until, which is not
// one of them, where the newest turn in it begins, and when the last of it was
// said.
type AnchoredAfterCommit struct {
	From          int       `json:"from"`
	Until         int       `json:"until"`
	LastTurnEvent int       `json:"last_turn_event"`
	LastAt        time.Time `json:"last_at"`
}

// After returns what of the piece comes after a part of the session, nil for
// nothing.
func (p AnchoredPiece) After(part AnchoredRange, body AnchoredSessionBody) *AnchoredAfterCommit {
	from, until := max(p.FirstEvent, part.FirstEvent+part.Events), body.events()
	if from >= until {
		return nil
	}
	return &AnchoredAfterCommit{From: from, Until: until, LastTurnEvent: max(from, p.LastTurnEvent), LastAt: p.LastAt}
}

// AnchoredCommitLink is the stored index entry behind AnchoredCommitSegment.
type AnchoredCommitLink struct {
	Provider  ProviderKind
	SessionID string
	CommitSHA string
	SegmentNo int
	Rule      string
}

// AnchoredSessionReceipt answers an upload. Changed is false when the stored
// report already had the same content. SendAgain, given with a changed one, names
// the sessions spawned in this one, of the same account and tool, whose reports
// name no spawn point, as when it is no longer known (AnchoredMove.Spawned):
// sent once more, they say where it is.
type AnchoredSessionReceipt struct {
	Revision  int64       `json:"revision"`
	BodyHash  ContentHash `json:"body_hash"`
	Changed   bool        `json:"changed"`
	SendAgain []string    `json:"send_again,omitempty"`
	// RestShown is true when the uploader shows teammates what is not pushed
	// yet in this repository.
	RestShown bool `json:"rest_shown,omitempty"`
}

// ValidAnchoredSessionKey reports whether a tool and session identifier can
// name a stored report.
func ValidAnchoredSessionKey(provider ProviderKind, sessionID string) bool {
	return (provider == ProviderClaude || provider == ProviderCodex) && anchoredSessionID.MatchString(sessionID)
}

// AcceptsAnchoredSessionID reports whether a new report may be stored under a
// session identifier, by the rule the CLI goes by. "." and ".." are not
// taken, as they are no names in a path; a report stored under one before
// stays readable (ValidAnchoredSessionKey).
func AcceptsAnchoredSessionID(id string) bool {
	return anchoredSessionID.MatchString(id) && id != "." && id != ".."
}

// ValidAnchoredCommitSHA reports whether sha is a full commit number.
func ValidAnchoredCommitSHA(sha string) bool { return anchoredCommitSHA.MatchString(sha) }

// anchoredCommitBeginning is the beginning of a commit's number, or all of
// it: seven digits are what Git prints at least.
var anchoredCommitBeginning = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// NormalizeAnchoredCommit returns a commit's number, or the beginning of one,
// as it is compared: without surrounding space and in lower case.
func NormalizeAnchoredCommit(raw string) (string, error) {
	digits := strings.ToLower(strings.TrimSpace(raw))
	if !anchoredCommitBeginning.MatchString(digits) {
		return "", fmt.Errorf("%w: a commit is named by its number, or by the first 7 or more digits of it", ErrValidation)
	}
	return digits, nil
}

// AnchoredCommitMatch is what the beginning of a commit's number names to one
// reader: a commit, or several, or nothing when both are empty. More says that
// there are more than Candidates lists, the newest first.
type AnchoredCommitMatch struct {
	Commit     string
	Candidates []AnchoredCommitCandidate
	More       bool
}

// AnchoredCommitCandidate is one of the commits whose numbers begin alike.
type AnchoredCommitCandidate struct {
	SHA     string     `json:"commit"`
	Subject string     `json:"subject"`
	At      *time.Time `json:"at,omitempty"`
}

func anchoredText(value string, limit int, required bool) bool {
	if value == "" {
		return !required
	}
	if len(value) > limit || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func anchoredOneOf(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

func anchoredInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: anchored session: %s", ErrValidation, fmt.Sprintf(format, args...))
}

func (r AnchoredRange) validate(what string, first, firstEvent int) error {
	if !anchoredText(r.First, anchoredNameLimit, true) || !anchoredText(r.Last, anchoredNameLimit, true) {
		return anchoredInvalid("%s needs its first and last record", what)
	}
	if r.FirstOrdinal != first || r.LastOrdinal < r.FirstOrdinal {
		return anchoredInvalid("%s must start at record %d and end at or after it", what, first)
	}
	if r.FirstEvent != firstEvent || r.Events < 0 {
		return anchoredInvalid("%s must start at event %d of the content", what, firstEvent)
	}
	if r.Commands < 0 {
		return anchoredInvalid("%s has a negative command count", what)
	}
	if r.StartedAt != nil && r.EndedAt != nil && r.EndedAt.Before(*r.StartedAt) {
		return anchoredInvalid("%s ends before it starts", what)
	}
	return nil
}

// Validate checks that a report is well formed: every record of the session
// is in exactly one segment or in the uncommitted part, in order, and every
// commit is named once.
func (b AnchoredSessionBody) Validate() error {
	if b.RuleVersion != AnchoredSessionRuleVersion {
		return anchoredInvalid("rule version %d is not supported", b.RuleVersion)
	}
	if !anchoredOneOf(b.Scope, AnchoredScopeFolder, AnchoredScopeOriginURL) {
		return anchoredInvalid("unknown scope")
	}
	if b.Parent != "" && !anchoredSessionID.MatchString(b.Parent) {
		return anchoredInvalid("parent is not a session identifier")
	}
	if b.Spawn != nil && (b.Parent == "" || !anchoredText(b.Spawn.AtRecord, anchoredNameLimit, true) || b.Spawn.AtOrdinal < 0 || !anchoredOneOf(b.Spawn.Rule, AnchoredSpawnToolCall, AnchoredSpawnStartTime)) {
		return anchoredInvalid("spawn point needs a parent, a record and a known rule")
	}
	if b.Spawn != nil && b.Spawn.CallID != "" && (b.Spawn.Rule != AnchoredSpawnToolCall || !anchoredText(b.Spawn.CallID, anchoredNameLimit, true)) {
		return anchoredInvalid("a spawning call is named only for a spawn point found at that call, as plain text")
	}
	if err := b.Title.validate(b.Records); err != nil {
		return err
	}
	if !anchoredText(b.Machine, anchoredNameLimit, false) {
		return anchoredInvalid("machine label is not plain text")
	}
	if b.Records < 0 || b.Commands < 0 || b.CopiedRecords < 0 || b.FileCopies < 0 {
		return anchoredInvalid("counts cannot be negative")
	}
	if len(b.CopiedFrom) > anchoredCopiedLimit {
		return anchoredInvalid("too many source sessions")
	}
	for _, source := range b.CopiedFrom {
		if !anchoredSessionID.MatchString(source) {
			return anchoredInvalid("a copied-from entry is not a session identifier")
		}
	}
	if len(b.Segments) > anchoredSegmentLimit {
		return anchoredInvalid("too many segments")
	}
	if content := b.Content; content != nil {
		if len(content.Parts) < 1 || len(content.Parts) > anchoredContentPartLimit || content.Events > anchoredEventLimit {
			return anchoredInvalid("content needs between 1 and %d parts and at most %d events", anchoredContentPartLimit, anchoredEventLimit)
		}
		events, named := 0, map[ContentHash]struct{}{}
		for _, part := range content.Parts {
			if ValidateContentHash(part.Doc) != nil || (part.Identity != DocumentIdentityLegacy && part.Identity != DocumentIdentityRootV1) ||
				part.Events < 1 || part.Events > content.Events-events {
				return anchoredInvalid("a part of the content needs a document, a known identity and its event count")
			}
			if _, twice := named[part.Doc]; twice {
				return anchoredInvalid("a document is named as two parts of the content")
			}
			named[part.Doc] = struct{}{}
			events += part.Events
		}
		if events != content.Events {
			return anchoredInvalid("the parts of the content hold %d events, the content says %d", events, content.Events)
		}
	}
	next, nextEvent := 0, 0
	seen := map[string]struct{}{}
	for index, segment := range b.Segments {
		if segment.Hidden {
			return anchoredInvalid("segment %d is marked hidden; a report holds every segment", index+1)
		}
		if segment.MembersOnly || segment.BeforeHidden {
			return anchoredInvalid("segment %d says who reads it; a report does not", index+1)
		}
		if err := segment.validate(fmt.Sprintf("segment %d", index+1), next, nextEvent); err != nil {
			return err
		}
		nextEvent += segment.Events
		if len(segment.Commits) == 0 || len(segment.Commits) > anchoredCommitLimit {
			return anchoredInvalid("segment %d must end at 1 to %d commits", index+1, anchoredCommitLimit)
		}
		for _, commit := range segment.Commits {
			if !ValidAnchoredCommitSHA(commit.SHA) || !anchoredOneOf(commit.Rule, AnchoredLinkPrintedNumber, AnchoredLinkFolderAndTime, AnchoredLinkHeldWork) {
				return anchoredInvalid("segment %d names a commit without a full number or a known rule", index+1)
			}
			if _, dup := seen[commit.SHA]; dup {
				return anchoredInvalid("commit %s is named twice", commit.SHA[:12])
			}
			seen[commit.SHA] = struct{}{}
			if !anchoredText(commit.AuthorEmail, anchoredNameLimit, false) || len(commit.Subject) > 1024 {
				return anchoredInvalid("commit %s has an oversized author or subject", commit.SHA[:12])
			}
			if commit.Session != "" && !ValidAnchoredCloudSession(commit.Session) {
				return anchoredInvalid("commit %s names a session that is not a cloud session's address", commit.SHA[:12])
			}
		}
		if err := segment.Origin.validate(fmt.Sprintf("segment %d", index+1)); err != nil {
			return err
		}
		next = segment.LastOrdinal + 1
	}
	if part := b.Uncommitted; part != nil {
		if err := part.validate("the uncommitted part", next, nextEvent); err != nil {
			return err
		}
		nextEvent += part.Events
		if len(part.Places) > anchoredPlaceLimit {
			return anchoredInvalid("too many places")
		}
		if part.Unplaced != (len(part.Places) == 0) {
			return anchoredInvalid("the uncommitted part is unplaced exactly when it has no place")
		}
		if part.Partial {
			return anchoredInvalid("the uncommitted part is marked partial; a report holds all of it")
		}
		if part.MembersOnly || part.BeforeHidden {
			return anchoredInvalid("the uncommitted part says who reads it; a report does not")
		}
		if err := part.Origin.validate("the uncommitted part"); err != nil {
			return err
		}
		if len(part.Turns) > anchoredTurnLimit {
			return anchoredInvalid("too many turns")
		}
		// Turns begin at the part's first record and go forward through its
		// records and, with content, through its events.
		for index, turn := range part.Turns {
			ordinal, event := part.FirstOrdinal, part.FirstEvent
			if index > 0 {
				ordinal, event = part.Turns[index-1].FirstOrdinal+1, part.Turns[index-1].FirstEvent
			}
			if (index == 0 && (turn.FirstOrdinal != ordinal || turn.FirstEvent != event)) || turn.FirstOrdinal < ordinal || turn.FirstOrdinal > part.LastOrdinal ||
				turn.FirstEvent < event || turn.FirstEvent > part.FirstEvent+part.Events {
				return anchoredInvalid("turn %d of the uncommitted part is out of place", index+1)
			}
		}
		for _, place := range part.Places {
			if !anchoredText(place.Worktree, anchoredNameLimit, true) || strings.ContainsAny(place.Worktree, `/\`) || !anchoredText(place.Branch, anchoredNameLimit, false) ||
				!anchoredOneOf(place.Rule, AnchoredPlaceRecorded, AnchoredPlaceHeadLog, AnchoredPlaceCurrentBranch, AnchoredPlaceRemovedFolder) {
				return anchoredInvalid("a place needs a worktree name, not a path, and a known rule")
			}
		}
		next = part.LastOrdinal + 1
	}
	if next != b.Records {
		return anchoredInvalid("segments and the uncommitted part cover %d records, the session has %d", next, b.Records)
	}
	// Without content no range claims an event; with it the ranges cover the
	// document exactly, in order.
	if events := 0; b.Content != nil {
		events = b.Content.Events
		if nextEvent != events {
			return anchoredInvalid("the ranges cover %d events, the content has %d", nextEvent, events)
		}
	} else if nextEvent != 0 {
		return anchoredInvalid("a range names events, the report names no content")
	}
	if b.Shown != nil {
		return anchoredInvalid("the report says what teammates read; that is the server's to say")
	}
	if err := b.validateSaid(); err != nil {
		return err
	}
	if len(b.AgentCalls) > anchoredAgentCallLimit {
		return anchoredInvalid("too many agent calls")
	}
	for _, call := range b.AgentCalls {
		if !anchoredText(call.Tool, anchoredNameLimit, true) || !anchoredText(call.From, anchoredNameLimit, true) || len(call.To) > anchoredCommitLimit ||
			!anchoredText(call.Status, anchoredNameLimit, false) || !anchoredText(call.Record, anchoredNameLimit, false) {
			return anchoredInvalid("an agent call needs a tool and a sender")
		}
		for _, receiver := range call.To {
			if !anchoredText(receiver, anchoredNameLimit, true) {
				return anchoredInvalid("an agent call names an empty receiver")
			}
		}
	}
	return nil
}

// Canonical returns the report in the one form it is stored and hashed in:
// times in UTC, and no nil slices where a list is always present.
func (b AnchoredSessionBody) Canonical() AnchoredSessionBody {
	utc := func(at *time.Time) *time.Time {
		if at == nil {
			return nil
		}
		value := at.UTC()
		return &value
	}
	out := b
	out.Title = b.Title.clone()
	out.StartedAt, out.EndedAt = utc(b.StartedAt), utc(b.EndedAt)
	out.CopiedFrom = append([]string(nil), b.CopiedFrom...)
	out.Segments = make([]AnchoredSegment, len(b.Segments))
	for index, segment := range b.Segments {
		segment.StartedAt, segment.EndedAt = utc(segment.StartedAt), utc(segment.EndedAt)
		commits := make([]AnchoredCommit, len(segment.Commits))
		for position, commit := range segment.Commits {
			commit.CreatedAt, commit.AuthoredAt = utc(commit.CreatedAt), utc(commit.AuthoredAt)
			commits[position] = commit
		}
		segment.Commits = commits
		segment.Origin = segment.Origin.clone()
		out.Segments[index] = segment
	}
	if b.Spawn != nil {
		spawn := *b.Spawn
		out.Spawn = &spawn
	}
	if b.Content != nil {
		content := *b.Content
		content.Parts = append([]AnchoredContentPart(nil), b.Content.Parts...)
		out.Content = &content
	}
	if b.Uncommitted != nil {
		part := *b.Uncommitted
		part.StartedAt, part.EndedAt = utc(part.StartedAt), utc(part.EndedAt)
		part.Places = append([]AnchoredPlace{}, part.Places...)
		part.Origin = part.Origin.clone()
		part.Turns = nil
		for _, turn := range b.Uncommitted.Turns {
			turn.StartedAt = utc(turn.StartedAt)
			part.Turns = append(part.Turns, turn)
		}
		out.Uncommitted = &part
	}
	out.Said = canonicalSaid(b.Said)
	out.AgentCalls = nil
	for _, call := range b.AgentCalls {
		call.At = utc(call.At)
		call.To = append([]string{}, call.To...)
		out.AgentCalls = append(out.AgentCalls, call)
	}
	return out
}

// Hash identifies the content of a report.
func (b AnchoredSessionBody) Hash() (ContentHash, error) {
	encoded, err := json.Marshal(b.Canonical())
	if err != nil {
		return "", err
	}
	return HashContent(encoded), nil
}

// CommitLinks lists the commit index entries a report implies.
func (b AnchoredSessionBody) CommitLinks(provider ProviderKind, sessionID string) []AnchoredCommitLink {
	var links []AnchoredCommitLink
	for index, segment := range b.Segments {
		for _, commit := range segment.Commits {
			links = append(links, AnchoredCommitLink{Provider: provider, SessionID: sessionID, CommitSHA: commit.SHA, SegmentNo: index + 1, Rule: commit.Rule})
		}
	}
	return links
}

// Summary lists a stored report without its ranges.
func (s AnchoredSession) Summary() AnchoredSessionSummary {
	body := s.Body
	summary := AnchoredSessionSummary{Provider: s.Provider, SessionID: s.SessionID, Title: body.Title.clone(), Parent: body.Parent, Sub: body.Sub, Revision: s.Revision,
		BodyHash: s.BodyHash, Records: body.Records, Commands: body.Commands, Segments: len(body.Segments), Machine: body.Machine,
		StartedAt: body.StartedAt, EndedAt: body.EndedAt, Content: body.Content != nil, Commits: []AnchoredSummaryCommit{}, Uploader: s.Uploader, UpdatedAt: s.UpdatedAt,
		ArchivedAt: s.ArchivedAt}
	for index, segment := range body.Segments {
		for _, commit := range segment.Commits {
			summary.Commits = append(summary.Commits, AnchoredSummaryCommit{SHA: commit.SHA, SegmentNo: index + 1, Rule: commit.Rule,
				Subject: commit.Subject, CreatedAt: commit.CreatedAt, AuthoredAt: commit.AuthoredAt, Session: commit.Session, Origin: segment.Origin.clone()})
		}
	}
	if part := body.Uncommitted; part != nil {
		summary.Uncommitted = &AnchoredSummaryUncommitted{Commands: part.Commands, StartedAt: part.StartedAt, EndedAt: part.EndedAt,
			Places: append([]AnchoredPlace{}, part.Places...), Unplaced: part.Unplaced, Origin: part.Origin.clone()}
	}
	return summary
}

// SpawnedIn places a spawn point in this session as it is cut now. It answers
// false when the point is in none of the session's ranges.
func (b AnchoredSessionBody) SpawnedIn(spawn AnchoredSpawn) (AnchoredSummarySpawn, bool) {
	for index, segment := range b.Segments {
		if spawn.AtOrdinal >= segment.FirstOrdinal && spawn.AtOrdinal <= segment.LastOrdinal {
			return AnchoredSummarySpawn{SegmentNo: index + 1, Rule: spawn.Rule, CallID: spawn.CallID}, true
		}
	}
	if part := b.Uncommitted; part != nil && spawn.AtOrdinal >= part.FirstOrdinal && spawn.AtOrdinal <= part.LastOrdinal {
		return AnchoredSummarySpawn{Uncommitted: true, Rule: spawn.Rule, CallID: spawn.CallID}, true
	}
	return AnchoredSummarySpawn{}, false
}

// anchoredCoverage is what open ranges cover of a session's own records, as
// disjoint spans [first, end) in order. What another account reads of a
// session and what its uploader is told is open are both read from it.
type anchoredCoverage [][2]int

func anchoredCovered(open []AnchoredPublishedRange) anchoredCoverage {
	return PublishedOrdinals(open)
}

// covers reports whether every record from first to last is open.
func (c anchoredCoverage) covers(first, last int) bool {
	for _, span := range c {
		if span[0] <= first && last < span[1] {
			return true
		}
	}
	return false
}

// touches reports whether any record from first to last is open.
func (c anchoredCoverage) touches(first, last int) bool {
	for _, span := range c {
		if span[0] <= last && first < span[1] {
			return true
		}
	}
	return false
}

// openEnd returns where the open beginning of the part after the last commit
// ends: the first of its records that is not open, or the one after its last
// record when all of it is. The part opens from its beginning, so only the
// span that holds its first record counts.
func (c anchoredCoverage) openEnd(part AnchoredUncommitted) int {
	end := part.FirstOrdinal
	for _, span := range c {
		if span[0] <= part.FirstOrdinal && part.FirstOrdinal < span[1] {
			end = span[1]
		}
	}
	return min(end, part.LastOrdinal+1)
}

// OpenView returns the session as another account reads it: only what is
// open, by what counts of the stored ranges (CountedRanges; a range that is
// not honoured opens nothing here either). A segment that is not open keeps its place and says nothing else, so
// a segment number means the same to everyone. The uncommitted part is cut to
// its open beginning. Worktree names, the machine label, the computer's name
// where a part was worked, the agent calls, the turn marks and the content
// document's hash are the uploader's alone; the conversation is read through the session, never by that hash. It answers
// false when nothing of the session is open.
func (s AnchoredSession) OpenView(open []AnchoredPublishedRange) (AnchoredSession, bool) {
	cover := anchoredCovered(open)
	if len(cover) == 0 {
		return AnchoredSession{}, false
	}
	body := s.Body
	view := AnchoredSessionBody{RuleVersion: body.RuleVersion, Sub: body.Sub, Title: body.Title.shared(open), Parent: body.Parent, Scope: body.Scope, StartedAt: body.StartedAt,
		Segments: make([]AnchoredSegment, len(body.Segments))}
	if body.Spawn != nil {
		spawn := *body.Spawn
		view.Spawn = &spawn
	}
	shown := false
	for index, segment := range body.Segments {
		if !cover.covers(segment.FirstOrdinal, segment.LastOrdinal) {
			view.Segments[index] = AnchoredSegment{Commits: []AnchoredCommit{}, Hidden: true}
			continue
		}
		segment.Commits = append([]AnchoredCommit{}, segment.Commits...)
		for position := range segment.Commits {
			segment.Commits[position].AuthorEmail = ""
		}
		segment.Origin = segment.Origin.shared(segment.Commits)
		view.Segments[index] = segment
		view.Records += segment.LastOrdinal - segment.FirstOrdinal + 1
		view.Commands += segment.Commands
		shown = true
	}
	if part := body.Uncommitted; part != nil {
		if end := cover.openEnd(*part); end > part.FirstOrdinal {
			cut := AnchoredUncommitted{AnchoredRange: AnchoredRange{FirstOrdinal: part.FirstOrdinal, LastOrdinal: end - 1, StartedAt: part.StartedAt, FirstEvent: part.FirstEvent},
				Places: []AnchoredPlace{}, Partial: end <= part.LastOrdinal}
			// Where the part was worked is read from all its records, so it
			// is said only of a part open as a whole: of a part open in
			// part it could tell of records that are not open.
			if !cut.Partial {
				cut.Origin = part.Origin.shared(nil)
			}
			if cut.Partial {
				for _, span := range PublishedEvents(open) {
					if span[0] <= part.FirstEvent && part.FirstEvent <= span[1] && span[1]-part.FirstEvent > cut.Events {
						cut.Events = span[1] - part.FirstEvent
					}
				}
				if cut.Events > part.Events {
					cut.Events = part.Events
				}
			} else {
				cut.First, cut.Last, cut.Commands, cut.EndedAt, cut.Events = part.First, part.Last, part.Commands, part.EndedAt, part.Events
			}
			cut.Places = openPlaces(part.Places)
			view.Uncommitted = &cut
			view.Records += end - part.FirstOrdinal
			shown = true
		}
	}
	if !shown {
		return AnchoredSession{}, false
	}
	if body.Content != nil {
		view.Content = &AnchoredContent{Events: body.Content.Events}
	}
	out := s
	out.Body, out.ArchivedBy = view, ""
	return out, true
}

// openPlaces names the branches the part after the last commit passed through,
// each once, without its worktrees.
func openPlaces(places []AnchoredPlace) []AnchoredPlace {
	out, seen := []AnchoredPlace{}, map[string]struct{}{}
	for _, place := range places {
		if _, dup := seen[place.Branch]; dup || place.Branch == "" {
			continue
		}
		seen[place.Branch] = struct{}{}
		out = append(out, AnchoredPlace{Branch: place.Branch, Rule: place.Rule})
	}
	return out
}

// OpenSummary lists a session as another account sees it in a list.
func (s AnchoredSession) OpenSummary(open []AnchoredPublishedRange) (AnchoredSessionSummary, bool) {
	return s.TeammateSummary(open, nil)
}

// TeammateSummary lists a session as a teammate of its uploader sees it in a
// list, with the piece the uploader shows (TeammateView), nil for none.
func (s AnchoredSession) TeammateSummary(open []AnchoredPublishedRange, piece *AnchoredPiece) (AnchoredSessionSummary, bool) {
	view, ok := s.TeammateView(open, piece)
	if !ok {
		return AnchoredSessionSummary{}, false
	}
	summary := view.Summary()
	summary.Shared, summary.Shown, summary.Segments, summary.Commits = true, view.Body.Shown, 0, []AnchoredSummaryCommit{}
	for index, segment := range view.Body.Segments {
		if segment.Hidden {
			continue
		}
		summary.Segments++
		for _, commit := range segment.Commits {
			summary.Commits = append(summary.Commits, AnchoredSummaryCommit{SHA: commit.SHA, SegmentNo: index + 1, Rule: commit.Rule,
				Subject: commit.Subject, CreatedAt: commit.CreatedAt, AuthoredAt: commit.AuthoredAt, Session: commit.Session, Origin: segment.Origin.clone(), MembersOnly: segment.MembersOnly})
		}
	}
	if summary.Uncommitted != nil {
		summary.Uncommitted.MembersOnly = view.Body.Uncommitted.MembersOnly
	}
	return summary, true
}

// OwnSummary lists a session for its uploader with what of it is open to the
// team: whether each commit's segment is, all of it or some of it, and how
// far the part after the last commit is. open is what counts of the stored
// publication (CountedRanges); a range that is not honoured opens nothing
// here either. opens is what the publication rule opens with what the server
// knows now, stored or not: what it opens beyond open is marked
// OpensUnstored, so that an opening the server has not stored is not taken
// for work that waits for a push. Only the uploader is given these marks;
// OpenSummary never sets them.
func (s AnchoredSession) OwnSummary(open, opens []AnchoredPublishedRange) AnchoredSessionSummary {
	summary := s.Summary()
	stored := anchoredCovered(open)
	ruled := anchoredCovered(append(append([]AnchoredPublishedRange{}, open...), opens...))
	for index := range summary.Commits {
		commit := &summary.Commits[index]
		segment := s.Body.Segments[commit.SegmentNo-1]
		covered := stored.covers(segment.FirstOrdinal, segment.LastOrdinal)
		commit.Open = &covered
		commit.OpenPart = !covered && stored.touches(segment.FirstOrdinal, segment.LastOrdinal)
		commit.OpensUnstored = !covered && ruled.covers(segment.FirstOrdinal, segment.LastOrdinal)
	}
	part, listed := s.Body.Uncommitted, summary.Uncommitted
	if part == nil || listed == nil {
		return summary
	}
	// How far a run that ends before end opens the part.
	extent := func(end int) string {
		switch {
		case end > part.LastOrdinal:
			return AnchoredOpenWhole
		case end > part.FirstOrdinal:
			return AnchoredOpenPartial
		}
		return AnchoredOpenNone
	}
	end := stored.openEnd(*part)
	listed.Open = extent(end)
	if listed.Open != AnchoredOpenNone {
		// What opened the beginning: of the stored ranges that count and hold
		// the part's first record, the one that reaches furthest.
		var by *AnchoredPublicationReason
		furthest := -1
		for _, published := range open {
			if published.Honoured() && published.FirstOrdinal <= part.FirstOrdinal && part.FirstOrdinal <= published.LastOrdinal && published.LastOrdinal > furthest {
				reason := published.By
				by, furthest = &reason, published.LastOrdinal
			}
		}
		listed.OpenBy = by
	}
	reach := ruled.openEnd(*part)
	if reach > end {
		listed.OpensUnstored = extent(reach)
	}
	if extent(reach) == AnchoredOpenPartial {
		for _, turn := range part.Turns {
			if turn.FirstOrdinal < reach {
				continue
			}
			if listed.HeldTurns == 0 && turn.StartedAt != nil {
				from := *turn.StartedAt
				listed.HeldFrom = &from
			}
			listed.HeldTurns++
		}
	}
	return summary
}
