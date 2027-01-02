package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A session with a person is told at its start, and another at its next prompt,
// that the uploads have failed for hours: once for as long as they fail.
func TestASessionIsToldThatTheUploadsFail(t *testing.T) {
	f := newSuspectedCmdFixture(t)
	const person, other = "0b0b0b0b-0000-7000-8000-000000000001", "0b0b0b0b-0000-7000-8000-000000000002"
	files, now := gitctx.NewCollectorFiles(), time.Date(2031, 1, 2, 4, 0, 0, 0, time.UTC)
	state := domain.CollectorState{Version: domain.CollectorStateVersion, EnabledAt: now.Format(time.RFC3339Nano)}
	ran := func(after time.Duration, failed string) {
		t.Helper()
		now = now.Add(after)
		state.RunEnded(domain.CollectorRun{At: now.Format(time.RFC3339Nano), Error: failed})
		if err := files.SaveCollectorState(context.Background(), f.repo, state); err != nil {
			t.Fatal(err)
		}
	}
	say := func(provider domain.ProviderKind, id string, start bool) string {
		line, done := uploadsFailingHookLine(context.Background(), provider, f.repo, id, start)
		if (line == "") != (done == nil) {
			t.Fatalf("a line %q with told %v", line, done != nil)
		}
		if done != nil {
			done()
		}
		return line
	}
	told := func(id string, start bool) bool { return say(domain.ProviderClaude, id, start) != "" }

	if told(person, true) {
		t.Error("told before any run")
	}
	ran(0, "synthetic status 500 with synthetic-detail")
	ran(time.Hour, "synthetic status 500 with synthetic-detail")
	if told(person, true) {
		t.Error("told after an hour")
	}
	ran(2*time.Hour, "synthetic status 500 with synthetic-detail")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "sdk-cli")
	if told(person, true) {
		t.Error("a run without a person is told")
	}
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "")
	line := say(domain.ProviderClaude, person, false)
	if !strings.Contains(line, "since 2031-01-02 04:00 UTC") || strings.Contains(line, "synthetic-detail") {
		t.Errorf("the line: %q", line)
	}
	if told(person, false) || !told(person, true) || !told(other, true) || told(other, false) {
		t.Error("a prompt repeats it, or a start does not say it")
	}
	ran(time.Hour, "synthetic status 500")
	if told(person, false) {
		t.Error("told again while it goes on")
	}
	ran(time.Hour, "")
	if told(person, true) {
		t.Error("told after a run that ended well")
	}
	ran(time.Hour, "synthetic status 500")
	ran(4*time.Hour, "synthetic status 500")
	if !told(person, false) {
		t.Error("not told that it fails anew")
	}

	day := filepath.Join(f.base, "home", ".codex", "sessions", "2031", "01", "02")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	const typed, program = "0c0c0c0c-0000-7000-8000-000000000001", "0c0c0c0c-0000-7000-8000-000000000002"
	for id, source := range map[string]string{typed: `"cli"`, program: `"exec"`} {
		meta := `{"type":"session_meta","payload":{"id":"` + id + `","source":` + source + `}}` + "\n"
		if err := os.WriteFile(filepath.Join(day, "rollout-2031-01-02T04-00-00-"+id+".jsonl"), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if say(domain.ProviderCodex, typed, false) == "" || say(domain.ProviderCodex, program, true) != "" {
		t.Error("the wrong Codex sessions are told")
	}

	f.run("config", "segments.auto", "off")
	if told(person, true) {
		t.Error("told with automatic upload turned off")
	}
	f.run("config", "segments.auto", "on")
	t.Setenv("CXT_REMOTE", "")
	if told(person, true) {
		t.Error("told without a server")
	}
}
