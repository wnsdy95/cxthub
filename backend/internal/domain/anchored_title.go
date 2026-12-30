package domain

import (
	"unicode"
	"unicode/utf8"
)

const (
	// AnchoredTitleByPerson is a name the coding tool recorded as given by a
	// person, and AnchoredTitleByTool any other title: one the tool made, or
	// the one its app shows, of which nothing says who gave it.
	AnchoredTitleByPerson = "person"
	AnchoredTitleByTool   = "tool"

	// anchoredTitleLimit bounds a title, in characters.
	anchoredTitleLimit = 200
)

// AnchoredSessionTitle is the title the session has in the tool that ran it.
type AnchoredSessionTitle struct {
	Text string `json:"text"`
	By   string `json:"by"`
	// AtOrdinal is the position, among the session's own records, of the
	// record the title was given after. It is absent for a title the session
	// had before its first own record.
	AtOrdinal *int `json:"at_ordinal,omitempty"`
}

func (t *AnchoredSessionTitle) validate(records int) error {
	if t == nil {
		return nil
	}
	if !anchoredText(t.Text, anchoredTitleLimit*utf8.UTFMax, true) || utf8.RuneCountInString(t.Text) > anchoredTitleLimit {
		return anchoredInvalid("a title is plain text of 1 to %d characters", anchoredTitleLimit)
	}
	for _, r := range t.Text {
		// The marks that end a line or turn the direction of writing would
		// change what stands around the title.
		if r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r) {
			return anchoredInvalid("a title is one line of plain text")
		}
	}
	if !anchoredOneOf(t.By, AnchoredTitleByPerson, AnchoredTitleByTool) {
		return anchoredInvalid("a title is given by a person or by the tool")
	}
	if t.AtOrdinal != nil && (*t.AtOrdinal < 0 || *t.AtOrdinal >= records) {
		return anchoredInvalid("a title is given after one of the session's records")
	}
	return nil
}

// shared is the title as another account reads it, anonymous readers too. It
// is made from what was said up to its record, so it is given only when that
// record is open. One without a record can be the name of the session this one
// was begun from, which nothing here says is open, so it is not given.
func (t *AnchoredSessionTitle) shared(open []AnchoredPublishedRange) *AnchoredSessionTitle {
	if t == nil || t.AtOrdinal == nil || !OrdinalOpen(open, *t.AtOrdinal) {
		return nil
	}
	return t.clone()
}

func (t *AnchoredSessionTitle) clone() *AnchoredSessionTitle {
	if t == nil {
		return nil
	}
	out := *t
	if t.AtOrdinal != nil {
		at := *t.AtOrdinal
		out.AtOrdinal = &at
	}
	return &out
}
