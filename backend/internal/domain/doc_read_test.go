package domain

import (
	"testing"
)

func TestDocReadIndexUsesCanonicalEventOrder(t *testing.T) {
	doc := SessionDoc{CIR: CIRDocument{Events: []CIREvent{
		{Kind: EventMessage, Seq: 9, Role: RoleAssistant, Blocks: []ContentBlock{{Type: "text", Text: "later"}}},
		{Kind: EventMessage, Seq: 1, Role: RoleUser, Blocks: []ContentBlock{{Type: "text", Text: "earlier"}}},
	}}}
	raw, err := CanonicalBytes(doc.CIR)
	if err != nil {
		t.Fatal(err)
	}
	doc.Hash = HashContent(raw)
	idx, err := BuildDocReadIndex(doc)
	if err != nil {
		t.Fatal(err)
	}
	_, bodies, err := splitCanonicalDocBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	for i, item := range idx.Events {
		ev, err := DecodeIndexedEvent(bodies[i], item)
		if err != nil {
			t.Fatal(err)
		}
		if item.Seq != ev.Seq || item.Role != string(ev.Role) || item.Text != SearchableEventText(ev) {
			t.Fatalf("index metadata disagrees with its own canonical event: index=%+v event=%+v", item, ev)
		}
	}
	if doc.CIR.Events[0].Seq != 9 {
		t.Fatal("index creation reordered caller input")
	}
}

// A database text column cannot hold the NUL character, so the text search
// keeps of an event leaves it out; the rest of the text is kept as it was.
func TestSearchableEventTextLeavesOutTheNULCharacter(t *testing.T) {
	// Korean text is written as escapes: the source tree is English only.
	for _, event := range []CIREvent{
		{Kind: EventMessage, Blocks: []ContentBlock{{Type: "text", Text: "before\x00after"}, {Type: "text", Text: "\x00\ud55c\uad6d\uc5b4\x00"}}},
		{Kind: EventReasoning, RedactedSummary: "before\x00after\n\ud55c\uad6d\uc5b4"},
	} {
		if got := SearchableEventText(event); got != "beforeafter\n\ud55c\uad6d\uc5b4" {
			t.Fatalf("searchable text %q", got)
		}
	}
	if got := SearchableEventText(CIREvent{Kind: EventMessage, Blocks: []ContentBlock{{Type: "text", Text: "plain"}}}); got != "plain" {
		t.Fatalf("searchable text %q", got)
	}
}
