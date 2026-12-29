package domain

import (
	"errors"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestAnchoredSearchQueryIsComparedInLowerCaseWithoutSurroundingSpace(t *testing.T) {
	if query, err := NormalizeAnchoredSearchQuery("  Parser FIX "); err != nil || query != "parser fix" {
		t.Fatalf("normalized: %q %v", query, err)
	}
	for _, raw := range []string{"", " ", "p", " p ", strings.Repeat("x", 257)} {
		if _, err := NormalizeAnchoredSearchQuery(raw); !errors.Is(err, ErrValidation) {
			t.Errorf("%q was accepted: %v", raw, err)
		}
	}
	if _, err := NormalizeAnchoredSearchQuery(strings.Repeat("x", 256)); err != nil {
		t.Fatalf("the longest query: %v", err)
	}
}

func TestAnchoredSnippetShowsTheTextAroundTheMatch(t *testing.T) {
	if snippet, ok := AnchoredSnippet("Fixed the Parser\n  today.", "parser"); !ok || snippet != "Fixed the Parser today." {
		t.Fatalf("a short text: %q %v", snippet, ok)
	}
	long := strings.Repeat("before ", 40) + "the needle is here " + strings.Repeat("after ", 40)
	snippet, ok := AnchoredSnippet(long, "needle")
	if !ok || !strings.Contains(snippet, "needle") || !strings.HasPrefix(snippet, "…") || !strings.HasSuffix(snippet, "…") || len([]rune(snippet)) > anchoredSnippetRunes+2 {
		t.Fatalf("a long text: %q %v", snippet, ok)
	}
	if _, ok := AnchoredSnippet("nothing of the kind", "needle"); ok {
		t.Fatal("a text without the query gave a snippet")
	}
}

func TestEventPartPlacesAnEventInTheSessionAsItIsGiven(t *testing.T) {
	body := AnchoredSessionBody{
		Segments: []AnchoredSegment{
			{AnchoredRange: AnchoredRange{FirstEvent: 0, Events: 2}},
			{AnchoredRange: AnchoredRange{FirstEvent: 2, Events: 2}},
		},
		Uncommitted: &AnchoredUncommitted{AnchoredRange: AnchoredRange{FirstEvent: 4, Events: 1}},
	}
	for event, want := range map[int][3]int{0: {1, 0, 1}, 1: {1, 0, 1}, 2: {2, 0, 1}, 3: {2, 0, 1}, 4: {0, 1, 1}, 5: {0, 0, 0}, -1: {0, 0, 0}} {
		segment, rest, ok := body.EventPart(event)
		got := [3]int{segment, 0, 0}
		if rest {
			got[1] = 1
		}
		if ok {
			got[2] = 1
		}
		if got != want {
			t.Errorf("event %d: %v, want %v", event, got, want)
		}
	}
	// The view another account is given holds no event of a part that is
	// not open.
	body.Segments[1] = AnchoredSegment{Commits: []AnchoredCommit{}, Hidden: true}
	body.Uncommitted = nil
	for _, event := range []int{2, 3, 4} {
		if _, _, ok := body.EventPart(event); ok {
			t.Errorf("event %d of a part that is not open was placed", event)
		}
	}
	if segment, _, ok := body.EventPart(1); !ok || segment != 1 {
		t.Fatalf("an open event: %d %v", segment, ok)
	}
}

// The runs of open events hold what EventPart places in the session.
func TestOpenEventsAreThoseOfTheOpenParts(t *testing.T) {
	random := rand.New(rand.NewPCG(237, 1))
	for range 500 {
		var body AnchoredSessionBody
		events := 0
		for range random.IntN(12) {
			segment := AnchoredSegment{AnchoredRange: AnchoredRange{FirstEvent: events, Events: random.IntN(4)}}
			events += segment.Events
			if random.IntN(2) == 0 {
				segment = AnchoredSegment{Hidden: true}
			}
			body.Segments = append(body.Segments, segment)
		}
		if random.IntN(2) == 0 {
			body.Uncommitted = &AnchoredUncommitted{AnchoredRange: AnchoredRange{FirstEvent: events, Events: random.IntN(4)}}
		}
		runs := body.OpenEvents()
		for first := range events + 5 {
			held := false
			for end := first + 1; end < events+6; end++ {
				_, _, open := body.EventPart(end - 1)
				if held = held || open; runs.Hold(first, end) != held {
					t.Fatalf("an event from %d to %d is open: %v, want %v; %v of %+v", first, end, !held, held, runs, body)
				}
			}
		}
		for index := 1; index < len(runs); index++ {
			if runs[index][0] <= runs[index-1][1] {
				t.Fatalf("two runs follow one another: %v", runs)
			}
		}
	}
}
