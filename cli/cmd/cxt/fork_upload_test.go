package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// codexForkTest is a Codex home as Codex 0.171 to 0.180 keep it, for the
// tables cxt reads.
type codexForkTest struct {
	*suspectedCmdFixture
	home, state, history string
	resumed              int
}

func newCodexForkTest(t *testing.T, pages bool) *codexForkTest {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 program not available")
	}
	f := &codexForkTest{suspectedCmdFixture: newSuspectedCmdFixture(t)}
	t.Setenv("CODEX_HOME", "")
	f.home = filepath.Join(f.base, "home", ".codex")
	if err := os.MkdirAll(f.home, 0o700); err != nil {
		t.Fatal(err)
	}
	f.state, f.history = filepath.Join(f.home, "state_5.sqlite"), filepath.Join(f.home, "thread_history_1.sqlite")
	f.sql(f.state, `CREATE TABLE threads (id TEXT PRIMARY KEY, cwd TEXT NOT NULL, git_origin_url TEXT, created_at_ms INTEGER, history_mode TEXT NOT NULL DEFAULT 'legacy', title TEXT NOT NULL DEFAULT '');
CREATE TABLE thread_spawn_edges (parent_thread_id TEXT NOT NULL, child_thread_id TEXT NOT NULL PRIMARY KEY, status TEXT NOT NULL);`)
	if pages {
		f.makeHistory()
	}
	return f
}

func (f *codexForkTest) makeHistory() {
	f.sql(f.history, `CREATE TABLE thread_items (thread_id TEXT NOT NULL, turn_id TEXT NOT NULL, item_id TEXT NOT NULL, rollout_ordinal INTEGER NOT NULL, created_at_ms INTEGER NOT NULL,
 item_json TEXT NOT NULL, item_type TEXT NOT NULL DEFAULT '', updated_at_ordinal INTEGER NOT NULL DEFAULT 0, started_at_ms INTEGER, completed_at_ms INTEGER, PRIMARY KEY (thread_id, turn_id, item_id));
CREATE INDEX idx_thread_items_updated_page ON thread_items(thread_id, updated_at_ordinal);`)
}

func (f *codexForkTest) sql(database, script string) {
	f.t.Helper()
	cmd := exec.Command("sqlite3", database)
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("sqlite3: %v\n%s", err, out)
	}
}

func sqlText(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

// addMessage adds what the person says at a line of the thread's file, a
// minute for each line after the thread began.
func (f *codexForkTest) addMessage(thread, turn, id string, line int, text string) {
	f.t.Helper()
	body, err := json.Marshal(map[string]any{"type": "userMessage", "id": id, "content": []any{map[string]any{"type": "text", "text": text}}})
	if err != nil {
		f.t.Fatal(err)
	}
	at := int64(1925089200000) + int64(line)*60000
	f.sql(f.history, fmt.Sprintf("INSERT INTO thread_items VALUES (%s,%s,%s,%d,%d,%s,'userMessage',%d,NULL,%d);", sqlText(thread), sqlText(turn), sqlText(id), line, at, sqlText(string(body)), line, at))
}

// resume does to a session file what "codex resume" does with one message and
// one command that commits: it keeps the thread in the mode the file names,
// lists the items of a paginated one, and writes a legacy one to the file
// alone. The records are those a real Codex writes, cut to what is read.
func (f *codexForkTest) resume(path string) (id, sha string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.repo, "made.txt"), []byte(path), 0o600); err != nil {
		f.t.Fatal(err)
	}
	f.resumed++
	turn := fmt.Sprintf("new-turn-%d", f.resumed)
	f.t.Setenv("GIT_AUTHOR_DATE", fmt.Sprintf("2031-01-02T0%d:00:00Z", 4+f.resumed))
	f.t.Setenv("GIT_COMMITTER_DATE", fmt.Sprintf("2031-01-02T0%d:00:00Z", 4+f.resumed))
	mainTestGit(f.t, f.repo, "add", "made.txt")
	mainTestGit(f.t, f.repo, "commit", "-m", "made in codex")
	head, err := exec.Command("git", "-C", f.repo, "rev-parse", "HEAD").Output()
	if err != nil {
		f.t.Fatal(err)
	}
	sha = strings.TrimSpace(string(head))
	when, err := exec.Command("git", "-C", f.repo, "show", "-s", "--format=%ct", "HEAD").Output()
	if err != nil {
		f.t.Fatal(err)
	}
	var seconds int64
	if _, err := fmt.Sscan(string(when), &seconds); err != nil {
		f.t.Fatal(err)
	}
	printed := "[main " + sha[:7] + "] made in codex\n 1 file changed, 1 insertion(+)\n"

	raw := string(mustRead(f.t, path))
	var insert strings.Builder
	mode, lines := "legacy", 0
	for _, text := range strings.Split(strings.TrimSpace(raw), "\n") {
		var line struct {
			Type    string `json:"type"`
			Ordinal *int   `json:"ordinal"`
			Payload struct {
				ID          string `json:"id"`
				HistoryMode string `json:"history_mode"`
				Type        string `json:"type"`
				TurnID      string `json:"turn_id"`
				ThreadID    string `json:"thread_id"`
				At          int64  `json:"completed_at_ms"`
				Item        map[string]any
			} `json:"payload"`
		}
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			f.t.Fatal(err)
		}
		if line.Type == "session_meta" {
			id = line.Payload.ID
			if line.Payload.HistoryMode != "" {
				mode = line.Payload.HistoryMode
			}
		}
		if mode == "paginated" && (line.Ordinal == nil || *line.Ordinal != lines) {
			f.t.Fatalf("line %d of a paginated file is not numbered so: %s", lines, text)
		}
		if mode == "paginated" && line.Payload.Type == "item_completed" {
			item := line.Payload.Item
			kind := item["type"].(string)
			item["type"] = strings.ToLower(kind[:1]) + kind[1:]
			if content, ok := item["content"].([]any); ok && kind == "AgentMessage" {
				item["text"] = content[0].(map[string]any)["text"]
				delete(item, "content")
			}
			if content, ok := item["content_items"]; ok {
				item["contentItems"] = content
			}
			body, _ := json.Marshal(item)
			fmt.Fprintf(&insert, "INSERT INTO thread_items VALUES (%s,%s,%s,%d,%d,%s,%s,%d,NULL,%d);\n", sqlText(line.Payload.ThreadID), sqlText(line.Payload.TurnID), sqlText(item["id"].(string)), lines, line.Payload.At,
				sqlText(string(body)), sqlText(item["type"].(string)), lines, line.Payload.At)
		}
		lines++
	}
	f.sql(f.state, fmt.Sprintf("INSERT INTO threads VALUES (%s,%s,NULL,%d,%s,'');", sqlText(id), sqlText(f.repo), seconds*1000-9000, sqlText(mode)))
	if mode == "paginated" {
		for index, item := range []map[string]any{
			{"type": "userMessage", "id": "new-1", "content": []any{map[string]any{"type": "text", "text": "commit it in codex"}}},
			{"type": "commandExecution", "id": "new-2", "command": "git commit", "cwd": f.repo, "status": "completed", "aggregatedOutput": printed, "exitCode": 0},
			{"type": "agentMessage", "id": "new-3", "text": "done in codex"},
		} {
			body, _ := json.Marshal(item)
			fmt.Fprintf(&insert, "INSERT INTO thread_items VALUES (%s,%s,%s,%d,%d,%s,%s,%d,%d,%d);\n", sqlText(id), sqlText(turn), sqlText(item["id"].(string)), lines+index, seconds*1000-2000+int64(index)*1000,
				sqlText(string(body)), sqlText(item["type"].(string)), lines+index, seconds*1000-1000, seconds*1000+500)
		}
		f.sql(f.history, insert.String())
		return id, sha
	}
	stamp := func(offset int64) string {
		return time.UnixMilli(seconds*1000 + offset).UTC().Format("2006-01-02T15:04:05.000Z")
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	arguments, _ := json.Marshal(map[string]any{"cmd": "git commit"})
	for _, line := range []struct {
		at      int64
		kind    string
		payload map[string]any
	}{
		{-3000, "event_msg", map[string]any{"type": "task_started", "turn_id": turn}},
		{-3000, "response_item", map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "<environment_context>not said by anyone</environment_context>"}}}},
		{-3000, "world_state", map[string]any{"full": true}},
		{-3000, "turn_context", map[string]any{"turn_id": turn, "cwd": f.repo}},
		{-2000, "response_item", map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "commit it in codex"}}}},
		{-2000, "event_msg", map[string]any{"type": "user_message", "message": "commit it in codex", "images": []any{}, "local_images": []any{}}},
		{-1000, "response_item", map[string]any{"type": "function_call", "name": "exec_command", "arguments": string(arguments), "call_id": "new-2"}},
		{-1000, "token_usage_record", map[string]any{"turn_id": turn}},
		{500, "response_item", map[string]any{"type": "function_call_output", "call_id": "new-2", "output": "Chunk ID: 418bd5\nWall time: 0.0000 seconds\nProcess exited with code 0\nOriginal token count: 16\nOutput:\n" + printed}},
		{900, "event_msg", map[string]any{"type": "agent_message", "message": "done in codex"}},
		{900, "response_item", map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "done in codex"}}}},
		{900, "event_msg", map[string]any{"type": "task_complete", "turn_id": turn}},
	} {
		raw, _ := json.Marshal(map[string]any{"timestamp": stamp(line.at), "type": line.kind, "payload": line.payload})
		if _, err := file.Write(append(raw, '\n')); err != nil {
			f.t.Fatal(err)
		}
	}
	return id, sha
}

func (f *codexForkTest) fork(provider, session, at string) string {
	f.t.Helper()
	var result domain.SessionForkResult
	if err := json.Unmarshal([]byte(f.run("fork", provider, session, "--at", at, "--to", "codex", "--json")), &result); err != nil || result.SessionPath == "" {
		f.t.Fatalf("fork: %v %+v", err, result)
	}
	return result.SessionPath
}

// A session continued in Codex is uploaded with the commit made in it: the
// whole way from the fork to what the server holds. A Codex that lists its
// threads' items is given a session whose items it lists; for one that does
// not, and for the sessions cxt 0.5.0 wrote, the session's file is read.
func TestAForkedCodexSessionIsUploadedWithItsCommit(t *testing.T) {
	for name, test := range map[string]struct{ pages, listed bool }{
		"a Codex that lists items":              {pages: true, listed: true},
		"a Codex without a history database":    {},
		"a session cxt 0.5.0 wrote, read later": {listed: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCodexForkTest(t, test.pages)
			const caveat, harness = "<local-command-caveat>Caveat: written by the tool.</local-command-caveat>", "<command-name>/clear</command-name>\n<command-message>clear</command-message>\n<command-args></command-args>"
			f.write("cleared", suspectedCmdRecord{"user", "c1", "p1", "01", caveat}, suspectedCmdRecord{"user", "c2", "p1", "02", harness},
				suspectedCmdRecord{"user", "c3", "p2", "03", "plan the parser"}, suspectedCmdRecord{"assistant", "c4", "", "04", []any{map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "ls"}}}},
				suspectedCmdRecord{"user", "c5", "p2", "05", []any{map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "one-file"}}}, suspectedCmdRecord{"assistant", "c6", "", "06", "it is planned"})
			f.run("push")
			var forked domain.SessionForkResult
			if err := json.Unmarshal([]byte(f.run("fork", "claude", "cleared", "--to", "codex", "--json")), &forked); err != nil || forked.SessionPath == "" {
				t.Fatalf("fork: %v %+v", err, forked)
			}
			if raw := string(mustRead(t, forked.SessionPath)); !strings.Contains(raw, "local-command-caveat") {
				t.Error("the agent is not given what its predecessor was")
			}
			if test.listed && !test.pages {
				f.makeHistory()
			}
			id, sha := f.resume(forked.SessionPath)
			if out := f.run("push"); strings.Contains(out, "older rollout file") {
				t.Errorf("push: %s", out)
			}
			var body domain.AnchoredSessionBody
			if err := json.Unmarshal([]byte(f.fake.held[id]), &body); err != nil {
				t.Fatalf("the forked session is not on the server: %v", err)
			}
			if body.Commands != 1 || len(body.Segments) != 1 || len(body.Segments[0].Commits) != 1 || body.Segments[0].Commits[0].SHA != sha || body.CopiedRecords != 0 {
				t.Fatalf("report = %+v", body)
			}
			document := f.document(id)
			for _, want := range []string{"plan the parser", "one-file", "it is planned", "commit it in codex", "git commit", "done in codex"} {
				if strings.Count(document, want) < 1 {
					t.Errorf("no %q in the uploaded conversation:\n%s", want, document)
				}
			}
			for _, wrong := range []string{"local-command-caveat", "command-name", "environment_context"} {
				if strings.Contains(document, wrong) {
					t.Errorf("%q is uploaded as part of the conversation:\n%s", wrong, document)
				}
			}

			// A fork of the fork, from Codex to Codex, is another session: its
			// copied part is its own, and the commit is not claimed again.
			second, commit := f.resume(f.fork("codex", id, sha))
			f.run("push")
			if err := json.Unmarshal([]byte(f.fake.held[second]), &body); err != nil {
				t.Fatalf("the fork of the fork is not on the server: %v", err)
			}
			commits := []string{}
			for _, segment := range body.Segments {
				for _, each := range segment.Commits {
					commits = append(commits, each.SHA)
				}
			}
			if len(commits) != 1 || commits[0] != commit || body.CopiedRecords != 0 {
				t.Fatalf("fork of the fork: commits %v (made %s), %+v", commits, commit, body)
			}
			if document := f.document(second); !strings.Contains(document, "plan the parser") || strings.Count(document, `"commit it in codex"`) != 2 {
				t.Errorf("fork of the fork:\n%s", document)
			}
		})
	}
}
