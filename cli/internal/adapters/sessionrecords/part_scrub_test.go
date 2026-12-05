package sessionrecords

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Every part of a long read is masked, each in its own place, whichever
// worker masks it: the parts are those a read of one part at a time gives.
func TestClaudeContentMasksEveryPartOfALongRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session-1.jsonl")
	var lines, ids, want []string
	for index := range 40 {
		id := fmt.Sprintf("u%d", index)
		lines = append(lines, claudeContentLine(t, "user", id, fmt.Sprintf("record %d uses sk-%024d", index, index)))
		ids = append(ids, id)
		want = append(want, fmt.Sprintf("record %d uses «redacted:api-key»", index))
	}
	writeClaudeContent(t, path, lines...)
	records := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: path}
	many := NewClaudeContent()
	many.partBytes = len(lines[0]) * 3
	read, err := many.ReadSessionParts(context.Background(), dir, records, ids, domain.SessionPartResume{})
	if err != nil || len(read.Parts) < 10 {
		t.Fatalf("read: %d parts %v", len(read.Parts), err)
	}
	var texts []string
	for _, part := range read.Parts {
		texts = append(texts, claudeContentTexts(part.Events)...)
	}
	if !reflect.DeepEqual(texts, want) {
		t.Fatalf("messages:\n%s", strings.Join(texts, "\n"))
	}
	// One part at a time gives the same parts.
	for kept := 1; kept < len(read.Parts); kept++ {
		from, held := claudePartsAfter(read, kept)
		rest, err := many.ReadSessionParts(context.Background(), dir, records, ids[held:], from)
		if err != nil || !reflect.DeepEqual(rest.Parts, read.Parts[kept:]) {
			t.Fatalf("after %d parts: %v", kept, err)
		}
	}
}

// A panic while a part is masked is raised again in the reader's goroutine,
// where whatever recovers there (the collector's crash note) sees it, and no
// worker is left running.
func TestClaudeContentRaisesAPanicOfTheMaskInTheReader(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session-1.jsonl")
	var lines, ids []string
	for index := range 12 {
		id := fmt.Sprintf("u%d", index)
		lines = append(lines, claudeContentLine(t, "user", id, fmt.Sprintf("record %d", index)))
		ids = append(ids, id)
	}
	writeClaudeContent(t, path, lines...)
	previous := scrubPart
	defer func() { scrubPart = previous }()
	scrubPart = func(doc domain.CIRDocument, root string) domain.CIRDocument {
		if strings.Contains(doc.Events[0].Blocks[0].Text, "record 6") {
			panic("synthetic mask panic")
		}
		return previous(doc, root)
	}
	reader := NewClaudeContent()
	reader.partBytes = len(lines[0]) * 2
	got := func() (recovered any) {
		defer func() { recovered = recover() }()
		_, _ = reader.ReadSessionParts(context.Background(), dir, domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: path}, ids, domain.SessionPartResume{})
		return nil
	}()
	if got != "synthetic mask panic" {
		t.Fatalf("recovered %v, want the mask's panic", got)
	}
}

// The background collector masks with fewer workers than the computer has.
func TestScrubWorkersHonourTheLimit(t *testing.T) {
	if got := scrubWorkers(1, 10); got != 1 {
		t.Fatalf("limit 1: %d workers", got)
	}
	if got := scrubWorkers(0, 1); got != 1 {
		t.Fatalf("one part: %d workers", got)
	}
	if got := scrubWorkers(0, 0); got != 1 {
		t.Fatalf("no parts: %d workers", got)
	}
}
