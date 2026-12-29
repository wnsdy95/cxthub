package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A Codex session is told once, a run without a person is not, and its agent
// can ask and mask but gets nothing released.
func TestACodexSessionAsksAboutSuspected(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	const person, program, subagent, unseen = "0a0a0a0a-0000-7000-8000-000000000001", "0a0a0a0a-0000-7000-8000-000000000002", "0a0a0a0a-0000-7000-8000-000000000003", "0a0a0a0a-0000-7000-8000-000000000004"
	day := filepath.Join(f.base, "home", ".codex", "sessions", "2031", "01", "02")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	for id, source := range map[string]string{person: `"cli"`, program: `"exec"`, subagent: `{"subagent":{"other":"x"}}`} {
		line := `{"type":"session_meta","payload":{"id":"` + id + `","source":` + source + `}}` + "\n"
		if err := os.WriteFile(filepath.Join(day, "rollout-2031-01-02T04-00-00-"+id+".jsonl"), []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	told := func(id string, start bool) bool {
		line, done := suspectedHookLine(context.Background(), domain.ProviderCodex, f.repo, id, start)
		if done != nil {
			done()
		}
		return line != ""
	}
	value := suspectedCmdValue("codex", 44)
	f.write("work", suspectedCmdRecord{"user", "w1", "p1", "01", "it is " + value})
	f.run("push")
	if told(person, true) {
		t.Fatal("told with the setting off")
	}
	f.run("config", "secrets.suspected", "ask")
	f.write("work", suspectedCmdRecord{"user", "w2", "p2", "02", "again " + value})
	f.run("push")
	if !told(person, true) || told(person, false) || !told(unseen, false) || told(program, true) || told(program, false) || told(subagent, true) {
		t.Error("the wrong sessions are told")
	}

	t.Setenv("CODEX_THREAD_ID", person)
	list := f.run("secrets", "suspected")
	calls := suspectedCalls(t, list)
	if len(calls) != 1 || len(calls[0].Questions) != 1 || len(calls[0].Questions[0].Options) != 2 || strings.Contains(list, `"Not a secret `) {
		t.Fatalf("the listing gives the agent:\n%s", list)
	}
	ref := calls[0].Questions[0].Header
	if _, err := segmentsTestRunErr(t, "secrets", "add", "--suspected", ref); err == nil {
		t.Error("the agent adds to the team keys")
	}
	state, _, err := capture.SuspectedStrings.Load(f.repo)
	if err != nil || len(state.Given) != 0 || state.Open() != 1 {
		t.Fatalf("%v: %d given, %d open", err, len(state.Given), state.Open())
	}
	if out := f.run("secrets", "suspected", "mask", ref); !strings.Contains(out, "not asked about again: 1") {
		t.Errorf("the agent masks: %s", out)
	}
	if told(unseen, true) {
		t.Error("told with nothing open")
	}
	f.run("push")
	if strings.Contains(f.document("work"), value) || strings.Contains(f.printed.String(), value) {
		t.Error("the value was uploaded or printed")
	}
}

// A string known from another session may have left as written in the beginning
// of a converted thread too, and then its question says so: at the terminal and
// also once the record it was asked about is gone.
func TestAKnownStringInTheBeginningOfAConvertedThread(t *testing.T) {
	const warning, thread = "An earlier upload may hold it as written", "0a0a0a0a-0000-7000-8000-00000000000b"
	f := newCodexForkTest(t, true)
	add := func(turn, id string, ordinal int, text string) { f.addMessage(thread, turn, id, ordinal, text) }
	known := suspectedCmdValue("known", 44)
	f.sql(f.state, fmt.Sprintf("INSERT INTO threads VALUES (%s,%s,NULL,%d,'paginated','');", sqlText(thread), sqlText(f.repo), int64(1925089200000)))
	// Without a name before it: with one it is masked by default.
	add("rollout-2", "item-1", 1, "it is "+known)
	f.run("push")
	if out := f.document(thread); !strings.Contains(out, known) {
		t.Fatalf("before the setting:\n%s", out)
	}
	f.run("config", "secrets.suspected", "ask")
	// Another session has it first, written since.
	f.write("work", suspectedCmdRecord{"user", "u1", "p1", "01", "API_" + "KEY=" + known})
	f.run("segments", "push", "claude", "work")
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "1 suspected secret") || strings.Contains(list, "earlier upload") {
		t.Fatalf("asked about in the other session:\n%s", list)
	}
	add("turn-b", "m2", 5000, "more")
	f.run("push")
	if out := f.document(thread); strings.Contains(out, known) {
		t.Fatalf("the beginning is uploaded as written again:\n%s", out)
	}
	list := f.run("secrets", "suspected")
	if !strings.Contains(list, "1 suspected secret") || !strings.Contains(list, warning) {
		t.Errorf("known for the beginning too:\n%s", list)
	}
	if err := os.Remove(filepath.Join(f.projects, "work.jsonl")); err != nil {
		t.Fatal(err)
	}
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "no longer on this computer") || !strings.Contains(list, warning) {
		t.Errorf("once its record is gone:\n%s", list)
	}
}

// cxt up to 0.6.0 could leave the beginning of a converted Codex thread out of
// its upload. It is uploaded once cxt knows it for the thread's own: a secret
// in it was never uploaded, however old it is, and is asked about first.
func TestTheBeginningOfAConvertedThreadIsAskedAbout(t *testing.T) {
	f := newCodexForkTest(t, true)
	const thread = "0a0a0a0a-0000-7000-8000-00000000000b"
	add := func(turn, id string, ordinal int, text string) { f.addMessage(thread, turn, id, ordinal, text) }
	missed, sent := suspectedCmdValue("beginning", 44), suspectedCmdValue("sent before", 44)
	f.sql(f.state, fmt.Sprintf("INSERT INTO threads VALUES (%s,%s,NULL,%d,'paginated','');", sqlText(thread), sqlText(f.repo), int64(1925089200000)))
	// As 0.6.0 read the thread.
	add("turn-b", "m1", 5, "it is "+sent)
	f.run("push")
	if out := f.document(thread); !strings.Contains(out, sent) {
		t.Fatalf("before the setting:\n%s", out)
	}
	f.run("config", "secrets.suspected", "ask")
	add("rollout-2", "item-1", 1, "DB_"+"PASSWORD="+missed)
	f.run("push")
	out := f.document(thread)
	if strings.Contains(out, missed) || !strings.Contains(out, "redacted:suspected") {
		t.Fatalf("the beginning left without a question:\n%s", out)
	}
	if !strings.Contains(out, sent) {
		t.Error("what was uploaded before the setting was turned on is looked through")
	}
	// cxt cannot tell that it was left out, and says what may be.
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "1 suspected secret") || !strings.Contains(list, "An earlier upload may hold it as written") || strings.Contains(f.printed.String(), missed) {
		t.Errorf("the listing:\n%s", list)
	}
	// What is written after the setting was turned on is uploaded masked from
	// the start: nothing is said of an earlier upload.
	add("turn-b", "m2", 5000, "NEW_"+"KEY="+suspectedCmdValue("new", 44))
	f.run("push")
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "It is masked in what is uploaded.\n\n") && !strings.HasSuffix(strings.TrimSpace(list), "It is masked in what is uploaded.") {
		t.Errorf("the listing with a new string:\n%s", list)
	}
}

// The agent of a Codex session masks what a person had said to be no secret
// with the code the question gives it: the conversation is uploaded again
// masked, and the output says so. A string that waits to be added to the team
// keys is left to that.
func TestACodexSessionMasksWhatWasNoSecret(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	f.automatic()
	value := suspectedCmdValue("codex released", 44)
	f.run("config", "secrets.suspected", "ask")
	f.collect()
	f.write("idle", suspectedCmdRecord{"user", "i1", "p1", "01", "it is " + value})
	f.collect()
	f.answer(value, domain.SuspectedNotSecret)
	f.collect()
	state, _, err := capture.SuspectedStrings.Load(f.repo)
	if err != nil || len(state.Questions) != 1 || !strings.Contains(f.document("idle"), value) {
		t.Fatalf("%+v %v", state.Questions, err)
	}
	t.Setenv("CODEX_THREAD_ID", "0a0a0a0a-0000-7000-8000-000000000001")
	list := f.run("secrets", "suspected", "show", state.Questions[0].Code)
	calls := suspectedCalls(t, list)
	if len(calls) != 1 || len(calls[0].Questions) != 1 || !strings.Contains(list, "It is masked from now on, and the conversation is uploaded again so.") || strings.Contains(list, "tays masked") || strings.Contains(list, "stay masked") {
		t.Fatalf("the question about a string that is no secret:\n%s", list)
	}
	ref := calls[0].Questions[0].Header
	if out := f.run("secrets", "suspected", "mask", ref); !strings.Contains(out, "not asked about again: 1.\nAn earlier upload may hold 1 of them as written: change it if it is a real key.\n") || !strings.Contains(out, "now masked") {
		t.Errorf("the agent masks: %s", out)
	}
	f.collect()
	if strings.Contains(f.document("idle"), value) {
		t.Error("masked after all, and the server still holds it as written")
	}
	f.answer(value, domain.SuspectedTeamKey)
	if out, err := segmentsTestRunErr(t, "secrets", "suspected", "mask", ref); err == nil {
		t.Errorf("masking takes the place of adding to the team keys: %s", out)
	}
}
