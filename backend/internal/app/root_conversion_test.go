package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// rootConversionStream is the canonical JSON of a conversation's events, as
// the chunks of its manifest-root document hold it, with each event's size
// and the NUL characters the events hold.
func rootConversionStream(t *testing.T, texts ...string) ([]byte, int64, int) {
	t.Helper()
	cir := domain.CIRDocument{Envelope: domain.CIREnvelope{CIRVersion: "1", SourceProvider: "codex", SessionOriginID: "scan"}}
	nul := 0
	for index, text := range texts {
		cir.Events = append(cir.Events, domain.CIREvent{Kind: domain.EventMessage, Seq: index, Role: domain.RoleUser, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}})
		nul += strings.Count(text, "\x00")
	}
	canonical, err := domain.CanonicalBytes(cir)
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(canonical, []byte(`,"events":[`)) + len(`,"events":[`)
	stream := canonical[start : len(canonical)-len(`]}`)]
	var events []json.RawMessage
	if err := json.Unmarshal(append(append([]byte("["), stream...), ']'), &events); err != nil {
		t.Fatal(err)
	}
	var largest int64
	for _, event := range events {
		largest = max(largest, int64(len(event)))
	}
	return stream, largest, nul
}

// The conversion reads a conversation a chunk at a time, and a chunk ends at
// a fixed size, anywhere in an event: inside a string, inside an escape, or
// between the backslashes before one. Wherever the chunks end, it finds the
// same NUL characters and the same largest event as in the whole stream, and
// takes a backslash written as text before u0000 for text.
func TestRootConversionScanFindsTheSameWhereverTheChunksEnd(t *testing.T) {
	stream, largest, nul := rootConversionStream(t,
		"plain text",
		"before\x00after",
		`a backslash and then u0000 as text: \u0000`,
		`two backslashes \\u0000 and three \\\u0000`,
		"a backslash before a NUL \\\x00 and \\\\\x00",
		"\x00\x00\x00 at the start, then \x01, \x1f and \x10, which JSON writes as other \\u escapes",
		strings.Repeat("a long message ", 40),
	)
	if nul != 6 {
		t.Fatalf("the fixture holds %d NUL characters", nul)
	}
	for first := 0; first <= len(stream); first++ {
		for _, second := range []int{first, first + 1, first + 2, first + 7, len(stream)} {
			if second > len(stream) {
				continue
			}
			var scan rootStreamScan
			scan.write(stream[:first])
			scan.write(stream[first:second])
			scan.write(stream[second:])
			if scan.nul != nul || scan.largest() != largest {
				t.Fatalf("cut at %d and %d: %d NUL, largest event %d; want %d and %d", first, second, scan.nul, scan.largest(), nul, largest)
			}
		}
	}
}
