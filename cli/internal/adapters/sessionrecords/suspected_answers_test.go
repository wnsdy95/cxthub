package sessionrecords

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

type answerLine = map[string]any

// TestWhoAnsweredASuspectedQuestion goes through the ways an answer can get
// into Claude Code's records. The shapes are those version 2.1.355 writes;
// the content is made up.
func TestWhoAnsweredASuspectedQuestion(t *testing.T) {
	card := domain.SuspectedCards(domain.SuspectedAsked{Code: "S-7Q4K", Total: 1, Source: "your message", Strings: []domain.SuspectedAskedString{{Number: 1, Kind: "entropy_run", Length: 44, Shown: "Ab…Cd"}}}, false, domain.SuspectedInTerminal)[0]
	const add, masks, releases = 0, 1, 2
	for _, picked := range []int{add, releases} {
		whoAnswered(t, card, picked, card.Options[masks].Label)
	}
}

// whoAnswered goes through them for one of the options only a person takes.
func whoAnswered(t *testing.T, card domain.SuspectedCard, picked int, mask string) {
	const session, at = "0a0a0a0a-0000-4000-8000-000000000001", "2031-01-02T03:00:10.000Z"
	release, answer := card.Options[picked].Label, domain.SuspectedNotSecret
	if picked == 0 {
		answer = domain.SuspectedTeamKey
	}
	options := func() []any {
		var out []any
		for _, option := range card.Options {
			out = append(out, answerLine{"label": option.Label, "description": option.Description})
		}
		return out
	}
	question := func() answerLine {
		return answerLine{"question": card.Question, "header": card.Ref, "multiSelect": false, "options": options()}
	}
	call := func() answerLine {
		return answerLine{"type": "assistant", "sessionId": session, "timestamp": at, "message": answerLine{"content": []any{answerLine{"type": "tool_use", "id": "q", "name": "AskUserQuestion", "input": answerLine{"questions": []any{question()}}}}}}
	}
	result := func() answerLine {
		return answerLine{"type": "user", "sessionId": session, "timestamp": at, "entrypoint": "cli",
			"permissionDecision": answerLine{"decision": "accept", "source": "user_temporary"}, "toolResultParts": []any{answerLine{"kind": "question"}, answerLine{"kind": "answer"}},
			"toolUseResult": answerLine{"questions": []any{question()}, "answers": answerLine{card.Question: release}, "annotations": answerLine{}},
			"message":       answerLine{"content": []any{answerLine{"type": "tool_result", "tool_use_id": "q", "content": "answered"}}}}
	}
	prompt := func() answerLine {
		return answerLine{"type": "user", "sessionId": session, "timestamp": at, "entrypoint": "cli", "promptSource": "typed", "origin": answerLine{"kind": "human"}, "message": answerLine{"content": release}}
	}
	asked := func(change func(call, result answerLine)) []answerLine {
		c, r := call(), result()
		change(c, r)
		return []answerLine{c, r}
	}
	typed := func(change func(prompt answerLine)) []answerLine {
		p := prompt()
		change(p)
		return []answerLine{p}
	}
	input := func(call answerLine) answerLine {
		return call["message"].(answerLine)["content"].([]any)[0].(answerLine)["input"].(answerLine)["questions"].([]any)[0].(answerLine)
	}
	for name, c := range map[string]struct {
		lines []answerLine
		want  domain.SuspectedAnswer
		why   domain.SuspectedDoubt
	}{
		"a person picks": {asked(func(_, _ answerLine) {}), answer, ""},
		"a person types": {typed(func(answerLine) {}), answer, ""},
		"typed in blocks": {typed(func(p answerLine) {
			p["message"] = answerLine{"content": []any{answerLine{"type": "text", "text": release + "\n"}}}
		}), answer, ""},
		"a hook answers": {asked(func(_, r answerLine) {
			r["permissionDecision"] = answerLine{"decision": "accept", "source": "hook"}
			r["executedInput"] = answerLine{"sources": []any{"settings-hook"}}
		}), "", domain.SuspectedAutomatic},
		"a hook changes the input":   {asked(func(_, r answerLine) { r["executedInput"] = answerLine{"sources": []any{"settings-hook"}} }), "", domain.SuspectedAutomatic},
		"a hook rewrites the answer": {asked(func(_, r answerLine) { delete(r, "toolResultParts") }), "", domain.SuspectedAutomatic},
		"a rule allows it":           {asked(func(_, r answerLine) { r["permissionDecision"] = answerLine{"decision": "accept", "source": "config"} }), "", domain.SuspectedAutomatic},
		"nothing says who":           {asked(func(_, r answerLine) { delete(r, "permissionDecision") }), "", domain.SuspectedAutomatic},
		"the card timed out":         {asked(func(_, r answerLine) { r["toolUseResult"].(answerLine)["afkTimeoutMs"] = 60000 }), "", domain.SuspectedAutomatic},
		"a program answers":          {asked(func(_, r answerLine) { r["entrypoint"] = "sdk-cli" }), "", domain.SuspectedNoTerminal},
		"in the desktop app":         {asked(func(_, r answerLine) { r["entrypoint"] = "claude-desktop" }), "", domain.SuspectedNoTerminal},
		"in a cloud session":         {asked(func(_, r answerLine) { r["entrypoint"] = "remote_desktop" }), "", domain.SuspectedNoTerminal},
		"typed in a cloud session":   {typed(func(p answerLine) { p["entrypoint"] = "remote_desktop"; p["promptSource"] = "sdk" }), "", domain.SuspectedNoTerminal},
		"an old version":             {asked(func(_, r answerLine) { delete(r, "entrypoint") }), "", domain.SuspectedNoTerminal},
		"another question":           {asked(func(c, r answerLine) { reword(release, input(c), r, "May I go on? S-7Q4K") }), "", domain.SuspectedReworded},
		"another description": {asked(func(c, _ answerLine) {
			input(c)["options"].([]any)[picked].(answerLine)["description"] = "It stays masked."
		}), "", domain.SuspectedReworded},
		"a preview beside the option": {asked(func(c, _ answerLine) { input(c)["options"].([]any)[picked].(answerLine)["preview"] = "Go on" }), "", domain.SuspectedReworded},
		"the same text twice": {asked(func(c, _ answerLine) {
			other := question()
			other["options"].([]any)[picked].(answerLine)["description"] = "It stays masked."
			call := c["message"].(answerLine)["content"].([]any)[0].(answerLine)["input"].(answerLine)
			call["questions"] = append(call["questions"].([]any), other)
		}), "", domain.SuspectedReworded},
		"only that option":             {asked(func(c, _ answerLine) { input(c)["options"] = options()[picked : picked+1] }), "", domain.SuspectedReworded},
		"no call of the question tool": {[]answerLine{result()}, "", ""},
		"the output of another tool": {asked(func(c, _ answerLine) {
			c["message"].(answerLine)["content"].([]any)[0].(answerLine)["name"] = "WebFetch"
		}), "", ""},
		"the agent's text":      {typed(func(p answerLine) { p["type"] = "assistant" }), "", ""},
		"a sub-agent's prompt":  {typed(func(p answerLine) { p["isSidechain"] = true }), "", ""},
		"the tool's own prompt": {typed(func(p answerLine) { p["isMeta"] = true }), "", ""},
		"a queued notice": {typed(func(p answerLine) {
			p["promptSource"] = "system"
			p["origin"] = answerLine{"kind": "task-notification"}
		}), "", domain.SuspectedAutomatic},
		"a suggestion taken":            {typed(func(p answerLine) { p["promptSource"] = "suggestion_accepted" }), "", domain.SuspectedAutomatic},
		"text that was not typed":       {typed(func(p answerLine) { p["textNotTyped"] = true }), "", domain.SuspectedAutomatic},
		"a prompt of a program":         {typed(func(p answerLine) { p["promptSource"] = "sdk"; p["entrypoint"] = "sdk-ts" }), "", domain.SuspectedNoTerminal},
		"more than the option":          {typed(func(p answerLine) { p["message"] = answerLine{"content": release + ", I think"} }), "", ""},
		"another session":               {typed(func(p answerLine) { p["sessionId"] = "0a0a0a0a-0000-4000-8000-000000000002" }), "", ""},
		"before the question was given": {typed(func(p answerLine) { p["timestamp"] = "2031-01-02T02:59:59.000Z" }), "", ""},
		"another code":                  {typed(func(p answerLine) { p["message"] = answerLine{"content": release + ".2"} }), "", ""},
		"masked by a program": {typed(func(p answerLine) {
			p["promptSource"] = "sdk"
			p["entrypoint"] = "sdk-ts"
			p["message"] = answerLine{"content": mask}
		}), domain.SuspectedMaskHere, ""},
	} {
		projects := t.TempDir()
		path := filepath.Join(projects, "-work", session+".jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		state := domain.SuspectedState{Version: 1, Key: "000102030405060708090a0b0c0d0e0f", Questions: []domain.SuspectedQuestion{{Code: "S-7Q4K", Strings: []domain.SuspectedString{{Number: 1, HMAC: "x"}}}}}
		state.Give("claude/"+session, path, 0, time.Date(2031, 1, 2, 3, 0, 0, 0, time.UTC), []domain.SuspectedCard{card})
		var raw []byte
		for _, line := range c.lines {
			each, err := json.Marshal(line)
			if err != nil {
				t.Fatal(err)
			}
			raw = append(append(raw, each...), '\n')
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		replies, err := NewClaudeAnswers(projects).Replies(context.Background(), session, nil, []string{"S-7Q4K"})
		if err != nil {
			t.Fatal(err)
		}
		_, refused := state.Take("claude/"+session, replies)
		if got := state.Questions[0].Strings[0].Answer; got != c.want {
			t.Errorf("%s, %s: the answer is %q, want %q", release, name, got, c.want)
		}
		if name == "the same text twice" && len(refused) == 2 && refused[1].Why == c.why && refused[0].Answer == answer {
			refused = refused[:1] // one for each of the two
		}
		if len(refused) > 1 || len(refused) == 1 != (c.why != "") || len(refused) == 1 && refused[0].Why != c.why {
			t.Errorf("%s, %s: refused %v, want %q", release, name, refused, c.why)
		}
	}
}

func reword(label string, asked, result answerLine, question string) {
	asked["question"] = question
	result["toolUseResult"].(answerLine)["answers"] = answerLine{question: label}
}

// A session is read from where it was when the question was given, whole when
// the file was replaced by a shorter one, and a line still being written is
// left for the next run.
func TestSuspectedAnswersAreReadFromWhereTheQuestionWasGiven(t *testing.T) {
	const session = "0a0a0a0a-0000-4000-8000-000000000003"
	projects := t.TempDir()
	path := filepath.Join(projects, "-work", session+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(answerLine{"type": "user", "sessionId": session, "timestamp": "2031-01-02T03:00:10.000Z", "message": answerLine{"content": "Not a secret S-7Q4K"}})
	line = append(line, '\n')
	if err := os.WriteFile(path, append(append(line[:len(line):len(line)], line...), line[:len(line)-1]...), 0o600); err != nil {
		t.Fatal(err)
	}
	answers := NewClaudeAnswers(projects)
	if file, offset := answers.Place(session); file != path || offset != int64(3*len(line)-1) {
		t.Errorf("the next records go to %s at %d", file, offset)
	}
	for _, c := range []struct {
		from int64
		want int
	}{{0, 2}, {int64(len(line)), 1}, {1 << 20, 2}} {
		read, err := answers.Replies(context.Background(), session, map[string]int64{path: c.from}, []string{"S-7Q4K"})
		if err != nil || len(read) != c.want {
			t.Errorf("from %d: %d answers, %v; want %d", c.from, len(read), err, c.want)
		}
	}
	if read, err := answers.Replies(context.Background(), "../"+session, nil, []string{"S"}); err != nil || read != nil {
		t.Errorf("a session that is no name: %v, %v", read, err)
	}
}
