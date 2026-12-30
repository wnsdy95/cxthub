package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func anchoredTitle(text, by string, at ...int) *AnchoredSessionTitle {
	title := &AnchoredSessionTitle{Text: text, By: by}
	if len(at) > 0 {
		title.AtOrdinal = &at[0]
	}
	return title
}

func TestAReportTakesATitleOfOnePlainLine(t *testing.T) {
	const person = AnchoredTitleByPerson
	records := anchoredTestBody().Records
	for name, c := range map[string]struct {
		title *AnchoredSessionTitle
		valid bool
	}{
		"none":                       {nil, true},
		"before the first record":    {anchoredTitle("Main work session", person), true},
		"after the last record":      {anchoredTitle("Main work session", AnchoredTitleByTool, records-1), true},
		"of the most letters":        {anchoredTitle(strings.Repeat("\uac00", anchoredTitleLimit), person), true},
		"with a joined picture":      {anchoredTitle("Work \U0001f469\u200d\U0001f4bb", person), true},
		"of one letter more":         {anchoredTitle(strings.Repeat("\uac00", anchoredTitleLimit+1), person), false},
		"empty":                      {anchoredTitle("", person), false},
		"with a space at its end":    {anchoredTitle("Main ", person), false},
		"of two lines":               {anchoredTitle("Main\nwork", person), false},
		"of two lines by a mark":     {anchoredTitle("Main\u2028work", person), false},
		"that turns the writing":     {anchoredTitle("Main \u202ework", person), false},
		"by nobody known":            {anchoredTitle("Main work session", "another"), false},
		"before any record":          {anchoredTitle("Main work session", person, -1), false},
		"after more records than it": {anchoredTitle("Main work session", person, records), false},
	} {
		body := anchoredTestBody()
		body.Title = c.title
		if err := body.Validate(); (err == nil) != c.valid || err != nil && !errors.Is(err, ErrValidation) {
			t.Errorf("a title %s: %v", name, err)
		}
	}
}

// The uploader always reads the title. Another account reads it once the
// record it was given after is open, and never one without such a record: it can
// be the name of the session this one was begun from.
func TestOthersReadATitleOnceItsRecordIsOpen(t *testing.T) {
	open := []AnchoredPublishedRange{{FirstOrdinal: 0, LastOrdinal: 1, By: AnchoredPublicationReason{Kind: AnchoredPublishedByCommit}}}
	for name, c := range map[string]struct {
		title *AnchoredSessionTitle
		shown bool
	}{
		"it had before the first record":        {anchoredTitle("Main work session", AnchoredTitleByPerson), false},
		"given after an open record":            {anchoredTitle("Main work session", AnchoredTitleByPerson, 1), true},
		"given after a record that is not open": {anchoredTitle("Main work session", AnchoredTitleByPerson, 2), false},
	} {
		body := anchoredTestBody()
		body.Title = c.title
		session := AnchoredSession{Provider: ProviderClaude, SessionID: "session-1", Uploader: "member-a", Body: body}
		view, ok := session.OpenView(open)
		summary, listed := session.OpenSummary(open)
		if !ok || !listed || (view.Body.Title != nil) != c.shown || (summary.Title != nil) != c.shown {
			t.Errorf("%s: read %+v, listed %+v", name, view.Body.Title, summary.Title)
		}
		if own := session.OwnSummary(open, nil); own.Title == nil || own.Title.Text != "Main work session" || own.Title.By != AnchoredTitleByPerson {
			t.Errorf("%s: its uploader is given %+v", name, own.Title)
		}
		if c.shown {
			view.Body.Title.Text = "changed"
			if summary.Title.Text == "changed" || body.Title.Text == "changed" {
				t.Errorf("%s: the view shares the report's title", name)
			}
		}
	}
}

// A report from a cxt that knows no titles is stored as it always was.
func TestAReportWithoutATitleKeepsItsForm(t *testing.T) {
	body := anchoredTestBody()
	before, err := body.Hash()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(body.Canonical())
	if err != nil || strings.Contains(string(encoded), "title") {
		t.Fatalf("%s %v", encoded, err)
	}
	body.Title = anchoredTitle("Main work session", AnchoredTitleByTool, 0)
	if after, err := body.Hash(); err != nil || after == before {
		t.Fatalf("a title does not change the report: %v", err)
	}
}
