package domain

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Session segments cut a recorded AI session at the commits it made.
//
// Every input is a record another tool left behind: the session files and
// databases of the coding agents, and Git's own worktrees, HEAD logs and commit
// objects. Nothing here depends on cxt, or one of its hooks, having run when the
// work happened. Reading the same records again gives the same report.

// SegmentLinkRule names the rule that linked a session to a commit.
type SegmentLinkRule string

const (
	// SegmentLinkPrintedNumber: a command's output printed the commit number
	// while the commit was being created.
	SegmentLinkPrintedNumber SegmentLinkRule = "printed-number"
	// SegmentLinkFolderAndTime is the fallback for a commit no session printed:
	// the HEAD log of a worktree records the commit, and a command of the
	// session was running in that worktree at that time. For a commit no
	// HEAD log records, because the worktree it was made in is gone, it is
	// the one session whose command ran git commit or git merge giving the
	// commit's subject at that time.
	SegmentLinkFolderAndTime SegmentLinkRule = "same-folder-and-time"
	// SegmentLinkHeldWork links a commit no session made, such as one made
	// in a terminal after the session ended, to the session whose work it
	// holds: every file the session's own file-writing calls wrote since its
	// last commit, up to the end of a turn that ended before the commit was
	// made, is a file the commit changed (linkHeldWork).
	SegmentLinkHeldWork SegmentLinkRule = "holds-written-files"
)

// SessionScopeRule names why a session belongs to the repository being read.
type SessionScopeRule string

const (
	SessionScopeFolder    SessionScopeRule = "working-folder"
	SessionScopeOriginURL SessionScopeRule = "origin-url"
)

// SessionPlaceRule names how the place of an uncommitted part was read.
type SessionPlaceRule string

const (
	SessionPlaceRecorded      SessionPlaceRule = "recorded-by-tool"
	SessionPlaceHeadLog       SessionPlaceRule = "head-log"
	SessionPlaceCurrentBranch SessionPlaceRule = "current-branch"
	SessionPlaceRemovedFolder SessionPlaceRule = "folder-no-longer-a-worktree"
)

// SpawnPointRule names how the point where a session was spawned was found.
type SpawnPointRule string

const (
	SpawnPointToolCall  SpawnPointRule = "tool-call"
	SpawnPointStartTime SpawnPointRule = "start-time"
)

// LocalCommitState is what the local repository alone shows about a commit.
// Pull-request commit lists are not visible locally, so this is an observation,
// not the final answer to where a commit lives now.
type LocalCommitState string

const (
	LocalCommitOnBranch    LocalCommitState = "on-a-branch"
	LocalCommitThroughCopy LocalCommitState = "through-its-copy"
	LocalCommitNotOnBranch LocalCommitState = "not-on-a-branch"
	LocalCommitNoObject    LocalCommitState = "object-not-in-git"
)

const (
	// A commit matches a command when it was created no earlier than two
	// seconds before the command started and no later than three seconds after
	// it ended.
	segmentSlackBeforeMs = 2000
	segmentSlackAfterMs  = 3000
	// SegmentReportVersion identifies the report layout, not a storage format.
	SegmentReportVersion = 1
)

// RecordedCommand is one shell command a tool recorded with its output.
type RecordedCommand struct {
	StartedMs int64
	EndedMs   int64
	// Folder is the working folder the tool recorded for the command.
	Folder string
	// Moved is set when the command's own text took it out of Folder, by
	// cd, pushd or git -C (ReadText). Folders then lists the folders it ran
	// in, each named literally by the text; a part that ran in a folder the
	// text does not name literally is in none of them.
	Moved   bool
	Folders []string
	// Commits are the git commands of the text that make commits, each in
	// the folder the text names for it, if it names one, and with the
	// message it gives, if it gives one.
	Commits []CommandCommit
	// Tokens are the commit-number candidates the output printed.
	Tokens []string
}

// RecordedItem is one message or item of a session, in the tool's own order.
type RecordedItem struct {
	// ID is the identifier the tool gave the item. A copied item keeps it.
	ID string
	// Turn is the tool's own turn unit; empty when the tool recorded none.
	Turn string
	AtMs int64
	// Folder and Branch are set only when the tool recorded them on the item.
	Folder   string
	Branch   string
	Detached bool
	// Commands are the shell commands this item completes.
	Commands []RecordedCommand
	// Usage is the token usage the tool recorded on this item for a model
	// answer; nil when it recorded none, or when its reader reads none.
	Usage *RecordedUsage
	// origin is where the tool says the item was written, when it says so:
	// a cloud session or a computer of the user's; empty when the record
	// does not say. It is unexported so that gob, which writes every
	// exported field's name into a read cache, leaves it out: the Codex
	// cache stays the bytes it was, and the Claude cache keeps it apart.
	origin SessionOrigin
	// wrote are the files the tool's own file-writing calls on this item
	// name, as folder keys: Claude Code's Edit, MultiEdit, Write and
	// NotebookEdit. A call that failed is named too. Shell commands are not
	// read for files. Unexported for the same reason as origin.
	wrote []string
	// said is when the item was said (SetSaid, SetSaidElsewhere), zero for
	// AtMs. Unexported for the same reason as origin.
	said int64
}

// copyKey names the item among the sessions of a tool: items of two sessions
// with the same key are copies of one another. It is the identifier, but for
// a Codex thread that "codex migrate-rollouts" converted from a file without
// turns, as cxt 0.5.0 wrote for a fork and old versions of Codex for every
// thread: such turns are named by the line they began at, and their items are
// counted ("rollout-2/item-1"), so that any two such threads have the same
// identifiers. The time tells them apart: Codex copies nothing into a fork of
// a converted thread, and cxt's forks have turns of their own. Only forks that
// Codex made of an old file before they were converted have the time of the
// fork, and are then sessions of their own.
func (i RecordedItem) copyKey(provider ProviderKind) string {
	if provider != ProviderCodex || !ConvertedCodexTurn(i.Turn) || i.ID == "" {
		return i.ID
	}
	return i.ID + "@" + strconv.FormatInt(i.AtMs, 10)
}

// ConvertedCodexTurn reports whether a turn has the name the conversion of an
// old file gives it, which other threads have too ("rollout-2").
func ConvertedCodexTurn(turn string) bool {
	line, converted := strings.CutPrefix(turn, "rollout-")
	if !converted {
		return false
	}
	_, err := strconv.Atoi(line)
	return err == nil
}

// Origin is where the tool says the item was written (SetOrigin).
func (i RecordedItem) Origin() SessionOrigin { return i.origin }

// SetOrigin records where the tool says the item was written.
func (i *RecordedItem) SetOrigin(origin SessionOrigin) { i.origin = origin }

// Wrote is the files the item's file-writing calls name (SetWrote).
func (i RecordedItem) Wrote() []string { return i.wrote }

// SetWrote records the files the item's file-writing calls name.
func (i *RecordedItem) SetWrote(files []string) { i.wrote = files }

// RecordedSession is one session as a tool recorded it. A session spawned by
// another session is a session of its own.
type RecordedSession struct {
	Provider ProviderKind
	ID       string
	Sub      bool
	// Parent is the session the tool says spawned this one.
	Parent string
	// SpawnItem is the parent's item that made the recorded spawning call,
	// and SpawnCall that call's identifier in the parent's conversation.
	SpawnItem   string
	SpawnCall   string
	StartFolder string
	// StartedMs is the creation time the tool recorded, when it recorded one.
	StartedMs int64
	Scope     SessionScopeRule
	// FileCopies counts identical copies of this session's record found
	// elsewhere and read only once.
	FileCopies int
	// Source is where the tool keeps this session's records, for a reader
	// that returns to them for their content: the session file of Claude
	// Code. It never leaves this computer.
	Source string
	// Continued names the further files the tool wrote the same session
	// into, in the order they are read after Source. A record that an
	// earlier file holds is that file's.
	Continued []string
	// UsageRead is true when the reader read the token usage the tool
	// records on the items, so that an item without Usage had none. A tool
	// whose usage cxt does not read yet leaves it false.
	UsageRead bool
	Items     []RecordedItem
	// Aside is what the reader set aside of the session's files, nil when
	// it read every one of them with the others.
	Aside *RecordedAside
	// title is unexported for the same reason as RecordedItem.origin.
	title RecordedTitle
	// foreign are the folders of the session that are not known to be outside
	// every other repository (SetForeignFolders). It depends on the folders as
	// they are now, and is no part of a read cache.
	foreign map[string]bool
}

// Title is the title the tool's records give the session (SetTitle).
func (s RecordedSession) Title() RecordedTitle { return s.title }

// SetTitle records the title the tool's records give the session.
func (s *RecordedSession) SetTitle(title RecordedTitle) { s.title = title }

// RecordedAgentCall is one agent-to-agent call a tool recorded. Sender and
// receivers are taken as recorded and never inferred.
type RecordedAgentCall struct {
	Provider ProviderKind
	Tool     string
	From     string
	To       []string
	Status   string
	AtMs     int64
	Item     string
}

// HeadMove is a branch change recorded in a worktree's HEAD log. An empty
// branch means HEAD was detached.
type HeadMove struct {
	AtSec  int64
	Branch string
}

// MadeCommit is a commit a worktree's HEAD log says was created there.
type MadeCommit struct {
	AtSec int64
	SHA   string
}

// RecordedWorktree is one worktree of the repository and its HEAD log.
type RecordedWorktree struct {
	Root string
	// Aliases are other spellings of Root, such as its symlink-free form.
	Aliases []string
	Main    bool
	// Current is the branch checked out now; empty when detached.
	Current string
	// Before is the branch recorded as left by the first move in the HEAD log.
	Before string
	Moves  []HeadMove
	Made   []MadeCommit
}

// RecordedCommit is a commit object Git still has.
type RecordedCommit struct {
	SHA         string
	CreatedSec  int64
	AuthoredSec int64
	AuthorEmail string
	Subject     string
	// Parents counts the commit's parents.
	Parents int
	// OnBranch reports reachability from a local or remote-tracking branch.
	OnBranch bool
	// Session is the cloud session the commit's Claude-Session trailer
	// names (CommitSessionLink); empty when it names none.
	Session string
}

// GitRecords is what Git recorded about the repository.
type GitRecords struct {
	Root      string
	Origin    string
	Worktrees []RecordedWorktree
	Commits   []RecordedCommit
	// CaseInsensitive is whether the file system compares folder names
	// without regard to case, as Windows does. Folders are then the same
	// when their names differ only in case.
	CaseInsensitive bool
}

// UnreadSessionRecord reports a record that exists but could not be read. Such
// records are reported, never skipped silently: the record is still there and
// can be read again once the reader understands it.
type UnreadSessionRecord struct {
	Provider ProviderKind `json:"provider,omitempty"`
	Source   string       `json:"source"`
	Reason   string       `json:"reason"`
}

// SessionRecordBatch is what one tool's records gave for a repository.
type SessionRecordBatch struct {
	Sessions []RecordedSession
	Calls    []RecordedAgentCall
	Unread   []UnreadSessionRecord
	// aliases are the folders through which the records reached a
	// worktree (FolderAliases). They are unexported so that gob, which keeps
	// the Codex reader's answers, neither writes nor reads them: they depend
	// on the folders as they are now, and an answer that found one is not
	// kept.
	aliases []FolderAlias
}

// FolderAlias says that Folder is the root of a worktree, Root, reached
// another way: through a symbolic link, or on Windows a junction, to the
// worktree or to a folder above it. Root is spelled as the worktree's Root
// or one of its Aliases.
type FolderAlias struct {
	Folder string
	Root   string
}

// AddFolderAliases adds aliases the records reached a worktree through.
func (b *SessionRecordBatch) AddFolderAliases(aliases ...FolderAlias) {
	b.aliases = append(b.aliases, aliases...)
}

// FolderAliases returns the aliases the records reached a worktree through.
func (b SessionRecordBatch) FolderAliases() []FolderAlias {
	return b.aliases
}

// AddFolderAliases adds each alias to the worktree whose root it names, so
// that records made in the alias are that worktree's.
func (g *GitRecords) AddFolderAliases(aliases []FolderAlias) {
	for _, alias := range aliases {
		root, folder := strings.TrimRight(alias.Root, "/"), strings.TrimRight(alias.Folder, "/")
		if root == "" || folder == "" {
			continue
		}
		for index := range g.Worktrees {
			worktree := &g.Worktrees[index]
			names := append([]string{worktree.Root}, worktree.Aliases...)
			if !slices.ContainsFunc(names, func(name string) bool { return strings.TrimRight(name, "/") == root }) {
				continue
			}
			if !slices.ContainsFunc(names, func(name string) bool { return strings.TrimRight(name, "/") == folder }) {
				worktree.Aliases = append(worktree.Aliases, folder)
			}
			break
		}
	}
}

// SegmentInputs is everything a report is computed from.
type SegmentInputs struct {
	Git      GitRecords
	Sessions []RecordedSession
	Calls    []RecordedAgentCall
	Unread   []UnreadSessionRecord
	// Withheld names, by tool and record identifier, the records of sessions
	// removed from the server: those a removed session owns, and those the
	// last report this computer sent of one holds. It is the identifier also
	// where that alone does not make two records copies (RecordedItem.copyKey):
	// a fork that Codex made of an old file has the text of what it copied
	// with a time of its own, and what a person removed does not come back
	// with it. The value is
	// the identifier of the removed session. Such a record belongs to the
	// first session, in the order they started, that names it in Reclaimed;
	// else to the removed session, when it is the one that started first,
	// which is not sent; else to none. So removing a session never brings its
	// records back in another session's report or conversation, whoever
	// started first.
	Withheld map[ProviderKind]map[string]string
	// Reclaimed names, by CollectorSessionKey of a session, withheld records
	// the session takes: the report the server holds of it holds them
	// already, as the history of a session a fork took over before the fork
	// was removed.
	Reclaimed map[string]map[string]bool
	// CommitFiles names the files a commit of one parent changed, as paths
	// relative to the repository with forward slashes; false when they
	// cannot be read. Nil leaves SegmentLinkHeldWork out, as for a server
	// that does not take it.
	CommitFiles func(sha string) ([]string, bool)
}

// SegmentRange is a part of one session. It names the first and last record by
// the tool's identifiers, so it does not commit to any storage layout.
type SegmentRange struct {
	First     string `json:"first"`
	Last      string `json:"last"`
	Records   int    `json:"records"`
	Commands  int    `json:"commands"`
	StartedAt string `json:"started_at,omitempty"`
	EndedAt   string `json:"ended_at,omitempty"`
	// Origin is where the range was worked (SessionOriginOf).
	Origin SessionOrigin `json:"origin,omitempty"`
}

// SegmentCommitLink links a segment to a commit and names the rule used.
type SegmentCommitLink struct {
	SHA  string          `json:"sha"`
	Rule SegmentLinkRule `json:"rule"`
}

// SessionSegment is the part of a session that ends at one or more commits.
type SessionSegment struct {
	SegmentRange
	Commits []SegmentCommitLink `json:"commits"`
	// ClosesTurn is true when the segment runs to the end of the turn because
	// it holds the turn's last commit.
	ClosesTurn bool `json:"closes_turn"`
}

// SessionPlace is a worktree and branch an uncommitted part passed through.
type SessionPlace struct {
	Worktree string `json:"worktree"`
	// Branch is empty when the work was done without a branch.
	Branch  string           `json:"branch,omitempty"`
	Removed bool             `json:"removed,omitempty"`
	Rule    SessionPlaceRule `json:"rule"`
}

// UncommittedPart is the part of a session after its last commit, or all of a
// session that made none. It is not cut further.
type UncommittedPart struct {
	SegmentRange
	// Turns says where each turn of the part begins, in order. The part is
	// not cut at them; they let a reader say which turns had begun by a
	// given time.
	Turns  []TurnMark     `json:"turns"`
	Places []SessionPlace `json:"places"`
	// Unplaced is true when no place could be read. None is guessed.
	Unplaced bool `json:"unplaced"`
}

// TurnMark is where one turn begins: the turn's first record, that record's
// position among the session's own records, and its time.
type TurnMark struct {
	First     string `json:"first"`
	Ordinal   int    `json:"ordinal"`
	StartedAt string `json:"started_at,omitempty"`
}

// SegmentedSession is one session with its segments.
type SegmentedSession struct {
	Provider  ProviderKind     `json:"provider"`
	ID        string           `json:"id"`
	Sub       bool             `json:"sub"`
	Parent    string           `json:"parent,omitempty"`
	Scope     SessionScopeRule `json:"scope"`
	StartedAt string           `json:"started_at,omitempty"`
	EndedAt   string           `json:"ended_at,omitempty"`
	Records   int              `json:"records"`
	Commands  int              `json:"commands"`
	// CopiedRecords are records this session holds that belong to an earlier
	// session; they are counted there and nowhere else.
	CopiedRecords int              `json:"copied_records"`
	CopiedFrom    []string         `json:"copied_from,omitempty"`
	FileCopies    int              `json:"file_copies,omitempty"`
	Segments      []SessionSegment `json:"segments"`
	Uncommitted   *UncommittedPart `json:"uncommitted,omitempty"`
	// Title is the title the session has in its tool, as the tool wrote it.
	Title *SessionTitle `json:"title,omitempty"`
	// Said says from where on the session is known to be new.
	Said []AnchoredSaidMark `json:"said,omitempty"`
}

// SegmentCommitSession names a session linked to a commit.
type SegmentCommitSession struct {
	Provider ProviderKind    `json:"provider"`
	ID       string          `json:"id"`
	Rule     SegmentLinkRule `json:"rule"`
}

// LocalCommitPosition is the local-only view of where a commit is now.
type LocalCommitPosition struct {
	State  LocalCommitState `json:"state"`
	Copies []string         `json:"copies,omitempty"`
}

// SegmentCommit is a commit with the sessions linked to it. A commit a HEAD
// log records with no session linked is listed with no sessions, so the gap
// stays visible.
type SegmentCommit struct {
	SHA       string                 `json:"sha"`
	CreatedAt string                 `json:"created_at,omitempty"`
	MadeIn    []string               `json:"made_in,omitempty"`
	Sessions  []SegmentCommitSession `json:"sessions"`
	Local     LocalCommitPosition    `json:"local"`
}

// SessionSpawn says which session spawned which, and where in the parent.
type SessionSpawn struct {
	Provider      ProviderKind `json:"provider"`
	Parent        string       `json:"parent"`
	Child         string       `json:"child"`
	ParentInScope bool         `json:"parent_in_scope"`
	AtRecord      string       `json:"at_record,omitempty"`
	// AtOrdinal is the position of AtRecord among the parent's own records.
	AtOrdinal *int `json:"at_ordinal,omitempty"`
	// ParentSegment is the 1-based segment of the parent holding the point.
	ParentSegment     int            `json:"parent_segment,omitempty"`
	ParentUncommitted bool           `json:"parent_uncommitted,omitempty"`
	Rule              SpawnPointRule `json:"rule,omitempty"`
	// CallID is the parent's tool call that spawned the session, as the
	// parent's conversation names it. It is set only with rule tool-call.
	CallID string `json:"call_id,omitempty"`
}

// SessionAgentCall is one recorded agent-to-agent call.
type SessionAgentCall struct {
	Provider ProviderKind `json:"provider"`
	Tool     string       `json:"tool"`
	From     string       `json:"from"`
	To       []string     `json:"to"`
	Status   string       `json:"status,omitempty"`
	At       string       `json:"at,omitempty"`
	Record   string       `json:"record,omitempty"`
}

// SegmentRepository identifies what was read.
type SegmentRepository struct {
	Root      string `json:"root"`
	Origin    string `json:"origin,omitempty"`
	Worktrees int    `json:"worktrees"`
}

// SegmentSessionCounts counts sessions or segments by tool and kind.
type SegmentSessionCounts struct {
	Total     int `json:"total"`
	Claude    int `json:"claude"`
	ClaudeSub int `json:"claude_sub"`
	Codex     int `json:"codex"`
	CodexSub  int `json:"codex_sub"`
}

// SegmentSummary holds the totals of a report.
type SegmentSummary struct {
	Sessions                 SegmentSessionCounts `json:"sessions"`
	SessionsWithCommits      SegmentSessionCounts `json:"sessions_with_commits"`
	SessionsWithoutCommits   SegmentSessionCounts `json:"sessions_without_commits"`
	Segments                 SegmentSessionCounts `json:"segments"`
	SegmentsWithOneCommit    int                  `json:"segments_with_one_commit"`
	SegmentsWithMoreCommits  int                  `json:"segments_with_more_commits"`
	LinkedCommits            int                  `json:"linked_commits"`
	LinkedByPrintedNumber    int                  `json:"linked_by_printed_number"`
	LinkedByFolderAndTime    int                  `json:"linked_by_folder_and_time"`
	LinkedByHeldWork         int                  `json:"linked_by_held_work"`
	CommitsWithOneSession    int                  `json:"commits_with_one_session"`
	CommitsWithMoreSessions  int                  `json:"commits_with_more_sessions"`
	HeadLogCommits           int                  `json:"head_log_commits"`
	HeadLogCommitsNoSession  int                  `json:"head_log_commits_without_session"`
	CopiedRecords            int                  `json:"copied_records"`
	SessionFileCopies        int                  `json:"session_file_copies"`
	Spawns                   int                  `json:"spawns"`
	AgentCalls               int                  `json:"agent_calls"`
	UnreadRecords            int                  `json:"unread_records"`
	UnplacedUncommittedParts int                  `json:"unplaced_uncommitted_parts"`
}

// SegmentReport is the read-only result for one repository.
type SegmentReport struct {
	Version    int                   `json:"version"`
	Repository SegmentRepository     `json:"repository"`
	Summary    SegmentSummary        `json:"summary"`
	Unread     []UnreadSessionRecord `json:"unread"`
	Sessions   []SegmentedSession    `json:"sessions"`
	Commits    []SegmentCommit       `json:"commits"`
	Spawns     []SessionSpawn        `json:"spawns"`
	AgentCalls []SessionAgentCall    `json:"agent_calls"`
}

// CommitNumberTokens returns the words of text that can be a commit number: 7
// to 40 lowercase hexadecimal digits standing alone as a word. Each token is
// returned once, in order of first appearance.
func CommitNumberTokens(text string) []string {
	const short, long = 7, 40
	var tokens []string
	var seen map[string]struct{}
	// A token holds one of every 7 characters in a row, so most of the text
	// is passed over.
	for from := 0; from+short <= len(text); {
		at := from + short - 1
		for at >= from && commitNumberByte(text[at]) {
			at--
		}
		if at >= from {
			from = at + 1
			continue
		}
		start, end := from, from+short
		for end < len(text) && commitNumberByte(text[end]) {
			end++
		}
		from = end
		if end-start > long || wordEndsAt(text, start) || wordBeginsAt(text, end) {
			continue
		}
		token := text[start:end]
		if _, dup := seen[token]; !dup {
			if seen == nil {
				seen = map[string]struct{}{}
			}
			seen[token] = struct{}{}
			tokens = append(tokens, token)
		}
	}
	return tokens
}

func commitNumberByte(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' }

func wordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// wordEndsAt and wordBeginsAt say whether the character before at, or the
// one at it, belongs to a word.
func wordEndsAt(text string, at int) bool {
	r, size := utf8.DecodeLastRuneInString(text[:at])
	return size > 0 && wordRune(r)
}

func wordBeginsAt(text string, at int) bool {
	r, size := utf8.DecodeRuneInString(text[at:])
	return size > 0 && wordRune(r)
}

// BranchAt reads the branch a worktree was on at a time from its HEAD log.
// Without a recorded move it falls back to the branch checked out now.
func (w RecordedWorktree) BranchAt(atSec int64) (string, SessionPlaceRule) {
	if len(w.Moves) == 0 {
		return w.Current, SessionPlaceCurrentBranch
	}
	index := sort.Search(len(w.Moves), func(i int) bool { return w.Moves[i].AtSec > atSec })
	if index == 0 {
		return w.Before, SessionPlaceHeadLog
	}
	return w.Moves[index-1].Branch, SessionPlaceHeadLog
}

type segmentLink struct {
	position int
	rule     SegmentLinkRule
}

type segmentSessionState struct {
	record RecordedSession
	// own lists the positions in record.Items this session owns.
	own        []int
	copied     int
	copiedFrom map[int]struct{}
	startedMs  int64
	links      map[string]segmentLink
	segments   []segmentSpan
	// rest is the first owned position after the last segment.
	rest int
}

type segmentSpan struct {
	first, last int
	commits     []string
	closesTurn  bool
}

// SessionRecordRanges names the records behind each range of one session: its
// segments in order, then its uncommitted part turn by turn. A copied record
// belongs to another session and is in none of them.
type SessionRecordRanges struct {
	Provider ProviderKind
	ID       string
	// Source and Continued are where the tool keeps the records, as the
	// session has them.
	Source    string
	Continued []string
	Ranges    [][]string
	// Read lists every record the session's files give, once and in their
	// order: the records the ranges name and the copies of records that
	// belong to another session.
	Read []SessionRecordRead
	// Usage is the token usage of the same records, counted by
	// SessionUsageSlots and split at the same ranges; nil when the tool's
	// usage was not read.
	Usage []AnchoredUsageSlot
}

// BuildSegmentReport applies the linking and cutting rules to the records.
func BuildSegmentReport(in SegmentInputs) SegmentReport {
	report, _ := BuildSegmentReportWithRecords(in)
	return report
}

// BuildSegmentReportWithRecords returns the same report together with the
// record identifiers behind every range, one entry per session in the order
// of the report's sessions.
func BuildSegmentReportWithRecords(in SegmentInputs) (SegmentReport, []SessionRecordRanges) {
	states := make([]*segmentSessionState, len(in.Sessions))
	for index, session := range in.Sessions {
		states[index] = &segmentSessionState{record: session, copiedFrom: map[int]struct{}{}, links: map[string]segmentLink{}}
	}
	// A stable order first, so ties below never depend on input order.
	sort.SliceStable(states, func(i, j int) bool {
		a, b := states[i].record, states[j].record
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.Parent < b.Parent
	})
	assignRecordOwners(states, in.Withheld, in.Reclaimed)

	roots := newWorktreeRoots(in.Git.Worktrees, in.Git.CaseInsensitive)
	commits := newCommitIndex(in.Git.Commits)
	printed := linkPrintedNumbers(states, commits)
	linkByFolderAndTime(states, in.Git.Worktrees, roots, commits, printed)
	linkGoneWorktreeCommits(states, in.Git.Worktrees, roots, commits, printed)
	linkHeldWork(states, in.Git.Worktrees, roots, commits, in.CommitFiles)
	for _, state := range states {
		state.cut()
	}
	report := assembleSegmentReport(in, states, roots, commits)
	type sessionKey struct {
		provider   ProviderKind
		id, parent string
	}
	byKey := make(map[sessionKey]*segmentSessionState, len(states))
	for _, state := range states {
		byKey[sessionKey{state.record.Provider, state.record.ID, state.record.Parent}] = state
	}
	records := make([]SessionRecordRanges, len(report.Sessions))
	for index, session := range report.Sessions {
		state := byKey[sessionKey{session.Provider, session.ID, session.Parent}]
		ranges := SessionRecordRanges{Provider: session.Provider, ID: session.ID, Source: state.record.Source,
			Continued: append([]string(nil), state.record.Continued...), Ranges: [][]string{}}
		ids := func(first, last int) []string {
			out := make([]string, 0, last-first+1)
			for position := first; position <= last; position++ {
				out = append(out, state.record.Items[state.own[position]].ID)
			}
			return out
		}
		// Every record of the files, once: a copy of an earlier record of
		// the same session is the same record, and was counted where it
		// was first read.
		own := make([]bool, len(state.record.Items))
		for _, position := range state.own {
			own[position] = true
		}
		seen := make(map[string]struct{}, len(state.record.Items))
		ranges.Read = make([]SessionRecordRead, 0, len(state.record.Items))
		for position, item := range state.record.Items {
			if _, dup := seen[item.ID]; dup && item.ID != "" {
				continue
			}
			if item.ID != "" {
				seen[item.ID] = struct{}{}
			}
			read := SessionRecordRead{ID: item.ID, Copy: !own[position]}
			if key := item.copyKey(state.record.Provider); key != item.ID {
				read.Key, read.AtMs = key, item.AtMs
			}
			_, withheld := in.Withheld[state.record.Provider][item.ID]
			read.Withheld = withheld && read.Copy
			ranges.Read = append(ranges.Read, read)
		}
		// bounds are the first own position of every range, in order.
		var bounds []int
		for _, span := range state.segments {
			ranges.Ranges = append(ranges.Ranges, ids(span.first, span.last))
			bounds = append(bounds, span.first)
		}
		// The uncommitted part is listed turn by turn, so that the place of
		// every turn in the conversation is known.
		starts := state.turnStarts(state.rest, len(state.own)-1)
		for index, first := range starts {
			last := len(state.own) - 1
			if index+1 < len(starts) {
				last = starts[index+1] - 1
			}
			ranges.Ranges = append(ranges.Ranges, ids(first, last))
			bounds = append(bounds, first)
		}
		if state.record.UsageRead {
			// The token usage is counted from the same records and split at
			// the same ranges, so it fits the report built with them.
			own := make([]RecordedItem, len(state.own))
			for position, item := range state.own {
				own[position] = state.record.Items[item]
			}
			ranges.Usage = SessionUsageSlots(own, bounds)
		}
		records[index] = ranges
	}
	return report, records
}

type recordHolderKey struct {
	provider ProviderKind
	id       string
}

// assignRecordOwners counts every record once. Tools copy the earlier part of
// a conversation into a new session file when a session is forked or resumed,
// keeping each record's identifier and time. A record held by several
// sessions belongs to the one that started first. Because a copy keeps its
// original time, a session starts at its earliest record no other session
// holds; a session whose records were all copied onward starts at its last.
//
// A withheld record, one a session removed from the server held, belongs
// instead to the first session that names it in reclaimed, as the report the
// server holds of that session holds it already; else it stays with the
// removed session when that one started first, and belongs to none
// otherwise: it is then a copy in the files of every session that holds it.
// Who starts first does not change with it, so the sessions keep their
// order.
func assignRecordOwners(states []*segmentSessionState, withheld map[ProviderKind]map[string]string, reclaimed map[string]map[string]bool) {
	keys := make([]string, len(states))
	for index, state := range states {
		keys[index] = CollectorSessionKey(state.record.Provider, state.record.ID)
	}
	// earlier reports whether other started before owner; states are
	// sorted, so the lower index wins a tie on time.
	earlier := func(other, owner int) bool {
		return states[other].startedMs < states[owner].startedMs || (states[other].startedMs == states[owner].startedMs && other < owner)
	}
	holders := map[recordHolderKey][]int{}
	for index, state := range states {
		seen := map[string]struct{}{}
		for _, item := range state.record.Items {
			if _, dup := seen[item.ID]; dup || item.ID == "" {
				continue
			}
			seen[item.ID] = struct{}{}
			key := recordHolderKey{state.record.Provider, item.copyKey(state.record.Provider)}
			holders[key] = append(holders[key], index)
		}
	}
	for _, state := range states {
		var unique, last int64
		hasItems, hasUnique := false, false
		for _, item := range state.record.Items {
			if !hasItems || item.AtMs > last {
				last = item.AtMs
			}
			hasItems = true
			alone := item.ID == "" || len(holders[recordHolderKey{state.record.Provider, item.copyKey(state.record.Provider)}]) == 1
			if alone && (!hasUnique || item.AtMs < unique) {
				unique, hasUnique = item.AtMs, true
			}
		}
		switch {
		case hasUnique:
			state.startedMs = unique
		case hasItems:
			state.startedMs = last
		default:
			state.startedMs = state.record.StartedMs
		}
	}
	for index, state := range states {
		seen := map[string]struct{}{}
		for position, item := range state.record.Items {
			if item.ID == "" {
				state.own = append(state.own, position)
				continue
			}
			if _, dup := seen[item.ID]; dup {
				continue
			}
			seen[item.ID] = struct{}{}
			key := item.copyKey(state.record.Provider)
			by, held := withheld[state.record.Provider][item.ID]
			owner, taker := index, -1
			for _, other := range holders[recordHolderKey{state.record.Provider, key}] {
				if earlier(other, owner) {
					owner = other
				}
				if held && reclaimed[keys[other]][item.ID] && (taker < 0 || earlier(other, taker)) {
					taker = other
				}
			}
			switch {
			case held && taker >= 0:
				owner = taker
			case held && states[owner].record.ID != by:
				owner = -1
			}
			if owner == index {
				state.own = append(state.own, position)
				continue
			}
			state.copied++
			if owner >= 0 {
				state.copiedFrom[owner] = struct{}{}
			}
		}
	}
}

type worktreeRoots struct {
	paths []string
	index []int
	// caseInsensitive compares folder names without regard to case.
	caseInsensitive bool
}

func newWorktreeRoots(worktrees []RecordedWorktree, caseInsensitive bool) worktreeRoots {
	roots := worktreeRoots{caseInsensitive: caseInsensitive}
	for index, worktree := range worktrees {
		for _, path := range append([]string{worktree.Root}, worktree.Aliases...) {
			if path = strings.TrimRight(path, "/"); path != "" {
				roots.paths = append(roots.paths, path)
				roots.index = append(roots.index, index)
			}
		}
	}
	return roots
}

// of returns the worktree holding folder, preferring the deepest root, or -1.
func (r worktreeRoots) of(folder string) int {
	best, _ := r.deepest(folder)
	return best
}

// deepest returns the worktree of the deepest root holding folder, or -1,
// and where that root ends in folder: its length in bytes of folder, which
// without regard to case can differ from the root's own.
func (r worktreeRoots) deepest(folder string) (int, int) {
	best, rootLength, end := -1, -1, -1
	for index, root := range r.paths {
		if len(root) <= rootLength {
			continue
		}
		if at, ok := folderWithinAt(folder, root, r.caseInsensitive); ok {
			best, rootLength, end = r.index[index], len(root), at
		}
	}
	return best, end
}

// nestedWorktreeFolders are where tools keep worktrees inside another
// worktree: Claude Code under .claude/worktrees.
var nestedWorktreeFolders = []string{"/.claude/worktrees/"}

// holding is the worktree a command in folder worked in. It is the one of
// returns, except for a folder in a place where worktrees are kept inside
// another worktree that holds no worktree now: that worktree has been
// removed, and the folder was never part of the one around it.
func (r worktreeRoots) holding(folder string) int {
	best, length := r.deepest(folder)
	if best < 0 {
		return best
	}
	for _, place := range nestedWorktreeFolders {
		if hasFolderPrefix(folder[length:], place, r.caseInsensitive) {
			return -1
		}
	}
	return best
}

// SessionRecordScope tells a reader which sessions belong to the repository:
// a session whose working folder is inside one of the repository's worktrees.
// The one fallback is a remote address the tool recorded that names the same
// origin, for a session whose folder is no longer a worktree.
type SessionRecordScope struct {
	Folders []string
	Origin  string
	// CaseInsensitive compares folder names without regard to case, as the
	// file systems of Windows do.
	CaseInsensitive bool `json:",omitempty"`
}

// ScopeOf returns the scope of the repository Git recorded.
func (g GitRecords) ScopeOf() SessionRecordScope {
	return SessionRecordScope{Folders: newWorktreeRoots(g.Worktrees, g.CaseInsensitive).paths, Origin: g.Origin, CaseInsensitive: g.CaseInsensitive}
}

// Holds reports whether folder is inside one of the repository's worktrees.
func (s SessionRecordScope) Holds(folder string) bool {
	for _, root := range s.Folders {
		if folderWithin(folder, root, s.CaseInsensitive) {
			return true
		}
	}
	return false
}

// folderWithin reports whether folder is root or inside it. Both are in the
// form the adapters give folders: separated by '/', without a trailing one.
func folderWithin(folder, root string, caseInsensitive bool) bool {
	_, ok := folderWithinAt(folder, root, caseInsensitive)
	return ok
}

// folderWithinAt is folderWithin, and also where root ends in folder.
func folderWithinAt(folder, root string, caseInsensitive bool) (int, bool) {
	if !caseInsensitive {
		return len(root), folder == root || strings.HasPrefix(folder, root+"/")
	}
	end, ok := upperCasePrefix(folder, root)
	return end, ok && (end == len(folder) || folder[end] == '/')
}

// hasFolderPrefix is strings.HasPrefix, without regard to case when
// caseInsensitive is set.
func hasFolderPrefix(folder, prefix string, caseInsensitive bool) bool {
	if !caseInsensitive {
		return strings.HasPrefix(folder, prefix)
	}
	_, ok := upperCasePrefix(folder, prefix)
	return ok
}

// upperCasePrefix reports whether s begins with prefix when each character
// of both is taken in its simple upper case, as NTFS compares names (one
// character at a time, by a table of upper cases), and returns the length
// in bytes of that beginning of s. strings.EqualFold is not used: it takes
// as equal names NTFS keeps apart, such as the Kelvin sign and k, and its
// matches can differ in length in bytes. A byte that is not UTF-8 matches
// only itself.
func upperCasePrefix(s, prefix string) (int, bool) {
	at := 0
	for index := 0; index < len(prefix); {
		if at >= len(s) {
			return 0, false
		}
		want, wantSize := utf8.DecodeRuneInString(prefix[index:])
		got, gotSize := utf8.DecodeRuneInString(s[at:])
		switch {
		case want == utf8.RuneError && wantSize == 1, got == utf8.RuneError && gotSize == 1:
			if wantSize != gotSize || prefix[index] != s[at] {
				return 0, false
			}
		case want != got && unicode.ToUpper(want) != unicode.ToUpper(got):
			return 0, false
		}
		index, at = index+wantSize, at+gotSize
	}
	return at, true
}

type commitIndex struct {
	commits  []RecordedCommit
	byPrefix map[string][]int
	bySHA    map[string]int
}

func newCommitIndex(commits []RecordedCommit) commitIndex {
	index := commitIndex{commits: commits, byPrefix: map[string][]int{}, bySHA: map[string]int{}}
	for position, commit := range commits {
		if len(commit.SHA) < 7 {
			continue
		}
		if _, dup := index.bySHA[commit.SHA]; dup {
			continue
		}
		index.bySHA[commit.SHA] = position
		index.byPrefix[commit.SHA[:7]] = append(index.byPrefix[commit.SHA[:7]], position)
	}
	return index
}

func withinCommand(command RecordedCommand, atMs int64) bool {
	return command.StartedMs-segmentSlackBeforeMs <= atMs && atMs <= command.EndedMs+segmentSlackAfterMs
}

// linkPrintedNumbers applies the first rule and returns the commits it linked.
func linkPrintedNumbers(states []*segmentSessionState, commits commitIndex) map[string]struct{} {
	printed := map[string]struct{}{}
	for _, state := range states {
		for position, itemIndex := range state.own {
			for _, command := range state.record.Items[itemIndex].Commands {
				for _, token := range command.Tokens {
					if len(token) < 7 {
						continue
					}
					for _, candidate := range commits.byPrefix[token[:7]] {
						commit := commits.commits[candidate]
						if !strings.HasPrefix(commit.SHA, token) || !withinCommand(command, commit.CreatedSec*1000) {
							continue
						}
						if _, linked := state.links[commit.SHA]; !linked {
							state.links[commit.SHA] = segmentLink{position, SegmentLinkPrintedNumber}
						}
						printed[commit.SHA] = struct{}{}
					}
				}
			}
		}
	}
	return printed
}

// linkByFolderAndTime applies the one fallback, only to commits no session
// printed. A command counts for a worktree it ran in, by its text or the
// folder the tool recorded. When some of the commands running then ran a git
// command that gives the commit's subject, there or in a folder their text
// does not name, only they are linked.
func linkByFolderAndTime(states []*segmentSessionState, worktrees []RecordedWorktree, roots worktreeRoots, commits commitIndex, printed map[string]struct{}) {
	type running struct {
		state    *segmentSessionState
		position int
		command  RecordedCommand
	}
	byWorktree := make([][]running, len(worktrees))
	// unnamed are the commands that ran a git command with a message in a
	// folder their text does not name: it can have been any worktree.
	var unnamed []running
	for _, state := range states {
		for position, itemIndex := range state.own {
			for _, command := range state.record.Items[itemIndex].Commands {
				// A command runs where its text took it, which may be
				// another worktree than the folder the tool recorded.
				seen := map[int]bool{}
				for _, folder := range command.RanIn() {
					if worktree := roots.holding(folder); worktree >= 0 && !seen[worktree] {
						seen[worktree] = true
						byWorktree[worktree] = append(byWorktree[worktree], running{state, position, command})
					}
				}
				for _, made := range command.Commits {
					if made.Folder == "" && made.Named() {
						unnamed = append(unnamed, running{state, position, command})
						break
					}
				}
			}
		}
	}
	for index, worktree := range worktrees {
		for _, made := range worktree.Made {
			if _, done := printed[made.SHA]; done {
				continue
			}
			var object *RecordedCommit
			if position, known := commits.bySHA[made.SHA]; known {
				object = &commits.commits[position]
			}
			// names reports whether the command ran a git command that gives
			// the commit's subject, in this worktree or a folder its text
			// does not name.
			names := func(command RecordedCommand) bool {
				if object == nil {
					return false
				}
				for _, git := range command.Commits {
					if (git.Folder == "" || roots.holding(git.Folder) == index) && git.Names(*object) {
						return true
					}
				}
				return false
			}
			var here, committing []running
			for _, candidate := range byWorktree[index] {
				if !withinCommand(candidate.command, made.AtSec*1000) {
					continue
				}
				here = append(here, candidate)
				if names(candidate.command) {
					committing = append(committing, candidate)
				}
			}
			for _, candidate := range unnamed {
				if withinCommand(candidate.command, made.AtSec*1000) && names(candidate.command) && !slices.ContainsFunc(committing, func(other running) bool {
					return other.state == candidate.state && other.position == candidate.position
				}) {
					committing = append(committing, candidate)
				}
			}
			if len(committing) > 0 {
				here = committing
			}
			for _, candidate := range here {
				if _, linked := candidate.state.links[made.SHA]; !linked {
					candidate.state.links[made.SHA] = segmentLink{candidate.position, SegmentLinkFolderAndTime}
				}
			}
		}
	}
}

// linkGoneWorktreeCommits applies the fallback to a commit no HEAD log
// records, because the worktree it was made in has since been removed and
// its HEAD log with it. The commit object is still in the repository. It is
// linked to the one session whose command, while the commit was created, ran
// git commit or git merge with the commit's subject in its text, in a folder
// no worktree holds now or one the text does not name. A worktree that still
// exists would have recorded the commit in its HEAD log, and a commit whose
// message the text does not give cannot be told from one someone else made
// at that moment. A command that gives a subject counts for no more commits
// of that subject than it makes, less those it printed or a HEAD log
// recorded. A copy of an earlier commit, as a rebase writes, is linked
// through its original instead.
func linkGoneWorktreeCommits(states []*segmentSessionState, worktrees []RecordedWorktree, roots worktreeRoots, commits commitIndex, printed map[string]struct{}) {
	recorded := map[string]struct{}{}
	for _, worktree := range worktrees {
		for _, made := range worktree.Made {
			recorded[made.SHA] = struct{}{}
		}
	}
	type copyKey struct {
		authoredSec int64
		email       string
		subject     string
	}
	// A copy keeps the author, author time and subject of its original. It is
	// made later, or, when the rewrite keeps the commit time too, at the same
	// second as an original another rule links.
	type earliest struct {
		createdSec int64
		linked     []string
	}
	first := map[copyKey]*earliest{}
	var unique []RecordedCommit
	for position, commit := range commits.commits {
		if indexed, known := commits.bySHA[commit.SHA]; !known || indexed != position {
			continue
		}
		unique = append(unique, commit)
		key := copyKey{commit.AuthoredSec, commit.AuthorEmail, commit.Subject}
		at := first[key]
		if at == nil || commit.CreatedSec < at.createdSec {
			at = &earliest{createdSec: commit.CreatedSec}
			first[key] = at
		}
		_, done := printed[commit.SHA]
		_, made := recorded[commit.SHA]
		if commit.CreatedSec == at.createdSec && (done || made) {
			at.linked = append(at.linked, commit.SHA)
		}
	}
	open := map[string]bool{}
	for _, commit := range unique {
		_, done := printed[commit.SHA]
		_, made := recorded[commit.SHA]
		at := first[copyKey{commit.AuthoredSec, commit.AuthorEmail, commit.Subject}]
		if !done && !made && commit.CreatedSec <= at.createdSec && len(at.linked) == 0 {
			open[commit.SHA] = true
		}
	}
	if len(open) == 0 {
		return
	}
	sort.Slice(unique, func(i, j int) bool {
		if unique[i].CreatedSec != unique[j].CreatedSec {
			return unique[i].CreatedSec < unique[j].CreatedSec
		}
		return unique[i].SHA < unique[j].SHA
	})
	type claim struct {
		state    *segmentSessionState
		position int
	}
	claims := map[string][]claim{}
	for _, state := range states {
		for position, itemIndex := range state.own {
			for _, command := range state.record.Items[itemIndex].Commands {
				// The git commands that can have made a commit no HEAD log
				// records, by the message each gives.
				makes := map[CommandCommit]int{}
				for _, made := range command.Commits {
					if made.Named() && (made.Folder == "" || roots.holding(made.Folder) < 0) {
						made.Folder = ""
						makes[made]++
					}
				}
				if len(makes) == 0 {
					continue
				}
				from := sort.Search(len(unique), func(i int) bool {
					return unique[i].CreatedSec*1000 >= command.StartedMs-segmentSlackBeforeMs
				})
				// A commit and its copies count once: a rebase in the same
				// text, or a rewrite that keeps the dates, copies it.
				found := map[CommandCommit]map[copyKey][]string{}
				accounted := map[CommandCommit]map[copyKey]bool{}
				for _, commit := range unique[from:] {
					if !withinCommand(command, commit.CreatedSec*1000) {
						break
					}
					known := !open[commit.SHA] && (commandPrinted(command, commit.SHA) || hasKey(recorded, commit.SHA))
					if !open[commit.SHA] && !known {
						continue
					}
					key := copyKey{commit.AuthoredSec, commit.AuthorEmail, commit.Subject}
					for made := range makes {
						switch {
						case !made.Names(commit):
						case known:
							if accounted[made] == nil {
								accounted[made] = map[copyKey]bool{}
							}
							accounted[made][key] = true
						default:
							if found[made] == nil {
								found[made] = map[copyKey][]string{}
							}
							found[made][key] = append(found[made][key], commit.SHA)
						}
					}
				}
				for made, keys := range found {
					count := len(keys)
					for key := range accounted[made] {
						if _, same := keys[key]; !same {
							count++
						}
					}
					if count > makes[made] {
						// More commits than the command makes: which are its
						// own is not known.
						continue
					}
					for _, shas := range keys {
						for _, sha := range shas {
							claims[sha] = append(claims[sha], claim{state, position})
						}
					}
				}
			}
		}
	}
	for sha, list := range claims {
		chosen := list[0]
		for _, other := range list[1:] {
			if other.state != chosen.state {
				chosen.state = nil
				break
			}
			if other.position < chosen.position {
				chosen.position = other.position
			}
		}
		if chosen.state == nil {
			// Commands of two sessions could have made it.
			continue
		}
		if _, linked := chosen.state.links[sha]; !linked {
			chosen.state.links[sha] = segmentLink{chosen.position, SegmentLinkFolderAndTime}
		}
	}
}

// commandPrinted reports whether the command's output printed the commit's
// number.
func commandPrinted(command RecordedCommand, sha string) bool {
	for _, token := range command.Tokens {
		if len(token) >= 7 && strings.HasPrefix(sha, token) {
			return true
		}
	}
	return false
}

func hasKey(set map[string]struct{}, key string) bool {
	_, ok := set[key]
	return ok
}

// cut closes a segment at every command that made a commit. The last commit of
// a turn keeps the rest of that turn; earlier commits of the turn close right
// after their command. A command that made several commits ends one segment
// linked to all of them.
func (s *segmentSessionState) cut() {
	cuts := map[int][]string{}
	for sha, link := range s.links {
		cuts[link.position] = append(cuts[link.position], sha)
	}
	positions := make([]int, 0, len(cuts))
	for position := range cuts {
		positions = append(positions, position)
	}
	sort.Ints(positions)
	begin := 0
	for index, position := range positions {
		turn := s.record.Items[s.own[position]].Turn
		end := position
		for turn != "" && end+1 < len(s.own) && s.record.Items[s.own[end+1]].Turn == turn {
			end++
		}
		closes := turn != "" && (index+1 == len(positions) || positions[index+1] > end)
		if !closes {
			end = position
		}
		shas := cuts[position]
		sort.Strings(shas)
		s.segments = append(s.segments, segmentSpan{first: begin, last: end, commits: shas, closesTurn: closes})
		begin = end + 1
	}
	s.rest = begin
}

func segmentTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")
}

func (s *segmentSessionState) span(first, last int) SegmentRange {
	out := SegmentRange{Records: last - first + 1}
	items := s.record.Items
	out.First, out.Last = items[s.own[first]].ID, items[s.own[last]].ID
	startedMs, endedMs := items[s.own[first]].AtMs, items[s.own[first]].AtMs
	for position := first; position <= last; position++ {
		item := items[s.own[position]]
		out.Commands += len(item.Commands)
		if item.AtMs < startedMs {
			startedMs = item.AtMs
		}
		if item.AtMs > endedMs {
			endedMs = item.AtMs
		}
	}
	out.StartedAt, out.EndedAt = segmentTime(startedMs), segmentTime(endedMs)
	origins := make([]SessionOrigin, 0, last-first+1)
	for position := first; position <= last; position++ {
		origins = append(origins, items[s.own[position]].Origin())
	}
	out.Origin = SessionOriginOf(s.record.Provider, origins)
	return out
}

// turnStarts lists the positions, among the session's own records from first
// to last, where a turn begins. Records the tool gave the same turn are one
// turn; a record without a turn is a turn of its own.
func (s *segmentSessionState) turnStarts(first, last int) []int {
	var starts []int
	for position := first; position <= last; position++ {
		turn := s.record.Items[s.own[position]].Turn
		if position == first || turn == "" || turn != s.record.Items[s.own[position-1]].Turn {
			starts = append(starts, position)
		}
	}
	return starts
}

// places reads where an uncommitted part was worked on. A tool-recorded branch
// is used as is. Otherwise the worktree's HEAD log gives the branch at that
// time, and a worktree with no recorded move gives the branch it is on now. A
// folder outside every worktree is never turned into a guess.
func (s *segmentSessionState) places(first, last int, worktrees []RecordedWorktree, roots worktreeRoots) []SessionPlace {
	var places []SessionPlace
	seen := map[SessionPlace]struct{}{}
	started := strings.TrimRight(s.record.StartFolder, "/")
	add := func(folder string, atMs int64, branch string, detached bool) {
		if folder == "" {
			return
		}
		index := roots.of(folder)
		var place SessionPlace
		switch {
		case index < 0 && s.record.Scope == SessionScopeOriginURL && started != "" && folderWithin(folder, started, roots.caseInsensitive):
			place = SessionPlace{Worktree: started, Removed: true, Rule: SessionPlaceRemovedFolder}
		case index < 0:
			return
		case branch != "" || detached:
			place = SessionPlace{Worktree: worktrees[index].Root, Branch: branch, Rule: SessionPlaceRecorded}
		default:
			name, rule := worktrees[index].BranchAt(atMs / 1000)
			place = SessionPlace{Worktree: worktrees[index].Root, Branch: name, Rule: rule}
		}
		if _, dup := seen[place]; !dup {
			seen[place] = struct{}{}
			places = append(places, place)
		}
	}
	items := s.record.Items
	for position := first; position <= last; position++ {
		item := items[s.own[position]]
		add(item.Folder, item.AtMs, item.Branch, item.Detached)
	}
	if len(places) == 0 {
		add(s.record.StartFolder, items[s.own[first]].AtMs, "", false)
	}
	return places
}

func (s *segmentSessionState) kind() (claude, sub bool) {
	return s.record.Provider == ProviderClaude, s.record.Sub
}

func (c *SegmentSessionCounts) add(claude, sub bool, n int) {
	c.Total += n
	switch {
	case claude && sub:
		c.ClaudeSub += n
	case claude:
		c.Claude += n
	case sub:
		c.CodexSub += n
	default:
		c.Codex += n
	}
}

func assembleSegmentReport(in SegmentInputs, states []*segmentSessionState, roots worktreeRoots, commits commitIndex) SegmentReport {
	report := SegmentReport{
		Version:    SegmentReportVersion,
		Repository: SegmentRepository{Root: in.Git.Root, Origin: in.Git.Origin, Worktrees: len(in.Git.Worktrees)},
		Unread:     append([]UnreadSessionRecord{}, in.Unread...),
		Sessions:   []SegmentedSession{},
		Commits:    []SegmentCommit{},
		Spawns:     []SessionSpawn{},
		AgentCalls: []SessionAgentCall{},
	}
	sort.SliceStable(report.Unread, func(i, j int) bool {
		a, b := report.Unread[i], report.Unread[j]
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.Reason < b.Reason
	})
	summary := &report.Summary
	summary.UnreadRecords = len(report.Unread)

	linked := map[string][]SegmentCommitSession{}
	startedMs := make([]int64, 0, len(states))
	for _, state := range states {
		record := state.record
		claude, sub := state.kind()
		session := SegmentedSession{
			Provider: record.Provider, ID: record.ID, Sub: record.Sub, Parent: record.Parent, Scope: record.Scope,
			Records: len(state.own), CopiedRecords: state.copied, FileCopies: record.FileCopies,
			Segments: []SessionSegment{}, Title: state.title(), Said: state.said(roots),
		}
		for owner := range state.copiedFrom {
			session.CopiedFrom = append(session.CopiedFrom, states[owner].record.ID)
		}
		sort.Strings(session.CopiedFrom)
		if len(state.own) > 0 {
			whole := state.span(0, len(state.own)-1)
			session.StartedAt, session.EndedAt, session.Commands = whole.StartedAt, whole.EndedAt, whole.Commands
		} else {
			session.StartedAt = segmentTime(record.StartedMs)
		}
		for _, span := range state.segments {
			segment := SessionSegment{SegmentRange: state.span(span.first, span.last), ClosesTurn: span.closesTurn}
			for _, sha := range span.commits {
				rule := state.links[sha].rule
				segment.Commits = append(segment.Commits, SegmentCommitLink{SHA: sha, Rule: rule})
				linked[sha] = append(linked[sha], SegmentCommitSession{Provider: record.Provider, ID: record.ID, Rule: rule})
			}
			session.Segments = append(session.Segments, segment)
			if len(span.commits) == 1 {
				summary.SegmentsWithOneCommit++
			} else {
				summary.SegmentsWithMoreCommits++
			}
		}
		if state.rest < len(state.own) {
			part := &UncommittedPart{SegmentRange: state.span(state.rest, len(state.own)-1), Turns: []TurnMark{}}
			for _, position := range state.turnStarts(state.rest, len(state.own)-1) {
				item := state.record.Items[state.own[position]]
				part.Turns = append(part.Turns, TurnMark{First: item.ID, Ordinal: position, StartedAt: segmentTime(item.AtMs)})
			}
			part.Places = state.places(state.rest, len(state.own)-1, in.Git.Worktrees, roots)
			if part.Places == nil {
				part.Places, part.Unplaced = []SessionPlace{}, true
				summary.UnplacedUncommittedParts++
			}
			session.Uncommitted = part
		}
		summary.Sessions.add(claude, sub, 1)
		summary.Segments.add(claude, sub, len(session.Segments))
		if len(session.Segments) > 0 {
			summary.SessionsWithCommits.add(claude, sub, 1)
		} else {
			summary.SessionsWithoutCommits.add(claude, sub, 1)
		}
		summary.CopiedRecords += state.copied
		summary.SessionFileCopies += record.FileCopies
		report.Sessions = append(report.Sessions, session)
		startedMs = append(startedMs, state.startedMs)
	}
	// states are already ordered by tool and identifier; a stable sort by start
	// keeps that order among sessions that started together.
	order := make([]int, len(report.Sessions))
	for index := range order {
		order[index] = index
	}
	sort.SliceStable(order, func(i, j int) bool { return startedMs[order[i]] < startedMs[order[j]] })
	sessions := make([]SegmentedSession, len(order))
	for index, from := range order {
		sessions[index] = report.Sessions[from]
	}
	report.Sessions = sessions

	report.Commits = assembleSegmentCommits(in.Git.Worktrees, commits, linked, summary)
	report.Spawns = assembleSessionSpawns(states)
	summary.Spawns = len(report.Spawns)
	report.AgentCalls = assembleAgentCalls(in.Calls, states)
	summary.AgentCalls = len(report.AgentCalls)
	return report
}

func assembleSegmentCommits(worktrees []RecordedWorktree, commits commitIndex, linked map[string][]SegmentCommitSession, summary *SegmentSummary) []SegmentCommit {
	madeIn := map[string][]string{}
	madeAt := map[string]int64{}
	for _, worktree := range worktrees {
		for _, made := range worktree.Made {
			if _, known := madeAt[made.SHA]; !known || made.AtSec < madeAt[made.SHA] {
				madeAt[made.SHA] = made.AtSec
			}
			present := false
			for _, root := range madeIn[made.SHA] {
				present = present || root == worktree.Root
			}
			if !present {
				madeIn[made.SHA] = append(madeIn[made.SHA], worktree.Root)
			}
		}
	}
	all := map[string]struct{}{}
	for sha := range linked {
		all[sha] = struct{}{}
	}
	for sha := range madeIn {
		all[sha] = struct{}{}
	}
	type copyKey struct {
		authoredSec int64
		email       string
		subject     string
	}
	copies := map[copyKey][]string{}
	for _, commit := range commits.commits {
		if commit.OnBranch {
			key := copyKey{commit.AuthoredSec, commit.AuthorEmail, commit.Subject}
			copies[key] = append(copies[key], commit.SHA)
		}
	}
	out := make([]SegmentCommit, 0, len(all))
	for sha := range all {
		entry := SegmentCommit{SHA: sha, Sessions: append([]SegmentCommitSession{}, linked[sha]...), MadeIn: madeIn[sha]}
		sort.Strings(entry.MadeIn)
		sort.SliceStable(entry.Sessions, func(i, j int) bool {
			a, b := entry.Sessions[i], entry.Sessions[j]
			if a.Provider != b.Provider {
				return a.Provider < b.Provider
			}
			return a.ID < b.ID
		})
		createdSec := madeAt[sha]
		if position, known := commits.bySHA[sha]; known {
			commit := commits.commits[position]
			createdSec = commit.CreatedSec
			switch others := copies[copyKey{commit.AuthoredSec, commit.AuthorEmail, commit.Subject}]; {
			case commit.OnBranch:
				entry.Local.State = LocalCommitOnBranch
			case len(others) > 0:
				entry.Local.State = LocalCommitThroughCopy
				entry.Local.Copies = append([]string{}, others...)
				sort.Strings(entry.Local.Copies)
			default:
				entry.Local.State = LocalCommitNotOnBranch
			}
		} else {
			entry.Local.State = LocalCommitNoObject
		}
		entry.CreatedAt = segmentTime(createdSec * 1000)
		out = append(out, entry)

		if _, recorded := madeIn[sha]; recorded {
			summary.HeadLogCommits++
			if len(entry.Sessions) == 0 {
				summary.HeadLogCommitsNoSession++
			}
		}
		if len(entry.Sessions) == 0 {
			continue
		}
		summary.LinkedCommits++
		// Every link to one commit comes from the same rule: the fallback is
		// used only when no session printed the commit, and held work only
		// when neither linked it.
		switch entry.Sessions[0].Rule {
		case SegmentLinkPrintedNumber:
			summary.LinkedByPrintedNumber++
		case SegmentLinkHeldWork:
			summary.LinkedByHeldWork++
		default:
			summary.LinkedByFolderAndTime++
		}
		if len(entry.Sessions) == 1 {
			summary.CommitsWithOneSession++
		} else {
			summary.CommitsWithMoreSessions++
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].SHA < out[j].SHA
	})
	return out
}

// assembleSessionSpawns reports who spawned whom. The point in the parent is
// the parent's item that made the recorded call; when the tool did not record
// one, it is the parent's last record at the time the spawned session started.
func assembleSessionSpawns(states []*segmentSessionState) []SessionSpawn {
	type sessionKey struct {
		provider ProviderKind
		id       string
	}
	byID := map[sessionKey]*segmentSessionState{}
	for _, state := range states {
		key := sessionKey{state.record.Provider, state.record.ID}
		if byID[key] == nil {
			byID[key] = state
		}
	}
	spawns := []SessionSpawn{}
	for _, child := range states {
		if child.record.Parent == "" {
			continue
		}
		spawn := SessionSpawn{Provider: child.record.Provider, Parent: child.record.Parent, Child: child.record.ID}
		if parent := byID[sessionKey{child.record.Provider, child.record.Parent}]; parent != nil {
			spawn.ParentInScope = true
			position, rule := -1, SpawnPointRule("")
			if child.record.SpawnItem != "" {
				for candidate, itemIndex := range parent.own {
					if parent.record.Items[itemIndex].ID == child.record.SpawnItem {
						position, rule = candidate, SpawnPointToolCall
						break
					}
				}
			}
			if position < 0 {
				startedMs := child.record.StartedMs
				if len(child.record.Items) > 0 {
					startedMs = child.record.Items[0].AtMs
					for _, item := range child.record.Items {
						if item.AtMs < startedMs {
							startedMs = item.AtMs
						}
					}
				}
				for candidate, itemIndex := range parent.own {
					if startedMs > 0 && parent.record.Items[itemIndex].AtMs <= startedMs {
						position, rule = candidate, SpawnPointStartTime
					}
				}
			}
			if position >= 0 {
				spawn.AtRecord, spawn.Rule = parent.record.Items[parent.own[position]].ID, rule
				if rule == SpawnPointToolCall {
					spawn.CallID = child.record.SpawnCall
				}
				ordinal := position
				spawn.AtOrdinal = &ordinal
				spawn.ParentUncommitted = position >= parent.rest
				for index, span := range parent.segments {
					if position >= span.first && position <= span.last {
						spawn.ParentSegment = index + 1
					}
				}
			}
		}
		spawns = append(spawns, spawn)
	}
	sort.SliceStable(spawns, func(i, j int) bool {
		a, b := spawns[i], spawns[j]
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		if a.Parent != b.Parent {
			return a.Parent < b.Parent
		}
		return a.Child < b.Child
	})
	return spawns
}

func assembleAgentCalls(calls []RecordedAgentCall, states []*segmentSessionState) []SessionAgentCall {
	inScope := map[recordHolderKey]struct{}{}
	for _, state := range states {
		inScope[recordHolderKey{state.record.Provider, state.record.ID}] = struct{}{}
	}
	out := []SessionAgentCall{}
	for _, call := range calls {
		_, involved := inScope[recordHolderKey{call.Provider, call.From}]
		for _, receiver := range call.To {
			if _, ok := inScope[recordHolderKey{call.Provider, receiver}]; ok {
				involved = true
			}
		}
		if !involved {
			continue
		}
		to := append([]string{}, call.To...)
		sort.Strings(to)
		out = append(out, SessionAgentCall{Provider: call.Provider, Tool: call.Tool, From: call.From, To: to, Status: call.Status, At: segmentTime(call.AtMs), Record: call.Item})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.At != b.At {
			return a.At < b.At
		}
		if a.From != b.From {
			return a.From < b.From
		}
		if a.Record != b.Record {
			return a.Record < b.Record
		}
		return a.Tool < b.Tool
	})
	return out
}
