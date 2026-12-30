package domain

import (
	"slices"
	"strings"
	"unicode"
)

// SessionTitleBy says who gave a session its title.
type SessionTitleBy string

const (
	// SessionTitleByPerson is a name the tool recorded as given by a person.
	SessionTitleByPerson SessionTitleBy = "person"
	// SessionTitleByTool is any other title: one the tool made, or the one
	// its app shows, of which nothing says who gave it.
	SessionTitleByTool SessionTitleBy = "tool"
)

// SessionTitleLimit bounds a session's title in a report, in characters.
const SessionTitleLimit = 200

// RecordedTitle is the title a tool's records give a session, as the tool
// wrote it.
type RecordedTitle struct {
	Text string
	By   SessionTitleBy
	// Item is the item the title was given after; empty before the first.
	Item string
}

// SessionTitle is the title a session has in the tool that ran it.
type SessionTitle struct {
	Text string         `json:"text"`
	By   SessionTitleBy `json:"by"`
	// AtOrdinal is the position, among the session's own records, of the
	// record the title was given after. The server shows the title to others
	// once that record is open to them. It is absent for a title the session
	// had before its first own record, which nobody else is shown.
	AtOrdinal *int `json:"at_ordinal,omitempty"`
}

// OneLineTitle is a title on one line, without the characters that would
// change how a page or a terminal shows the text around it: control
// characters, and the unseen ones that turn the direction of writing. The two
// that join letters or parts of a picture stay.
func OneLineTitle(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), r == unicode.ReplacementChar, unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d':
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	return strings.Join(strings.Fields(text), " ")
}

// masked is the title as it is sent: masked before it is cut, as the cut could
// leave half a secret. It is nil when nothing is left, as where mask leaves the
// whole title out.
func (t *SessionTitle) masked(mask func(string) string) *SessionTitle {
	if t == nil || mask == nil {
		return nil
	}
	text := []rune(OneLineTitle(mask(OneLineTitle(t.Text))))
	sent := *t
	sent.Text = strings.TrimSpace(string(text[:min(len(text), SessionTitleLimit)]))
	if sent.Text == "" {
		return nil
	}
	return &sent
}

// AddTitles gives every upload of the plan, which was built from report, the
// title its session has in its tool, masked by mask. Without mask the titles
// are left out.
func (p *AnchoredUploadPlan) AddTitles(report SegmentReport, mask func(string) string) {
	for index := range p.Uploads {
		p.Uploads[index].Body.Title = report.Sessions[index].Title.masked(mask)
	}
}

// WithoutTitle is the body without the session's title: what a server from
// before that field takes.
func (b AnchoredSessionBody) WithoutTitle() AnchoredSessionBody {
	b.Title = nil
	return b
}

// WithTitle is the report with the session's title masked by mask, and whether
// that changed it. The report it is called on stays as it was.
func (b AnchoredSessionBody) WithTitle(mask func(string) string) (AnchoredSessionBody, bool) {
	if b.Title == nil {
		return b, false
	}
	title := b.Title.masked(mask)
	changed := title == nil || title.Text != b.Title.Text
	b.Title = title
	return b, changed
}

// title is the session's title with its place among the session's own records.
// One that stands before the first of them can be the name of the session this
// one was begun from (/clear, --fork-session), which may say what that one was
// about: it has no place. A title given after a record that is another
// session's is placed at the next own one: until that one is open nothing says
// that the title may be read.
func (s *segmentSessionState) title() *SessionTitle {
	recorded := s.record.Title()
	text := OneLineTitle(recorded.Text)
	if text == "" {
		return nil
	}
	out := &SessionTitle{Text: text, By: recorded.By}
	if recorded.Item == "" || len(s.own) == 0 {
		return out
	}
	at := slices.IndexFunc(s.record.Items, func(item RecordedItem) bool { return item.ID == recorded.Item })
	if at >= 0 && at < s.own[0] {
		return out
	}
	ordinal := len(s.own) - 1
	if at >= 0 {
		next, _ := slices.BinarySearch(s.own, at)
		ordinal = min(next, ordinal)
	}
	out.AtOrdinal = &ordinal
	return out
}
