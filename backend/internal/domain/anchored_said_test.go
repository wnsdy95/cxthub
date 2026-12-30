package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAReportTakesMarksThatGoForward(t *testing.T) {
	at := time.Date(2027, 1, 8, 9, 0, 0, 0, time.UTC)
	mark := func(ordinal, event int, after time.Duration) AnchoredSaidMark {
		return AnchoredSaidMark{FirstOrdinal: ordinal, FirstEvent: event, From: at.Add(after)}
	}
	body := anchoredTestBodyWithContent()
	last, events := body.Records-1, body.Content.Events
	for name, c := range map[string]struct {
		marks []AnchoredSaidMark
		valid bool
	}{
		"none":                       {nil, true},
		"of the whole session":       {[]AnchoredSaidMark{mark(0, 0, 0)}, true},
		"that go forward":            {[]AnchoredSaidMark{mark(0, 0, 0), mark(last, events, time.Second)}, true},
		"of one record twice":        {[]AnchoredSaidMark{mark(last, 0, 0), mark(last, 0, time.Second)}, false},
		"that go back in place":      {[]AnchoredSaidMark{mark(last, 0, 0), mark(0, 0, time.Second)}, false},
		"that go back in the events": {[]AnchoredSaidMark{mark(0, 1, 0), mark(last, 0, time.Second)}, false},
		"of one time twice":          {[]AnchoredSaidMark{mark(0, 0, 0), mark(last, 0, 0)}, false},
		"that go back in time":       {[]AnchoredSaidMark{mark(0, 0, 0), mark(last, 0, -time.Second)}, false},
		"before the first record":    {[]AnchoredSaidMark{mark(-1, 0, 0)}, false},
		"after the last record":      {[]AnchoredSaidMark{mark(last+1, 0, 0)}, false},
		"before the first event":     {[]AnchoredSaidMark{mark(0, -1, 0)}, false},
		"after the last event":       {[]AnchoredSaidMark{mark(0, events+1, 0)}, false},
		"without a time":             {[]AnchoredSaidMark{{}}, false},
		"of more than the limit":     {make([]AnchoredSaidMark, anchoredSaidLimit+1), false},
	} {
		body := anchoredTestBodyWithContent()
		body.Said = c.marks
		if err := body.Validate(); (err == nil) != c.valid || err != nil && !errors.Is(err, ErrValidation) {
			t.Errorf("marks %s: %v", name, err)
		}
	}
	body = anchoredTestBody()
	body.Said = []AnchoredSaidMark{mark(0, 1, 0)}
	if err := body.Validate(); !errors.Is(err, ErrValidation) {
		t.Errorf("a mark names an event of a report without a conversation: %v", err)
	}
}

// The marks say when a session was worked, before and after what is open, so
// they are for its uploader alone. A report without them keeps its form.
func TestTheMarksAreTheUploadersAlone(t *testing.T) {
	body := anchoredTestBody()
	before, err := body.Hash()
	if err != nil {
		t.Fatal(err)
	}
	if encoded, err := json.Marshal(body.Canonical()); err != nil || strings.Contains(string(encoded), "said") {
		t.Fatalf("%s %v", encoded, err)
	}
	body.Said = []AnchoredSaidMark{{From: time.Date(2027, 1, 8, 18, 0, 0, 0, time.FixedZone("", 9*60*60))}}
	if after, err := body.Hash(); err != nil || after == before {
		t.Fatalf("marks do not change the report: %v", err)
	}
	if from := body.Canonical().Said[0].From; from.Location() != time.UTC || from.Hour() != 9 {
		t.Fatalf("stored with the time %s", from)
	}
	session := AnchoredSession{Provider: ProviderClaude, SessionID: "session-1", Uploader: "member-a", Body: body}
	open := []AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: body.Records - 1, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit}}}
	view, ok := session.OpenView(open)
	if !ok || view.Body.Said != nil {
		t.Fatalf("another account is given %+v", view.Body.Said)
	}
}
