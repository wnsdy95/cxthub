package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Retelling is what an event of a conversation has to do with what was said
// before it. The zero value has nothing to do with it.
type Retelling struct {
	Kind RetellingKind
	// Call stands for the tool call an event makes or answers. The zero value
	// is a call without a name.
	Call RetellingCall
}

// RetellingCall is the beginning of the hash of a call's name.
type RetellingCall [8]byte

type RetellingKind uint8

const (
	// RetellsNothing is every event that none of the others is.
	RetellsNothing RetellingKind = iota
	// RetellsBefore holds what was said before it (RetellsConversation).
	RetellsBefore
	// CallsTool calls a tool, and CallsRecords one of CXTHub's own, which
	// answer what was said in this session and in others before, or one it
	// does not name, which can be one of them.
	CallsTool
	CallsRecords
	// AnswersCall holds what a tool answered. Which one, only its call says.
	AnswersCall
)

// EventRetelling is the retelling of one event, by its place.
type EventRetelling struct {
	Event int
	Retelling
}

// RetoldEvents names the events that hold what was said before, of those of a
// conversation from the first that a teammate reads on: the ones that retell
// it, and the answers of CXTHub's own tools. An answer whose call is not among
// the events before it, or names no tool, is one too: nothing says which tool
// gave it. events
// are in the order of the conversation and can leave out what retells nothing.
func RetoldEvents(events []EventRetelling) []int {
	records, called := map[RetellingCall]bool{}, map[RetellingCall]bool{{}: false}
	for _, event := range events {
		if event.Kind == CallsRecords {
			records[event.Call] = true
		}
	}
	var retold []int
	for _, event := range events {
		switch event.Kind {
		case RetellsBefore:
			retold = append(retold, event.Event)
		case CallsTool:
			called[event.Call] = event.Call != RetellingCall{}
		case AnswersCall:
			if !called[event.Call] || records[event.Call] {
				retold = append(retold, event.Event)
			}
		}
	}
	return retold
}

// ReadRetelling reads the retelling of an event from its JSON. item is its
// place in the index of its document.
func ReadRetelling(raw []byte, item DocEventIndex) (Retelling, error) {
	if HashContent(raw) != item.Hash {
		return Retelling{}, ErrIntegrity
	}
	// Most events are messages, which need not be decoded.
	if !bytes.Contains(raw, []byte(`"`+string(EventToolCall)+`"`)) && !bytes.Contains(raw, []byte(`"`+string(EventToolResult)+`"`)) && !MayRetellConversation(raw) {
		return Retelling{}, nil
	}
	kind := docRangeJSONField(raw, "kind")
	calls, answers := docRangeJSONTextEquals(kind, string(EventToolCall)), docRangeJSONTextEquals(kind, string(EventToolResult))
	if !calls && !answers {
		entry, err := DecodeDocRangeMetadata(raw, item)
		if err != nil {
			return Retelling{}, err
		}
		if retells, err := RetellsConversation(raw, entry); err != nil || !retells {
			return Retelling{}, err
		}
		return Retelling{Kind: RetellsBefore}, nil
	}
	call, err := retellingText(raw, "call_id")
	if err != nil {
		return Retelling{}, err
	}
	retelling := Retelling{Kind: AnswersCall}
	if call != "" {
		hash := sha256.Sum256([]byte(call))
		copy(retelling.Call[:], hash[:])
	}
	if answers {
		return retelling, nil
	}
	named, records := false, false
	for _, field := range []string{"tool_name", "provider_tool_name"} {
		name, err := retellingText(raw, field)
		if err != nil {
			return Retelling{}, err
		}
		name = toolsOwnName(name)
		named, records = named || name != "", records || slices.Contains(recordTools, name)
	}
	retelling.Kind = CallsTool
	if records || !named {
		retelling.Kind = CallsRecords
	}
	return retelling, nil
}

// retellingText reads a text of an event, empty when it has none.
func retellingText(raw []byte, field string) (text string, err error) {
	if value := docRangeJSONField(raw, field); value != nil {
		if err = json.Unmarshal(value, &text); err != nil {
			err = fmt.Errorf("%w: a stored event cannot be read", ErrIntegrity)
		}
	}
	return text, err
}

// recordTools are the tools of CXTHub's MCP server that answer what was said
// in sessions.
var recordTools = []string{"session_read", "session_search", "session_summaries", "session_commit", "session_list"}

// toolsOwnName is a tool's own name of its name in a conversation: what comes
// after the server's, which people name as they like, in every way the two are
// joined. It is empty when the conversation does not say which tool it was.
func toolsOwnName(name string) string {
	for _, joint := range []string{":", "__", "."} {
		name = name[strings.LastIndex(name, joint)+1:]
	}
	// Three underscores in a row are cut after the first two.
	return strings.TrimLeft(name, "_")
}

// retellingMarks are in the JSON of every event RetellsConversation knows: the
// kind or the flag by its name, or the words such a summary opens with.
var retellingMarks = func() [][]byte {
	marks := [][]byte{[]byte(`"` + string(EventCompaction) + `"`), []byte(`"compact_summary"`)}
	for _, opener := range slices.Concat(summaryOpenerPrefixes, seedSummaryPrefixes) {
		marks = append(marks, []byte(opener))
	}
	return marks
}()

// MayRetellConversation reports whether an event of a conversation can be one
// RetellsConversation knows. It only looks for their words in the event's
// JSON, so that the many that hold none need not be decoded. An event that
// spells a letter as an escape can be one.
func MayRetellConversation(raw []byte) bool {
	for _, mark := range retellingMarks {
		if bytes.Contains(raw, mark) {
			return true
		}
	}
	escape := []byte(`\u00`)
	for at := bytes.Index(raw, escape); at >= 0; at = bytes.Index(raw, escape) {
		raw = raw[at+len(escape):]
		// What is below a space is no letter, and < > & are often written so.
		if len(raw) >= 2 && raw[0] >= '2' && raw[0] <= '7' && !slices.Contains([]string{"26", "3c", "3e"}, string(raw[:2])) {
			return true
		}
	}
	return false
}

// RetellsConversation reports whether an event of a conversation retells what
// was said before it: a compaction, a message the tool flagged as the summary
// of one or that opens as such a summary does (a record can lack the flag),
// and a summary cxt put at the beginning of a session. raw is the event's
// JSON and entry what DecodeDocRangeMetadata read of it.
func RetellsConversation(raw []byte, entry DocRangeEntry) (bool, error) {
	if entry.Kind == EventCompaction || entry.CompactSummary || entry.SeedSummary {
		return true, nil
	}
	if entry.Kind != EventMessage {
		return false, nil
	}
	var message struct {
		Blocks []struct {
			Text string `json:"text"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return false, fmt.Errorf("%w: a stored event cannot be read", ErrIntegrity)
	}
	for _, block := range message.Blocks {
		if text := strings.TrimSpace(block.Text); text != "" {
			return startsWithAny(text, summaryOpenerPrefixes) || seedSummaryText(text), nil
		}
	}
	return false, nil
}
