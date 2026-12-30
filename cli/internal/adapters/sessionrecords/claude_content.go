package sessionrecords

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// ClaudeContent reads the conversation of a Claude Code session's records
// back from its session files. It converts and masks them with the codec and
// the masking policy capture uses, so the same record gives the same events.
//
// Besides the records, it reads the messages Claude Code queued while the
// agent worked and gave it with the next request: what the person typed
// meanwhile, a sub-agent's report, a background task's notice. Claude Code
// writes each as a queued_command attachment line. Such a line is no record,
// so it changes no record's place, count or range: it is read and converted
// together with the next record line of its file, and counted with that
// record. One after a file's last record waits until a record follows it.
// Other attachments are the tool's context and are not read.
type ClaudeContent struct {
	codec *codec.ClaudeCodec
	// partBytes is where a part of a conversation is sealed.
	partBytes int
	// scrubWorkers bounds the workers that scrub parts; zero is as many as
	// Go runs threads (WithScrubWorkers).
	scrubWorkers int
	// withoutPatternScrub leaves the pattern scrub out
	// (WithoutPatternScrub).
	withoutPatternScrub bool
	// atOnce decodes the lines and converts the parts several at a time
	// (ReadingAtOnce).
	atOnce bool
	// index says what the lines of files read before are.
	index *ClaudeLineIndex
	// others read back the suspected strings of other tools' sessions
	// (LearningFrom).
	others []suspectedPlaceReader
}

// NewClaudeContent creates the reader.
func NewClaudeContent() *ClaudeContent {
	return &ClaudeContent{codec: codec.NewClaudeCodec(), partBytes: domain.SessionPartBytes}
}

// WithScrubWorkers bounds how many workers scrub the parts of one read: the
// collector, which runs while the person works, leaves them part of the
// computer. Zero, the default, uses as many as Go runs threads.
func (c *ClaudeContent) WithScrubWorkers(n int) *ClaudeContent {
	c.scrubWorkers = n
	return c
}

// WithoutPatternScrub reads the conversation with the values listed in
// .cxtsecrets masked, as always, but without the pattern scrub and without
// hiding local paths: what the count of suspected secrets reads, which applies
// the steps it needs itself (capture.SuspectedInDoc). Nothing read so is
// uploaded.
func (c *ClaudeContent) WithoutPatternScrub() *ClaudeContent {
	c.withoutPatternScrub = true
	return c
}

// ReadingAtOnce decodes the lines of a session several at a time and converts
// its parts beside each other, for the count of suspected secrets. The events
// are the ones a read in turn gives; the envelope of each part says only what
// that part's own records say, and nothing read so can be gone on from.
func (c *ClaudeContent) ReadingAtOnce() *ClaudeContent {
	c.atOnce = true
	return c
}

// WithLineIndex takes what the lines of a file are from the index a
// ClaudeRecords filled, for a file that has not changed since.
func (c *ClaudeContent) WithLineIndex(index *ClaudeLineIndex) *ClaudeContent {
	c.index = index
	return c
}

// claudeResume is where the records after a sealed part are looked for: the
// line of that part's last record, by the session file it is in, where it
// begins, how long it is and which record it is. Asked names the calls whose
// answers, still to come, are left out (claudeAsked).
type claudeResume struct {
	File   int      `json:"file,omitempty"`
	Offset int64    `json:"offset"`
	Length int      `json:"length"`
	ID     string   `json:"id"`
	Asked  []string `json:"asked,omitempty"`
}

// claudeAt is a place in a session's files: a file, by its position among
// them, and a byte offset in it.
type claudeAt struct {
	file   int
	offset int64
}

func (a claudeAt) before(b claudeAt) bool {
	return a.file < b.file || (a.file == b.file && a.offset < b.offset)
}

// claudeRecordLine is the complete line of one record and where it begins,
// with the lines queued before it that are read with it: lead holds them,
// leads counts them, and leadAt says where each begins and how long it is.
type claudeRecordLine struct {
	raw    []byte
	at     claudeAt
	lead   []byte
	leads  int
	leadAt []claudeLeadAt
}

type claudeLeadAt struct {
	offset int64
	bytes  int
}

// claudeFilesOf lists the files of a session in the order they are read.
func claudeFilesOf(records domain.SessionRecordRanges) []string {
	if records.Source == "" {
		return nil
	}
	return append([]string{records.Source}, records.Continued...)
}

// after returns where the lines after the remembered record begin, when the
// record is still the line it was. Anything else, such as a file that was
// written anew, is no place to go on from.
func (r claudeResume) after(files []string) (claudeAt, bool) {
	if r.File < 0 || r.File >= len(files) {
		return claudeAt{}, false
	}
	file, err := providerfs.OpenRegularFile(files[r.File])
	if err != nil {
		return claudeAt{}, false
	}
	defer file.Close()
	// Only what the file holds there is read, whatever length is remembered.
	line, err := io.ReadAll(io.NewSectionReader(file, r.Offset, int64(r.Length)))
	if err != nil {
		return claudeAt{}, false
	}
	var entry claudeEntry
	if json.Unmarshal(line, &entry) != nil || !claudeConversation(entry) || entry.UUID != r.ID {
		return claudeAt{}, false
	}
	return claudeAt{file: r.File, offset: r.Offset + int64(r.Length)}, true
}

// ReadSessionParts converts the records named by ids, in order, into the
// parts of the session's conversation that follow what from stands for. A
// record that is not in the session's files is listed as missing, never
// skipped silently.
//
// The records are looked for after the place from.Token remembers, which is
// where they are when a session went on: the tool only adds to its files.
// When that place is not what it was, or the records are not found in order
// after it, all the files are read instead; what is returned is the same.
func (c *ClaudeContent) ReadSessionParts(ctx context.Context, repoRoot string, records domain.SessionRecordRanges, ids []string, from domain.SessionPartResume) (domain.SessionPartsRead, error) {
	out := domain.SessionPartsRead{}
	files := claudeFilesOf(records)
	if records.Provider != domain.ProviderClaude || len(files) == 0 {
		return out, fmt.Errorf("no Claude Code session file is recorded for session %s", records.ID)
	}
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	start, resumed := claudeAt{}, false
	var remembered claudeResume
	if from.Token != "" && json.Unmarshal([]byte(from.Token), &remembered) == nil {
		start, resumed = remembered.after(files)
	}
	lines, ordered, err := c.linesInOrder(ctx, files, start, wanted, ids)
	if err != nil {
		return out, err
	}
	if resumed && !ordered {
		// Not every record follows the remembered place in order.
		if lines, ordered, err = c.linesInOrder(ctx, files, claudeAt{}, wanted, ids); err != nil {
			return out, err
		}
	}
	sizes := make([]int, len(ids))
	for index, id := range ids {
		line, ok := lines[id]
		if !ok {
			out.Missing = append(out.Missing, id)
			continue
		}
		sizes[index] = len(line.lead) + len(line.raw)
	}
	if len(out.Missing) > 0 {
		return out, nil
	}
	cut, sealed := domain.CutSessionParts(sizes, c.partBytes)
	envelope, events, at := from.Envelope, from.Events, 0
	// Another Claude session's message keeps its words unless the
	// repository's policy asks for the stub (segments.peer_messages off).
	decoder := c.codec.WithPeerStubs(capture.LoadScrubOptions(repoRoot).PeerStubs)
	asked := claudeAskedFrom(remembered.Asked)
	if c.atOnce {
		return c.partsAtOnce(ctx, repoRoot, records.ID, ids, cut, sealed, lines, decoder, events, asked)
	}
	// The pattern scrub of each part runs beside the conversion of the parts
	// after it; the parts are returned once every one is scrubbed.
	parts := make([]domain.SessionPartRead, len(cut))
	step, err := openSuspectedStep(ctx, repoRoot, records, c.withoutPatternScrub, append([]suspectedPlaceReader{c}, c.others...), len(cut))
	if err != nil {
		return domain.SessionPartsRead{}, err
	}
	perLine := make([][]int, len(cut))
	scrubber := newPartScrubber(parts, repoRoot, scrubWorkers(c.scrubWorkers, len(cut)), c.withoutPatternScrub).withSuspected(step)
	defer func() {
		if scrubber != nil {
			scrubber.wait()
		}
	}()
	for index, held := range cut {
		if err := ctx.Err(); err != nil {
			return domain.SessionPartsRead{}, err
		}
		doc, counts, eachLine, err := convertClaudePart(ctx, repoRoot, records.ID, ids[at:at+held], lines, decoder, envelope, events)
		if err != nil {
			return domain.SessionPartsRead{}, err
		}
		asked.leaveAnswersOut(doc.Events)
		perLine[index] = eachLine
		envelope = doc.Envelope
		events += len(doc.Events)
		part := domain.SessionPartRead{Counts: counts, Events: doc.Events, Envelope: envelope, Sealed: sealed || index < len(cut)-1}
		// A place to go on from is remembered only where the records were
		// found in the order they are named in.
		if last := lines[ids[at+held-1]]; part.Sealed && ordered {
			token, _ := json.Marshal(claudeResume{File: last.at.file, Offset: last.at.offset, Length: len(last.raw), ID: ids[at+held-1], Asked: asked.open()})
			part.Token = string(token)
		}
		parts[index] = part
		scrubber.scrub(index)
		at += held
	}
	done := scrubber
	scrubber = nil
	done.wait()
	if step != nil {
		out.Suspected, out.Again, err = step.finish(ctx, parts, func(part, event int) domain.SuspectedPlace {
			first := 0
			for _, held := range cut[:part] {
				first += held
			}
			return claudePlaceOf(files, ids[first:first+cut[part]], lines, perLine[part], event)
		}, from, func(forms [][]byte) (bool, error) {
			return claudeHoldsBefore(ctx, files, start, forms)
		})
		if err != nil || out.Again {
			return domain.SessionPartsRead{Again: out.Again}, err
		}
	}
	out.Parts = parts
	return out, nil
}

// convertClaudePart converts the records of one part, with the lines queued
// before them, into events, and counts the events of each record and of each
// line.
func convertClaudePart(ctx context.Context, repoRoot, session string, ids []string, lines map[string]claudeRecordLine, decoder *codec.ClaudeCodec, envelope domain.Envelope, events int) (domain.CIRDocument, []int, []int, error) {
	var raw bytes.Buffer
	size := 0
	for _, id := range ids {
		size += len(lines[id].lead) + len(lines[id].raw)
	}
	raw.Grow(size)
	for _, id := range ids {
		raw.Write(lines[id].lead)
		raw.Write(lines[id].raw)
	}
	// The same two masking steps capture applies: the repository's listed
	// secret values on the tool's bytes, then the pattern scrub on events.
	scrubbed, _, err := capture.ScrubSecrets(raw.Bytes(), repoRoot)
	if err != nil {
		return domain.CIRDocument{}, nil, nil, err
	}
	doc, perLine, err := decoder.DecodeAppendCounted(ctx, scrubbed, envelope, events)
	if err != nil {
		return domain.CIRDocument{}, nil, nil, fmt.Errorf("session %s: %w", session, err)
	}
	// The codec counts every line; a record's count takes in the lines
	// queued before it.
	counts, counted := foldLeadCounts(perLine, ids, lines)
	if !counted {
		return domain.CIRDocument{}, nil, nil, fmt.Errorf("session %s: the records were not converted line by line", session)
	}
	return doc, counts, perLine, nil
}

// partsAtOnce converts the parts beside each other (ReadingAtOnce). Each is
// scrubbed as it is converted; the events are numbered once all are there.
func (c *ClaudeContent) partsAtOnce(ctx context.Context, repoRoot, session string, ids []string, cut []int, sealed bool, lines map[string]claudeRecordLine, decoder *codec.ClaudeCodec, events int, asked claudeAsked) (domain.SessionPartsRead, error) {
	parts, errs := make([]domain.SessionPartRead, len(cut)), make([]error, len(cut))
	from := make([]int, len(cut))
	for index := 1; index < len(cut); index++ {
		from[index] = from[index-1] + cut[index-1]
	}
	claudeEach(len(cut), func(index int) {
		if errs[index] = ctx.Err(); errs[index] != nil {
			return
		}
		doc, counts, _, err := convertClaudePart(ctx, repoRoot, session, ids[from[index]:from[index]+cut[index]], lines, decoder, domain.Envelope{}, 0)
		if err != nil {
			errs[index] = err
			return
		}
		if !c.withoutPatternScrub {
			doc.Events = scrubPart(doc, repoRoot).Events
		}
		parts[index] = domain.SessionPartRead{Counts: counts, Events: doc.Events, Envelope: doc.Envelope, Sealed: sealed || index < len(cut)-1}
	})
	for index := range parts {
		if errs[index] != nil {
			return domain.SessionPartsRead{}, errs[index]
		}
		asked.leaveAnswersOut(parts[index].Events)
		for at := range parts[index].Events {
			parts[index].Events[at].Seq += events
		}
		events += len(parts[index].Events)
	}
	return domain.SessionPartsRead{Parts: parts}, nil
}

// linesInOrder reads the lines of the wanted records at or after start and
// says whether every one of ids was found and each begins after the one
// before it.
func (c *ClaudeContent) linesInOrder(ctx context.Context, files []string, start claudeAt, wanted map[string]struct{}, ids []string) (map[string]claudeRecordLine, bool, error) {
	lines, err := claudeRecordLines(ctx, files, start, wanted, c.atOnce, c.index)
	if err != nil {
		return nil, false, err
	}
	next := start
	for _, id := range ids {
		line, ok := lines[id]
		if !ok || line.at.before(next) {
			return lines, false, nil
		}
		next = claudeAt{file: line.at.file, offset: line.at.offset + int64(len(line.raw))}
	}
	return lines, true, nil
}

// claudeRecordLines returns the complete lines of the wanted conversation
// records that begin at or after start, keyed by record identifier, each with
// the queued lines read with it. The first line under an identifier, in the
// first file that holds it, is the record, as in the reader that listed them.
func claudeRecordLines(ctx context.Context, files []string, start claudeAt, wanted map[string]struct{}, atOnce bool, known *ClaudeLineIndex) (map[string]claudeRecordLine, error) {
	lines := make(map[string]claudeRecordLine, len(wanted))
	for index := start.file; index < len(files); index++ {
		from := int64(0)
		if index == start.file {
			from = start.offset
		}
		if err := claudeFileRecordLines(ctx, files[index], claudeAt{file: index, offset: from}, wanted, lines, atOnce, known); err != nil {
			return nil, err
		}
	}
	return lines, nil
}

// claudeFileRecordLines adds the wanted records of one file to lines. A
// record, a line the listing reader takes for one, takes the queued lines
// written after the record before it, wanted or not, already found or not;
// one written twice under its identifier there is read once. Leads are told
// apart only within one record's: a place to go on from is always after a
// record line, so a read that goes on from there reads every lead it reaches
// whole, and gives what a read from the start gives.
func claudeFileRecordLines(ctx context.Context, path string, start claudeAt, wanted map[string]struct{}, lines map[string]claudeRecordLine, atOnce bool, index *ClaudeLineIndex) error {
	file, err := providerfs.OpenRegularFile(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Seek(start.offset, io.SeekStart); err != nil {
		return err
	}
	offset := start.offset
	var lead []byte
	var leadAt []claudeLeadAt
	leads := 0
	queued := map[string]struct{}{}
	take := func(line []byte, peek claudePeek) {
		begins := offset
		offset += int64(len(line))
		switch peek.kind {
		case claudePeekQueued:
			if _, dup := queued[peek.id]; dup && peek.id != "" {
				return
			}
			queued[peek.id] = struct{}{}
			lead, leads = append(lead, line...), leads+1
			leadAt = append(leadAt, claudeLeadAt{offset: begins, bytes: len(line)})
		case claudePeekRecord:
			// What was queued before a record goes with it, or with nothing.
			held, heldLeads, heldAt := lead, leads, leadAt
			lead, leads, leadAt = nil, 0, nil
			clear(queued)
			if _, want := wanted[peek.id]; !want {
				return
			}
			if _, dup := lines[peek.id]; dup {
				return
			}
			lines[peek.id] = claudeRecordLine{raw: line, at: claudeAt{file: start.file, offset: begins}, lead: held, leads: heldLeads, leadAt: heldAt}
		}
	}
	if indexed, ok := index.of(path); ok && start.offset == 0 {
		if held, ok := indexed.lines(path); ok {
			if err := ctx.Err(); err != nil {
				return err
			}
			for number, line := range held {
				take(line, indexed.peeks[number])
			}
			return nil
		}
	}
	if atOnce {
		return claudeWindows(file, claudeWindow, true, func(window [][]byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			peeks := make([]claudePeek, len(window))
			claudeEachLine(window, func(index int) { peeks[index] = peekClaudeLine(window[index]) })
			for index, line := range window {
				take(line, peeks[index])
			}
			return nil
		})
	}
	reader := bufio.NewReaderSize(file, 1<<16)
	for number := 0; ; number++ {
		if number%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		line, err := reader.ReadBytes('\n')
		if err != nil {
			// A line without its newline is still being written.
			if err != io.EOF {
				return err
			}
			return nil
		}
		take(line, peekClaudeLine(line))
	}
}

// claudePeek is what a line is to the content reader, and its identifier.
type claudePeek struct {
	kind claudePeekKind
	id   string
}

type claudePeekKind int

const (
	// claudePeekOther is no record to the reader that lists them: what was
	// queued waits for the next one.
	claudePeekOther claudePeekKind = iota
	claudePeekQueued
	claudePeekRecord
)

func peekClaudeLine(line []byte) claudePeek {
	var entry claudeEntry
	if json.Unmarshal(line, &entry) != nil {
		return claudePeek{}
	}
	return peekClaudeEntry(line, entry)
}

func peekClaudeEntry(line []byte, entry claudeEntry) claudePeek {
	switch {
	case entry.Type == "attachment":
		if claudeQueuedCommand(line) {
			return claudePeek{claudePeekQueued, entry.UUID}
		}
	case claudeListedRecord(entry):
		return claudePeek{claudePeekRecord, entry.UUID}
	}
	return claudePeek{}
}

// claudeListedRecord reports whether a line is a record to the reader that
// lists a session's records: a conversation record with an identifier and a
// time it can read.
func claudeListedRecord(entry claudeEntry) bool {
	if !claudeConversation(entry) || entry.UUID == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, entry.Timestamp)
	return err == nil
}

// claudeQueuedCommand reports whether an attachment line holds a queued
// message. The other attachments are the tool's context and are not read.
func claudeQueuedCommand(line []byte) bool {
	if !bytes.Contains(line, []byte(`"queued_command"`)) {
		return false
	}
	var record struct {
		Attachment struct {
			Type json.RawMessage `json:"type"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &record) != nil {
		return false
	}
	var kind string
	return json.Unmarshal(record.Attachment.Type, &kind) == nil && kind == "queued_command"
}

// foldLeadCounts turns the codec's count of every line into a count of every
// record: the lines queued before a record count with it. It reports whether
// the lines were the records and their leads.
func foldLeadCounts(perLine []int, ids []string, lines map[string]claudeRecordLine) ([]int, bool) {
	perRecord := make([]int, len(ids))
	at := 0
	for index, id := range ids {
		for line := 0; line <= lines[id].leads; line++ {
			if at >= len(perLine) {
				return nil, false
			}
			perRecord[index] += perLine[at]
			at++
		}
	}
	return perRecord, at == len(perLine)
}
