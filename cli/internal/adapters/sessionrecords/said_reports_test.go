package sessionrecords

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// marksEachWay reads the files of a projects folder in every way there is, and
// tells where the marks of session id are not want: whole, narrowed, and
// through a cache with the last line of the session's own file by line.
func marksEachWay(t *testing.T, name, projects string, scope domain.SessionRecordScope, id, want string) {
	t.Helper()
	check := func(way string, reader *ClaudeRecords) {
		t.Helper()
		batch, err := reader.ReadSessionRecords(context.Background(), scope)
		if err != nil {
			t.Fatal(err)
		}
		if got := marksOf(t, batch, scope, id); got != want {
			t.Errorf("%s, %s: %q, want %q", name, way, got, want)
		}
	}
	check("whole", NewClaudeRecords(projects))
	check("narrowed", NewClaudeRecords(projects).Narrowed())
	path := filepath.Join(projects, "-work", "s1.jsonl")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cached := NewClaudeRecords(projects).WithCache(t.TempDir())
	lines := strings.SplitAfter(string(content), "\n")
	for index := range lines {
		if err := os.WriteFile(path, []byte(strings.Join(lines[:index+1], "")), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := cached.ReadSessionRecords(context.Background(), scope); err != nil {
			t.Fatal(err)
		}
	}
	check("line by line through the cache", cached)
	check("from the cache", cached)
}

// with is the line with one field more.
func with(line claudeLine, field string, value any) claudeLine {
	line = maps.Clone(line)
	line[field] = value
	return line
}

// callOf is a call of a tool with its input.
func callOf(id, name string, input map[string]any) []any {
	return []any{map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}}
}

func notice(task, call string) string {
	return "<task-notification>\n<task-id>" + task + "</task-id>\n<tool-use-id>" + call + "</tool-use-id>\n<status>completed</status>\n<result>what it found</result>\n</task-notification>"
}

// What a sub-agent, or a task in the background, reports in a turn was said
// from when that began on, however it arrives.
func TestClaudeReportsCountFromWhenTheirWorkBegan(t *testing.T) {
	user := func(id, turn string, second int, content any) claudeLine {
		return claudeUser(id, "s1", turn, second, "/work/app", "main", content)
	}
	agent := func(id string, second int, content any) claudeLine {
		return claudeAssistant(id, "s1", second, "/work/app", "main", content)
	}
	returned := func(id, turn string, second int, call string, result map[string]any) claudeLine {
		return with(user(id, turn, second, toolResult(call, "done")), "toolUseResult", result)
	}
	attached := func(second int, text string) claudeLine {
		line := queuedAttachment(second, "")
		line["attachment"] = map[string]any{"type": "queued_command", "prompt": text}
		return line
	}
	// The first turn begins a sub-agent, a command and a workflow, which all go
	// on in the background, and the second has nothing to do with them.
	begun := []any{user("u1", "p1", 0, "begin"),
		agent("a1", 2, callOf("agent-1", "Agent", map[string]any{"prompt": "look"})), returned("r1", "p1", 3, "agent-1", map[string]any{"status": "async_launched", "agentId": "helper"}),
		agent("a2", 5, bashCall("bash-1")), returned("r2", "p1", 6, "bash-1", map[string]any{"backgroundTaskId": "b1"}),
		agent("a3", 7, callOf("flow-1", "Workflow", nil)), with(returned("r3", "p1", 8, "flow-1", map[string]any{"status": "async_launched", "taskId": "w1", "runId": "wf_1"}), "sourceToolAssistantUUID", "a3"),
		user("u2", "p2", 20, "go on")}
	last := user("u9", "p9", 90, "more")
	for _, tc := range []struct {
		name  string
		lines []any
		want  string
	}{
		{"none", []any{user("u3", "p3", 30, "and on")}, "0@0 7@20 8@30 9@90"},
		{"asked for with TaskOutput", []any{user("u3", "p3", 30, "ask"), agent("a4", 31, callOf("ask-1", "TaskOutput", map[string]any{"task_id": "helper"})), user("r4", "p3", 32, toolResult("ask-1", "what it found"))}, "0@0 7@2 11@90"},
		{"asked for under the names before", []any{user("u3", "p3", 30, "ask"), agent("a4", 31, callOf("ask-1", "AgentOutputTool", map[string]any{"agentId": "helper"})), user("r4", "p3", 32, toolResult("ask-1", "what it found"))}, "0@0 7@2 11@90"},
		{"the answer comes in the next turn", []any{user("u3", "p3", 30, "ask"), agent("a4", 31, callOf("ask-1", "TaskOutput", map[string]any{"task_id": "helper"})), user("r4", "p4", 40, toolResult("ask-1", "what it found"))}, "0@0 7@2 11@90"},
		{"a command's output", []any{user("u3", "p3", 30, "ask"), agent("a4", 31, callOf("ask-1", "BashOutput", map[string]any{"bash_id": "b1"})), user("r4", "p3", 32, toolResult("ask-1", "ok"))}, "0@0 7@5 11@90"},
		{"a task nobody knows", []any{user("u3", "p3", 30, "ask"), agent("a4", 31, callOf("ask-1", "TaskOutput", map[string]any{"task_id": "other"})), user("r4", "p3", 32, toolResult("ask-1", "ok"))}, "11@90"},
		{"no task named", []any{user("u3", "p3", 30, "ask"), agent("a4", 31, callOf("ask-1", "TaskOutput", nil)), user("r4", "p3", 32, toolResult("ask-1", "ok"))}, "11@90"},
		{"a notice in a turn", []any{user("u3", "p3", 30, "go on"), attached(35, notice("helper", "agent-1")), user("r4", "p3", 36, toolResult("c", "x"))}, "0@0 7@2 10@90"},
		{"a notice that begins a turn", []any{user("u3", "p3", 30, notice("helper", "agent-1"))}, "0@0 7@2 9@90"},
		{"notices among other words", []any{user("u3", "p3", 30, []any{map[string]any{"type": "text", "text": "Two are done."}, map[string]any{"type": "text", "text": notice("b1", "bash-1") + "\n" + notice("helper", "agent-1")}})}, "0@0 7@2 9@90"},
		{"a notice of a command", []any{user("u3", "p3", 30, notice("b1", "bash-1"))}, "0@0 7@5 9@90"},
		{"a notice of a workflow", []any{user("u3", "p3", 30, notice("w1", "flow-1"))}, "0@0 7@7 9@90"},
		{"a notice that names its task alone", []any{user("u3", "p3", 30, strings.ReplaceAll(notice("b1", ""), "tool-use-id", "none"))}, "0@0 7@5 9@90"},
		{"a notice of a call nobody knows", []any{user("u3", "p3", 30, notice("other", "call-9"))}, "9@90"},
		{"a message of the sub-agent", []any{with(user("u3", "p3", 30, "what it found"), "origin", map[string]any{"kind": "peer", "from": "helper", "senderTaskId": "helper"})}, "0@0 7@2 9@90"},
		{"a sub-agent that went on", []any{user("u3", "p3", 30, "ask"), agent("a4", 31, callOf("agent-2", "Agent", map[string]any{"resume": "helper"})), returned("r4", "p3", 40, "agent-2", map[string]any{"status": "completed", "agentId": "helper"})}, "0@0 7@4 11@90"},
		{"one whose session is not here", []any{user("u3", "p3", 30, "ask"), agent("a4", 31, callOf("agent-2", "Agent", nil)), returned("r4", "p3", 40, "agent-2", map[string]any{"status": "completed", "agentId": "gone"})}, "11@90"},
		{"a call that began none", []any{user("u3", "p3", 30, "ask"), agent("a4", 31, callOf("agent-2", "Agent", nil)), user("r4", "p3", 32, toolResult("agent-2", "no such agent"))}, "0@0 7@20 8@30 11@90"},
	} {
		projects := t.TempDir()
		writeClaudeFile(t, filepath.Join(projects, "-work", "s1.jsonl"), append(append(append([]any{}, begun...), tc.lines...), last)...)
		sub := filepath.Join(projects, "-work", "s1", "subagents", "agent-helper")
		writeClaudeFile(t, sub+".jsonl", claudeUser("v1", "s1", "p1", 4, "/work/app", "main", "look"))
		writeClaudeFile(t, sub+".meta.json", `{"toolUseId":"agent-1"}`)
		writeClaudeFile(t, filepath.Join(projects, "-work", "s1", "subagents", "workflows", "wf_1", "agent-worker.jsonl"), claudeUser("w1", "s1", "p1", 9, "/work/app", "main", "look"))
		marksEachWay(t, tc.name, projects, testScope, "s1", tc.want)
	}
}

// A report of a sub-agent that was in another repository is about that one,
// also when it comes through a sub-agent that was not.
func TestClaudeReportsFromAnotherRepositoryAreClosed(t *testing.T) {
	scope, home := saidPlaces(t)
	for _, tc := range []struct {
		name string
		// first and second are where the sub-agent was, and below where the
		// one was that it began.
		first, second, below string
		want                 string
	}{
		{"in this repository", "/app", "/side", "", "0@0 1@1 3@30"},
		{"also in a folder of none", "/plain", "/app", "", "0@0 1@1 3@30"},
		{"only in a folder of none", "/plain", "/plain", "", "0@0 1@1 3@30"},
		{"also in another repository", "/app", "/other/pkg", "", "3@30"},
		{"only in another repository", "/other", "/other/pkg", "", "3@30"},
		{"one it began, here", "/app", "/app", "/app", "0@0 1@1 3@30"},
		{"one it began, there", "/app", "/app", "/other", "3@30"},
	} {
		for _, by := range []string{"meta", "run"} {
			projects := t.TempDir()
			subagents := filepath.Join(projects, "-work", "s1", "subagents")
			spawn := claudeAssistant("a1", "s1", 1, home+"/app", "main", agentCall("spawn-1", map[string]string{"meta": "Agent", "run": "Workflow"}[by]))
			result := claudeUser("r1", "s1", "p1", 20, home+"/app", "main", toolResult("spawn-1", "what it found"))
			path := filepath.Join(subagents, "agent-helper.jsonl")
			if by == "run" {
				path = filepath.Join(subagents, "workflows", "wf_1", "agent-helper.jsonl")
				result["toolUseResult"], result["sourceToolAssistantUUID"] = map[string]any{"runId": "wf_1"}, "a1"
			} else {
				writeClaudeFile(t, filepath.Join(subagents, "agent-helper.meta.json"), `{"toolUseId":"spawn-1"}`)
			}
			writeClaudeFile(t, filepath.Join(projects, "-work", "s1.jsonl"), claudeUser("u0", "s1", "p0", 0, home+"/app", "main", "begin"), with(spawn, "promptId", "p1"), result, claudeUser("u2", "s1", "p2", 30, home+"/app", "main", "more"))
			helper := []any{claudeUser("v1", "s1", "p1", 2, home+tc.first, "main", "look")}
			if tc.below != "" {
				helper = append(helper, claudeAssistant("v2", "s1", 3, home+tc.first, "main", agentCall("spawn-2", "Agent")), claudeUser("v3", "s1", "p1", 9, home+tc.first, "main", toolResult("spawn-2", "what it found")))
				writeClaudeFile(t, filepath.Join(subagents, "agent-below.jsonl"), claudeUser("x1", "s1", "p1", 4, home+tc.below, "main", "look there"))
				writeClaudeFile(t, filepath.Join(subagents, "agent-below.meta.json"), `{"toolUseId":"spawn-2"}`)
			}
			writeClaudeFile(t, path, append(helper, claudeUser("v4", "s1", "p1", 10, home+tc.second, "main", "look on"))...)
			marksEachWay(t, tc.name+", by "+by, projects, scope, "s1", tc.want)
		}
	}
}

// CXTHub's own tools answer with what was said in earlier sessions. Such an
// answer does not close its turn: a server that shows a part before it is
// pushed leaves the answer out of it, and cxt tells agents to use these tools.
func TestTurnsThatReadEarlierSessionsStayOpen(t *testing.T) {
	for _, tool := range []string{"mcp__cxthub__session_read", "mcp__cxthub__session_search", "Read"} {
		projects := t.TempDir()
		writeClaudeFile(t, filepath.Join(projects, "-work", "s1.jsonl"), claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "begin"),
			with(claudeAssistant("a1", "s1", 20, "/work/app", "main", agentCall("ask-1", tool)), "promptId", "p2"), claudeUser("r1", "s1", "p2", 21, "/work/app", "main", toolResult("ask-1", "what was said")),
			claudeUser("u3", "s1", "p3", 30, "/work/app", "main", "more"))
		marksEachWay(t, tool, projects, testScope, "s1", "0@0 1@20 3@30")
	}
}

// A Codex thread hears from another one in the items of its calls, which hold
// the last message of each thread they name.
func TestCodexReportsCountFromWhenTheirThreadBegan(t *testing.T) {
	scope, home := saidPlaces(t)
	scope.Origin = testScope.Origin
	at := func(second int) int64 { return claudeMs(second) }
	call := func(tool string, receivers ...string) map[string]any {
		return map[string]any{"type": "collabAgentToolCall", "tool": tool, "senderThreadId": "lead", "receiverThreadIds": receivers, "status": "completed"}
	}
	for _, tc := range []struct {
		name string
		item map[string]any
		want string
	}{
		{"a message", messageBody("agentMessage"), "0@0 2@20 3@30 4@40"},
		{"it waits for one that began here", call("wait", "worker"), "0@0 2@5 4@40"},
		{"it closes one that began here", call("closeAgent", "worker"), "0@0 2@5 4@40"},
		{"it waits for two", call("wait", "late", "worker"), "0@0 2@5 4@40"},
		{"it begins one", call("spawnAgent", "there"), "0@0 2@20 3@30 4@40"},
		{"it waits for one that was in another repository", call("wait", "there"), "4@40"},
		{"it waits for one that heard from that one", call("wait", "middle"), "4@40"},
		{"it waits for one that is not here", call("wait", "gone"), "4@40"},
		{"it waits for none", call("wait"), "0@0 2@20 3@30 4@40"},
		{"it waits for itself", call("wait", "lead"), "4@40"},
		{"it reads an earlier session", map[string]any{"type": "mcpToolCall", "server": "cxthub", "tool": "session_read", "status": "completed"}, "0@0 2@20 3@30 4@40"},
	} {
		d := newCodexTestDatabases(t)
		var threads, items strings.Builder
		for _, thread := range []struct {
			id, folder string
			second     int
		}{{"lead", "/app", 0}, {"worker", "/app", 5}, {"late", "/app", 25}, {"there", "/app", 6}, {"middle", "/app", 7}} {
			fmt.Fprintf(&threads, "INSERT INTO threads (id, cwd, git_origin_url, created_at_ms, history_mode) VALUES (%s, %s, NULL, %d, 'paginated');\n", sqlQuote(thread.id), sqlQuote(home+thread.folder), at(thread.second))
		}
		add := func(thread, turn, item string, second int, body map[string]any) {
			items.WriteString(d.upsert(thread, turn, item, at(second), nil, nil, body))
		}
		add("worker", "w1", "i1", 5, messageBody("userMessage"))
		add("late", "l1", "i1", 25, messageBody("userMessage"))
		items.WriteString(d.upsert("there", "e1", "i1", at(8), at(8), at(8), commandBody(home+"/other", "")))
		add("middle", "b1", "i1", 9, map[string]any{"type": "collabAgentToolCall", "tool": "wait", "senderThreadId": "middle", "receiverThreadIds": []string{"there"}, "status": "completed"})
		add("lead", "t1", "i1", 0, messageBody("userMessage"))
		add("lead", "t1", "i2", 1, call("spawnAgent", "worker"))
		add("lead", "t2", "i1", 20, messageBody("userMessage"))
		add("lead", "t3", "i1", 30, tc.item)
		add("lead", "t4", "i1", 40, messageBody("userMessage"))
		d.write(d.state, threads.String())
		d.write(d.history, items.String())
		cache := t.TempDir()
		for _, way := range []string{"without a cache", "with one", "from the cache"} {
			reader := NewCodexRecords(d.home, testNormalize)
			if way != "without a cache" {
				reader = reader.WithCache(cache)
			}
			batch, err := reader.ReadSessionRecords(context.Background(), scope)
			if err != nil || len(batch.Unread) != 0 {
				t.Fatalf("%s: %v %v", tc.name, err, batch.Unread)
			}
			if got := marksOf(t, batch, scope, "lead"); got != tc.want {
				t.Errorf("%s, %s: %q, want %q", tc.name, way, got, tc.want)
			}
		}
	}
}
