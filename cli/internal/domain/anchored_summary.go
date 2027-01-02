package domain

import (
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// A summary is what cxt writes down of a session when the session made a
// commit: what was done in the segment that ends at that commit. The server
// keeps one for a session at each commit a segment of it ends at. It is made
// by the rules a capture's memory is made by, from that segment's own
// conversation (SegmentConversation) and the tool's own memory.

// The limits the server holds a summary to.
const (
	anchoredSummaryTextLimit  = 64 << 10
	anchoredSummaryItemLimit  = 4 << 10
	anchoredSummaryItemsLimit = 256
)

// AnchoredSummaryBody is the text of a summary, as the server stores it.
type AnchoredSummaryBody struct {
	Summary   string   `json:"summary"`
	KeyFacts  []string `json:"key_facts"`
	OpenTasks []string `json:"open_tasks"`
	// TasksAuthoritative says that the open tasks are the tool's own list,
	// as the session kept it or as the summary the tool wrote of its
	// conversation gives it, and not what cxt picked out of the
	// conversation.
	TasksAuthoritative bool `json:"tasks_authoritative,omitempty"`
}

// cutSummaryText cuts text to limit bytes at the start of a character and
// drops zero bytes, which the server takes for something that is not text.
func cutSummaryText(text string, limit int) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\x00", "")
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func cutSummaryItems(items []string) []string {
	kept := []string{}
	for _, item := range items {
		if item = cutSummaryText(strings.TrimSpace(item), anchoredSummaryItemLimit); item == "" {
			continue
		}
		if len(kept) == anchoredSummaryItemsLimit {
			break
		}
		kept = append(kept, item)
	}
	return kept
}

// AnchoredSummaryOf returns what a digest says, within the limits the server
// holds a summary to. It answers false when the digest says nothing.
func AnchoredSummaryOf(digest MemoryDigest) (AnchoredSummaryBody, bool) {
	body := AnchoredSummaryBody{Summary: cutSummaryText(digest.Summary, anchoredSummaryTextLimit),
		KeyFacts: cutSummaryItems(digest.KeyFacts), OpenTasks: cutSummaryItems(digest.OpenTasks)}
	body.TasksAuthoritative = digest.TasksAuthoritative && len(body.OpenTasks) > 0
	return body, strings.TrimSpace(body.Summary) != "" || len(body.KeyFacts) > 0 || len(body.OpenTasks) > 0
}

// EventSpan is a run of a session's content events: from Start up to, not
// including, End, counted from the start of the content.
type EventSpan struct {
	Start int
	End   int
}

// AnchoredSummaryPoint is a place a session is summarized at: the commits a
// segment ends at, and where the segment's own events lie in the session's
// content.
type AnchoredSummaryPoint struct {
	Commits []string
	EventSpan
}

// AnchoredSummaryPoints lists where the report's session is summarized: once
// for each segment that ends at a commit and holds events of its own. The
// report must have its content attached.
func AnchoredSummaryPoints(body AnchoredSessionBody) []AnchoredSummaryPoint {
	points := []AnchoredSummaryPoint{}
	if body.Content == nil {
		return points
	}
	for _, segment := range body.Segments {
		start, end := segment.FirstEvent, segment.FirstEvent+segment.Events
		if len(segment.Commits) == 0 || start < 0 || end <= start || end > body.Content.Events {
			continue
		}
		point := AnchoredSummaryPoint{EventSpan: EventSpan{Start: start, End: end}}
		for _, commit := range segment.Commits {
			point.Commits = append(point.Commits, commit.SHA)
		}
		points = append(points, point)
	}
	return points
}

// SegmentConversation is what the summary at a commit is written from: the
// events of the segment that ends at the commit, as they were recorded.
// Left out are the summaries a coding tool wrote of the conversation when it
// compacted it (CompactionSummaryMessage) and the compaction events, whose
// replacement holds the context the tool kept of the conversation before
// them. Such a summary tells of the work before the compaction, which may be
// days and commits earlier, and is cumulative; it says nothing of what the
// segment did, so it is neither a commit's summary nor a part of one.
func SegmentConversation(conversation CIRDocument, span EventSpan) CIRDocument {
	out := conversation
	out.Events = make([]Event, 0, span.End-span.Start)
	for _, event := range conversation.Events[span.Start:span.End] {
		if event.Kind == EventCompaction || CompactionSummaryMessage(event) {
			continue
		}
		out.Events = append(out.Events, event)
	}
	return out
}

// CompactionSummaryMessage reports whether an event is the summary a coding
// tool wrote of the conversation when it compacted it: a message the tool
// flagged as one (Claude Code's isCompactSummary), or user-side text that
// opens as the tool opens such a summary (SummaryOpenerPrefixes), for a
// record that carries no flag.
func CompactionSummaryMessage(event Event) bool {
	if event.Kind != EventMessage {
		return false
	}
	if event.CompactSummary {
		return true
	}
	if event.Role != "user" {
		return false
	}
	for _, block := range event.Blocks {
		if strings.TrimSpace(block.Text) != "" {
			return startsWithAny(leftTrimmedText(block.Text), SummaryOpenerPrefixes)
		}
	}
	return false
}

// AnchoredSummaryOwed reports whether the report names a commit to summarize
// that is not among those already summarized, or whose segment holds more
// events than its summary was written from (from, by commit; a commit it does
// not name is settled). A commit is mostly summarized while its turn still
// runs, and what closes the turn is what the summary is to tell.
func AnchoredSummaryOwed(body AnchoredSessionBody, summarized []string, from map[string]int) bool {
	for _, point := range AnchoredSummaryPoints(body) {
		for _, commit := range point.Commits {
			if !slices.Contains(summarized, commit) || point.Outgrew(from[commit]) {
				return true
			}
		}
	}
	return false
}

// Outgrew reports whether the point's segment holds more events than the
// summary written from events of them; 0 is not known, and says no.
func (p AnchoredSummaryPoint) Outgrew(events int) bool {
	return events > 0 && p.End-p.Start > events
}

// AnchoredSummaryRemembered returns, sorted, the commits among done that the
// points still name: what a later run need not summarize again.
func AnchoredSummaryRemembered(points []AnchoredSummaryPoint, done map[string]struct{}) []string {
	kept := []string{}
	for _, point := range points {
		for _, commit := range point.Commits {
			if _, ok := done[commit]; ok {
				kept = append(kept, commit)
			}
		}
	}
	sort.Strings(kept)
	return kept
}

// AnchoredSummary is a session's summary at one commit as the server answers
// a read: where it belongs and what it says.
type AnchoredSummary struct {
	Provider     ProviderKind        `json:"provider"`
	SessionID    string              `json:"session_id"`
	Commit       string              `json:"commit"`
	Body         AnchoredSummaryBody `json:"body"`
	SegmentNo    int                 `json:"segment_no,omitempty"`
	UploaderName string              `json:"uploader_name,omitempty"`
	// At is the commit of the walk the summary stands at: its own commit,
	// the commit its pull request was merged as, or its copy. Pull is that
	// pull request's number when the walk reached the summary through the
	// commit the pull request became. A server that does not say where a
	// summary stands sends neither.
	At   string `json:"at,omitempty"`
	Pull int    `json:"pull,omitempty"`
}

// AnchoredMemory is what the server found along a branch, the summary of the
// newest commit first. Branch is the branch of the remote it read: the one
// asked for, or the default branch when the remote holds no branch of that
// name and the walk did not start at the caller's commits. Base is set when
// the walk started at the caller's commits the server holds: the newest of
// them. Branch is empty when the remote holds no branch of that name and the
// walk started there.
type AnchoredMemory struct {
	Branch    string            `json:"branch,omitempty"`
	Head      string            `json:"head,omitempty"`
	Base      string            `json:"base,omitempty"`
	Summaries []AnchoredSummary `json:"summaries"`
	// Rests are the parts of other people's sessions their authors show
	// before they are pushed. A server from before that names none.
	Rests []AnchoredRest `json:"rests,omitempty"`
	// Notes are what people wrote by hand about the commits along the branch,
	// at most three. A server from before that gives none.
	Notes []AnchoredMemoryNote `json:"notes,omitempty"`
	// OwnRests are the person's own sessions that went on after their last
	// commit, which no summary holds. A server from before that names none.
	OwnRests []AnchoredOwnRest `json:"own_rests,omitempty"`
	// ToolMemories are the memories the coding tools themselves wrote, when
	// they compacted, of the sessions that made the commits: the newest one of
	// each, the session with the newest commit first. A server from before
	// that gives none.
	ToolMemories []AnchoredToolMemory `json:"tool_memories,omitempty"`
}

// AnchoredToolMemory is such a memory: whose session it is when it is another
// person's, the newest commit the session had made by then, when it was
// written, and its text without that session's requests, tasks and plans.
type AnchoredToolMemory struct {
	Provider     ProviderKind `json:"provider"`
	SessionID    string       `json:"session"`
	Title        string       `json:"title,omitempty"`
	UploaderName string       `json:"uploader,omitempty"`
	AfterCommit  string       `json:"after_commit,omitempty"`
	WrittenAt    time.Time    `json:"written_at"`
	Text         string       `json:"text"`
}

// AnchoredOwnRest is such a session: its title when it has one, the commit it
// went on after when that is along the branch, and when it last went on.
type AnchoredOwnRest struct {
	Provider    ProviderKind `json:"provider"`
	SessionID   string       `json:"session"`
	Title       string       `json:"title,omitempty"`
	AfterCommit string       `json:"after_commit,omitempty"`
	LastAt      time.Time    `json:"last_at"`
}

// AnchoredMemoryNote is such a note: the commit it was written about, the one
// that commit stands at when it is another, who wrote it, when, and its text.
type AnchoredMemoryNote struct {
	Commit     string    `json:"commit"`
	At         string    `json:"at,omitempty"`
	AuthorName string    `json:"author,omitempty"`
	WrittenAt  time.Time `json:"written_at"`
	Text       string    `json:"text"`
}

// AnchoredRest is where such a part stands: whose session it is, the commit it
// follows when it follows one, the event it can be read from, the time of the
// last thing said in it, and the agent's last answer there. An earlier server
// gives no answer. What the person said is never in it.
type AnchoredRest struct {
	Provider    ProviderKind `json:"provider"`
	SessionID   string       `json:"session"`
	Name        string       `json:"name"`
	AfterCommit string       `json:"after_commit,omitempty"`
	FromEvent   int          `json:"from_event"`
	LastAt      time.Time    `json:"last_at"`
	Answer      string       `json:"answer,omitempty"`
}

// anchoredRestsGiven is how many of these parts a session is told of, the most
// the server names.
const anchoredRestsGiven = 3

// Key names the part and how far it goes: a part that went on is another one.
func (r AnchoredRest) Key() string {
	return string(r.Provider) + "/" + r.SessionID + " " + r.LastAt.UTC().Format(time.RFC3339Nano)
}

// AnchoredRestsToGive are the parts a session can be told of: those that name
// a session of a known tool. What does not is left out, so that nothing the
// server passes on can pass for a line of cxt.
func AnchoredRestsToGive(rests []AnchoredRest) []AnchoredRest {
	var given []AnchoredRest
	for _, rest := range rests {
		if (rest.Provider != ProviderClaude && rest.Provider != ProviderCodex) || !ValidAnchoredSessionID(rest.SessionID) || rest.FromEvent < 0 || rest.LastAt.IsZero() {
			continue
		}
		if len(rest.AfterCommit) > 64 || !errorTextHex.MatchString(rest.AfterCommit) {
			rest.AfterCommit = ""
		}
		if given = append(given, rest); len(given) == anchoredRestsGiven {
			break
		}
	}
	return given
}

// anchoredNotesGiven is how many notes a session is told of, the most the
// server gives.
const anchoredNotesGiven = 3

// AnchoredNotesToGive are the notes a session can be told of: those that say
// something, and when, about a commit. Of anything else nothing the server
// passes on can pass for a line of cxt.
func AnchoredNotesToGive(notes []AnchoredMemoryNote) []AnchoredMemoryNote {
	var given []AnchoredMemoryNote
	for _, note := range notes {
		if len(note.Commit) > 64 || !errorTextHex.MatchString(note.Commit) || note.WrittenAt.IsZero() || strings.TrimSpace(PlainText(note.Text)) == "" {
			continue
		}
		if given = append(given, note); len(given) == anchoredNotesGiven {
			break
		}
	}
	return given
}

// AnchoredOwnRestsToGive are the sessions of the same person one of them can
// be told of: not itself, and none that does not name a session of a known
// tool.
func AnchoredOwnRestsToGive(rests []AnchoredOwnRest, provider ProviderKind, sessionID string) []AnchoredOwnRest {
	var given []AnchoredOwnRest
	for _, rest := range rests {
		if (rest.Provider != ProviderClaude && rest.Provider != ProviderCodex) || !ValidAnchoredSessionID(rest.SessionID) || rest.LastAt.IsZero() ||
			(rest.Provider == provider && rest.SessionID == sessionID) {
			continue
		}
		if len(rest.AfterCommit) > 64 || !errorTextHex.MatchString(rest.AfterCommit) {
			rest.AfterCommit = ""
		}
		if given = append(given, rest); len(given) == anchoredRestsGiven {
			break
		}
	}
	return given
}

// AnchoredToolMemoryToGive is the one a session can be told of: the newest that
// is not its own, of a session of a known tool, that says something and when.
func AnchoredToolMemoryToGive(memories []AnchoredToolMemory, provider ProviderKind, sessionID string) *AnchoredToolMemory {
	for _, memory := range memories {
		if (memory.Provider != ProviderClaude && memory.Provider != ProviderCodex) || !ValidAnchoredSessionID(memory.SessionID) || memory.WrittenAt.IsZero() ||
			(memory.Provider == provider && memory.SessionID == sessionID) {
			continue
		}
		if memory.Text = strings.TrimSpace(PlainText(memory.Text)); memory.Text == "" {
			continue
		}
		if len(memory.AfterCommit) > 64 || !errorTextHex.MatchString(memory.AfterCommit) {
			memory.AfterCommit = ""
		}
		return &memory
	}
	return nil
}

// BranchGiven is what a session was last told of its branch. CommitsOnly says
// that the server did not answer then, so that the sessions are still to be
// given. Rests are the keys of the parts not pushed yet it was told of.
type BranchGiven struct {
	Branch      string
	CommitsOnly bool
	Rests       []string
}

const (
	// AnchoredMemoryLocalCommits is the most commits of this folder one read
	// along a branch may name.
	AnchoredMemoryLocalCommits = 50
	// BranchSummaryRead is how many summaries are asked for when a session is
	// told of its branch, the most the server answers: several sessions, or
	// several commits of one pull request, may stand at the newest commit.
	BranchSummaryRead = 20
)

// BranchSummaryFor is the newest summary BranchSummariesFor gives, and
// whether there is one.
func BranchSummaryFor(memory AnchoredMemory, provider ProviderKind, sessionID string, inHistory func(commit string) (bool, error)) (AnchoredSummary, bool, error) {
	summaries, err := BranchSummariesFor(memory, provider, sessionID, 1, inHistory)
	if err != nil || len(summaries) == 0 {
		return AnchoredSummary{}, false, err
	}
	return summaries[0], true, nil
}

// BranchSummariesFor picks what a session is given from what was found along
// its branch: the newest summaries other sessions wrote at commits the
// session's folder has, the newest first and no more than most. What the
// session wrote itself is already in its own conversation. A summary that
// says where it stands (At) on a walk that started at the folder's own
// commits (Base) is in the folder's history and is given as it is, also past
// the depth of a shallow clone. Any other comes from a walk that started
// elsewhere (the branch's newest commit on the remote, the default branch,
// or a server that does not say), and is given only when inHistory reports
// the commit it stands at (At, or its own commit when the server does not
// say) in the folder's history; a nil inHistory gives none of them. Git is
// not asked about more summaries than it takes to find most. An error of
// inHistory is returned.
func BranchSummariesFor(memory AnchoredMemory, provider ProviderKind, sessionID string, most int, inHistory func(commit string) (bool, error)) ([]AnchoredSummary, error) {
	var picked []AnchoredSummary
	for _, summary := range memory.Summaries {
		if len(picked) >= most {
			break
		}
		if summary.Provider == provider && summary.SessionID == sessionID {
			continue
		}
		if summary.At != "" && memory.Base != "" {
			picked = append(picked, summary)
			continue
		}
		if inHistory == nil {
			continue
		}
		at := summary.At
		if at == "" {
			at = summary.Commit
		}
		held, err := inHistory(at)
		if err != nil {
			return nil, err
		}
		if held {
			picked = append(picked, summary)
		}
	}
	return picked, nil
}
