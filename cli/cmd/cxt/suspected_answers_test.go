package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// agent runs a command as the agent of a Claude Code session does.
func (f *suspectedCmdFixture) agent(session, entrypoint string, args ...string) string {
	f.t.Helper()
	for name, value := range map[string]string{"CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": session, "CLAUDE_CODE_ENTRYPOINT": entrypoint} {
		f.t.Setenv(name, value)
		defer f.t.Setenv(name, "")
	}
	return f.run(args...)
}

// raw appends lines to a session as the tool writes them now.
func (f *suspectedCmdFixture) raw(session string, lines ...map[string]any) {
	f.t.Helper()
	file, err := os.OpenFile(filepath.Join(f.projects, session+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	for _, line := range lines {
		f.lines++
		line["sessionId"], line["cwd"], line["gitBranch"] = session, f.repo, "main"
		line["uuid"], line["timestamp"] = "raw-"+session+"-"+string(rune('a'+f.lines/26))+string(rune('a'+f.lines%26)), time.Now().UTC().Format(time.RFC3339Nano)
		raw, err := json.Marshal(line)
		if err != nil {
			f.t.Fatal(err)
		}
		if _, err := file.Write(append(raw, '\n')); err != nil {
			f.t.Fatal(err)
		}
	}
}

type suspectedCall struct {
	Questions []struct {
		Question string                   `json:"question"`
		Header   string                   `json:"header"`
		Options  []domain.SuspectedOption `json:"options"`
	} `json:"questions"`
}

// calls reads the calls a listing gives the agent.
func suspectedCalls(t *testing.T, list string) []suspectedCall {
	t.Helper()
	var out []suspectedCall
	for _, line := range strings.Split(list, "\n") {
		if strings.HasPrefix(line, `{"questions"`) {
			var call suspectedCall
			if err := json.Unmarshal([]byte(line), &call); err != nil {
				t.Fatal(err)
			}
			out = append(out, call)
		}
	}
	return out
}

// pick answers a call as a person does at the terminal: the option that
// begins with each of picks.
func (f *suspectedCmdFixture) pick(session string, call suspectedCall, picks ...string) {
	f.t.Helper()
	answers := map[string]any{}
	for index, pick := range picks {
		for _, option := range call.Questions[index].Options {
			if pick != "" && strings.HasPrefix(option.Label, pick) {
				answers[call.Questions[index].Question] = option.Label
			}
		}
	}
	id := "ask-" + call.Questions[0].Header + session
	f.raw(session,
		map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": id, "name": "AskUserQuestion", "input": call}}}},
		map[string]any{"type": "user", "promptId": "p-" + id, "entrypoint": "cli", "permissionDecision": map[string]any{"decision": "accept", "source": "user_temporary"}, "toolResultParts": []any{map[string]any{"kind": "answer"}},
			"toolUseResult": map[string]any{"questions": call.Questions, "answers": answers, "annotations": map[string]any{}},
			"message":       map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": "answered"}}}})
}

// hook runs an agent hook and returns what it tells the agent.
func (f *suspectedCmdFixture) hook(event, session string) string {
	f.t.Helper()
	input, err := os.CreateTemp(f.base, "hook-")
	if err != nil {
		f.t.Fatal(err)
	}
	defer input.Close()
	payload, _ := json.Marshal(map[string]string{"session_id": session, "cwd": f.repo, "prompt": time.Now().String()})
	if _, err := input.Write(payload); err != nil {
		f.t.Fatal(err)
	}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		f.t.Fatal(err)
	}
	read, write, err := os.Pipe()
	if err != nil {
		f.t.Fatal(err)
	}
	stdin, stdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = input, write
	code := runHookEntry([]string{"cxt", "hook", "--provider", "claude", "--event", event})
	os.Stdin, os.Stdout = stdin, stdout
	write.Close()
	raw, _ := io.ReadAll(read)
	read.Close()
	if code != 0 {
		f.t.Errorf("%s exits %d", event, code)
	}
	if strings.Count(string(raw), "\n") > 1 {
		f.t.Errorf("%s gives more than one answer: %s", event, raw)
	}
	f.printed.Write(raw)
	return string(raw)
}

func (f *suspectedCmdFixture) automatic() {
	f.t.Helper()
	f.collect()
	path := filepath.Join(f.repo, ".git", "cxt", "collector-v1.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	var state domain.CollectorState
	if err := json.Unmarshal(raw, &state); err != nil {
		f.t.Fatal(err)
	}
	state.EnabledAt = "2030-01-01T00:00:00Z"
	raw, _ = json.Marshal(state)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// The whole of it: the prompt hook tells the agent once, the listing gives it
// the questions, and what the person picks is applied by the next automatic
// upload with nothing else run, several answers in one rebuild.
func TestAPersonAnswersSuspectedInTheConversation(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	if out := f.hook("SessionStart", "work"); strings.Contains(out, "secrets suspected") {
		t.Fatalf("told with the setting off: %s", out)
	}
	f.run("config", "secrets.suspected", "ask")
	f.automatic()
	one, two, three, typed := suspectedCmdValue("conv one", 44), suspectedCmdValue("conv two", 44), suspectedCmdValue("conv three", 32), suspectedCmdValue("conv typed", 48)
	f.write("work", suspectedCmdRecord{"user", "w1", "p1", "01", "first " + one},
		suspectedCmdRecord{"assistant", "w2", "", "02", "a <b> & \"c\" DB_" + "PASSWORD=" + two + "\nAPI_" + "TOKEN=" + three},
		suspectedCmdRecord{"user", "w3", "p3", "03", "again " + typed})
	f.write("other", suspectedCmdRecord{"user", "o1", "p1", "01", "hello " + one})
	f.collect()
	if out := f.hook("UserPromptSubmit", "work"); !strings.Contains(out, "4 strings in this repository's sessions look like secrets") || !strings.Contains(out, "cxt secrets suspected") {
		t.Fatalf("the prompt says %s", out)
	}
	if out := f.hook("UserPromptSubmit", "work"); out != "" {
		t.Errorf("the second prompt says it again: %s", out)
	}
	if out := f.hook("SessionStart", "work"); !strings.Contains(out, "4 strings") {
		t.Errorf("a session that starts again is not told: %s", out)
	}
	if out := f.hook("UserPromptSubmit", "other"); !strings.Contains(out, "4 strings") {
		t.Errorf("the other session is not told: %s", out)
	}
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "sdk-cli")
	if out := f.hook("SessionStart", "alone"); strings.Contains(out, "secrets suspected") {
		t.Errorf("a run without a person is told: %s", out)
	}
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "")

	list := f.agent("work", "cli", "secrets", "suspected")
	calls := suspectedCalls(t, list)
	if len(calls) != 1 || len(calls[0].Questions) != 3 {
		t.Fatalf("the listing gives the agent %d calls:\n%s", len(calls), list)
	}
	group := calls[0].Questions[1]
	if len(group.Options) != 3 || !strings.HasPrefix(group.Options[0].Label, "Mask all and add to team keys S-") || !strings.HasPrefix(group.Options[1].Label, "Mask all on this computer only S-") || !strings.HasPrefix(group.Options[2].Label, "Choose one by one S-") {
		t.Fatalf("the question about two strings offers %v", group.Options)
	}
	// The agent's own words, and what a command prints, are no answer.
	first := calls[0].Questions[0].Options[2].Label
	f.raw("work", map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": first}},
		map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": "echo", "name": "Bash", "input": map[string]any{"command": "echo"}}}}},
		map[string]any{"type": "user", "entrypoint": "cli", "permissionDecision": map[string]any{"decision": "accept", "source": "user_temporary"}, "toolResultParts": []any{map[string]any{"kind": "answer"}},
			"toolUseResult": map[string]any{"stdout": first}, "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "echo", "content": first}}}})
	f.collect()
	if out := f.document("work"); strings.Contains(out, one) {
		t.Fatal("an answer that no person gave counts")
	}
	// Nor does what cxt printed about a string ask about it again.
	if again := f.run("secrets", "suspected"); !strings.Contains(again, "4 suspected strings wait") {
		t.Fatalf("the listing itself is asked about:\n%s", again)
	}

	f.pick("work", calls[0], "Not a secret", "Choose one by one", "")
	each := suspectedCalls(t, f.agent("work", "cli", "secrets", "suspected", "show", group.Header))
	if len(each) != 1 || len(each[0].Questions) != 2 || each[0].Questions[0].Header != group.Header+".1" {
		t.Fatalf("one by one gives %v", each)
	}
	f.pick("work", each[0], "Mask on", "Not a secret")
	f.write("work", suspectedCmdRecord{"assistant", "w4", "", "04", list})
	f.raw("work", map[string]any{"type": "user", "promptId": "typed", "entrypoint": "cli", "promptSource": "typed", "origin": map[string]any{"kind": "human"},
		"message": map[string]any{"role": "user", "content": calls[0].Questions[2].Options[2].Label}})
	f.collect()
	puts := 0
	for _, put := range f.fake.puts {
		if strings.HasSuffix(put.path, "/work") {
			puts++
		}
	}
	if out := f.document("work"); puts != 1 || !strings.Contains(out, one) || strings.Contains(out, two) || !strings.Contains(out, three) || !strings.Contains(out, typed) {
		t.Fatalf("%d uploads after the answers; released %v %v %v, masked %v", puts, strings.Contains(out, one), strings.Contains(out, three), strings.Contains(out, typed), !strings.Contains(out, two))
	}
	if out := f.document("other"); !strings.Contains(out, one) {
		t.Error("the other session keeps the released string masked")
	}
	f.collect()
	if len(f.fake.puts) != 0 {
		t.Errorf("the rebuild is done again: %d reports", len(f.fake.puts))
	}
	if out := f.hook("SessionStart", "work"); strings.Contains(out, "secrets suspected") {
		t.Errorf("told with nothing open: %s", out)
	}
	// An amended commit and a rebuilt history ask nothing again.
	mainTestGit(t, f.repo, "commit", "-q", "--amend", "--allow-empty", "-m", "amended")
	f.write("work", suspectedCmdRecord{"user", "w9", "p9", "09", "more " + two})
	f.collect()
	if out := f.document("work"); !strings.Contains(out, one) || strings.Contains(out, two) {
		t.Error("an amended commit changes what was answered")
	}
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "No suspected secrets") {
		t.Errorf("asked again:\n%s", list)
	}
	for _, value := range []string{one, two, three, typed} {
		if strings.Contains(f.printed.String(), value) {
			t.Error("a value was printed")
		}
		raw, _ := os.ReadFile(filepath.Join(f.repo, ".git", "cxt", "suspected-v1.json"))
		if strings.Contains(string(raw), value) {
			t.Error("the state holds a value")
		}
	}
}

// Two sessions of one repository, one in a second worktree, are asked at
// once: each answer counts in its own session only, the later one wins, and
// an answer in a session that was not asked does not count. The setting
// turned off afterwards changes no answer.
func TestTwoSessionsAreAskedAboutSuspectedAtOnce(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	f.run("config", "secrets.suspected", "ask")
	f.automatic()
	one, two := suspectedCmdValue("both one", 44), suspectedCmdValue("both two", 44)
	f.write("first", suspectedCmdRecord{"user", "a1", "p1", "01", "it is " + one})
	f.write("second", suspectedCmdRecord{"user", "b1", "p1", "01", "it is " + two})
	f.write("third", suspectedCmdRecord{"user", "c1", "p1", "01", "hello"})
	f.collect()
	calls := suspectedCalls(t, f.agent("first", "cli", "secrets", "suspected"))
	f.pick("third", calls[0], "Not a secret", "Not a secret")
	f.collect()
	if strings.Contains(f.document("first"), one) || strings.Contains(f.document("second"), two) {
		t.Fatal("an answer counts in a session that was not asked")
	}
	worktree := filepath.Join(f.base, "beside")
	mainTestGit(t, f.repo, "worktree", "add", "-q", worktree)
	t.Chdir(worktree)
	beside := suspectedCalls(t, f.agent("second", "cli", "secrets", "suspected"))
	t.Chdir(f.repo)
	f.pick("first", calls[0], "Mask on", "Not a secret")
	f.pick("second", beside[0], "Not a secret", "")
	f.collect()
	if !strings.Contains(f.document("first"), one) || !strings.Contains(f.document("second"), two) {
		t.Fatal("the later answer does not count")
	}
	if _, _, err := suspectedSetting().Off(context.Background(), f.repo); err != nil {
		t.Fatal(err)
	}
	f.run("push")
	if out := f.hook("SessionStart", "first"); strings.Contains(out, "secrets suspected") {
		t.Errorf("told with the setting off: %s", out)
	}
	if !strings.Contains(f.document("first"), one) {
		t.Error("turning the setting off masks what was released")
	}
}

// In an app or under a program "not a secret" is not offered, does not count
// and the listing says why. Masking works everywhere.
func TestSuspectedIsNotReleasedOutsideATerminal(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	f.run("config", "secrets.suspected", "ask")
	value := suspectedCmdValue("app", 44)
	f.write("work", suspectedCmdRecord{"user", "w1", "p1", "01", "it is " + value})
	f.run("push")
	list := f.agent("work", "claude-desktop", "secrets", "suspected")
	call := suspectedCalls(t, list)[0]
	ref := call.Questions[0].Header
	if strings.Contains(list, `"Not a secret `) || strings.Contains(list, `"Mask and add`) || !strings.HasPrefix(call.Questions[0].Options[1].Label, "Decide in a terminal ") {
		t.Fatalf("an app is offered:\n%s", list)
	}
	if !strings.Contains(call.Questions[0].Options[1].Description, "cxt secrets suspected show "+ref) || !strings.Contains(list, "tell them plainly") {
		t.Errorf("an app is not told what to do instead:\n%s", list)
	}
	f.raw("work", map[string]any{"type": "user", "promptId": "typed", "entrypoint": "claude-desktop", "promptSource": "sdk", "message": map[string]any{"role": "user", "content": "Not a secret " + ref}})
	if list := f.agent("work", "claude-desktop", "secrets", "suspected"); !strings.Contains(list, "about "+ref+" was not taken: outside a terminal") || !strings.Contains(list, "in their own terminal, in this repository: cxt secrets suspected show "+ref) {
		t.Errorf("the listing does not say why:\n%s", list)
	}
	f.run("push")
	if strings.Contains(f.document("work"), value) {
		t.Fatal("the value was uploaded")
	}
	f.raw("work", map[string]any{"type": "user", "promptId": "typed2", "entrypoint": "claude-desktop", "promptSource": "sdk", "message": map[string]any{"role": "user", "content": "Mask on this computer only " + ref}})
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "No suspected secrets") {
		t.Errorf("masking in an app does not count:\n%s", list)
	}
	t.Setenv("CLAUDE_CODE_REMOTE", "true")
	other := suspectedCmdValue("app other", 44)
	f.write("work", suspectedCmdRecord{"user", "w2", "p2", "02", "and " + other})
	f.run("push")
	if list := f.agent("work", "remote_desktop", "secrets", "suspected"); !strings.Contains(list, `"label":"Decide later S-`) || strings.Contains(list, "show S-") {
		t.Errorf("a cloud session is sent to a terminal it has not:\n%s", list)
	}
	state, _, err := capture.SuspectedStrings.Load(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if out := f.agent("work", "remote", "secrets", "suspected", "mask", state.Questions[1].Code); !strings.Contains(out, "not asked about again: 1") {
		t.Errorf("the agent masks: %s", out)
	}
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "No suspected secrets") {
		t.Errorf("still asked:\n%s", list)
	}
}

// TestHoldSuspectedLock is no test: another process runs it to hold the lock.
func TestHoldSuspectedLock(t *testing.T) {
	path := os.Getenv("CXT_TEST_HOLD_LOCK")
	if path == "" {
		t.Skip("run by TestALockedSuspectedStateStopsNothing")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := platform.Lock(context.Background(), file, platform.Exclusive, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// Another process holds the lock of the state: hooks, push and the collector
// go on, no string leaves unmasked, and an answer given meanwhile counts
// once the lock is free.
func TestALockedSuspectedStateStopsNothing(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	f.run("config", "secrets.suspected", "ask")
	f.automatic()
	value, fresh := suspectedCmdValue("locked", 44), suspectedCmdValue("locked fresh", 44)
	f.write("work", suspectedCmdRecord{"user", "w1", "p1", "01", "it is " + value})
	f.collect()
	call := suspectedCalls(t, f.agent("work", "cli", "secrets", "suspected"))[0]
	holder := exec.Command(os.Args[0], "-test.run=^TestHoldSuspectedLock$")
	holder.Env = append(os.Environ(), "CXT_TEST_HOLD_LOCK="+filepath.Join(f.repo, ".git", "cxt", "suspected.lock"))
	in, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	release := func() { in.Close(); _ = holder.Wait() }
	defer release()
	if _, err := io.ReadFull(out, make([]byte, len("held\n"))); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		f.hook(event, "work")
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the hooks wait %v for the lock", took)
	}
	f.pick("work", call, "Not a secret")
	f.write("work", suspectedCmdRecord{"user", "w2", "p2", "02", "and " + fresh})
	f.collect()
	f.run("push")
	f.fake.mu.Lock()
	for _, chunk := range f.fake.chunks {
		if strings.Contains(string(chunk), value) || strings.Contains(string(chunk), fresh) {
			t.Error("a value was uploaded while the state was locked")
		}
	}
	f.fake.mu.Unlock()
	release()
	f.collect()
	if out := f.document("work"); !strings.Contains(out, value) || strings.Contains(out, fresh) {
		t.Error("the answer does not count once the lock is free")
	}
}

// A string said to be no secret is uploaded as written. Once a person says that
// it is one after all, the next automatic run replaces what the server holds,
// whether the setting is on, off or was turned off and on in between, and the
// question says that an earlier upload may hold it.
func TestAStringSaidToBeASecretAfterAllIsMaskedOnTheServer(t *testing.T) {
	off := func(f *suspectedCmdFixture) {
		if _, _, err := suspectedSetting().Off(context.Background(), f.repo); err != nil {
			t.Fatal(err)
		}
		f.collect()
	}
	on := func(f *suspectedCmdFixture) {
		f.run("config", "secrets.suspected", "ask")
		f.collect()
	}
	for name, between := range map[string][]func(*suspectedCmdFixture){
		"the setting stays on": nil,
		"it is off":            {off},
		"it was off and on":    {off, on},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSuspectedCmdFixture(t)
			f.automatic()
			value := suspectedCmdValue("after all", 44)
			on(f)
			f.write("idle", suspectedCmdRecord{"user", "i1", "p1", "01", "it is " + value})
			f.collect()
			f.answer(value, domain.SuspectedNotSecret)
			f.collect()
			if !strings.Contains(f.document("idle"), value) {
				t.Fatal("not a secret, and masked")
			}
			for _, step := range between {
				step(f)
			}
			state, _, err := capture.SuspectedStrings.Load(f.repo)
			if err != nil || len(state.Questions) != 1 {
				t.Fatalf("%+v %v", state.Questions, err)
			}
			show := []string{"secrets", "suspected", "show", state.Questions[0].Code}
			if out := f.run(show...); !strings.Contains(out, "This is uploaded as written, as you answered.") || strings.Contains(out, "masked in what is uploaded") {
				t.Fatalf("while it is no secret:\n%s", out)
			}
			f.answer(value, domain.SuspectedMaskHere)
			f.collect()
			if strings.Contains(f.document("idle"), value) {
				t.Fatal("masked after all, and the server still holds it as written")
			}
			if out := f.run(show...); !strings.Contains(out, "It is masked in what is uploaded.\nAn earlier upload may hold it as written: change it if it is a real key.") {
				t.Fatalf("masked after all:\n%s", out)
			}
			f.collect()
			if len(f.fake.puts) != 0 {
				t.Fatal("nothing is new, and it is uploaded again")
			}
		})
	}
}
