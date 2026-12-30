package sessionrecords

import (
	"encoding/json"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// What came of a sub-agent, or of other work that went on in the background,
// reaches a Claude Code session as the result of the call that began it, as the
// answer of a tool that asks for it, or as a notice among what the person says.
// It was said from when that work began on (said_reports.go).

// claudeReport is a record that holds such a report: the call that began the
// work and the name of the task, which for a sub-agent is the session's, where
// they are known. Unknown is set when the record counts as said elsewhere
// unless the session that reported is found.
type claudeReport struct {
	Item, Call, Task string
	Unknown          bool
}

// claudeNotice is what a report among what the person says names.
type claudeNotice struct{ Task, Call string }

// claudeAsk is a call that is to give a report. Task names the work a call asks
// for; one that asks for no named work is Unnamed.
type claudeAsk struct {
	Task    string
	Unnamed bool
}

// claudeSender is the sub-agent a message is from, read of its origin.
type claudeSender string

func (s *claudeSender) UnmarshalJSON(raw []byte) error {
	var origin struct {
		Task claudeLenientString `json:"senderTaskId"`
	}
	if json.Unmarshal(raw, &origin) == nil {
		*s = claudeSender(origin.Task)
	}
	return nil
}

// claudeNoticesIn reads the notices Claude Code put into a text. They name what
// they tell of before what it said.
func claudeNoticesIn(text string) []claudeNotice {
	var notices []claudeNotice
	for {
		_, rest, found := strings.Cut(text, "<task-notification>")
		if !found {
			return notices
		}
		var notice string
		notice, text, _ = strings.Cut(rest, "</task-notification>")
		tagged := func(tag string) string {
			_, rest, _ := strings.Cut(notice, "<"+tag+">")
			value, _, closed := strings.Cut(rest, "</"+tag+">")
			if !closed {
				return ""
			}
			return strings.Clone(strings.TrimSpace(value))
		}
		notices = append(notices, claudeNotice{Task: tagged("task-id"), Call: tagged("tool-use-id")})
	}
}

// askReport follows a tool call.
func (f *claudeFold) askReport(block claudeBlock, atMs int64) {
	if block.ID == "" {
		return
	}
	f.began[block.ID] = atMs
	switch block.Name {
	case "Agent", "Task", "Workflow":
		f.asks[block.ID] = claudeAsk{}
	case "TaskOutput", "AgentOutputTool", "BashOutput":
		f.asks[block.ID] = claudeAsk{Task: block.Input.Task, Unnamed: block.Input.Task == ""}
	}
}

// takeReport follows the result of a tool call.
func (f *claudeFold) takeReport(item *domain.RecordedItem, call string, result *claudeToolUseResult) {
	if _, known := f.out.tasks[result.Task]; result.Task != "" && !known {
		if f.out.tasks == nil {
			f.out.tasks = map[string]string{}
		}
		f.out.tasks[result.Task] = call
	}
	ask, asked := f.asks[call]
	delete(f.asks, call)
	switch {
	case ask.Unnamed:
		item.SetSaidElsewhere()
	case ask.Task != "":
		f.report(item, claudeNotice{Task: ask.Task})
	case asked || result.Agent != "":
		// The sub-agent can have begun before this call, which then had it go
		// on, so its own session says since when.
		f.out.reports = append(f.out.reports, claudeReport{Item: item.ID, Call: call, Task: result.Agent, Unknown: result.Agent != ""})
	}
}

// report gives the record the time the work of a report was begun at.
func (f *claudeFold) report(item *domain.RecordedItem, of claudeNotice) {
	if of == (claudeNotice{}) {
		// It says nothing of what it tells of.
		return
	}
	at := f.began[of.Call]
	if at == 0 && f.out.tasks[of.Task] != "" {
		of.Call = f.out.tasks[of.Task]
		at = f.began[of.Call]
	}
	item.SetSaid(at)
	f.out.reports = append(f.out.reports, claudeReport{Item: item.ID, Call: of.Call, Task: of.Task, Unknown: at == 0})
}
