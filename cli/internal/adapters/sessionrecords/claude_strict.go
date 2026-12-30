package sessionrecords

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"math/bits"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// encoding/json reads a record several times over: once to check it, then
// once for each level that is kept undecoded, by the record reader and again
// by the codec. strictLine reads the records Claude Code writes in one pass.
//
// It takes only lines it is sure to read as those two do: valid JSON whose
// known fields are named exactly, once each, and hold the type they have in
// Claude Code's records. For anything else it answers false, and the line is
// read by the record reader and the codec themselves. So it never decides
// what an unusual line means.

// strictText is a JSON string as written: where its content is, whether it
// holds an escape, and whether it holds anything outside ASCII.
type strictText struct {
	from, to    int
	there       bool
	esc, beyond bool
}

// strictReader reads one line.
type strictReader struct {
	b []byte
	i int
	// odd is set when a number was read that a decoder may refuse: one with
	// an exponent, or a very long one.
	odd bool
	// scratch is where borrow decodes.
	scratch *[]byte
}

// strictDepth bounds nesting, far below what encoding/json allows.
const strictDepth = 200

func (r *strictReader) space() {
	for r.i < len(r.b) && (r.b[r.i] == ' ' || r.b[r.i] == '\t' || r.b[r.i] == '\n' || r.b[r.i] == '\r') {
		r.i++
	}
}

// at skips spaces and reports whether c is next, going past it.
func (r *strictReader) at(c byte) bool {
	r.space()
	if r.i < len(r.b) && r.b[r.i] == c {
		r.i++
		return true
	}
	return false
}

func (r *strictReader) next() byte {
	r.space()
	if r.i < len(r.b) {
		return r.b[r.i]
	}
	return 0
}

// text reads a string.
func (r *strictReader) text() (strictText, bool) {
	const ones, highs = 0x0101010101010101, 0x8080808080808080
	if r.next() != '"' {
		return strictText{}, false
	}
	b, i := r.b, r.i+1
	out := strictText{from: i, there: true}
	var beyond uint64
	for {
		// Eight characters at a time up to a quote, a backslash or a
		// control character. The lowest mark in stop is exact.
		for i+8 <= len(b) {
			w := binary.LittleEndian.Uint64(b[i:])
			quote, slash := w^(ones*'"'), w^(ones*'\\')
			stop := ((quote-ones)&^quote | (slash-ones)&^slash | (w-ones*0x20)&^w) & highs
			if stop == 0 {
				beyond |= w & highs
				i += 8
				continue
			}
			held := bits.TrailingZeros64(stop) / 8
			beyond |= w & highs & (1<<(held*8) - 1)
			i += held
			break
		}
		if i >= len(b) {
			return strictText{}, false
		}
		switch c := b[i]; {
		case c == '"':
			out.to, out.beyond = i, beyond != 0
			r.i = i + 1
			return out, true
		case c == '\\':
			out.esc = true
			if i+1 >= len(b) {
				return strictText{}, false
			}
			switch b[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i += 2
			case 'u':
				if i+6 > len(b) {
					return strictText{}, false
				}
				for _, h := range b[i+2 : i+6] {
					if strictHex(h) < 0 {
						return strictText{}, false
					}
				}
				i += 6
			default:
				return strictText{}, false
			}
		case c < 0x20:
			return strictText{}, false
		default:
			beyond |= uint64(c & 0x80)
			i++
		}
	}
}

func strictHex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// value returns what a string says, in memory of its own. ok is false only
// when encoding/json cannot read it either.
func (r *strictReader) value(t strictText) (string, bool) {
	raw := r.b[t.from:t.to]
	if !t.esc && !t.beyond {
		return string(raw), true
	}
	text, ok := r.borrow(t)
	return strings.Clone(text), ok
}

// borrow is value in memory that is only good until the next borrow, or
// until the line is.
func (r *strictReader) borrow(t strictText) (string, bool) {
	raw := r.b[t.from:t.to]
	if len(raw) == 0 {
		return "", true
	}
	if t.beyond && !utf8.Valid(raw) {
		return r.valueSlowly(t)
	}
	if !t.esc {
		return unsafe.String(&raw[0], len(raw)), true
	}
	if r.scratch == nil {
		r.scratch, _ = strictScratch.Get().(*[]byte)
		if r.scratch == nil {
			r.scratch = new([]byte)
		}
	}
	out := (*r.scratch)[:0]
	for {
		// The text between two escapes is copied whole.
		at := bytes.IndexByte(raw, '\\')
		if at < 0 {
			out = append(out, raw...)
			break
		}
		out = append(out, raw[:at]...)
		size := 2
		switch c := raw[at+1]; c {
		case 'n':
			out = append(out, '\n')
		case 't':
			out = append(out, '\t')
		case 'r':
			out = append(out, '\r')
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'u':
			c := rune(strictHex(raw[at+2])<<12 | strictHex(raw[at+3])<<8 | strictHex(raw[at+4])<<4 | strictHex(raw[at+5]))
			if c >= 0xd800 && c < 0xe000 {
				// One half of a pair, or half of nothing.
				*r.scratch = out
				return r.valueSlowly(t)
			}
			out = utf8.AppendRune(out, c)
			size = 6
		default:
			out = append(out, c)
		}
		raw = raw[at+size:]
	}
	*r.scratch = out
	if len(out) == 0 {
		return "", true
	}
	return unsafe.String(&out[0], len(out)), true
}

// strictScratch holds the memory borrow decodes into.
var strictScratch sync.Pool

// done gives back what the reader borrowed.
func (r *strictReader) done() {
	if r.scratch != nil && cap(*r.scratch) <= 8<<20 {
		strictScratch.Put(r.scratch)
	}
	r.scratch = nil
}

func (r *strictReader) valueSlowly(t strictText) (string, bool) {
	var out string
	err := json.Unmarshal(r.b[t.from-1:t.to+1], &out)
	return out, err == nil
}

// is reports whether a string without escapes says name.
func (r *strictReader) is(t strictText, name string) bool {
	return !t.esc && string(r.b[t.from:t.to]) == name
}

// word reads the literal name.
func (r *strictReader) word(name string) bool {
	r.space()
	if len(r.b)-r.i < len(name) || string(r.b[r.i:r.i+len(name)]) != name {
		return false
	}
	r.i += len(name)
	return true
}

// number reads a number.
func (r *strictReader) number() bool {
	b, start := r.b, r.i
	digits := func() bool {
		from := r.i
		for r.i < len(b) && b[r.i] >= '0' && b[r.i] <= '9' {
			r.i++
		}
		return r.i > from
	}
	if r.i < len(b) && b[r.i] == '-' {
		r.i++
	}
	if r.i < len(b) && b[r.i] == '0' {
		r.i++
	} else if !digits() {
		return false
	}
	if r.i < len(b) && b[r.i] == '.' {
		r.i++
		if !digits() {
			return false
		}
	}
	if r.i < len(b) && (b[r.i] == 'e' || b[r.i] == 'E') {
		r.odd = true
		r.i++
		if r.i < len(b) && (b[r.i] == '+' || b[r.i] == '-') {
			r.i++
		}
		if !digits() {
			return false
		}
	}
	r.odd = r.odd || r.i-start > 60
	return true
}

// skip reads any value.
func (r *strictReader) skip(depth int) bool {
	if depth > strictDepth {
		return false
	}
	switch c := r.next(); c {
	case '"':
		_, ok := r.text()
		return ok
	case '{':
		r.i++
		if r.at('}') {
			return true
		}
		for {
			if _, ok := r.text(); !ok || !r.at(':') || !r.skip(depth+1) {
				return false
			}
			if r.at(',') {
				continue
			}
			return r.at('}')
		}
	case '[':
		r.i++
		if r.at(']') {
			return true
		}
		for {
			if !r.skip(depth + 1) {
				return false
			}
			if r.at(',') {
				continue
			}
			return r.at(']')
		}
	case 't':
		return r.word("true")
	case 'f':
		return r.word("false")
	case 'n':
		return r.word("null")
	default:
		return (c == '-' || c >= '0' && c <= '9') && r.number()
	}
}

// fields reads an object, giving do the place in names of each field, or -1
// for a field of no such name; do reads the value. A name that is written
// with escapes, twice, or in another case, which encoding/json would take
// for the same field, is refused.
func (r *strictReader) fields(names []string, do func(field int) bool) bool {
	if !r.at('{') {
		return false
	}
	if r.at('}') {
		return true
	}
	var seen uint32
	for {
		key, ok := r.text()
		if !ok || key.esc || key.beyond || !r.at(':') {
			return false
		}
		field, raw := -1, r.b[key.from:key.to]
		for index, name := range names {
			if len(name) != len(raw) || name[0]|0x20 != raw[0]|0x20 {
				continue
			}
			if string(raw) == name {
				field = index
				break
			}
			if strings.EqualFold(string(raw), name) {
				return false
			}
		}
		if field >= 0 {
			if seen&(1<<field) != 0 {
				return false
			}
			seen |= 1 << field
		}
		if !do(field) {
			return false
		}
		if r.at(',') {
			continue
		}
		return r.at('}')
	}
}

// textOrNull reads a string field; null leaves it empty, as encoding/json
// does.
func (r *strictReader) textOrNull(out *strictText) bool {
	if r.next() == 'n' {
		return r.word("null")
	}
	var ok bool
	*out, ok = r.text()
	return ok
}

// strictTexts passes on every text the scrub masks in a value that is
// decoded as it is (maskValue), with the name of its field where it is one:
// every string but those names and the data of an object with a media type.
func (r *strictReader) strictTexts(depth int, name string, do func(name string, text strictText) bool) bool {
	if depth > strictDepth {
		return false
	}
	switch r.next() {
	case '"':
		t, ok := r.text()
		return ok && do(name, t)
	case '{':
		r.i++
		if r.at('}') {
			return true
		}
		var held [16][2]int
		names := held[:0]
		media := false
		var data strictText
		for {
			key, ok := r.text()
			if !ok || key.esc || key.beyond || !r.at(':') || len(names) == 256 {
				return false
			}
			// Of a name written twice the later value counts.
			for _, name := range names {
				if string(r.b[name[0]:name[1]]) == string(r.b[key.from:key.to]) {
					return false
				}
			}
			names = append(names, [2]int{key.from, key.to})
			media = media || r.is(key, "media_type")
			if r.next() == '"' && r.is(key, "data") {
				if data, ok = r.text(); !ok {
					return false
				}
			} else if !r.strictTexts(depth+1, string(r.b[key.from:key.to]), do) {
				return false
			}
			if r.at(',') {
				continue
			}
			if !r.at('}') {
				return false
			}
			break
		}
		return media || !data.there || do("data", data)
	case '[':
		r.i++
		if r.at(']') {
			return true
		}
		for {
			if !r.strictTexts(depth+1, "", do) {
				return false
			}
			if r.at(',') {
				continue
			}
			return r.at(']')
		}
	default:
		return r.skip(depth)
	}
}

const (
	strictType = iota
	strictUUID
	strictSession
	strictTimestamp
	strictCwd
	strictBranch
	strictEntrypoint
	strictPrompt
	strictCopied
	strictSubtype
	strictVersion
	strictTextFields
	strictMessage = iota - 1
	strictSourceTool
	strictToolResult
	strictSummary
	strictOrigin
	strictForked
	strictSentAt
)

var strictEntryNames = []string{"type", "uuid", "sessionId", "timestamp", "cwd", "gitBranch", "entrypoint", "promptId", "cxtCopied", "subtype", "version",
	"message", "sourceToolAssistantUUID", "toolUseResult", "isCompactSummary", "origin", "forkedFrom", "sentAtMs"}

var (
	strictMessageNames = []string{"role", "model", "id", "usage", "content"}
	strictUsageNames   = []string{"output_tokens", "input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"}
	strictBlockNames   = []string{"type", "id", "name", "tool_use_id", "text", "thinking", "signature", "is_error", "content", "input"}
	strictInputNames   = []string{"command", "file_path", "notebook_path", "task_id", "agentId", "bash_id"}
	strictResultNames  = []string{"text"}
)

// strictBlock is one content block with the texts in it.
type strictBlock struct {
	texts [7]strictText // the text fields, in the order of strictBlockNames
	// content is what a tool returned.
	hasContent bool
	// from and to are where the undecoded value of input or content is.
	input, content [2]int
}

// strictLine reads a line in one pass. looked is told what the codec would
// make of it, when it is set; it answers false when it leaves the line to
// the codec. ok is false when the line is one to read otherwise.
func strictLine(line []byte, look *claudeLook) (out claudeParsedLine, ok bool) {
	r := &strictReader{b: line}
	defer r.done()
	var texts [strictTextFields]strictText
	var source strictText
	summary := false
	message, result := [2]int{-1, -1}, [2]int{-1, -1}
	var origin []byte
	var forked bool
	var sentAt int64
	var said strictMessageRead
	read := r.fields(strictEntryNames, func(field int) bool {
		switch {
		case field < 0:
			return r.skip(1)
		case field < strictTextFields:
			return r.textOrNull(&texts[field])
		}
		r.space()
		from := r.i
		switch field {
		case strictMessage:
			message[0] = from
			ok := r.message(&said)
			message[1] = r.i
			return ok
		case strictSourceTool:
			if r.next() == '"' {
				var ok bool
				source, ok = r.text()
				return ok
			}
			return r.skip(1)
		case strictToolResult:
			ok := r.skip(1)
			result = [2]int{from, r.i}
			return ok
		case strictOrigin:
			ok := r.skip(1)
			origin = line[from:r.i]
			return ok
		case strictForked:
			ok := r.skip(1)
			forked = string(line[from:r.i]) != "null"
			return ok
		case strictSentAt:
			return r.count(&sentAt)
		default:
			summary = r.next() == 't'
			return summary && r.word("true") || r.word("false") || r.word("null")
		}
	})
	if r.space(); !read || r.i != len(line) {
		return claudeParsedLine{}, false
	}
	entry := &out.entry
	for field, to := range []*string{&entry.Type, &entry.UUID, &entry.SessionID, &entry.Timestamp, &entry.Cwd, &entry.GitBranch, &entry.Entrypoint, &entry.PromptID} {
		var ok bool
		if *to, ok = r.value(texts[field]); !ok {
			return claudeParsedLine{}, false
		}
	}
	copied, read := r.value(texts[strictCopied])
	if !read {
		return claudeParsedLine{}, false
	}
	entry.Copied, entry.Forked, entry.SentAtMs = claudeLenientString(copied), claudeGiven(forked), claudeCount(sentAt)
	if entry.Type == "attachment" {
		out.peek = peekClaudeEntry(line, *entry)
		// What was queued is the codec's to read.
		return out, out.peek.kind == claudePeekOther
	}
	if !claudeConversation(*entry) {
		// A title, and what the queue does, are the record reader's to read.
		return out, !claudeTitleType(entry.Type) && entry.Type != claudeQueueType
	}
	out.conversation = true
	entry.Cwd = platform.FolderKey(entry.Cwd)
	out.at, out.timeErr = time.Parse(time.RFC3339Nano, entry.Timestamp)
	if entry.UUID == "" || out.timeErr != nil {
		return out, true
	}
	out.peek = claudePeek{claudePeekRecord, entry.UUID}
	if message[0] < 0 {
		return claudeParsedLine{}, false
	}
	if uuid, ok := r.value(source); ok {
		entry.SourceToolAssistantUUID = claudeLenientString(uuid)
	}
	if result[0] >= 0 && entry.ToolUseResult.UnmarshalJSON(line[result[0]:result[1]]) != nil {
		return claudeParsedLine{}, false
	}
	if origin != nil && entry.Origin.UnmarshalJSON(origin) != nil {
		return claudeParsedLine{}, false
	}
	if !r.blocks(&out, &said, summary, origin, look) {
		return claudeParsedLine{}, false
	}
	return out, true
}

// strictMessageRead is a message with its blocks still to be read.
type strictMessageRead struct {
	role, model, id strictText
	hasUsage        bool
	usage           [4]int64
	// content is where a text or a list of blocks is.
	content int
	text    strictText
	blocks  []strictBlock
	held    [2]strictBlock
}

func (r *strictReader) message(out *strictMessageRead) bool {
	out.content = -1
	ok := r.fields(strictMessageNames, func(field int) bool {
		switch field {
		case 0:
			return r.textOrNull(&out.role)
		case 1:
			return r.textOrNull(&out.model)
		case 2:
			return r.textOrNull(&out.id)
		case 3:
			if r.next() == 'n' {
				return r.word("null")
			}
			out.hasUsage = true
			return r.fields(strictUsageNames, func(count int) bool {
				if count < 0 {
					return r.skip(3)
				}
				return r.count(&out.usage[count])
			})
		case 4:
			out.content = r.i
			if r.next() == '"' {
				var ok bool
				out.text, ok = r.text()
				return ok
			}
			return r.blockList(out)
		}
		return r.skip(2)
	})
	return ok && out.content >= 0
}

// count reads a plain whole number.
func (r *strictReader) count(out *int64) bool {
	r.space()
	from := r.i
	for r.i < len(r.b) && r.b[r.i] >= '0' && r.b[r.i] <= '9' {
		*out = *out*10 + int64(r.b[r.i]-'0')
		r.i++
	}
	size := r.i - from
	if size == 0 || size > 15 || size > 1 && r.b[from] == '0' {
		return false
	}
	// More of the number, a fraction say, is what no list or object goes on
	// with, so it is refused by the caller.
	return true
}

func (r *strictReader) blockList(out *strictMessageRead) bool {
	if !r.at('[') {
		return false
	}
	out.blocks = out.held[:0]
	if r.at(']') {
		return true
	}
	for {
		var block strictBlock
		if !r.fields(strictBlockNames, func(field int) bool {
			switch {
			case field < 0:
				return r.skip(4)
			case field < len(block.texts):
				return r.textOrNull(&block.texts[field])
			case field == 7:
				return r.word("true") || r.word("false") || r.word("null")
			}
			r.space()
			from := r.i
			if field == 9 && r.next() != '{' {
				return r.word("null")
			}
			ok := r.skip(4)
			if field == 8 {
				block.hasContent, block.content = true, [2]int{from, r.i}
			} else {
				block.input = [2]int{from, r.i}
			}
			return ok
		}) {
			return false
		}
		out.blocks = append(out.blocks, block)
		if r.at(',') {
			continue
		}
		return r.at(']')
	}
}

// person is claudePersonText.
func (r *strictReader) person(said *strictMessageRead) (person bool, text string, notices []claudeNotice, ok bool) {
	if said.text.there {
		whole, ok := r.borrow(said.text)
		return true, claudeTextKey(whole), claudeNoticesIn(whole), ok
	}
	var texts []string
	for index := range said.blocks {
		kind, ok := r.value(said.blocks[index].texts[0])
		if !ok || kind == "tool_result" {
			return false, "", nil, ok
		}
		if kind == "text" {
			text, ok := r.value(said.blocks[index].texts[4])
			if !ok {
				return false, "", nil, false
			}
			texts = append(texts, text)
		}
	}
	whole := strings.Join(texts, "\n")
	return true, claudeTextKey(whole), claudeNoticesIn(whole), true
}

// blocks reads the blocks of a record's message for the record reader, and
// for look what the codec makes of them.
func (r *strictReader) blocks(out *claudeParsedLine, said *strictMessageRead, summary bool, origin []byte, look *claudeLook) bool {
	if out.entry.Type == "assistant" && said.hasUsage {
		id, okID := r.value(said.id)
		if !okID {
			return false
		}
		if id != "" && !r.is(said.model, claudeSyntheticModel) {
			if said.model.esc {
				return false
			}
			out.usage = &domain.RecordedUsage{MessageID: id, Output: said.usage[0], Input: said.usage[1], CacheWrite: said.usage[2], CacheRead: said.usage[3]}
		}
	}
	role, ok := r.value(said.role)
	if !ok {
		return false
	}
	if out.entry.Type == "user" {
		if out.person, out.text, out.notices, ok = r.person(said); !ok {
			return false
		}
	}
	if role == "" {
		role = "assistant"
	}
	message := claudeLookedEvent{kind: domain.EventMessage, role: role}
	// A person's text may be another session's, and is then the codec's to
	// read.
	person := out.entry.Type == "user" && !summary
	look.begin(out)
	// takeNamed looks through one text of the event opened last and what name
	// before it says of it, take through one without a name.
	takeNamed := func(name string, t strictText) bool {
		if !t.there || !look.wants(out) {
			return true
		}
		text, ok := r.borrow(t)
		if ok {
			look.text(out, name, text)
		}
		return ok
	}
	take := func(t strictText) bool { return takeNamed("", t) }
	takeMessage := func(t strictText, person bool) bool {
		event := message
		if person {
			// The codec gives it that role whatever the message says.
			event.role = "user"
		}
		look.open(out, event)
		if person && look.wants(out) {
			text, ok := r.borrow(t)
			if !ok {
				return false
			}
			if !codec.ClaudeKeepsUserText(origin, text) {
				look.leave(out)
			}
		}
		return take(t)
	}
	if said.text.there {
		ok := takeMessage(said.text, person)
		look.close(out)
		return ok
	}
	for index := range said.blocks {
		block := &said.blocks[index]
		var texts [4]string // type, id, name, tool_use_id
		for field := range texts {
			if texts[field], ok = r.value(block.texts[field]); !ok {
				return false
			}
		}
		read := claudeBlock{Type: texts[0], ID: texts[1], Name: texts[2], ToolUseID: texts[3]}
		switch read.Type {
		case "tool_use":
			if claudeTitleTool(read.Name) {
				return false
			}
			look.open(out, claudeLookedEvent{kind: domain.EventToolCall, call: read.ID, tool: codec.CanonicalToolName(read.Name)})
			ok = r.input(&read, block, look.wants(out), takeNamed)
		case "tool_result":
			look.open(out, claudeLookedEvent{kind: domain.EventToolResult, call: read.ToolUseID})
			ok = r.result(&read, block, look.wants(out), takeNamed, func(text string) {
				if look.wants(out) {
					look.text(out, "", text)
				}
			})
		case "thinking":
			look.open(out, claudeLookedEvent{kind: domain.EventReasoning})
			ok = take(block.texts[5])
		default:
			// The codec takes a type it does not know for a message.
			ok = takeMessage(block.texts[4], person && (read.Type == "text" || read.Type == ""))
		}
		if !ok {
			return false
		}
		look.close(out)
		out.blocks = append(out.blocks, read)
	}
	return true
}

// input reads the input of a call: what the record reader keeps of it, and
// its texts.
func (r *strictReader) input(out *claudeBlock, block *strictBlock, looks bool, do func(string, strictText) bool) bool {
	if block.input[1] == 0 {
		return true
	}
	of := &strictReader{b: r.b, i: block.input[0]}
	var kept [6]strictText
	if !of.fields(strictInputNames, func(field int) bool {
		if field >= 0 && of.next() == '"' {
			var ok bool
			kept[field], ok = of.text()
			return ok
		}
		return of.skip(1)
	}) || of.odd {
		return false
	}
	var texts [6]string
	for field, text := range kept {
		var ok bool
		if texts[field], ok = r.value(text); !ok {
			return false
		}
	}
	out.Input.Command, out.Input.File = texts[0], texts[1]
	if out.Input.File == "" {
		out.Input.File = texts[2]
	}
	out.Input.Task = cmp.Or(texts[3:]...)
	of.i = block.input[0]
	return !looks || of.strictTexts(0, "", do)
}

// strictTokens reads the commit-number candidates of a text into memory of
// their own.
func strictTokens(text string) []string {
	tokens := domain.CommitNumberTokens(text)
	for index := range tokens {
		tokens[index] = strings.Clone(tokens[index])
	}
	return tokens
}

// result reads what a tool returned: the numbers that can be a commit's, and
// its texts. whole is given what it returned when that is one text.
func (r *strictReader) result(out *claudeBlock, block *strictBlock, looks bool, do func(string, strictText) bool, whole func(string)) bool {
	if !block.hasContent {
		return true
	}
	of := &strictReader{b: r.b, i: block.content[0]}
	switch of.next() {
	case '"':
		text, ok := of.text()
		if !ok {
			return false
		}
		value, ok := r.borrow(text)
		if !ok || claudeMayNameSession(value) {
			return false
		}
		out.tokens, out.tokensRead = strictTokens(value), true
		whole(value)
		return true
	case '[':
		var parts []string
		of.i++
		for !of.at(']') {
			var text strictText
			if !of.fields(strictResultNames, func(field int) bool {
				if field == 0 {
					return of.textOrNull(&text)
				}
				return of.skip(1)
			}) {
				return false
			}
			value, ok := r.value(text)
			if !ok || claudeMayNameSession(value) {
				return false
			}
			parts = append(parts, value)
			of.at(',')
		}
		out.tokens, out.tokensRead = strictTokens(strings.Join(parts, "\n")), true
	default:
		// The codec writes any other value as text.
		return false
	}
	if of.odd {
		return false
	}
	of.i = block.content[0]
	return !looks || of.strictTexts(0, "", do)
}
