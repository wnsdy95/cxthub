package main

import (
	"context"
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
