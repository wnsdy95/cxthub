package domain

import (
	"slices"
	"strings"
	"time"
	"unicode"
)

// A coding tool that compacts a conversation writes down what it is to know
// of it from then on: the tool's own memory of the session. It is a message
// of the conversation itself, and retells all that was said before it, also
// what was said many commits earlier. A commit's summary therefore leaves it
// out (wnsdy95/cxthub#645), and it is given on its own: one to a session, the
// newest.
//
// What it retells decides who reads it. Its uploader always does; anyone else
// only when everything before it in the conversation is open to them, and
// nothing came into the session that is not in its conversation.

// CompactionSummaryText reports whether the text of a user's message is a
// summary a coding tool wrote of the conversation when it compacted it. It is
// known by the line the tool writes above it.
func CompactionSummaryText(text string) bool {
	return startsWithAny(leftTrimmedText(text), summaryOpenerPrefixes)
}

// CompactionSummaryOpeners are the beginnings CompactionSummaryText knows, in
// lower case, as the search index keeps texts.
func CompactionSummaryOpeners() []string {
	openers := make([]string, len(summaryOpenerPrefixes))
	for index, opener := range summaryOpenerPrefixes {
		openers[index] = strings.ToLower(opener)
	}
	return openers
}

// DocCompactions is where the memories of the tool stand in one document of a
// conversation, by the places of their events in it. Spoke is the first
// message of the agent's own, or -1. A document never changes, so neither
// does this.
type DocCompactions struct {
	Summaries []int
	Spoke     int
}

// FindCompactions finds them among the events of a document: in texts, which
// are those of its events that may be one, each with its text.
func FindCompactions(events, texts []DocEventIndex) DocCompactions {
	found := DocCompactions{Spoke: -1}
	for _, event := range events {
		if event.Role == string(RoleAssistant) {
			found.Spoke = event.Index
			break
		}
	}
	for _, event := range texts {
		if event.Role == string(RoleUser) && CompactionSummaryText(event.Text) {
			found.Summaries = append(found.Summaries, event.Index)
		}
	}
	slices.Sort(found.Summaries)
	found.Summaries = slices.Compact(found.Summaries)
	return found
}

// AnchoredCompactions is where the memories of the tool stand in the
// conversation of a session. Bounded says that each tells only of what stands
// before it there: nothing was copied into the session from another, and the
// agent spoke before the first of them, so that one does not stand for an
// earlier session.
type AnchoredCompactions struct {
	At      []int
	Bounded bool
}

// Compactions puts together what is known of the documents of a session's
// conversation. It answers false when one of them is not known.
func (b AnchoredSessionBody) Compactions(docs map[ContentHash]DocCompactions) (AnchoredCompactions, bool) {
	found, spoke, first := AnchoredCompactions{}, -1, 0
	if b.Content == nil {
		return found, true
	}
	for _, part := range b.Content.Parts {
		doc, known := docs[part.Doc]
		if !known {
			return AnchoredCompactions{}, false
		}
		for _, at := range doc.Summaries {
			found.At = append(found.At, first+at)
		}
		if spoke < 0 && doc.Spoke >= 0 {
			spoke = first + doc.Spoke
		}
		first += part.Events
	}
	found.Bounded = b.CopiedRecords == 0 && len(b.CopiedFrom) == 0 && spoke >= 0 && (len(found.At) == 0 || spoke < found.At[0])
	return found, true
}

// OpenEvents lists the events of the conversation that lie in the published
// ranges of its session, as disjoint spans [first, end) in order.
func (c *AnchoredContent) OpenEvents(ranges []AnchoredPublishedRange) [][2]int {
	var open [][2]int
	for _, span := range PublishedEvents(ranges) {
		if span[1] = min(span[1], c.Events); span[0] < span[1] {
			open = append(open, span)
		}
	}
	return open
}

// CommitBefore returns the newest of the commits of standsAt that the session
// had made before the event at, by the commit it stands at there.
func (b AnchoredSessionBody) CommitBefore(at int, standsAt map[string]string) string {
	for index := len(b.Segments) - 1; index >= 0; index-- {
		segment := b.Segments[index]
		if segment.FirstEvent+segment.Events > at {
			continue
		}
		for made := len(segment.Commits) - 1; made >= 0; made-- {
			if commit, looked := standsAt[segment.Commits[made].SHA]; looked {
				return commit
			}
		}
	}
	return ""
}

// OpenTo returns how far into the conversation these memories tell only of
// what is open, when open lists the events a reader may read: one at an event
// before it is that reader's to read, and none at or after it.
func (c AnchoredCompactions) OpenTo(open [][2]int) int {
	if !c.Bounded || len(open) == 0 || open[0][0] != 0 {
		return 0
	}
	return open[0][1]
}

// Newest returns the event of the last memory before end.
func (c AnchoredCompactions) Newest(end int) (int, bool) {
	at, _ := slices.BinarySearch(c.At, end)
	if at == 0 {
		return 0, false
	}
	return c.At[at-1], true
}

// withheldMemoryText stands for a memory of the tool in a conversation whose
// reader is not given it.
const withheldMemoryText = "The coding tool compacted the conversation here. What it wrote down also tells of parts of this session that are not open to you, so it is not shown."

// WithheldMemory stands in a page of a conversation for the memory of the tool
// at index, which the reader is not given: that it is there, and nothing of
// what it says or how long it is.
func WithheldMemory(index, seq int) DocViewEvent {
	return DocViewEvent{Index: index, Withheld: true, Event: CIREvent{Kind: EventMessage, Seq: seq, Role: RoleUser, CompactSummary: true,
		Blocks: []ContentBlock{{Type: "text", Text: withheldMemoryText}}}}
}

// ToolWritten reports whether an event of a page is a memory the coding tool
// wrote. A summary cxt put at the beginning of a session is none.
func (event DocViewEvent) ToolWritten() bool {
	var text string
	for _, block := range event.Event.Blocks {
		if text = block.Text; strings.TrimSpace(text) != "" {
			break
		}
	}
	return event.Event.Kind == EventMessage && (event.Event.CompactSummary && !event.SeedSummary && !seedSummaryText(text) || event.Event.Role == RoleUser && CompactionSummaryText(text))
}

const (
	// ToolMemoriesLimit is the most sessions' memories one read along a branch
	// gives.
	ToolMemoriesLimit = 3
	// ToolMemoryRunes is how much of one it gives.
	ToolMemoryRunes = 6000
)

// ToolMemoryPlace is where a memory of the tool stands in the conversation of
// its session, which it retells up to there, and when it was written.
type ToolMemoryPlace struct {
	Event     int        `json:"event"`
	WrittenAt *time.Time `json:"written_at,omitempty"`
}

// ToolMemory is the newest memory a coding tool wrote of a session, as another
// session is given it: without that session's requests, tasks and plans
// (CarriedSummaryText), and shortened evenly when it is long. AfterCommit is
// the newest of the commits looked at that the session had made by then.
type ToolMemory struct {
	ToolMemoryPlace
	Provider  ProviderKind `json:"provider"`
	SessionID string       `json:"session"`
	Title     string       `json:"title,omitempty"`
	// Uploader is the account, when it is not the caller's own. It is never
	// sent; its public handle is.
	Uploader     string `json:"-"`
	UploaderName string `json:"uploader,omitempty"`
	AfterCommit  string `json:"after_commit,omitempty"`
	Text         string `json:"text"`
	Cut          bool   `json:"cut,omitempty"`
}

// Tells gives the memory the text of its event and says whether that tells
// another session anything.
func (m *ToolMemory) Tells(blocks []ContentBlock) bool {
	texts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		texts = append(texts, block.Text)
	}
	m.Text, m.Cut = MemoryExcerpt(CarriedSummaryText(strings.Join(texts, "\n")), ToolMemoryRunes)
	return AnchoredSummaryBody{Summary: m.Text}.TellsAnotherSession()
}

// MemoryExcerpt shortens a tool's memory to at most room characters. It is
// written in numbered sections, and the last ones say as much as the first, so
// each of them keeps its beginning: the short ones whole, and the long ones as
// much as each other. It says whether anything was left out.
func MemoryExcerpt(text string, room int) (string, bool) {
	if len([]rune(text)) <= room {
		return text, false
	}
	var sections [][]rune
	var section strings.Builder
	ends := func() {
		if whole := strings.TrimRight(section.String(), " \t\r\n"); whole != "" {
			sections = append(sections, []rune(whole))
		}
		section.Reset()
	}
	depth := -1
	for _, line := range strings.SplitAfter(text, "\n") {
		if indent, _, ok := numberedSectionLine(line); ok && (depth < 0 || indent <= depth) {
			ends()
			depth = indent
		}
		section.WriteString(line)
	}
	ends()
	// Two line breaks stand between two sections.
	left := room - 2*(len(sections)-1)
	if left < len(sections) {
		return clippedRunes([]rune(text), room), true
	}
	order := make([]int, len(sections))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(a, b int) int { return len(sections[a]) - len(sections[b]) })
	kept := make([]string, len(sections))
	for done, index := range order {
		share := left / (len(sections) - done)
		if len(sections[index]) > share {
			kept[index] = clippedRunes(sections[index], share)
			left -= share
			continue
		}
		kept[index] = string(sections[index])
		left -= len(sections[index])
	}
	return strings.Join(kept, "\n\n"), true
}

// clippedRunes returns the beginning of a text that is longer than room, with
// a sign that it goes on: up to the end of a line or a word where one ends in
// the last third.
func clippedRunes(text []rune, room int) string {
	if room < 2 {
		return string(text[:max(room, 0)])
	}
	end := room - 2
	for _, ends := range []func(rune) bool{func(r rune) bool { return r == '\n' }, unicode.IsSpace} {
		at := end
		for at > end*2/3 && !ends(text[at]) {
			at--
		}
		if at > end*2/3 {
			end = at
			break
		}
	}
	return strings.TrimRightFunc(string(text[:end]), unicode.IsSpace) + " …"
}
