package domain

import (
	"reflect"
	"testing"
)

// convertedItem is a record as "codex migrate-rollouts" names it in a thread
// whose file had no turns: by a line and a count, with nothing of the thread.
func convertedItem(id, turn string, sec int64) RecordedItem {
	return segmentMessage(turn+"/"+id, turn, sec, "/work/app")
}

// Two threads converted by Codex hold the same identifiers for different
// messages: neither is a copy of the other. A real copy has the time of its
// record too, and is counted once.
func TestConvertedCodexThreadsAreNoCopiesOfOneAnother(t *testing.T) {
	first := []RecordedItem{convertedItem("item-1", "rollout-2", 10), convertedItem("item-2", "rollout-4", 20)}
	second := []RecordedItem{convertedItem("item-1", "rollout-2", 110), convertedItem("item-2", "rollout-4", 120), segmentMessage("turn-b/m1", "turn-b", 130, "/work/app")}
	copied := append(append([]RecordedItem{}, first...), segmentMessage("turn-c/m1", "turn-c", 230, "/work/app"))
	report, records := BuildSegmentReportWithRecords(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}},
		Sessions: []RecordedSession{
			{Provider: ProviderCodex, ID: "first", Items: first},
			{Provider: ProviderCodex, ID: "second", Items: second},
			{Provider: ProviderCodex, ID: "copy", Items: copied},
		},
	})
	for id, want := range map[string][2]int{"first": {2, 0}, "second": {3, 0}, "copy": {1, 2}} {
		if got := segmentSession(t, report, id); got.Records != want[0] || got.CopiedRecords != want[1] {
			t.Errorf("%s: %d records, %d copied; want %v", id, got.Records, got.CopiedRecords, want)
		}
	}
	if got := segmentSession(t, report, "copy").CopiedFrom; !reflect.DeepEqual(got, []string{"first"}) {
		t.Errorf("copied from %v", got)
	}
	// The identifiers stay as Codex wrote them, so that reports sent before
	// are still found in the records.
	for _, held := range records {
		if held.ID == "second" && !reflect.DeepEqual(held.Ranges, [][]string{{"rollout-2/item-1"}, {"rollout-4/item-2"}, {"turn-b/m1"}}) {
			t.Errorf("ranges of second: %v", held.Ranges)
		}
	}
}

// Only Codex's names by line are not enough: every other identifier names
// one record, whatever its time.
func TestOnlyLineNamedCodexTurnsAreToldApartByTime(t *testing.T) {
	for _, test := range []struct {
		provider ProviderKind
		turn     string
		same     bool
	}{
		{ProviderCodex, "rollout-12", false},
		{ProviderCodex, "rollout-", true},
		{ProviderCodex, "rollout-a", true},
		{ProviderCodex, "01a2a56b-b200-7813-97a6-a412d45349d7", true},
		{ProviderClaude, "rollout-12", true},
	} {
		a, b := convertedItem("item-1", test.turn, 10), convertedItem("item-1", test.turn, 20)
		if same := a.copyKey(test.provider) == b.copyKey(test.provider); same != test.same {
			t.Errorf("%s %s: same %v", test.provider, test.turn, same)
		}
	}
}
