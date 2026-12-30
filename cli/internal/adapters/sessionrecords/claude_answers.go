package sessionrecords

import (
	"encoding/json"
	"sort"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/codec"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The answers a cloud session's title is read from (claude_title.go) hold much
// more than the title: the session's to-do list, the names of its pages and
// repositories, what it cost, or the same of another session. The title is
// read from the session file and goes up with the report, so the answer itself
// is left out of the conversation: it is not uploaded and not in the copy
// under .cxt/sessions.

// claudeAnswerLeftOut stands in the conversation where such an answer was.
const claudeAnswerLeftOut = "[answer about a cloud session, not uploaded]"

// claudeAsked holds the calls of the title tools in a conversation: true while
// a call has no answer.
type claudeAsked map[string]bool

// claudeAskedFrom are the calls that had no answer where a part was sealed.
func claudeAskedFrom(calls []string) claudeAsked {
	asked := claudeAsked{}
	for _, call := range calls {
		asked[call] = true
	}
	return asked
}

// open names the calls without an answer.
func (a claudeAsked) open() []string {
	var calls []string
	for call, open := range a {
		if open {
			calls = append(calls, call)
		}
	}
	sort.Strings(calls)
	return calls
}

// leaveAnswersOut puts claudeAnswerLeftOut in the place of every answer of a
// title tool. One whose call is not among the events, as where the session was
// forked in between, is known by its form.
func (a claudeAsked) leaveAnswersOut(events []domain.Event) {
	for index := range events {
		event := &events[index]
		switch event.Kind {
		case domain.EventToolCall:
			if event.CallID != "" && claudeTitleTool(event.ProviderToolName) {
				a[event.CallID] = true
			}
		case domain.EventToolResult:
			_, ours := a[event.CallID]
			if ours {
				a[event.CallID] = false
			}
			if ours || claudeNamesSession(event.Output) {
				event.Output = claudeAnswerLeftOut
			}
		}
	}
}

// claudeNamesSession reports whether what a tool returned is an answer about a
// cloud session.
func claudeNamesSession(output any) bool {
	switch output.(type) {
	case string, []any:
	default:
		return false
	}
	if text, ok := output.(string); ok && !claudeMayNameSession(text) {
		return false
	}
	content, err := json.Marshal(output)
	if err != nil {
		return false
	}
	id, _ := claudeAnsweredTitle(content)
	return id != ""
}

// claudeAnswerOf reports whether a result found in a line is the answer to a
// call of a title tool; calls names the tool of each call before it.
func claudeAnswerOf(event claudeLookedEvent, calls map[string]string) bool {
	tool := calls[event.call]
	return event.kind == domain.EventToolResult && (tool == codec.CanonicalToolName(claudeGetSessionTool) || tool == codec.CanonicalToolName(claudeSetTitleTool))
}
