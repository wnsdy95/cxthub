package memory_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/memory"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

type fields = map[string]interface{}

func said(role, text string) domain.Event {
	return domain.Event{Kind: domain.EventMessage, Role: role, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}}
}

// used is a call of a tool and its result.
func used(tool string, input fields, output interface{}) []domain.Event {
	id := fmt.Sprintf("%s-%v", tool, input)
	return []domain.Event{{Kind: domain.EventToolCall, CallID: id, ToolName: tool, Input: input}, {Kind: domain.EventToolResult, CallID: id, Output: output}}
}

// joined makes one list of single events and lists of them.
func joined(parts ...interface{}) (out []domain.Event) {
	for _, part := range parts {
		switch part := part.(type) {
		case domain.Event:
			out = append(out, part)
		case []domain.Event:
			out = append(out, part...)
		}
	}
	return out
}

func summarized(t *testing.T, events []domain.Event, spans ...domain.EventSpan) []domain.MemoryDigest {
	t.Helper()
	if len(spans) == 0 {
		spans = []domain.EventSpan{{End: len(events)}}
	}
	conversation := domain.CIRDocument{Envelope: domain.Envelope{SourceProvider: domain.ProviderClaude}, Events: events}
	digests, err := memory.NewSessionSummarizer(nil, memory.NewRuleDistiller(), keepNative).Summarize(context.Background(), "", domain.ProviderClaude, "s", conversation, spans)
	if err != nil || len(digests) != len(spans) {
		t.Fatalf("digests: %+v %v", digests, err)
	}
	return digests
}

// outcomes are the assistant's texts a summary holds.
func outcomes(summary string) (out []string) {
	_, list, _ := strings.Cut(summary, "Recent assistant outcomes:\n")
	for _, line := range strings.Split(strings.TrimSpace(list), "\n") {
		out = append(out, strings.TrimPrefix(line, "- "))
	}
	return out
}

// Of what the assistant said, a commit's summary holds the answers that close
// a turn: not the notes before a tool call, and not the answer to a notice
// after which nothing was done.
func TestCommitSummaryHoldsTheAnswersThatCloseATurn(t *testing.T) {
	read := used("shell", fields{"command": "cat parser.go"}, "package app")
	notice := said("user", "<task-notification> <task-id>b1</task-id> <status>completed</status> </task-notification>")
	for name, c := range map[string]struct {
		events []domain.Event
		want   []string
	}{
		"notes before a tool call": {joined(said("user", "Add the parser."), said("assistant", "I will read it first."), read, said("assistant", "The parser is in.")),
			[]string{"The parser is in."}},
		"a notice nothing was done about": {joined(said("user", "Add the parser."), said("assistant", "The parser is in."), notice, said("assistant", "Still waiting."), said("user", "Thanks. Commit it."), said("assistant", "Committed.")),
			[]string{"The parser is in.", "Committed."}},
		"a notice a file was written for": {joined(said("user", "Add the parser."), said("assistant", "Started a check."), notice, used("apply_patch", fields{"path": "parser.go"}, "ok"), said("assistant", "The check failed; fixed."), said("user", "Good."), said("assistant", "Done.")),
			[]string{"Started a check.", "The check failed; fixed.", "Done."}},
		"a notice a commit was made for": {joined(said("user", "Add the parser."), said("assistant", "Started a check."), notice, used("shell", fields{"command": "git add -A && git commit -qm parser"}, ""), said("assistant", "Committed the parser."), said("user", "Good."), said("assistant", "Done.")),
			[]string{"Started a check.", "Committed the parser.", "Done."}},
		"the turn the commit was made in, begun by a notice": {joined(said("user", "Add the parser."), said("assistant", "Started a check."), notice, said("assistant", "The check passed.")),
			[]string{"Started a check.", "The check passed."}},
		"a segment that begins inside a turn": {joined(said("assistant", "The rest of the parser is in."), said("user", "Good."), said("assistant", "Done.")),
			[]string{"The rest of the parser is in.", "Done."}},
		"a turn that was cut short": {joined(said("user", "Add the parser."), said("assistant", "I will read it first."), read, said("user", "Stop. Which format?"), said("assistant", "TOML.")),
			[]string{"TOML."}},
		"a segment of notes alone": {joined(said("user", "Add the parser."), said("assistant", "I will read it first."), said("assistant", "Then I will write it."), read),
			[]string{"Then I will write it."}},
	} {
		if got := outcomes(summarized(t, c.events)[0].Summary); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A conversation too long for a summary loses its oldest messages, not the
// answer that closed it.
func TestCommitSummaryKeepsTheLastAnswerOfALongConversation(t *testing.T) {
	var events []domain.Event
	for index := range 6 {
		events = append(events, said("user", fmt.Sprintf("Request %d. ", index)+strings.Repeat("a line of a log ", 120)), said("assistant", fmt.Sprintf("Answer %d. ", index)+strings.Repeat("It is done. ", 160)))
	}
	summary := summarized(t, events)[0].Summary
	kept := outcomes(summary)
	if units := len([]rune(summary)); units > 16000 || units < 12000 || len(kept) < 3 || !strings.HasPrefix(kept[len(kept)-1], "Answer 5. ") || !strings.HasSuffix(kept[len(kept)-1], "It is done.") {
		t.Fatalf("%d characters, %d answers, the last: %.40q", units, len(kept), kept[len(kept)-1])
	}
	if !strings.Contains(summary, "- Request 5. ") || strings.Contains(summary, "- Request 0. ") {
		t.Fatalf("the requests:\n%.300s", summary)
	}
}

func asks(questions ...string) fields {
	var list []interface{}
	for _, question := range questions {
		list = append(list, fields{"question": question, "options": []interface{}{fields{"label": "Yes"}, fields{"label": "No"}}})
	}
	return fields{"questions": list}
}

// What the person chose in the question form in this segment is a key fact.
func TestCommitSummaryHoldsWhatThePersonDecided(t *testing.T) {
	const form = "unknown:AskUserQuestion"
	refused := used(form, asks("Delete it?"), `"Delete it?"="Yes"`)
	refused[1].IsError = true
	suspected := fields{"questions": []interface{}{fields{"question": "What should it do?", "options": []interface{}{fields{"label": "Mask S-7Q4K.2"}}}}}
	events := joined(
		said("user", "Add the parser."), used(form, asks("Which language?"), `The user answered: "Which language?"="Go". Read the answers carefully.`), said("assistant", "Go it is."),
		said("user", "Go on."),
		used(form, asks("Which \"format\"?", "Keep the\nold one?"), []interface{}{fields{"type": "text", "text": `Your questions have been answered: "Which "format"?"="TOML, "strict"", "Keep the` + "\n" + `old one?"="No". You can now continue.`}}),
		used(form, asks("Which name?"), "The user did not answer."), refused,
		used(form, suspected, `"What should it do?"="Mask S-7Q4K.2"`),
		used(form, asks(strings.Repeat("Is this a long question? ", 40)), `"`+strings.Repeat("Is this a long question? ", 40)+`"="`+strings.Repeat("Quite long. ", 40)+`"`),
		said("assistant", "TOML it is."),
	)
	digests := summarized(t, events, domain.EventSpan{End: 4}, domain.EventSpan{Start: 4, End: len(events)})
	if want := []string{"Which language? -> Go"}; !reflect.DeepEqual(digests[0].KeyFacts, want) {
		t.Fatalf("the first segment: %q", digests[0].KeyFacts)
	}
	facts := digests[1].KeyFacts
	if len(facts) != 3 || facts[0] != `Which "format"? -> TOML, "strict"` || facts[1] != "Keep the old one? -> No" {
		t.Fatalf("the second segment: %q", facts)
	}
	if long := facts[2]; domain.TextUnits(long) > 300 || !strings.HasPrefix(long, "Is this a long question? ") || !strings.Contains(long, " -> Quite long. ") {
		t.Fatalf("a long question: %d characters: %q", domain.TextUnits(long), long)
	}
	var many []domain.Event
	for index := range 7 {
		question := fmt.Sprintf("Question %d?", index)
		many = append(many, used(form, asks(question), `"`+question+`"="Yes"`)...)
	}
	if facts := summarized(t, append(many, said("assistant", "Done.")))[0].KeyFacts; len(facts) != 5 || facts[0] != "Question 2? -> Yes" || facts[4] != "Question 6? -> Yes" {
		t.Fatalf("the newest five: %q", facts)
	}
}

// What the session's own list still had to do where the segment ends is what
// is left, whichever way the tool keeps the list.
func TestCommitSummaryHoldsWhatTheSessionStillHadToDo(t *testing.T) {
	const create, update = "unknown:TaskCreate", "unknown:TaskUpdate"
	made := func(id, subject string) []domain.Event {
		return used(create, fields{"subject": subject}, "Task #"+id+" created successfully: "+subject)
	}
	changed := func(id string, change fields) []domain.Event {
		change["taskId"] = id
		return used(update, change, "Updated task #"+id)
	}
	failed := changed("2", fields{"status": "completed"})
	failed[1].IsError = true
	todos := func(states ...string) fields {
		var list []interface{}
		for index, state := range states {
			list = append(list, fields{"content": fmt.Sprintf("Todo %d", index+1), "status": state})
		}
		return fields{"todos": list}
	}
	for name, c := range map[string]struct {
		events []domain.Event
		want   []string
	}{
		"a list built task by task": {joined(made("1", "Read the parser"), made("2", "Write the parser"), made("3", "Document it"), made("4", "Ask for a review"), made("5", "Never mind"),
			changed("1", fields{"status": "completed"}), changed("3", fields{"status": "in_progress", "subject": "Document the parser"}), changed("5", fields{"status": "deleted"}), changed("9", fields{"status": "in_progress"}), failed),
			[]string{"Document the parser", "Write the parser", "Ask for a review"}},
		// The tool counts up: a number given before begins another list.
		"a list begun anew": {joined(made("1", "Read"), made("2", "Write"), made("1", "Ship it"), made("2", "Tell the team"), changed("1", fields{"status": "completed"})),
			[]string{"Tell the team"}},
		"a list put back": {joined(made("1", "Read"), made("2", "Write"), made("3", "Document"), made("2", "Ship it"), changed("2", fields{"status": "in_progress"})),
			[]string{"Ship it", "Read"}},
		"a list written whole": {joined(used("update_plan", todos("pending", "pending"), "ok"), used("update_plan", todos("completed", "pending", "in_progress"), "ok")),
			[]string{"Todo 3", "Todo 2"}},
		"a Codex plan": {used("update_plan", fields{"plan": []interface{}{fields{"step": "Read", "status": "completed"}, fields{"step": "Write in /home/alex/app", "status": "pending"}}}, "ok"),
			[]string{"Write in ~/app"}},
		"a list that is done": {used("update_plan", todos("completed"), "ok"), nil},
		"no list":             {nil, nil},
	} {
		digest := summarized(t, append(c.events, said("assistant", "Done.")))[0]
		if !reflect.DeepEqual(append([]string(nil), digest.OpenTasks...), c.want) || digest.TasksAuthoritative != (len(c.want) > 0) {
			t.Errorf("%s: %q authoritative=%v, want %q", name, digest.OpenTasks, digest.TasksAuthoritative, c.want)
		}
	}
	// The list as it stood at each commit, begun before the segment.
	events := joined(said("user", "Add the parser."), made("1", "Write the parser"), made("2", "Document it"), said("assistant", "Listed."),
		said("user", "Go on."), changed("1", fields{"status": "completed"}), said("assistant", "The parser is in."))
	digests := summarized(t, events, domain.EventSpan{End: 6}, domain.EventSpan{Start: 6, End: len(events)})
	if !reflect.DeepEqual(digests[0].OpenTasks, []string{"Write the parser", "Document it"}) || !reflect.DeepEqual(digests[1].OpenTasks, []string{"Document it"}) {
		t.Fatalf("at each commit: %q, %q", digests[0].OpenTasks, digests[1].OpenTasks)
	}
	// A long list is cut.
	var many []domain.Event
	for index := range 30 {
		many = append(many, made(fmt.Sprint(index), fmt.Sprintf("Task %d %s", index, strings.Repeat("long ", 100)))...)
	}
	tasks := summarized(t, append(many, said("assistant", "Done.")))[0].OpenTasks
	if len(tasks) != 20 || domain.TextUnits(tasks[0]) > 300 || !strings.HasPrefix(tasks[0], "Task 0 long") {
		t.Fatalf("a long list: %d tasks, the first %q", len(tasks), tasks[0])
	}
}
