package sessionrecords

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Every record in these tests is synthetic.

var testScope = domain.SessionRecordScope{Folders: []string{"/work/app", "/work/app-feature"}, Origin: "example.test/team/app"}

type claudeLine map[string]any

func claudeUser(uuid, session, prompt string, second int, cwd, branch string, content any) claudeLine {
	line := claudeLine{"type": "user", "uuid": uuid, "sessionId": session, "timestamp": claudeTime(second), "cwd": cwd, "gitBranch": branch, "message": map[string]any{"role": "user", "content": content}}
	if prompt != "" {
		line["promptId"] = prompt
	}
	return line
}

func claudeAssistant(uuid, session string, second int, cwd, branch string, content any) claudeLine {
	return claudeLine{"type": "assistant", "uuid": uuid, "sessionId": session, "timestamp": claudeTime(second), "cwd": cwd, "gitBranch": branch, "message": map[string]any{"role": "assistant", "content": content}}
}

func claudeTime(second int) string {
	return fmt.Sprintf("2031-01-02T03:%02d:%02d.500Z", second/60, second%60)
}

func claudeMs(second int) int64 {
	at, err := time.Parse(time.RFC3339Nano, claudeTime(second))
	if err != nil {
		panic(err)
	}
	return at.UnixMilli()
}

func bashCall(id string) []any {
	return []any{map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": "git commit"}}}
}

func toolResult(id string, content any) []any {
	return []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": content}}
}

func writeClaudeFile(t *testing.T, path string, lines ...any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, line := range lines {
		if raw, ok := line.(string); ok {
			out.WriteString(raw)
			continue
		}
		encoded, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(encoded)
		out.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(out.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readClaude(t *testing.T, projects string) domain.SessionRecordBatch {
	t.Helper()
	batch, err := NewClaudeRecords(projects).ReadSessionRecords(context.Background(), testScope)
	if err != nil {
		t.Fatal(err)
	}
	return batch
}

func sessionByID(t *testing.T, batch domain.SessionRecordBatch, id string) domain.RecordedSession {
	t.Helper()
	for _, session := range batch.Sessions {
		if session.ID == id {
			return session
		}
	}
	t.Fatalf("session %q was not read; got %d sessions", id, len(batch.Sessions))
	return domain.RecordedSession{}
}

func TestClaudeRecordsReadsConversationRecordsAndCommands(t *testing.T) {
	projects := t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeLine{"type": "mode", "sessionId": "s1"},
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "please commit"),
		claudeAssistant("a1", "s1", 1, "/work/app", "main", bashCall("call-1")),
		// The same call and result repeated inside a non-conversation record
		// must not be counted a second time.
		claudeLine{"type": "api-request-blob", "uuid": "blob", "timestamp": claudeTime(2), "message": map[string]any{"content": append(bashCall("call-1"), toolResult("call-1", "[main abc1234] again")...)}},
		claudeUser("u2", "s1", "p1", 9, "/work/app/pkg", "main", toolResult("call-1", "[main abc1234] change\n 1 file changed")),
		claudeAssistant("a2", "s1", 10, "/work/app/pkg", "main", []any{map[string]any{"type": "text", "text": "done abc1234"}}),
		claudeUser("u3", "s1", "p2", 20, "/work/app", "HEAD", "now detached"),
		claudeAssistant("a3", "s1", 21, "/work/app", "HEAD", bashCall("call-2")),
		claudeUser("u4", "s1", "p2", 25, "/work/app", "HEAD", toolResult("call-2", []any{
			map[string]any{"type": "text", "text": "first line"},
			map[string]any{"type": "text", "text": "def5678 at the start of a line"},
			map[string]any{"type": "image", "source": map[string]any{"data": "0000000"}},
		})),
		// A user record without a turn identifier stays in the current turn.
		claudeUser("u5", "s1", "", 30, "/work/app", "", "injected"),
	)
	batch := readClaude(t, projects)
	if len(batch.Sessions) != 1 || len(batch.Unread) != 0 {
		t.Fatalf("sessions=%d unread=%+v", len(batch.Sessions), batch.Unread)
	}
	session := sessionByID(t, batch, "s1")
	if session.Provider != domain.ProviderClaude || session.Sub || session.Scope != domain.SessionScopeFolder {
		t.Fatalf("session = %+v", session)
	}
	// The text of each call, `git commit`, is read for where it committed.
	commitHere := []domain.CommandCommit{{Folder: "/work/app", Verb: "commit"}}
	want := []domain.RecordedItem{
		{ID: "u1", Turn: "p1", AtMs: claudeMs(0), Folder: "/work/app", Branch: "main"},
		{ID: "a1", Turn: "p1", AtMs: claudeMs(1), Folder: "/work/app", Branch: "main"},
		{ID: "u2", Turn: "p1", AtMs: claudeMs(9), Folder: "/work/app/pkg", Branch: "main", Commands: []domain.RecordedCommand{
			{StartedMs: claudeMs(1), EndedMs: claudeMs(9), Folder: "/work/app", Commits: commitHere, Tokens: []string{"abc1234"}},
		}},
		{ID: "a2", Turn: "p1", AtMs: claudeMs(10), Folder: "/work/app/pkg", Branch: "main"},
		{ID: "u3", Turn: "p2", AtMs: claudeMs(20), Folder: "/work/app", Detached: true},
		{ID: "a3", Turn: "p2", AtMs: claudeMs(21), Folder: "/work/app", Detached: true},
		{ID: "u4", Turn: "p2", AtMs: claudeMs(25), Folder: "/work/app", Detached: true, Commands: []domain.RecordedCommand{
			{StartedMs: claudeMs(21), EndedMs: claudeMs(25), Folder: "/work/app", Commits: commitHere, Tokens: []string{"def5678"}},
		}},
		{ID: "u5", Turn: "p2", AtMs: claudeMs(30), Folder: "/work/app"},
	}
	if !reflect.DeepEqual(session.Items, want) {
		t.Fatalf("items:\n got %+v\nwant %+v", session.Items, want)
	}
}

func TestClaudeRecordsReadWhereABashCommandsTextTookIt(t *testing.T) {
	projects := t.TempDir()
	home := claudeHome
	claudeHome = func() string { return "/home/me" }
	t.Cleanup(func() { claudeHome = home })
	quiet := "cd /work/app-feature && git add -A && git commit -q -F - <<'EOF'\nfix: a quiet change\n\nCo-Authored-By: someone\nEOF"
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "commit in the other worktree"),
		claudeAssistant("a1", "s1", 1, "/work/app", "main", []any{map[string]any{"type": "tool_use", "id": "call-1", "name": "Bash",
			"input": map[string]any{"command": quiet, "description": "Commit quietly"}}}),
		claudeUser("u2", "s1", "p1", 3, "/work/app", "main", toolResult("call-1", "")),
		// An input that is not an object fails nothing.
		claudeAssistant("a2", "s1", 4, "/work/app", "main", []any{map[string]any{"type": "tool_use", "id": "call-2", "name": "Bash", "input": "ls"}}),
		claudeUser("u3", "s1", "p1", 5, "/work/app", "main", toolResult("call-2", "")),
		// `~` is the home folder of the user whose records these are.
		claudeAssistant("a3", "s1", 6, "/work/app", "main", []any{map[string]any{"type": "tool_use", "id": "call-3", "name": "Bash",
			"input": map[string]any{"command": "cd ~/app && git commit -q -m 'fix: at home'"}}}),
		claudeUser("u4", "s1", "p1", 7, "/work/app", "main", toolResult("call-3", "")),
	)
	session := sessionByID(t, readClaude(t, projects), "s1")
	if len(session.Items) != 7 {
		t.Fatalf("items = %+v", session.Items)
	}
	if got := session.Items[6].Commands; len(got) != 1 || !reflect.DeepEqual(got[0].Commits, []domain.CommandCommit{{Folder: "/home/me/app", Verb: "commit", Subject: "fix: at home"}}) {
		t.Fatalf("a command under the home folder: %+v", got)
	}
	got := session.Items[2].Commands
	want := []domain.RecordedCommand{{StartedMs: claudeMs(1), EndedMs: claudeMs(3), Folder: "/work/app", Moved: true, Folders: []string{"/work/app-feature"},
		Commits: []domain.CommandCommit{{Folder: "/work/app-feature", Verb: "commit", Subject: "fix: a quiet change"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands:\n got %+v\nwant %+v", got, want)
	}
	if got := session.Items[4].Commands; len(got) != 1 || got[0].Moved || got[0].Commits != nil || got[0].Folder != "/work/app" {
		t.Fatalf("a call without a readable text: %+v", got)
	}
}

func TestClaudeRecordsKeepsOnlySessionsThatWorkedInTheRepository(t *testing.T) {
	projects := t.TempDir()
	// The project folder name does not decide; the records' folders do.
	writeClaudeFile(t, filepath.Join(projects, "-somewhere-else", "visited.jsonl"),
		claudeUser("v1", "visited", "p1", 0, "/somewhere/else", "x", "start outside"),
		claudeUser("v2", "visited", "p1", 5, "/work/app-feature/pkg", "feature", "then inside"),
	)
	writeClaudeFile(t, filepath.Join(projects, "-work-app-other", "outside.jsonl"),
		claudeUser("o1", "outside", "p1", 0, "/work/app-other", "main", "a sibling folder is not inside"),
	)
	batch := readClaude(t, projects)
	if len(batch.Sessions) != 1 || batch.Sessions[0].ID != "visited" || len(batch.Sessions[0].Items) != 2 {
		t.Fatalf("sessions = %+v", batch.Sessions)
	}
}

func TestClaudeRecordsReadsSubSessionsAndTheirSpawningCall(t *testing.T) {
	projects := t.TempDir()
	dir := filepath.Join(projects, "-work-app")
	writeClaudeFile(t, filepath.Join(dir, "parent.jsonl"),
		claudeUser("u1", "parent", "p1", 0, "/work/app", "main", "delegate"),
		claudeAssistant("a1", "parent", 1, "/work/app", "main", []any{map[string]any{"type": "tool_use", "id": "spawn-1", "name": "Agent", "input": map[string]any{}}}),
		claudeAssistant("a2", "parent", 2, "/work/app", "main", []any{map[string]any{"type": "tool_use", "id": "unrelated", "name": "Read", "input": map[string]any{}}}),
	)
	writeClaudeFile(t, filepath.Join(dir, "parent", "subagents", "agent-withcall.jsonl"),
		claudeUser("s1", "parent", "", 3, "/work/app", "main", "sub task"),
	)
	writeClaudeFile(t, filepath.Join(dir, "parent", "subagents", "agent-withcall.meta.json"), `{"agentType":"general","toolUseId":"spawn-1","spawnDepth":1}`)
	writeClaudeFile(t, filepath.Join(dir, "parent", "subagents", "workflows", "review", "agent-inworkflow.jsonl"),
		claudeUser("w1", "parent", "", 4, "/work/app", "main", "workflow task"),
	)
	// Not a sub-session file: wrong name.
	writeClaudeFile(t, filepath.Join(dir, "parent", "subagents", "notes.jsonl"), claudeUser("n1", "parent", "", 5, "/work/app", "main", "x"))

	batch := readClaude(t, projects)
	if len(batch.Sessions) != 3 {
		t.Fatalf("sessions = %+v", batch.Sessions)
	}
	withCall := sessionByID(t, batch, "withcall")
	if !withCall.Sub || withCall.Parent != "parent" || withCall.SpawnItem != "a1" || withCall.FileCopies != 0 {
		t.Fatalf("sub-session with a recorded call = %+v", withCall)
	}
	inWorkflow := sessionByID(t, batch, "inworkflow")
	if !inWorkflow.Sub || inWorkflow.Parent != "parent" || inWorkflow.SpawnItem != "" {
		t.Fatalf("workflow sub-session = %+v", inWorkflow)
	}
}

func TestClaudeRecordsReadsACopiedSubSessionFileOnce(t *testing.T) {
	projects := t.TempDir()
	dir := filepath.Join(projects, "-work-app")
	original := []any{
		claudeUser("s1", "original", "", 3, "/work/app", "main", "sub task"),
		claudeAssistant("s2", "original", 4, "/work/app", "main", []any{map[string]any{"type": "text", "text": "ok"}}),
	}
	writeClaudeFile(t, filepath.Join(dir, "original.jsonl"), claudeUser("u1", "original", "p1", 0, "/work/app", "main", "go"))
	// The fork's folder sorts first, and its copy keeps the records' own
	// session identifier. The parent comes from the records, not the folder.
	writeClaudeFile(t, filepath.Join(dir, "a-fork", "subagents", "agent-shared.jsonl"), original...)
	writeClaudeFile(t, filepath.Join(dir, "original", "subagents", "agent-shared.jsonl"), original...)
	writeClaudeFile(t, filepath.Join(dir, "original", "subagents", "agent-shared.meta.json"), `{"toolUseId":"missing-call"}`)
	// Another parent with an agent of the same name is a different session.
	writeClaudeFile(t, filepath.Join(dir, "other", "subagents", "agent-shared.jsonl"), claudeUser("x1", "other", "", 9, "/work/app", "main", "different"))

	batch := readClaude(t, projects)
	var subs []domain.RecordedSession
	for _, session := range batch.Sessions {
		if session.Sub {
			subs = append(subs, session)
		}
	}
	if len(subs) != 2 {
		t.Fatalf("sub-sessions = %+v", subs)
	}
	for _, sub := range subs {
		switch sub.Parent {
		case "original":
			if sub.ID != "shared" || sub.FileCopies != 1 || len(sub.Items) != 2 || sub.SpawnItem != "" {
				t.Fatalf("copied sub-session = %+v", sub)
			}
		case "other":
			if sub.FileCopies != 0 || len(sub.Items) != 1 {
				t.Fatalf("other sub-session = %+v", sub)
			}
		default:
			t.Fatalf("unexpected parent %q", sub.Parent)
		}
	}
}

func TestClaudeRecordsLeavesCopiedConversationForTheRulesToCountOnce(t *testing.T) {
	projects := t.TempDir()
	dir := filepath.Join(projects, "-work-app")
	shared := func(session string) []any {
		// A fork copies records with their identifiers and rewrites only the
		// session identifier.
		return []any{
			claudeUser("m1", session, "p1", 0, "/work/app", "main", "start"),
			claudeAssistant("m2", session, 1, "/work/app", "main", bashCall("call-1")),
			claudeUser("m3", session, "p1", 5, "/work/app", "main", toolResult("call-1", "[main aaaaaaa] before the fork")),
		}
	}
	writeClaudeFile(t, filepath.Join(dir, "original.jsonl"), append(shared("original"), claudeUser("m4", "original", "p2", 10, "/work/app", "main", "continue"))...)
	writeClaudeFile(t, filepath.Join(dir, "fork.jsonl"), append(shared("fork"), claudeUser("f1", "fork", "p9", 60, "/work/app", "main", "branch off"))...)

	batch := readClaude(t, projects)
	report := domain.BuildSegmentReport(domain.SegmentInputs{
		Git: domain.GitRecords{
			Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main"}},
			Commits:   []domain.RecordedCommit{{SHA: strings.Repeat("a", 40), CreatedSec: claudeMs(3) / 1000}},
		},
		Sessions: batch.Sessions,
	})
	for _, session := range report.Sessions {
		switch session.ID {
		case "original":
			if session.Records != 4 || session.CopiedRecords != 0 || len(session.Segments) != 1 {
				t.Fatalf("original = %+v", session)
			}
		case "fork":
			if session.Records != 1 || session.CopiedRecords != 3 || len(session.Segments) != 0 || !reflect.DeepEqual(session.CopiedFrom, []string{"original"}) {
				t.Fatalf("fork = %+v", session)
			}
		}
	}
	if report.Summary.CopiedRecords != 3 || report.Summary.LinkedCommits != 1 || report.Summary.CommitsWithOneSession != 1 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestClaudeRecordsReportsWhatItCouldNotRead(t *testing.T) {
	projects := t.TempDir()
	dir := filepath.Join(projects, "-work-app")
	writeClaudeFile(t, filepath.Join(dir, "partly.jsonl"),
		claudeUser("u1", "partly", "p1", 0, "/work/app", "main", "fine"),
		"{this line is not JSON}\n",
		claudeLine{"type": "user", "sessionId": "partly", "timestamp": claudeTime(2), "cwd": "/work/app"},
		claudeLine{"type": "assistant", "uuid": "a9", "sessionId": "partly", "timestamp": "yesterday", "cwd": "/work/app"},
		// A record whose fields changed type cannot be decoded either.
		`{"type":"user","uuid":"u9","timestamp":12345}`+"\n",
		claudeUser("u2", "partly", "p1", 5, "/work/app", "main", "still fine"),
		// A last line without its newline is still being written.
		`{"type":"user","uuid":"u3","timestamp":"`+claudeTime(6)+`","cwd":"/work/app"`,
	)
	// Nothing in this file can be read, so it cannot be placed in any
	// repository. It is reported rather than passed over.
	writeClaudeFile(t, filepath.Join(projects, "-unknown", "newformat.jsonl"), "<session format=\"2\">\n", "</session>\n")
	// Readable records place this session outside the repository.
	writeClaudeFile(t, filepath.Join(projects, "-elsewhere", "elsewhere.jsonl"),
		claudeUser("e1", "elsewhere", "p1", 0, "/elsewhere", "main", "other project"),
		"{broken}\n",
	)
	batch := readClaude(t, projects)
	if got := sessionByID(t, batch, "partly").Items; len(got) != 2 || got[0].ID != "u1" || got[1].ID != "u2" {
		t.Fatalf("readable records = %+v", got)
	}
	want := []domain.UnreadSessionRecord{
		{Provider: domain.ProviderClaude, Source: filepath.Join(projects, "-unknown", "newformat.jsonl"), Reason: "2 line(s) could not be decoded as session records, first at line 1"},
		{Provider: domain.ProviderClaude, Source: filepath.Join(dir, "partly.jsonl"), Reason: "2 line(s) could not be decoded as session records, first at line 2"},
		{Provider: domain.ProviderClaude, Source: filepath.Join(dir, "partly.jsonl"), Reason: "2 conversation record(s) have no readable identifier or time"},
	}
	if !reflect.DeepEqual(batch.Unread, want) {
		t.Fatalf("unread:\n got %+v\nwant %+v", batch.Unread, want)
	}
}

func TestClaudeRecordsCountsARepeatedRecordOnceWithinAFile(t *testing.T) {
	projects := t.TempDir()
	line := claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "once")
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), line, line)
	if items := sessionByID(t, readClaude(t, projects), "s1").Items; len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
}

func TestClaudeRecordsWithoutASessionFolderOrWhenCancelled(t *testing.T) {
	if batch := readClaude(t, filepath.Join(t.TempDir(), "missing")); len(batch.Sessions) != 0 || len(batch.Unread) != 0 {
		t.Fatalf("missing folder = %+v", batch)
	}
	projects := t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "x"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewClaudeRecords(projects).ReadSessionRecords(ctx, testScope); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read: %v", err)
	}
}

func agentCall(id, name string) []any {
	return []any{map[string]any{"type": "tool_use", "id": id, "name": name, "input": map[string]any{}}}
}

// claudeWorkflowResult is the record of a workflow call's result: it names
// the call's record and the run the workflow started.
func claudeWorkflowResult(uuid, session string, second int, call, callRecord, run string) claudeLine {
	line := claudeUser(uuid, session, "", second, "/work/app", "main", toolResult(call, "Workflow started"))
	line["sourceToolAssistantUUID"] = callRecord
	line["toolUseResult"] = map[string]any{"status": "async_launched", "runId": run, "taskId": "w-task"}
	return line
}

// splitClaudeSession writes one session in the files of two project
// folders, as Claude Code leaves a session that went on from another working
// folder: the second file begins with a copy of the first one's last
// records, then holds its own. The second file is in the folder whose name
// sorts first. Its own records spawn a sub-agent, whose file sits under the
// first folder, and start a workflow, whose run's sub-session sits under the
// second.
func splitClaudeSession(t *testing.T, projects string) (first, second string) {
	t.Helper()
	first, second = filepath.Join(projects, "-work", "s1.jsonl"), filepath.Join(projects, "-home", "s1.jsonl")
	copied := []any{
		claudeUser("u2", "s1", "p1", 2, "/work/app", "main", "go on"),
		claudeAssistant("a2", "s1", 3, "/work/app", "main", []any{map[string]any{"type": "text", "text": "ok"}}),
	}
	writeClaudeFile(t, first, append([]any{
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start"),
		claudeAssistant("a1", "s1", 1, "/work/app", "main", agentCall("spawn-early", "Agent")),
	}, copied...)...)
	writeClaudeFile(t, second, append(copied,
		claudeUser("u3", "s1", "p2", 10, "/home", "", "continue from home"),
		claudeAssistant("a3", "s1", 11, "/home", "", agentCall("wf-call", "Workflow")),
		claudeWorkflowResult("u4", "s1", 12, "wf-call", "a3", "wf_1"),
		claudeAssistant("a4", "s1", 13, "/work/app", "main", agentCall("spawn-late", "Agent")),
		// A later result naming the same run does not move its start.
		claudeWorkflowResult("u5", "s1", 14, "other-call", "a4", "wf_1"),
		// The tool writes what some tools returned as plain text.
		claudeLine{"type": "user", "uuid": "u6", "sessionId": "s1", "timestamp": claudeTime(15), "cwd": "/work/app", "gitBranch": "main",
			"message": map[string]any{"role": "user", "content": toolResult("call-x", "Error: refused")}, "toolUseResult": "Error: refused", "sourceToolAssistantUUID": 7},
	)...)
	writeClaudeFile(t, filepath.Join(projects, "-work", "s1", "subagents", "agent-early.jsonl"), claudeUser("e1", "s1", "", 1, "/work/app", "main", "early task"))
	writeClaudeFile(t, filepath.Join(projects, "-work", "s1", "subagents", "agent-early.meta.json"), `{"toolUseId":"spawn-early"}`)
	writeClaudeFile(t, filepath.Join(projects, "-work", "s1", "subagents", "agent-late.jsonl"), claudeUser("l1", "s1", "", 13, "/work/app", "main", "late task"))
	writeClaudeFile(t, filepath.Join(projects, "-work", "s1", "subagents", "agent-late.meta.json"), `{"toolUseId":"spawn-late"}`)
	writeClaudeFile(t, filepath.Join(projects, "-home", "s1", "subagents", "workflows", "wf_1", "agent-worker.jsonl"), claudeUser("w1", "s1", "", 12, "/work/app", "main", "workflow task"))
	writeClaudeFile(t, filepath.Join(projects, "-home", "s1", "subagents", "workflows", "wf_1", "agent-worker.meta.json"), `{"agentType":"worker","inWorkflowRun":true}`)
	return first, second
}

// One session written into the files of two project folders is read as one
// session: the records of both in time order, each copy once, and what
// either file says of its calls and runs.
func TestClaudeRecordsReadOneSessionFromTheFilesOfTwoFolders(t *testing.T) {
	projects := t.TempDir()
	first, second := splitClaudeSession(t, projects)
	batch := readClaude(t, projects)
	if len(batch.Unread) != 0 {
		t.Fatalf("unread: %+v", batch.Unread)
	}
	var parents []domain.RecordedSession
	for _, session := range batch.Sessions {
		if session.ID == "s1" {
			parents = append(parents, session)
		}
	}
	if len(parents) != 1 {
		t.Fatalf("%d sessions named s1", len(parents))
	}
	parent := parents[0]
	var ids []string
	for _, item := range parent.Items {
		ids = append(ids, item.ID)
	}
	if !reflect.DeepEqual(ids, []string{"u1", "a1", "u2", "a2", "u3", "a3", "u4", "a4", "u5", "u6"}) {
		t.Fatalf("records: %v", ids)
	}
	// The file with the earlier records is read first, whatever its folder's name.
	if parent.Source != first || !reflect.DeepEqual(parent.Continued, []string{second}) {
		t.Fatalf("files: %s then %v", parent.Source, parent.Continued)
	}
	spawned := map[string][2]string{}
	for _, session := range batch.Sessions {
		if session.Sub {
			spawned[session.ID] = [2]string{session.SpawnItem, session.SpawnCall}
		}
	}
	want := map[string][2]string{"early": {"a1", "spawn-early"}, "late": {"a4", "spawn-late"}, "worker": {"a3", "wf-call"}}
	if !reflect.DeepEqual(spawned, want) {
		t.Fatalf("spawn points: %v", spawned)
	}

	// The report places every child at its call, and names the call.
	report, records := domain.BuildSegmentReportWithRecords(domain.SegmentInputs{
		Git:      domain.GitRecords{Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main"}}},
		Sessions: batch.Sessions,
	})
	calls := map[string]string{}
	for _, spawn := range report.Spawns {
		if spawn.Rule != domain.SpawnPointToolCall {
			t.Fatalf("spawn of %s by %s", spawn.Child, spawn.Rule)
		}
		calls[spawn.Child] = spawn.CallID
	}
	if !reflect.DeepEqual(calls, map[string]string{"early": "spawn-early", "late": "spawn-late", "worker": "wf-call"}) {
		t.Fatalf("calls: %v", calls)
	}
	sessions := 0
	for index, session := range report.Sessions {
		if session.ID == "s1" {
			sessions++
			if session.Records != 10 || records[index].Source != first || !reflect.DeepEqual(records[index].Continued, []string{second}) {
				t.Fatalf("report of s1: %d records, files %s %v", session.Records, records[index].Source, records[index].Continued)
			}
		}
	}
	if sessions != 1 {
		t.Fatalf("the report holds s1 %d times", sessions)
	}
}

// A workflow's sub-session is linked to the call that started the run whose
// folder holds it. Without a recorded run, or when the run's result names no
// call record, it is placed by time as before.
func TestClaudeRecordsLinkAWorkflowSubSessionToItsRun(t *testing.T) {
	projects := t.TempDir()
	dir := filepath.Join(projects, "-work-app")
	writeClaudeFile(t, filepath.Join(dir, "parent.jsonl"),
		claudeUser("u1", "parent", "p1", 0, "/work/app", "main", "run the review"),
		claudeAssistant("a1", "parent", 1, "/work/app", "main", agentCall("wf-call", "Workflow")),
		claudeWorkflowResult("u2", "parent", 2, "wf-call", "a1", "wf_run"),
		claudeAssistant("a2", "parent", 3, "/work/app", "main", agentCall("wf-other", "Workflow")),
		claudeWorkflowResult("u3", "parent", 4, "wf-other", "", "wf_unnamed"),
	)
	for _, run := range []string{"wf_run", "wf_unnamed", "wf_unknown"} {
		writeClaudeFile(t, filepath.Join(dir, "parent", "subagents", "workflows", run, "agent-"+run+".jsonl"), claudeUser("w-"+run, "parent", "", 5, "/work/app", "main", "task"))
	}
	batch := readClaude(t, projects)
	if len(batch.Unread) != 0 {
		t.Fatalf("unread: %+v", batch.Unread)
	}
	for run, want := range map[string][2]string{"wf_run": {"a1", "wf-call"}, "wf_unnamed": {}, "wf_unknown": {}} {
		session := sessionByID(t, batch, run)
		if got := [2]string{session.SpawnItem, session.SpawnCall}; got != want {
			t.Errorf("%s: spawned at %v", run, got)
		}
	}
}

// claudeItemsOf lists a session's records as id@folder:branch:turn.
func claudeItemsOf(session domain.RecordedSession) []string {
	var out []string
	for _, item := range session.Items {
		out = append(out, item.ID+"@"+item.Folder+":"+item.Branch+":"+item.Turn)
	}
	return out
}

// A session that went on from another folder before anything was compacted
// begins its new file with a copy of its very first record. The copy carries
// the new folder, branch and turn; the record stays the original's whatever
// the folders are named, and the session stays in the repository it was made
// in.
func TestClaudeRecordsKeepTheOriginalOfACopyFromTheFirstRecord(t *testing.T) {
	text := []any{map[string]any{"type": "text", "text": "ok"}}
	original := []any{
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start"),
		claudeAssistant("a1", "s1", 1, "/work/app", "main", text),
	}
	copies := func(cwd, branch string) []any {
		return []any{claudeUser("u1", "s1", "p9", 0, cwd, branch, "start"), claudeAssistant("a1", "s1", 1, cwd, branch, text)}
	}
	t.Run("in a folder outside the repository", func(t *testing.T) {
		projects := t.TempDir()
		writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), original...)
		// '-home' sorts before '-work-app'.
		writeClaudeFile(t, filepath.Join(projects, "-home", "s1.jsonl"), append(copies("/home", ""), claudeUser("u2", "s1", "p10", 10, "/home", "", "go on"))...)
		session := sessionByID(t, readClaude(t, projects), "s1")
		if got := claudeItemsOf(session); !reflect.DeepEqual(got, []string{"u1@/work/app:main:p1", "a1@/work/app:main:p1"}) {
			t.Fatalf("records %v", got)
		}
	})
	t.Run("in a folder inside the repository", func(t *testing.T) {
		projects := t.TempDir()
		first := filepath.Join(projects, "-work-app", "s1.jsonl")
		writeClaudeFile(t, first, original...)
		// '-work-app-feature' sorts before '-work-app/'.
		second := filepath.Join(projects, "-work-app-feature", "s1.jsonl")
		writeClaudeFile(t, second, append(copies("/work/app-feature", "feature"), claudeUser("u2", "s1", "p10", 10, "/work/app-feature", "feature", "go on"))...)
		// The records decide before the files' times: the original may be
		// touched after the copy was made.
		later := time.Date(2031, 1, 2, 4, 0, 0, 0, time.UTC)
		if err := os.Chtimes(first, later, later); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(second, later.Add(-time.Hour), later.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		session := sessionByID(t, readClaude(t, projects), "s1")
		if got := claudeItemsOf(session); !reflect.DeepEqual(got, []string{"u1@/work/app:main:p1", "a1@/work/app:main:p1", "u2@/work/app-feature:feature:p10"}) {
			t.Fatalf("records %v", got)
		}
		if session.Source != first || !reflect.DeepEqual(session.Continued, []string{second}) {
			t.Fatalf("files %s then %v", session.Source, session.Continued)
		}
	})
	t.Run("before the new file holds a record of its own", func(t *testing.T) {
		projects := t.TempDir()
		first, second := filepath.Join(projects, "-work-app", "s1.jsonl"), filepath.Join(projects, "-work-app-feature", "s1.jsonl")
		writeClaudeFile(t, first, original...)
		writeClaudeFile(t, second, copies("/work/app-feature", "feature")...)
		// The copy was written after the file it copies.
		earlier := time.Date(2031, 1, 2, 3, 0, 0, 0, time.UTC)
		if err := os.Chtimes(first, earlier, earlier); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(second, earlier.Add(time.Hour), earlier.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		session := sessionByID(t, readClaude(t, projects), "s1")
		if got := claudeItemsOf(session); !reflect.DeepEqual(got, []string{"u1@/work/app:main:p1", "a1@/work/app:main:p1"}) || session.Source != first {
			t.Fatalf("records %v from %s", got, session.Source)
		}
	})
}

// The files of one session are read as one only where they hold work in the
// repository: a file whose records name only folders outside it stays out,
// as it did when every file was read on its own, so neither repository gets
// the other's part of the session.
func TestClaudeRecordsReadOnlyTheFilesOfASessionThatWorkInTheRepository(t *testing.T) {
	projects := t.TempDir()
	here, there := filepath.Join(projects, "-work-app", "s1.jsonl"), filepath.Join(projects, "-other-repo", "s1.jsonl")
	writeClaudeFile(t, here,
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start"),
		claudeAssistant("a1", "s1", 1, "/work/app", "main", []any{map[string]any{"type": "text", "text": "ok"}}),
	)
	writeClaudeFile(t, there,
		claudeAssistant("a1", "s1", 1, "/other/repo", "trunk", []any{map[string]any{"type": "text", "text": "ok"}}),
		claudeUser("u2", "s1", "p2", 10, "/other/repo", "trunk", "work on the other repository"),
		claudeAssistant("a2", "s1", 11, "/other/repo", "trunk", []any{map[string]any{"type": "text", "text": "done"}}),
	)
	session := sessionByID(t, readClaude(t, projects), "s1")
	if got := claudeItemsOf(session); !reflect.DeepEqual(got, []string{"u1@/work/app:main:p1", "a1@/work/app:main:p1"}) || session.Source != here || len(session.Continued) != 0 {
		t.Fatalf("here: %v from %s and %v", got, session.Source, session.Continued)
	}
	other, err := NewClaudeRecords(projects).ReadSessionRecords(context.Background(), domain.SessionRecordScope{Folders: []string{"/other/repo"}})
	if err != nil {
		t.Fatal(err)
	}
	session = sessionByID(t, other, "s1")
	if got := claudeItemsOf(session); !reflect.DeepEqual(got, []string{"a1@/other/repo:trunk:", "u2@/other/repo:trunk:p2", "a2@/other/repo:trunk:p2"}) || session.Source != there || len(session.Continued) != 0 {
		t.Fatalf("there: %v from %s and %v", got, session.Source, session.Continued)
	}
}

// Files of one session whose own records alternate in time are merged by
// time, each file's own order kept.
func TestClaudeRecordsMergeTheFilesOfASessionByTime(t *testing.T) {
	projects := t.TempDir()
	text := []any{map[string]any{"type": "text", "text": "ok"}}
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start"),
		claudeAssistant("a1", "s1", 1, "/work/app", "main", text),
		claudeUser("u3", "s1", "p3", 5, "/work/app", "main", "here again"),
		claudeAssistant("a3", "s1", 6, "/work/app", "main", text),
	)
	writeClaudeFile(t, filepath.Join(projects, "-work-app-feature", "s1.jsonl"),
		claudeAssistant("a1", "s1", 1, "/work/app-feature", "feature", text),
		claudeUser("u2", "s1", "p2", 3, "/work/app-feature", "feature", "there"),
		claudeAssistant("a2", "s1", 4, "/work/app-feature", "feature", text),
		claudeUser("u4", "s1", "p4", 8, "/work/app-feature", "feature", "there again"),
	)
	session := sessionByID(t, readClaude(t, projects), "s1")
	var ids []string
	for _, item := range session.Items {
		ids = append(ids, item.ID)
	}
	if !reflect.DeepEqual(ids, []string{"u1", "a1", "u2", "a2", "u3", "a3", "u4"}) {
		t.Fatalf("records %v", ids)
	}
}

// A workflow run that two files of one session name is the one the earlier
// file names: a later result cannot move where its sub-sessions were spawned.
func TestClaudeRecordsTakeARunFromTheEarlierFile(t *testing.T) {
	projects := t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "review"),
		claudeAssistant("a1", "s1", 1, "/work/app", "main", agentCall("wf-early", "Workflow")),
		claudeWorkflowResult("u2", "s1", 2, "wf-early", "a1", "wf_1"),
	)
	writeClaudeFile(t, filepath.Join(projects, "-work-app-feature", "s1.jsonl"),
		claudeUser("u5", "s1", "p5", 10, "/work/app-feature", "feature", "again"),
		claudeAssistant("a5", "s1", 11, "/work/app-feature", "feature", agentCall("wf-late", "Workflow")),
		claudeWorkflowResult("u6", "s1", 12, "wf-late", "a5", "wf_1"),
	)
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1", "subagents", "workflows", "wf_1", "agent-worker.jsonl"), claudeUser("w1", "s1", "", 3, "/work/app", "main", "task"))
	worker := sessionByID(t, readClaude(t, projects), "worker")
	if worker.SpawnItem != "a1" || worker.SpawnCall != "wf-early" {
		t.Fatalf("spawned at %s by %s", worker.SpawnItem, worker.SpawnCall)
	}
}
