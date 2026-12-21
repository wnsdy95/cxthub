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

// claudeResume is where the records after a sealed part are looked for: the
// line of that part's last record, by the session file it is in, where it
// begins, how long it is and which record it is.
type claudeResume struct {
	File   int    `json:"file,omitempty"`
	Offset int64  `json:"offset"`
	Length int    `json:"length"`
	ID     string `json:"id"`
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
// leads counts them.
type claudeRecordLine struct {
	raw   []byte
	at    claudeAt
	lead  []byte
	leads int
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
	// The pattern scrub of each part runs beside the conversion of the parts
	// after it; the parts are returned once every one is scrubbed.
	parts := make([]domain.SessionPartRead, len(cut))
	scrubber := newPartScrubber(parts, repoRoot, scrubWorkers(c.scrubWorkers, len(cut)), c.withoutPatternScrub)
	defer func() {
		if scrubber != nil {
			scrubber.wait()
		}
	}()
	for index, held := range cut {
		if err := ctx.Err(); err != nil {
			return domain.SessionPartsRead{}, err
		}
		var raw bytes.Buffer
		for _, id := range ids[at : at+held] {
			raw.Write(lines[id].lead)
			raw.Write(lines[id].raw)
		}
		// The same two masking steps capture applies: the repository's listed
		// secret values on the tool's bytes, then the pattern scrub on events.
		scrubbed, _, err := capture.ScrubSecrets(raw.Bytes(), repoRoot)
		if err != nil {
			return domain.SessionPartsRead{}, err
		}
		doc, perLine, err := decoder.DecodeAppendCounted(ctx, scrubbed, envelope, events)
		if err != nil {
			return domain.SessionPartsRead{}, fmt.Errorf("session %s: %w", records.ID, err)
		}
		// The codec counts every line; a record's count takes in the lines
		// queued before it.
		counts, counted := foldLeadCounts(perLine, ids[at:at+held], lines)
		if !counted {
			return domain.SessionPartsRead{}, fmt.Errorf("session %s: the records were not converted line by line", records.ID)
		}
		envelope = doc.Envelope
		events += len(doc.Events)
		part := domain.SessionPartRead{Counts: counts, Events: doc.Events, Envelope: envelope, Sealed: sealed || index < len(cut)-1}
		// A place to go on from is remembered only where the records were
		// found in the order they are named in.
		if last := lines[ids[at+held-1]]; part.Sealed && ordered {
			token, _ := json.Marshal(claudeResume{File: last.at.file, Offset: last.at.offset, Length: len(last.raw), ID: ids[at+held-1]})
			part.Token = string(token)
		}
		parts[index] = part
		scrubber.scrub(index)
		at += held
	}
	done := scrubber
	scrubber = nil
	done.wait()
	out.Parts = parts
	return out, nil
}

// linesInOrder reads the lines of the wanted records at or after start and
// says whether every one of ids was found and each begins after the one
// before it.
func (c *ClaudeContent) linesInOrder(ctx context.Context, files []string, start claudeAt, wanted map[string]struct{}, ids []string) (map[string]claudeRecordLine, bool, error) {
	lines, err := claudeRecordLines(ctx, files, start, wanted)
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
func claudeRecordLines(ctx context.Context, files []string, start claudeAt, wanted map[string]struct{}) (map[string]claudeRecordLine, error) {
	lines := make(map[string]claudeRecordLine, len(wanted))
	for index := start.file; index < len(files); index++ {
		from := int64(0)
		if index == start.file {
			from = start.offset
		}
		if err := claudeFileRecordLines(ctx, files[index], claudeAt{file: index, offset: from}, wanted, lines); err != nil {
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
func claudeFileRecordLines(ctx context.Context, path string, start claudeAt, wanted map[string]struct{}, lines map[string]claudeRecordLine) error {
	file, err := providerfs.OpenRegularFile(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Seek(start.offset, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(file, 1<<16)
	offset := start.offset
	var lead []byte
	leads := 0
	queued := map[string]struct{}{}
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
		begins := offset
		offset += int64(len(line))
		var entry claudeEntry
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		if entry.Type == "attachment" {
			if !claudeQueuedCommand(line) {
				continue
			}
			if _, dup := queued[entry.UUID]; dup && entry.UUID != "" {
				continue
			}
			queued[entry.UUID] = struct{}{}
			lead, leads = append(lead, line...), leads+1
			continue
		}
		if !claudeListedRecord(entry) {
			// No record to the reader that lists them: what was queued
			// waits for the next one.
			continue
		}
		// What was queued before a record goes with it, or with nothing.
		held, heldLeads := lead, leads
		lead, leads = nil, 0
		clear(queued)
		if _, want := wanted[entry.UUID]; !want {
			continue
		}
		if _, dup := lines[entry.UUID]; dup {
			continue
		}
		lines[entry.UUID] = claudeRecordLine{raw: line, at: claudeAt{file: start.file, offset: begins}, lead: held, leads: heldLeads}
	}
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
