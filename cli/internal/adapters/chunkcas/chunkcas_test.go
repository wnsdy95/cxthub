package chunkcas

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// What the package comment says: cxt writes v2 at fixed ChunkTarget offsets,
// appending events keeps every full chunk of the shorter document and changes
// only its last, partial chunk, and Assemble builds the canonical bytes.
func TestAppendingEventsKeepsOnlyTheFullChunks(t *testing.T) {
	envelope := json.RawMessage(`{"a":1}`)
	large := []byte(`{"k":"` + strings.Repeat("x", ChunkTarget+100<<10) + `"}`)
	for _, c := range []struct {
		name       string
		events     [][]byte
		fullChunks int
	}{
		{"one small event", [][]byte{[]byte(`{"k":"x"}`)}, 0},
		{"an event larger than a chunk", [][]byte{large}, 1},
	} {
		short := Assemble(envelope, c.events)
		long := Assemble(envelope, append(append([][]byte(nil), c.events...), []byte(`{"k":"y"}`)))
		want := `{"envelope":{"a":1},"events":[` + string(bytes.Join(c.events, []byte(","))) + `]}`
		if string(short) != want {
			t.Fatalf("%s: Assemble is not the canonical document", c.name)
		}
		p1, ok1 := PlanDoc(short)
		p2, ok2 := PlanDoc(long)
		if !ok1 || !ok2 || p1.Manifest.Format != FormatV2 || p2.Manifest.Format != FormatV2 {
			t.Fatalf("%s: not planned as %s (%v %v %q %q)", c.name, FormatV2, ok1, ok2, p1.Manifest.Format, p2.Manifest.Format)
		}
		if len(p1.Order) != c.fullChunks+1 {
			t.Fatalf("%s: %d chunks, want %d", c.name, len(p1.Order), c.fullChunks+1)
		}
		for i, h := range p1.Order {
			if len(p1.Bodies[h]) > ChunkTarget {
				t.Errorf("%s: chunk %d holds %d bytes, more than %d", c.name, i, len(p1.Bodies[h]), ChunkTarget)
			}
			full := i < c.fullChunks
			if full != (len(p1.Bodies[h]) == ChunkTarget) {
				t.Errorf("%s: chunk %d holds %d bytes", c.name, i, len(p1.Bodies[h]))
			}
			if kept := i < len(p2.Order) && p2.Order[i] == h; kept != full {
				t.Errorf("%s: chunk %d (full=%v) kept=%v after an append", c.name, i, full, kept)
			}
		}
	}
}
