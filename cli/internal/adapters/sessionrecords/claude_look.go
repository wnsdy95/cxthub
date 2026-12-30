package sessionrecords

import (
	"bytes"
	"context"
	"io"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The count of suspected secrets reads a session file to find the session's
// records, and would read it again for their conversation. What a line holds
// is the same whatever range it ends up in, so the record reader looks
// through each line while it has it, and the count then only puts together
// what was found in the records it counts (SuspectedIn).
//
// Only a line strictLine is sure of is looked through so. A person's text
// that is another session's message (codec.ClaudeKeepsUserText), a line holding a value .cxtsecrets lists,
// which is masked before the line is decoded, a queued message and any
// unusual line are converted by the codec, as the content reader does.

// claudeLook is what is looked for in the lines as they are read. Several
// goroutines can use one.
type claudeLook struct {
	looker *capture.SuspectedLooker
	// listed says a line holds a value .cxtsecrets lists.
	listed func(raw []byte) bool
}

// claudeLooked is what was found in a line. whole is false when the codec is
// to read the line.
type claudeLooked struct {
	whole  bool
	events []claudeLookedEvent
}

// claudeLookedEvent is one event of a line: what tells its place
// (capture.SuspectedSourceOf), and the strings found in it.
type claudeLookedEvent struct {
	kind             string
	role, call, tool string
	found            map[string]capture.SuspectedKind
}

func (e claudeLookedEvent) event() domain.Event {
	return domain.Event{Kind: e.kind, Role: e.role, CallID: e.call, ToolName: e.tool}
}

// claudeLookLine is the longest line looked through as it is read. The codec
// refuses a line of 64 MiB, and decides for itself about any near that.
const claudeLookLine = 32 << 20

// LookAs has the lines of every file read from now on looked through for
// suspected strings, as the repository at root uploads them. Where its listed
// values cannot be read nothing is looked through, and the content reader
// says so.
func (x *ClaudeLineIndex) LookAs(root string) {
	listed, err := capture.ListedSecrets(root)
	if err != nil {
		x.look, x.root = nil, ""
		return
	}
	x.look, x.root = &claudeLook{looker: capture.NewSuspectedLooker(root), listed: listed}, root
}

// readClaudeLine is parseClaudeLine, in one pass where strictLine can, and
// looks through the line when look is set.
func readClaudeLine(line []byte, look *claudeLook) claudeParsedLine {
	if look != nil && (len(line) >= claudeLookLine || look.listed(line)) {
		look = nil
	}
	if out, ok := strictLine(line, look); ok {
		return out
	}
	return parseClaudeLine(line)
}

// begin starts a record's line.
func (l *claudeLook) begin(out *claudeParsedLine) {
	if l != nil {
		out.looked.whole = true
	}
}

// open starts an event of the line.
func (l *claudeLook) open(out *claudeParsedLine, event claudeLookedEvent) {
	if l.wants(out) {
		out.looked.events = append(out.looked.events, event)
	}
}

// leave leaves the line to the codec.
func (l *claudeLook) leave(out *claudeParsedLine) { out.looked = claudeLooked{} }

// wants says whether the texts of the event opened last are looked through.
func (l *claudeLook) wants(out *claudeParsedLine) bool { return l != nil && out.looked.whole }

// text looks through one text of the event opened last. name is the key it
// stands under in what a tool took or gave, where it has one.
func (l *claudeLook) text(out *claudeParsedLine, name, text string) {
	event := &out.looked.events[len(out.looked.events)-1]
	if event.found == nil {
		event.found = map[string]capture.SuspectedKind{}
	}
	l.looker.Text(text, event.found)
	if name != "" {
		l.looker.Named(name, text, event.found)
	}
}

// close drops the event opened last when it says nothing: only a call names
// a tool for what comes after it.
func (l *claudeLook) close(out *claudeParsedLine) {
	if !l.wants(out) {
		return
	}
	last := len(out.looked.events) - 1
	event := &out.looked.events[last]
	if len(event.found) == 0 && (event.kind != domain.EventToolCall || event.call == "") {
		out.looked.events = out.looked.events[:last]
	}
}

// claudeLookedLine is where a record is among the files of a session: its
// file, its line there and the lines queued before it that are read with it.
type claudeLookedLine struct {
	file, line int
	leads      []int
}

// claudeLookedLines finds the wanted records in the files, as
// claudeRecordLines does, by what the index says of their lines.
func claudeLookedLines(files []claudeIndexedFile, wanted map[string]struct{}) map[string]claudeLookedLine {
	lines := make(map[string]claudeLookedLine, len(wanted))
	for number, file := range files {
		var leads []int
		queued := map[string]struct{}{}
		for index, peek := range file.peeks {
			switch peek.kind {
			case claudePeekQueued:
				if _, dup := queued[peek.id]; dup && peek.id != "" {
					continue
				}
				queued[peek.id] = struct{}{}
				leads = append(leads, index)
			case claudePeekRecord:
				held := leads
				if len(leads) > 0 {
					leads = nil
					clear(queued)
				}
				if _, want := wanted[peek.id]; !want {
					continue
				}
				if _, dup := lines[peek.id]; !dup {
					lines[peek.id] = claudeLookedLine{file: number, line: index, leads: held}
				}
			}
		}
	}
	return lines
}

// claudeConvertRecords is how many of the records left to the codec are
// converted together.
const claudeConvertRecords = 256

// SuspectedIn returns the suspected strings in the records of a session named
// by ids, in order: what capture.SuspectedInDoc finds in the conversation
// ReadSessionParts gives. read is false when the session's files were not
// looked through as they were read, or have changed since; the caller then
// reads the conversation.
func (c *ClaudeContent) SuspectedIn(ctx context.Context, repoRoot string, records domain.SessionRecordRanges, ids []string) (hits map[string]capture.SuspectedHit, read bool, err error) {
	if records.Provider != domain.ProviderClaude || c.index == nil || c.index.look == nil || c.index.root != repoRoot {
		return nil, false, nil
	}
	paths := claudeFilesOf(records)
	if len(paths) == 0 {
		return nil, false, nil
	}
	files := make([]claudeIndexedFile, len(paths))
	for index, path := range paths {
		file, ok := c.index.of(path)
		if !ok || len(file.looks) != len(file.peeks) {
			return nil, false, nil
		}
		files[index] = file
	}
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	lines := claudeLookedLines(files, wanted)
	looks := make([]claudeLooked, len(ids))
	var left []int
	for index, id := range ids {
		at, ok := lines[id]
		if !ok {
			// A record that is gone gives no conversation.
			return nil, true, nil
		}
		if looks[index] = files[at.file].looks[at.line]; !looks[index].whole || len(at.leads) > 0 {
			left = append(left, index)
		}
	}
	if len(left) > 0 {
		raw, ok := claudeLookedRaw(paths, files, lines, ids, left)
		if !ok {
			return nil, false, nil
		}
		if err := c.lookConverted(ctx, repoRoot, records.ID, ids, left, raw, looks); err != nil {
			return nil, false, err
		}
	}
	hits = map[string]capture.SuspectedHit{}
	calls := map[string]string{}
	for _, look := range looks {
		for _, event := range look.events {
			if claudeAnswerOf(event, calls) {
				continue
			}
			from := capture.SuspectedSourceOf(event.event(), calls)
			for value, kind := range event.found {
				capture.AddSuspectedHit(hits, value, capture.SuspectedHit{Kind: kind, From: from})
			}
		}
	}
	return hits, true, nil
}

// claudeLookedRaw reads the lines of the records left to the codec. ok is
// false when they are not there as they were.
func claudeLookedRaw(paths []string, files []claudeIndexedFile, lines map[string]claudeLookedLine, ids []string, left []int) (raw map[string]claudeRecordLine, ok bool) {
	raw = make(map[string]claudeRecordLine, len(left))
	for number, path := range paths {
		var offsets []int64
		var file io.ReaderAt
		read := func(line int) ([]byte, bool) {
			text := make([]byte, files[number].sizes[line])
			_, err := file.ReadAt(text, offsets[line])
			return text, (err == nil || err == io.EOF) && bytes.IndexByte(text, '\n') == len(text)-1
		}
		for _, index := range left {
			at := lines[ids[index]]
			if at.file != number {
				continue
			}
			if file == nil {
				opened, err := providerfs.OpenRegularFile(path)
				if err != nil {
					return nil, false
				}
				defer opened.Close()
				file, offsets = opened, make([]int64, len(files[number].sizes))
				for line := 1; line < len(offsets); line++ {
					offsets[line] = offsets[line-1] + int64(files[number].sizes[line-1])
				}
			}
			held := claudeRecordLine{leads: len(at.leads)}
			for _, line := range at.leads {
				text, ok := read(line)
				if !ok {
					return nil, false
				}
				held.lead = append(held.lead, text...)
			}
			if held.raw, ok = read(at.line); !ok {
				return nil, false
			}
			raw[ids[index]] = held
		}
		if now, ok := stampOf(path); file != nil && (!ok || now != files[number].stamp) {
			return nil, false
		}
	}
	return raw, true
}

// lookConverted looks through the records left to the codec, as the content
// reader converts them. No event Claude Code's records give holds others.
func (c *ClaudeContent) lookConverted(ctx context.Context, repoRoot, session string, ids []string, left []int, raw map[string]claudeRecordLine, looks []claudeLooked) error {
	decoder := c.codec.WithPeerStubs(capture.LoadScrubOptions(repoRoot).PeerStubs)
	runs := (len(left) + claudeConvertRecords - 1) / claudeConvertRecords
	errs := make([]error, runs)
	claudeEach(runs, func(run int) {
		mine := left[run*claudeConvertRecords : min(len(left), (run+1)*claudeConvertRecords)]
		errs[run] = c.lookConvertedRun(ctx, repoRoot, session, ids, mine, raw, looks, decoder)
	})
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *ClaudeContent) lookConvertedRun(ctx context.Context, repoRoot, session string, ids []string, mine []int, raw map[string]claudeRecordLine, looks []claudeLooked, decoder *codec.ClaudeCodec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	named := make([]string, len(mine))
	for at, index := range mine {
		named[at] = ids[index]
	}
	doc, counts, _, err := convertClaudePart(ctx, repoRoot, session, named, raw, decoder, domain.Envelope{}, 0)
	if err != nil {
		return err
	}
	claudeAsked{}.leaveAnswersOut(doc.Events)
	from := 0
	for at, index := range mine {
		looked := claudeLooked{whole: true}
		for _, event := range doc.Events[from : from+counts[at]] {
			found := map[string]capture.SuspectedKind{}
			c.index.look.looker.Event(event, found)
			looked.events = append(looked.events, claudeLookedEvent{kind: event.Kind, role: event.Role, call: event.CallID, tool: event.ToolName, found: found})
		}
		looks[index] = looked
		from += counts[at]
	}
	return nil
}
