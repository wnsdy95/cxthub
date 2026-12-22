package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// TestMeasureSuspectedStep times what secrets.suspected ask adds to an
// upload, on synthetic sessions and against a local server. It runs only when
// CXT_MEASURE_SUSPECTED is "sessions,sub-agents of each,megabytes of each
// session" (a sub-agent has a quarter of that).
func TestMeasureSuspectedStep(t *testing.T) {
	asked := strings.Split(os.Getenv("CXT_MEASURE_SUSPECTED"), ",")
	if len(asked) != 3 {
		t.Skip("set CXT_MEASURE_SUSPECTED to sessions,sub-agents,megabytes")
	}
	sessions, _ := strconv.Atoi(asked[0])
	subs, _ := strconv.Atoi(asked[1])
	megabytes, _ := strconv.Atoi(asked[2])
	f := newSuspectedCmdFixture(t)
	random := rand.New(rand.NewSource(7))
	words := strings.Fields("the run reads every record of the session and sends its conversation in parts while the server verifies each document internal/adapters/capture/scrubber.go TestSessionKeepsEverySegment_AfterCommit 2f1c9a7e5b3d4e8f9a0123456789abcdef012345 func return error /home/person/work/app/web/src/index.tsx DATABASE_HOST=localhost")
	text := func(n int) string {
		var b strings.Builder
		for b.Len() < n {
			b.WriteString(words[random.Intn(len(words))])
			b.WriteByte(" \n"[random.Intn(8)/7])
		}
		return b.String()
	}
	total, made := 0, 0
	write := func(path, session, id string, from, bytes int) int {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		written, index := 0, from
		for ; written < bytes; index++ {
			body := text(3000)
			if index%400 == 7 || from > 0 && index == from {
				made++
				body += "\nSERVICE_" + "TOKEN=" + suspectedCmdValue(fmt.Sprint("measure ", made), 32)
			}
			content := any(body)
			if index%2 == 1 {
				content = []any{map[string]any{"type": "tool_result", "tool_use_id": fmt.Sprint("c", index), "content": body}}
			}
			at := time.Date(2031, 1, 2, 4, 0, 0, 0, time.UTC).Add(time.Duration(index) * time.Second)
			raw, err := json.Marshal(map[string]any{"type": "user", "uuid": fmt.Sprintf("%s-%d", id, index), "sessionId": session, "timestamp": at.Format(time.RFC3339Nano),
				"cwd": f.repo, "gitBranch": "main", "message": map[string]any{"content": content}})
			if err != nil {
				t.Fatal(err)
			}
			n, err := file.Write(append(raw, '\n'))
			if err != nil {
				t.Fatal(err)
			}
			written += n
		}
		total += written
		return index
	}
	next := 0
	for s := range sessions {
		id := fmt.Sprintf("long%d", s)
		next = write(filepath.Join(f.projects, id+".jsonl"), id, id, 0, megabytes<<20)
		for sub := range subs {
			name := fmt.Sprintf("agent-%d-%d", s, sub)
			write(filepath.Join(f.projects, id, "subagents", name+".jsonl"), id, name, 0, megabytes<<18)
		}
	}
	timed := func(what string, do func()) {
		t.Helper()
		began := time.Now()
		do()
		t.Logf("%-68s %6.2f s", what, time.Since(began).Seconds())
	}
	enable := func() {
		path := filepath.Join(f.repo, ".git", "cxt", "collector-v1.json")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var state domain.CollectorState
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		state.EnabledAt = "2030-01-01T00:00:00Z"
		moved, _ := json.Marshal(state)
		if err := os.WriteFile(path, moved, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d sessions, %d sub-agents, %.0f MB, %d suspected strings", sessions, sessions*subs, float64(total)/(1<<20), made)
	last := fmt.Sprintf("long%d", sessions-1)
	grow := func() { next = write(filepath.Join(f.projects, last+".jsonl"), last, last, next, 200<<10) }
	f.run("push") // the disk cache, and the server's copy of every document
	f.collect()
	enable()
	f.collect()
	grow()
	timed("off: collector, one session went on by 200 KB, with a new string", f.collect)
	timed("off: cxt push, every session", func() { f.run("push") })
	if os.Getenv("CXT_MEASURE_BEFORE") != "" {
		return
	}
	timed("cxt config secrets.suspected ask", func() { f.run("config", "secrets.suspected", "ask") })
	grow()
	timed("on: collector, one session went on by 200 KB, with a new string", f.collect)
	grow()
	timed("on: again", f.collect)
	timed("on: collector, nothing new", f.collect)
	timed("on: cxt push, every session", func() { f.run("push") })
	timed("cxt secrets suspected", func() { f.run("secrets", "suspected") })
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		timed("hook "+event, func() { _ = runHookEntry([]string{"cxt", "hook", "--provider", "claude", "--event", event}) })
	}
	var list string
	timed("cxt secrets suspected, by an agent", func() { list = f.agent(last, "cli", "secrets", "suspected") })
	call := suspectedCalls(t, list)[0]
	timed("collector, the question open, nothing new", f.collect)
	f.pick(last, call, "Mask on")
	timed("collector, one answered: masked", f.collect)
	f.pick(last, suspectedCalls(t, f.agent(last, "cli", "secrets", "suspected"))[0], "Not a secret")
	timed("collector, one answered: not a secret", f.collect)
	raw, _ := os.ReadFile(filepath.Join(f.repo, ".git", "cxt", "suspected-v1.json"))
	t.Logf("state %d KB", len(raw)>>10)
}
