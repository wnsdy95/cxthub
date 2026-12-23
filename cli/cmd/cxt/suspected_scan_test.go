package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// What was uploaded before the setting was turned on is looked through only
// when it is asked for. The strings are then asked about, said to have left
// as written; nothing is uploaded or changed until a person answers.
func TestWhatWasUploadedBeforeIsLookedThroughOnRequest(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	f.automatic()
	old, both, fresh := suspectedCmdValue("scan old", 44), suspectedCmdValue("scan both", 44), suspectedCmdValue("scan fresh", 44)
	idle := suspectedCmdValue("scan idle", 44)
	f.write("idle", suspectedCmdRecord{"user", "i1", "p1", "01", "it is " + idle + " and " + both})
	f.write("work", suspectedCmdRecord{"user", "w1", "p1", "01", "first " + old},
		suspectedCmdRecord{"user", "w2", "p2", "02", "second " + both})
	f.write("gone", suspectedCmdRecord{"user", "g1", "p1", "01", "hello"})
	f.write("clean", suspectedCmdRecord{"user", "c1", "p1", "01", "nothing here"})
	f.collect()
	if out := f.document("work"); !strings.Contains(out, old) || !strings.Contains(out, both) {
		t.Fatal("the setting is off, and a string is masked")
	}
	if _, err := segmentsTestRunErr(t, "secrets", "suspected", "--scan-uploaded"); err == nil || !strings.Contains(err.Error(), "cxt config secrets.suspected ask") {
		t.Fatalf("it runs with the setting off: %v", err)
	}
	if _, found, err := capture.SuspectedStrings.Load(f.repo); err != nil || found == capture.SuspectedStateRead {
		t.Fatalf("a state was written with the setting off: %v %v", found, err)
	}

	f.run("config", "secrets.suspected", "ask")
	f.write("work", suspectedCmdRecord{"user", "w3", "p3", "03", "third " + fresh + " and " + both})
	f.collect()
	if list := f.run("secrets", "suspected"); !strings.Contains(list, "2 suspected secrets from one source") || strings.Contains(list, "uploaded as written") {
		t.Fatalf("before the request:\n%s", list)
	}
	policy, err := capture.ScrubPolicyFingerprint(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(f.projects, "gone.jsonl")); err != nil {
		t.Fatal(err)
	}

	out := f.run("secrets", "suspected", "--scan-uploaded")
	for _, want := range []string{"were looked through: ", "no longer on this computer: 1.", "were uploaded as written: 3.", "change every one that is a real key", "4 suspected strings wait", "This was uploaded as written before."} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "built again") {
		t.Errorf("the look has something uploaded:\n%s", out)
	}
	if now, err := capture.ScrubPolicyFingerprint(f.repo); err != nil || now != policy {
		t.Fatalf("the look changes the policy: %v", err)
	}
	f.collect()
	if len(f.fake.puts) != 0 || !strings.Contains(f.document("work"), old) || !strings.Contains(f.document("idle"), idle) {
		t.Fatalf("something was uploaded before anyone answered: %d reports", len(f.fake.puts))
	}

	f.answer(idle, domain.SuspectedMaskHere)
	f.collect()
	if out := f.document("idle"); strings.Contains(out, idle) || strings.Contains(out, both) {
		t.Fatal("the stored conversation still holds a string after the answer")
	}
	if out := f.document("work"); strings.Contains(out, old) || strings.Contains(out, both) || strings.Contains(out, fresh) {
		t.Fatal("a string nobody answered about is uploaded as written again")
	}
	f.collect()
	if len(f.fake.puts) != 0 {
		t.Errorf("it is built again once more: %d reports", len(f.fake.puts))
	}
	state, _, err := capture.SuspectedStrings.Load(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	for value, sent := range map[string]bool{old: true, both: true, fresh: false} {
		if held := state.String(state.Of(value)); held == nil || held.Sent != sent {
			t.Errorf("sent before: want %v, got %+v", sent, held)
		}
	}
	// An agent's question says it too.
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	if list := f.agent("work", "cli", "secrets", "suspected"); !strings.Contains(list, "A real key should be changed too.") {
		t.Errorf("the agent does not say it:\n%s", list)
	}
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "")

	// Released, a string is uploaded as written again.
	f.answer(old, domain.SuspectedNotSecret)
	f.collect()
	if out := f.document("work"); !strings.Contains(out, old) || strings.Contains(out, both) {
		t.Error("the answer does not count")
	}
	for _, value := range []string{old, both, fresh, idle} {
		if strings.Contains(f.printed.String(), value) {
			t.Error("a value was printed")
		}
	}
}

// Where nothing is found the policy stays, and nothing is uploaded again.
func TestALookThroughThatFindsNothingChangesNothing(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	f.automatic()
	f.write("work", suspectedCmdRecord{"user", "w1", "p1", "01", "nothing here"})
	f.collect()
	f.run("config", "secrets.suspected", "ask")
	f.collect()
	before, err := capture.ScrubPolicyFingerprint(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if out := f.run("secrets", "suspected", "--scan-uploaded"); !strings.Contains(out, "No suspected secrets wait") || strings.Contains(out, "built again") {
		t.Errorf("%s", out)
	}
	if after, err := capture.ScrubPolicyFingerprint(f.repo); err != nil || after != before {
		t.Errorf("the policy changed: %v", err)
	}
	f.collect()
	if len(f.fake.puts) != 0 {
		t.Errorf("%d reports are sent again", len(f.fake.puts))
	}
}
