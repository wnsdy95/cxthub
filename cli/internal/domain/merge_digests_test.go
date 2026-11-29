package domain

import (
	"testing"
)

func TestRenderExtractiveFallbackSummaryPreservesWireFormat(t *testing.T) {
	want := "Conversation digest (extractive fallback; provider compaction summary unavailable):\n\n\n" +
		"Recent user intent:\n- Keep the existing hash contract.\n\n\n" +
		"Recent assistant outcomes:\n- Verified the canonical whitespace."
	got := RenderExtractiveFallbackSummary(
		[]string{"Keep the existing hash contract."},
		[]string{"Verified the canonical whitespace."},
	)
	if got != want {
		t.Fatalf("extractive fallback wire format changed:\n got %q\nwant %q", got, want)
	}
}

// The digest after a provider's compaction summary has its own header, in the
// same layout; a section of the summary above ends at it.
func TestRenderExtractiveConversationWritesTheDeltaHeader(t *testing.T) {
	want := "Conversation after the summary above:\n\n\n" +
		"Recent user intent:\n- Also handle inline tables.\n\n\n" +
		"Recent assistant outcomes:\n- Inline tables are parsed."
	got := RenderExtractiveConversation(ExtractiveConversationDeltaHeader, []string{"Also handle inline tables."}, []string{"Inline tables are parsed."})
	if got != want {
		t.Fatalf("delta wire format:\n got %q\nwant %q", got, want)
	}
	if ExtractiveFallbackHeader != extractiveFallbackHeader || RenderExtractiveConversation(ExtractiveFallbackHeader, []string{"a b"}, nil) != RenderExtractiveFallbackSummary([]string{"a b"}, nil) {
		t.Fatal("the fallback header and layout differ")
	}
	tasks := "7. Pending Tasks:\n   - Stale task.\n" + got
	if projected := withoutStructuredTaskNarrative(tasks); projected != got {
		t.Fatalf("a task section ran into the delta:\n%s", projected)
	}
}
