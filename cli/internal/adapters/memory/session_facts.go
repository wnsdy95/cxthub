package memory

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// This file reads from a session's own tool calls what its person decided and
// what its list of tasks still holds, for the summary at a commit.

const (
	mostDecisions = 5
	mostOpenTasks = 20
	factMaxUnits  = 300
	answerUnits   = 200
)

// calledTool reports whether an event calls the named tool.
func calledTool(event domain.Event, name string) bool {
	return event.ProviderToolName == name || event.ToolName == "unknown:"+name
}

// personDecisions lists what the session's person chose when the agent asked
// with Claude Code's question form, the last five as "question -> answer".
// The answers stand only in the text of the form's result, each after its
// question. A question of cxt about a suspected secret is never taken. masked
// hides the writer's folders; it runs before a text is cut, as a folder cut
// short is not known again.
func personDecisions(events []domain.Event, masked func(string) string) []string {
	asked := map[string][]askedQuestion{}
	var out []string
	for _, event := range events {
		switch event.Kind {
		case domain.EventToolCall:
			if calledTool(event, "AskUserQuestion") {
				asked[event.CallID] = askedQuestions(event.Input)
			}
		case domain.EventToolResult:
			questions := asked[event.CallID]
			if len(questions) == 0 || event.IsError {
				continue
			}
			text := toolText(event.Output)
			for index, question := range questions {
				if answer := answerTo(text, questions, index); answer != "" && !domain.NamesSuspectedCode(question.shown+answer) {
					answer = " -> " + domain.ClipText(masked(oneLine(answer)), answerUnits)
					out = append(out, domain.ClipText(masked(oneLine(question.text)), factMaxUnits-domain.TextUnits(answer))+answer)
				}
			}
		}
	}
	return out[max(0, len(out)-mostDecisions):]
}

// askedQuestion is a question of the form; shown is all the person saw of it
// that can name a suspected secret: the question and the answers it offers.
type askedQuestion struct{ text, shown string }

func askedQuestions(input map[string]interface{}) []askedQuestion {
	var out []askedQuestion
	for _, fields := range objects(input["questions"]) {
		question := askedQuestion{text: textField(fields, "question")}
		question.shown = question.text + "\n"
		for _, option := range objects(fields["options"]) {
			question.shown += textField(option, "label") + "\n"
		}
		if question.text != "" {
			out = append(out, question)
		}
	}
	return out
}

// answerTo finds the answer to a question in the form's result, which reads
// `"question"="answer", "question"="answer". What to do now.` It ends where
// the next question begins, or at the last quotation mark.
func answerTo(text string, questions []askedQuestion, index int) string {
	_, rest, found := strings.Cut(text, `"`+questions[index].text+`"="`)
	if !found {
		return ""
	}
	end := strings.LastIndex(rest, `"`)
	for other, question := range questions {
		if at := strings.Index(rest, `", "`+question.text+`"="`); other != index && at >= 0 {
			end = min(end, at)
		}
	}
	return strings.TrimSpace(rest[:max(end, 0)])
}

// sessionTask is an entry of the list a tool keeps of what is to be done.
type sessionTask struct{ id, text, status string }

var createdTask = regexp.MustCompile(`^Task #(\S+) created`)

// openTasks replays the session's task list over events, which run from the
// session's start to the commit, and lists what was not finished there: what
// was in progress first. The list is the last one the tool wrote whole
// (TodoWrite, update_plan), or the one built task by task (TaskCreate,
// TaskUpdate), whichever was used last. A call counts once its result says
// that it did not fail. masked is as for personDecisions.
func openTasks(events []domain.Event, masked func(string) string) []string {
	calls := map[string]domain.Event{}
	var built, tasks []sessionTask
	for _, event := range events {
		if event.Kind == domain.EventToolCall {
			if event.ToolName == "update_plan" || calledTool(event, "TaskCreate") || calledTool(event, "TaskUpdate") {
				calls[event.CallID] = event
			}
			continue
		}
		call, ok := calls[event.CallID]
		if event.Kind != domain.EventToolResult || !ok || event.IsError {
			continue
		}
		switch {
		case call.ToolName == "update_plan":
			tasks = writtenTasks(call.Input)
		case calledTool(call, "TaskCreate"):
			if created := createdTask.FindStringSubmatch(strings.TrimSpace(toolText(event.Output))); created != nil {
				built = append(tasksBefore(built, created[1]), sessionTask{id: created[1], text: textField(call.Input, "subject")})
			}
			tasks = built
		default:
			built = updatedTasks(built, call.Input)
			tasks = built
		}
	}
	var out []string
	for _, underway := range []bool{true, false} {
		for _, task := range tasks {
			if text := oneLine(task.text); text != "" && task.status != "completed" && (task.status == "in_progress") == underway {
				out = append(out, domain.ClipText(masked(text), factMaxUnits))
			}
		}
	}
	return out[:min(len(out), mostOpenTasks)]
}

// writtenTasks reads a list written whole: Claude Code's todos, or the steps
// of a Codex plan.
func writtenTasks(input map[string]interface{}) []sessionTask {
	var out []sessionTask
	for _, fields := range append(objects(input["todos"]), objects(input["plan"])...) {
		out = append(out, sessionTask{text: textField(fields, "content") + textField(fields, "step"), status: textField(fields, "status")})
	}
	return out
}

// tasksBefore are the tasks the list still held when it gave out the number
// id. The tool counts up, so a number at or under one given before says that
// the list was begun anew, or was put back to an earlier state.
func tasksBefore(tasks []sessionTask, id string) []sessionTask {
	number, err := strconv.Atoi(id)
	return slices.DeleteFunc(slices.Clone(tasks), func(task sessionTask) bool {
		held, heldErr := strconv.Atoi(task.id)
		return task.id == id || err == nil && heldErr == nil && held > number
	})
}

func updatedTasks(tasks []sessionTask, input map[string]interface{}) []sessionTask {
	at := slices.IndexFunc(tasks, func(task sessionTask) bool { return task.id == textField(input, "taskId") })
	if at < 0 {
		return tasks
	}
	if subject := textField(input, "subject"); subject != "" {
		tasks[at].text = subject
	}
	if status := textField(input, "status"); status == "deleted" {
		return slices.Delete(tasks, at, at+1)
	} else if status != "" {
		tasks[at].status = status
	}
	return tasks
}

// objects are the objects of a list in a tool's input or result.
func objects(list interface{}) []map[string]interface{} {
	items, _ := list.([]interface{})
	var out []map[string]interface{}
	for _, item := range items {
		if fields, ok := item.(map[string]interface{}); ok {
			out = append(out, fields)
		}
	}
	return out
}

func textField(fields map[string]interface{}, name string) string {
	text, _ := fields[name].(string)
	return text
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// toolText is the text of a tool result: the string, or the text of its
// blocks.
func toolText(output interface{}) string {
	if text, ok := output.(string); ok {
		return text
	}
	var parts []string
	for _, block := range objects(output) {
		if text := textField(block, "text"); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}
