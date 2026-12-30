package sessionrecords

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// atOnceLines are the lines of a made-up session file, from random: records
// with commands and their results, calls, runs and written files, copies of
// earlier records, queued messages, other attachments, blank lines, lines
// that cannot be read, titles, questions for the session's title with their
// answers, and records without a time. ids are the records.
func atOnceLines(random *rand.Rand, prefix string, count int) (lines, ids []string) {
	var open, asked []string
	for number := 0; number < count; number++ {
		id := fmt.Sprintf("%s-%d", prefix, number)
		record := map[string]any{"type": "user", "uuid": id, "sessionId": "session-1", "timestamp": fmt.Sprintf("2031-01-02T03:%02d:%02d.000Z", number/60%60, number%60),
			"cwd": []string{"/work/app", "/work/app/pkg"}[random.Intn(2)], "gitBranch": []string{"main", "HEAD"}[random.Intn(2)]}
		listed := true
		switch random.Intn(14) {
		case 0, 1, 2:
			call := "call-" + id
			open = append(open, call)
			record["type"] = "assistant"
			record["message"] = map[string]any{"role": "assistant", "id": "m" + id, "model": "synthetic", "usage": map[string]any{"input_tokens": number, "output_tokens": 2}, "content": []any{
				map[string]any{"type": "text", "text": strings.Repeat("said ", random.Intn(40))},
				map[string]any{"type": "tool_use", "id": call, "name": []string{"Bash", "Bash", "Write", "Task", "TaskOutput", "mcp__x__session_read"}[random.Intn(6)], "input": map[string]any{"command": "cd pkg && git commit -m x", "file_path": "/work/app/a.go", "task_id": "task-1"}},
			}}
		case 3, 4, 5:
			call := "none"
			if len(open) > 0 {
				call = open[random.Intn(len(open))]
			}
			record["promptId"] = "p" + id
			record["sourceToolAssistantUUID"] = id
			record["toolUseResult"] = map[string]any{"runId": []string{"", "run-1", "run-2"}[random.Intn(3)], []string{"agentId", "taskId", "backgroundTaskId"}[random.Intn(3)]: []string{"", "task-1", "task-2"}[random.Intn(3)]}
			record["message"] = map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": call, "content": fmt.Sprintf("[main %07x] done %s", 0xabc0000+number, strings.Repeat("é out\n", random.Intn(60)))}}}
		case 6:
			record["type"] = "attachment"
			record["attachment"] = map[string]any{"type": []string{"queued_command", "file"}[random.Intn(2)], "prompt": "queued " + id + []string{"", notice("task-1", "call-r-1")}[random.Intn(2)]}
			listed = false
		case 7:
			if len(lines) == 0 {
				continue
			}
			// A line written twice.
			lines = append(lines, lines[random.Intn(len(lines))])
			continue
		case 8:
			lines = append(lines, []string{"\n", "  \r\n", "not a record\n", "{\"type\":\"user\"\n", "{\"type\":7}\n", "[]\n"}[random.Intn(6)])
			continue
		case 9:
			record["timestamp"] = "soon"
			record["message"] = map[string]any{"role": "user", "content": "without a time"}
			listed = false
		case 10:
			title := []any{"Title " + id, "Title", "", 7}[random.Intn(4)]
			record = map[string]any{"type": []string{"custom-title", "ai-title"}[random.Intn(2)], "customTitle": title, "aiTitle": title, "sessionId": "session-1"}
			listed = false
		case 11:
			asked = append(asked, "ask-"+id)
			record["type"] = "assistant"
			record["message"] = map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": "ask-" + id, "name": claudeGetSessionTool, "input": map[string]any{}}}}
		case 12:
			call := "none"
			if len(asked) > 0 {
				call = asked[random.Intn(len(asked))]
			}
			record["message"] = map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": call, "content": namesSession("session_01Synthetic", "Shown "+id)}}}
		default:
			record["promptId"] = "p" + id
			record["entrypoint"] = "cli"
			record["message"] = map[string]any{"role": "user", "content": "asked " + id}
		}
		raw, err := json.Marshal(record)
		if err != nil {
			panic(err)
		}
		lines = append(lines, string(raw)+"\n")
		if listed {
			ids = append(ids, id)
		}
	}
	return lines, ids
}

// Decoding the lines several at a time gives what reading them one after
// another gives, wherever the windows cut the file.
func TestClaudeFileAtOnceReadsWhatLineByLineReads(t *testing.T) {
	random := rand.New(rand.NewSource(3))
	path := filepath.Join(t.TempDir(), "session-1.jsonl")
	commands, runs, reports, bad, titles := 0, 0, 0, 0, map[string]bool{}
	for round := 0; round < 150; round++ {
		lines, ids := atOnceLines(random, "r", random.Intn(60))
		raw := strings.Join(lines, "")
		if round%3 == 0 {
			// A line still being written.
			raw += `{"type":"user","uuid":"late"`
		}
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		wanted := map[string]struct{}{}
		for _, id := range ids {
			if random.Intn(2) == 0 {
				wanted["call-"+id] = struct{}{}
			}
		}
		want := readClaudeFile(path, wanted, false)
		want.end = claudeEnd{}
		for _, item := range want.items {
			commands += len(item.Commands)
		}
		runs, reports, bad = runs+len(want.runs), reports+len(want.reports), bad+want.badLines+want.badEntries
		kind, _, _ := strings.Cut(want.titles.Named.Text, " ")
		titles[kind] = true
		for _, size := range []int{1, 97, 1000, 1 << 20} {
			got := readClaudeFileInWindows(path, wanted, NewClaudeLineIndex(), size)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("round %d, windows of %d:\n%+v\nline by line:\n%+v", round, size, got, want)
			}
		}
	}
	if commands == 0 || runs == 0 || reports == 0 || bad == 0 || !titles["Title"] || !titles["Shown"] {
		t.Fatalf("the files held %d commands, %d runs, %d reports, %d unread lines, titles %v", commands, runs, reports, bad, titles)
	}
}

func TestClaudeFileAtOnceSaysWhatCannotBeOpened(t *testing.T) {
	if file := readClaudeFileAtOnce(filepath.Join(t.TempDir(), "gone.jsonl"), nil, nil); file.openErr == nil {
		t.Fatal("a file that is not there was read")
	}
}

// Converting the parts beside each other, with or without what the record
// reader remembered of the lines, gives the events and counts of a read in
// turn; also from a file that went on after it was remembered.
func TestClaudeContentAtOnceGivesTheSameEvents(t *testing.T) {
	random := rand.New(rand.NewSource(5))
	dir := t.TempDir()
	root := suspectedReadRoot(t)
	ctx := context.Background()
	many := 0
	for round := 0; round < 60; round++ {
		first, second := filepath.Join(dir, "a", "session-1.jsonl"), filepath.Join(dir, "b", "session-1.jsonl")
		oneLines, oneIDs := atOnceLines(random, "one", 5+random.Intn(60))
		twoLines, twoIDs := atOnceLines(random, "two", random.Intn(30))
		// The second file begins with a copy, as the tool writes it.
		twoLines = append(append([]string{}, oneLines[:len(oneLines)/2]...), twoLines...)
		writeClaudeContent(t, first, oneLines...)
		writeClaudeContent(t, second, twoLines...)
		index := NewClaudeLineIndex()
		readClaudeFileAtOnce(first, nil, index)
		readClaudeFileAtOnce(second, nil, index)
		if len(index.files) != 2 {
			t.Fatalf("%d files are remembered, want 2", len(index.files))
		}
		if round%2 == 1 {
			more, moreIDs := atOnceLines(random, "more", 10)
			file, err := os.OpenFile(second, os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteString(strings.Join(more, "")); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			twoIDs = append(twoIDs, moreIDs...)
		}
		ids := append(append([]string{}, oneIDs...), twoIDs...)
		if len(ids) == 0 {
			continue
		}
		records := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: first, Continued: []string{second}}
		read := func(reader *ClaudeContent, ids []string) domain.SessionPartsRead {
			reader.partBytes = 2000
			parts, err := reader.WithoutPatternScrub().ReadSessionParts(ctx, root, records, ids, domain.SessionPartResume{})
			if err != nil {
				t.Fatal(err)
			}
			// What a part leaves behind is not given by a read at once.
			for index := range parts.Parts {
				parts.Parts[index].Envelope, parts.Parts[index].Token = domain.Envelope{}, ""
			}
			return parts
		}
		want := read(NewClaudeContent(), ids)
		many = max(many, len(want.Parts))
		if got := read(NewClaudeContent().ReadingAtOnce(), ids); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: at once:\n%+v\nin turn:\n%+v", round, got, want)
		}
		if got := read(NewClaudeContent().ReadingAtOnce().WithLineIndex(index), ids); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: with the lines remembered:\n%+v\nin turn:\n%+v", round, got, want)
		}
		if got := read(NewClaudeContent().ReadingAtOnce().WithLineIndex(index), append([]string{"gone"}, ids...)); !reflect.DeepEqual(got.Missing, []string{"gone"}) {
			t.Fatalf("round %d: missing %v", round, got.Missing)
		}
	}
	if many < 4 {
		t.Fatalf("no conversation had more than %d parts", many)
	}
}
