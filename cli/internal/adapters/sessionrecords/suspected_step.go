package sessionrecords

import (
	"bufio"
	"bytes"
	"context"
	"io"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// suspectedStep masks the suspected strings of one read of a session
// (capture.SuspectedReading): each part is scrubbed and looked through on its
// own, and masked once all of them are.
type suspectedStep struct {
	reading *capture.SuspectedReading
	session domain.SessionRecordRanges
	parts   []*capture.SuspectedPart
	// always, where a reader sets it before the first part is handed over,
	// names the events looked through whatever their time.
	always func(part, event int) bool
}

// suspectedPlaceReader reads the events of the record at a place back from
// where a tool keeps it, with the values of .cxtsecrets masked. It answers
// nothing for a place of another tool or one that is gone.
type suspectedPlaceReader interface {
	suspectedEvents(ctx context.Context, repoRoot string, place domain.SuspectedPlace) []domain.Event
}

// openSuspectedStep begins the step for a read, or returns nil when the
// repository does not have it. The strings held masked that this process has
// not met are read back first, so that they are masked wherever they stand.
func openSuspectedStep(ctx context.Context, repoRoot string, session domain.SessionRecordRanges, withoutPatternScrub bool, readers []suspectedPlaceReader, parts int) (*suspectedStep, error) {
	if withoutPatternScrub {
		return nil, nil
	}
	reading, err := capture.OpenSuspected(repoRoot, session.Provider, session.ID)
	if err != nil || reading == nil {
		return nil, err
	}
	// The strings of one question are in one record: it is read once.
	type at struct {
		file, record string
		offset       int64
	}
	read := map[at][]domain.Event{}
	for _, held := range reading.Unknown() {
		for _, place := range held.Places {
			where := at{place.File, place.Record, place.Offset}
			events, done := read[where]
			for _, reader := range readers {
				if done || len(events) > 0 {
					break
				}
				events = reader.suspectedEvents(ctx, repoRoot, place)
			}
			read[where] = events
			if reading.Learn(events, held, place) {
				break
			}
		}
	}
	return &suspectedStep{reading: reading, session: session, parts: make([]*capture.SuspectedPart, parts)}, nil
}

func (s *suspectedStep) look(index int, doc domain.CIRDocument) {
	var always func(event int) bool
	if s.always != nil {
		always = func(event int) bool { return s.always(index, event) }
	}
	s.parts[index] = s.reading.Part(doc, always)
}

// finish masks the parts and hands their events back. See
// capture.SuspectedReading.Finish.
func (s *suspectedStep) finish(ctx context.Context, parts []domain.SessionPartRead, locate func(part, event int) domain.SuspectedPlace, from domain.SessionPartResume, earlier func(forms [][]byte) (bool, error)) (string, bool, error) {
	note, again, err := s.reading.Finish(ctx, s.parts, func(part, event int) domain.SuspectedPlace {
		place := locate(part, event)
		place.Provider, place.SessionID = s.session.Provider, s.session.ID
		return place
	}, sessionGoesOn(from), from.Suspected, earlier)
	if err != nil || again {
		return "", again, err
	}
	for index := range parts {
		parts[index].Events = s.parts[index].Events
	}
	return note, false, nil
}

// sessionGoesOn reports whether a read follows parts built before.
func sessionGoesOn(from domain.SessionPartResume) bool {
	return from.Events > 0 || from.Token != "" || from.Envelope.CIRVersion != ""
}

// LearningFrom reads the suspected strings of Codex threads back with codex,
// so that a string met there is masked here too.
func (c *ClaudeContent) LearningFrom(codex *CodexContent) *ClaudeContent {
	c.others = []suspectedPlaceReader{codex}
	return c
}

// LearningFrom reads the suspected strings of Claude Code sessions back with
// claude, so that a string met there is masked here too.
func (c *CodexContent) LearningFrom(claude *ClaudeContent) *CodexContent {
	c.others = []suspectedPlaceReader{claude}
	return c
}

// suspectedLineLimit is the longest line a place is believed to name.
const suspectedLineLimit = 256 << 20

func (c *ClaudeContent) suspectedEvents(ctx context.Context, repoRoot string, place domain.SuspectedPlace) []domain.Event {
	if place.Provider != domain.ProviderClaude || place.File == "" || place.Bytes <= 0 || place.Bytes > suspectedLineLimit || place.Offset < 0 {
		return nil
	}
	file, err := providerfs.OpenRegularFile(place.File)
	if err != nil {
		return nil
	}
	defer file.Close()
	line, err := io.ReadAll(io.NewSectionReader(file, place.Offset, int64(place.Bytes)))
	if err != nil || !bytes.HasSuffix(line, []byte("\n")) || bytes.Count(line, []byte("\n")) != 1 {
		return nil
	}
	if line, _, err = capture.ScrubSecrets(line, repoRoot); err != nil {
		return nil
	}
	doc, _, err := c.codec.DecodeAppendCounted(ctx, line, domain.Envelope{}, 0)
	if err != nil {
		return nil
	}
	return doc.Events
}

func (c *CodexContent) suspectedEvents(ctx context.Context, repoRoot string, place domain.SuspectedPlace) []domain.Event {
	if place.Provider != domain.ProviderCodex || !codexThreadID.MatchString(place.SessionID) {
		return nil
	}
	items, err := c.threadItems(ctx, place.SessionID)
	if err != nil {
		return nil
	}
	c.giveCompactionSummaries(place.SessionID, items, []string{place.Record})
	item, ok := items[place.Record]
	if !ok {
		return nil
	}
	if item.JSON, _, err = capture.ScrubSecrets(item.JSON, repoRoot); err != nil {
		return nil
	}
	doc, _, err := codec.DecodeCodexItemsCounted([]codec.CodexItem{item}, domain.Envelope{}, 0)
	if err != nil {
		return nil
	}
	return doc.Events
}

// claudePlaceOf names the line the event of a part comes from: that of one of
// its records, or one queued before it.
func claudePlaceOf(files, ids []string, lines map[string]claudeRecordLine, perLine []int, event int) domain.SuspectedPlace {
	at := 0
	for _, id := range ids {
		line := lines[id]
		for lead := 0; lead <= line.leads; lead++ {
			if at >= len(perLine) {
				return domain.SuspectedPlace{Record: id}
			}
			if event >= perLine[at] {
				event -= perLine[at]
				at++
				continue
			}
			place := domain.SuspectedPlace{Record: id, File: files[line.at.file], Offset: line.at.offset, Bytes: len(line.raw)}
			if lead < line.leads {
				place.Offset, place.Bytes = line.leadAt[lead].offset, line.leadAt[lead].bytes
			}
			return place
		}
	}
	return domain.SuspectedPlace{}
}

// claudeHoldsBefore reports whether the files hold one of forms before the
// place a read went on from, or anywhere when it went on from none.
func claudeHoldsBefore(ctx context.Context, files []string, start claudeAt, forms [][]byte) (bool, error) {
	holds := capture.HoldsAny(forms)
	for index, path := range files {
		if index > start.file && start != (claudeAt{}) {
			break
		}
		file, err := providerfs.OpenRegularFile(path)
		if err != nil {
			return false, err
		}
		var source io.Reader = file
		if index == start.file && start != (claudeAt{}) {
			source = io.LimitReader(file, start.offset)
		}
		held, err := readerHolds(ctx, source, holds)
		file.Close()
		if held || err != nil {
			return held, err
		}
	}
	return false, nil
}

// readerHolds looks through whole lines: no form holds a line end.
func readerHolds(ctx context.Context, source io.Reader, holds func([]byte) bool) (bool, error) {
	reader := bufio.NewReaderSize(source, 1<<20)
	block := make([]byte, 0, 2<<20)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		block = block[:cap(block)]
		read, err := io.ReadFull(reader, block)
		block = block[:read]
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return false, err
		}
		if err == nil {
			rest, lineErr := reader.ReadBytes('\n')
			if lineErr != nil && lineErr != io.EOF {
				return false, lineErr
			}
			block = append(block, rest...)
		}
		if holds(block) {
			return true, nil
		}
		if err != nil {
			return false, nil
		}
	}
}

// codexHoldsBefore reports whether an item of the thread that is not among
// ids holds one of forms.
func codexHoldsBefore(items map[string]codec.CodexItem, ids []string, forms [][]byte) bool {
	holds := capture.HoldsAny(forms)
	read := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		read[id] = struct{}{}
	}
	for id, item := range items {
		if _, now := read[id]; !now && holds(item.JSON) {
			return true
		}
	}
	return false
}
