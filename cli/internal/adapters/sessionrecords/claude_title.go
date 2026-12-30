package sessionrecords

import (
	"encoding/json"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Claude Code writes the title of a session into its session file, as a line
// that is no record:
//
//	{"type":"custom-title","customTitle":"...","sessionId":"..."}  a person named it
//	{"type":"ai-title","aiTitle":"...","sessionId":"..."}          the tool made it
//
// It writes the line again when the session is opened again, and as the first
// line of a session begun from another one (/clear, --fork-session). The last
// one counts, but a name's line that only repeats the last name says nothing
// new: the title may have been changed in the app since. No line of a cloud
// session gives the title its app shows. That one is read where the session
// asked for its own, or renamed itself, through the tools below, whose answers
// name the session with its title.
//
// The lines are the tool's own and may change: what cannot be read is no title
// and no error.
const (
	claudeCustomTitle = "custom-title"
	claudeMadeTitle   = "ai-title"

	claudeGetSessionTool = "mcp__claude-code-remote__get_session"
	claudeSetTitleTool   = "mcp__claude-code-remote__set_session_title"
)

// titleBytesLimit bounds what is taken for a title of either tool.
const titleBytesLimit = 4 << 10

func claudeTitleType(kind string) bool { return kind == claudeCustomTitle || kind == claudeMadeTitle }

func claudeTitleTool(name string) bool {
	return name == claudeGetSessionTool || name == claudeSetTitleTool
}

// claudeTitle is a title with the record it was given after; the record is
// empty for a title before the first one.
type claudeTitle struct {
	Text   string
	Person bool
	After  string
}

// claudeTitles is what a session file says of the session's title. Named is
// the newest of the names a person gave and the titles the app showed, and Made
// the newest title the tool made. The name counts where there is one. Shown is
// the newest title the app showed, and Line the name in the last line that gave
// one.
type claudeTitles struct {
	Named, Made, Shown, Line claudeTitle
}

// give takes a title up, and reports whether it is a new one. The same title
// once more keeps the place it was given at first.
func (t *claudeTitle) give(next claudeTitle) bool {
	next.Text = domain.OneLineTitle(next.Text)
	if next.Text == "" || len(next.Text) > titleBytesLimit || next.Text == t.Text {
		return false
	}
	*t = next
	return true
}

func (t claudeTitles) recorded() domain.RecordedTitle {
	title := t.Named
	if title.Text == "" {
		title = t.Made
	}
	if title.Text == "" {
		return domain.RecordedTitle{}
	}
	by := domain.SessionTitleByTool
	if title.Person {
		by = domain.SessionTitleByPerson
	}
	return domain.RecordedTitle{Text: title.Text, By: by, Item: title.After}
}

// claudeTitleLine is a line that gives a title.
type claudeTitleLine struct {
	kind, text, session string
}

func readClaudeTitleLine(line []byte, entry claudeEntry) claudeTitleLine {
	var named struct {
		Custom claudeLenientString `json:"customTitle"`
		Made   claudeLenientString `json:"aiTitle"`
	}
	if json.Unmarshal(line, &named) != nil {
		return claudeTitleLine{}
	}
	text := named.Custom
	if entry.Type == claudeMadeTitle {
		text = named.Made
	}
	return claudeTitleLine{kind: entry.Type, text: string(text), session: entry.SessionID}
}

// takeTitleLine takes up the title a line gives the session of this file. A
// line that names another session is not read.
func (f *claudeFold) takeTitleLine(line claudeTitleLine) {
	if line.session == "" || line.session != f.id {
		return
	}
	title := claudeTitle{Text: line.text, Person: line.kind == claudeCustomTitle}
	if last := len(f.out.items) - 1; last >= 0 {
		title.After = f.out.items[last].ID
	}
	if !title.Person {
		f.out.titles.Made.give(title)
		return
	}
	if f.out.titles.Line.give(title) {
		f.out.titles.Named.give(title)
	}
}

// askTitle remembers a call whose answer may name this session with its title.
// Titles of other sessions stand in the answers of the same tools, so where the
// cloud session is not known, only a call that names none asks for its own.
func (f *claudeFold) askTitle(block claudeBlock, entry *claudeEntry) {
	if !claudeTitleTool(block.Name) || block.ID == "" || entry.Copied != "" || entry.SessionID != f.id {
		return
	}
	if f.out.remote == "" && (block.Name != claudeGetSessionTool || block.Input.OfSession) {
		return
	}
	f.asked[block.ID] = true
}

// takeTitleAnswer reads the title the answer to such a call gives this
// session.
func (f *claudeFold) takeTitleAnswer(block claudeBlock, record string) {
	if !f.asked[block.ToolUseID] {
		return
	}
	delete(f.asked, block.ToolUseID)
	id, title := claudeAnsweredTitle(block.Content)
	if id == "" || f.out.remote != "" && id != claudeRemoteKey(f.out.remote) {
		return
	}
	f.out.titles.Shown.give(claudeTitle{Text: title, After: record})
	f.out.titles.Named.give(claudeTitle{Text: title, After: record})
}

// claudeAnsweredTitle reads which session an answer is of, and its title. The
// whole answer has to be the service's JSON: one wrapped in other text, as the
// answer for another session is, gives nothing.
func claudeAnsweredTitle(content json.RawMessage) (id, title string) {
	var text string
	if json.Unmarshal(content, &text) != nil {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(content, &blocks) != nil || len(blocks) != 1 || blocks[0].Type != "text" {
			return "", ""
		}
		text = blocks[0].Text
	}
	if !claudeMayNameSession(text) {
		return "", ""
	}
	var answer struct {
		Session struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"ccr"`
	}
	if json.Unmarshal([]byte(text), &answer) != nil {
		return "", ""
	}
	return claudeRemoteKey(answer.Session.ID), answer.Session.Title
}

// claudeMayNameSession reports whether what a tool returned can be an answer
// claudeAnsweredTitle reads.
func claudeMayNameSession(text string) bool {
	return strings.HasPrefix(strings.TrimLeft(text, " \t\r\n"), "{") && strings.Contains(text, `"ccr"`)
}

// claudeRemoteKey is a cloud session's identifier without its kind: the
// environment writes cse_<key> where the service's answers write
// session_<key>.
func claudeRemoteKey(id string) string {
	for _, kind := range []string{"session_", "cse_"} {
		if key, ok := strings.CutPrefix(id, kind); ok {
			return key
		}
	}
	return ""
}

// mergeClaudeTitles is the title of a session read from several files. owned
// is what each file holds of its own. A later file begins with a copy of
// earlier records, so a title it gives before its first own record was given no
// earlier than that record: the session went on there.
func mergeClaudeTitles(files []claudeFile, owned [][]domain.RecordedItem) claudeTitles {
	if len(files) == 1 {
		return files[0].titles
	}
	var out claudeTitles
	last := ""
	for index, file := range files {
		place := func(title claudeTitle) claudeTitle {
			own := owned[index]
			for _, item := range own {
				if item.ID == title.After {
					return title
				}
			}
			if index > 0 {
				title.After = last
				if len(own) > 0 {
					title.After = own[0].ID
				}
			}
			return title
		}
		named := file.titles.Named
		if named.Person && named.Text == out.Line.Text {
			// The name of an earlier file, written again.
			named = file.titles.Shown
		}
		out.Line.give(file.titles.Line)
		out.Named.give(place(named))
		out.Made.give(place(file.titles.Made))
		if own := owned[index]; len(own) > 0 {
			last = own[len(own)-1].ID
		}
	}
	return out
}
