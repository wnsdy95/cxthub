package domain

import (
	"strings"
	"testing"
)

func TestTheTitleOfASessionHasAPlaceAmongItsOwnRecords(t *testing.T) {
	items := make([]RecordedItem, 0, 6)
	for _, id := range []string{"r0", "r1", "r2", "r3", "r4", "r5"} {
		items = append(items, RecordedItem{ID: id})
	}
	at := func(ordinal int) *int { return &ordinal }
	for name, c := range map[string]struct {
		item string
		own  []int
		want *int
	}{
		"before the first record":              {"", []int{0, 1, 2}, nil},
		"after the first":                      {"r0", []int{0, 1, 2}, at(0)},
		"after the last":                       {"r2", []int{0, 1, 2}, at(2)},
		"after a copied one before its own":    {"r1", []int{2, 3}, nil},
		"after one that is not its own":        {"r3", []int{2, 5}, at(1)},
		"after its last one, then not its own": {"r5", []int{2, 3}, at(1)},
		"after one that was not read":          {"gone", []int{0, 1, 2}, at(2)},
		"without a record of its own":          {"r1", nil, nil},
	} {
		state := segmentSessionState{record: RecordedSession{Items: items}, own: c.own}
		state.record.SetTitle(RecordedTitle{Text: "Orders\npage", By: SessionTitleByTool, Item: c.item})
		got := state.title()
		if got == nil || got.Text != "Orders page" || got.By != SessionTitleByTool || (got.AtOrdinal == nil) != (c.want == nil) || c.want != nil && *got.AtOrdinal != *c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := (&segmentSessionState{record: RecordedSession{Items: items}, own: []int{0}}).title(); got != nil {
		t.Errorf("a session without a title: %+v", got)
	}
}

// The title is masked as a whole, and then cut: a cut first would leave half of
// what the mask looks for.
func TestATitleIsMaskedBeforeItIsCut(t *testing.T) {
	mask := func(text string) string { return strings.ReplaceAll(text, "synthetic-secret", "***") }
	long := strings.Repeat("\uac00", SessionTitleLimit-5) + " synthetic-secret"
	body := AnchoredSessionBody{Title: &SessionTitle{Text: long, By: SessionTitleByPerson}}
	masked, changed := body.WithTitle(mask)
	if want := strings.Repeat("\uac00", SessionTitleLimit-5) + " ***"; !changed || masked.Title == nil || masked.Title.Text != want || body.Title.Text != long {
		t.Fatalf("masked: %+v", masked.Title)
	}
	if _, changed := masked.WithTitle(mask); changed {
		t.Fatal("a masked title changed again")
	}
	for name, mask := range map[string]func(string) string{"no mask": nil, "a mask that leaves it out": func(string) string { return "" }} {
		if left, changed := body.WithTitle(mask); left.Title != nil || !changed {
			t.Errorf("%s: %+v", name, left.Title)
		}
	}
}
