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
