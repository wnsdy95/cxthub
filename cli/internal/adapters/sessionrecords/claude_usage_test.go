package sessionrecords

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Every record in these tests is synthetic.

// claudeAnswer is a record of an answer of the model, with the answer's
// identifier, its model and its token usage, as Claude Code writes one record
// per content block of an answer.
func claudeAnswer(uuid, session string, second int, cwd, message, model string, usage any, content any) claudeLine {
	line := claudeAssistant(uuid, session, second, cwd, "main", content)
	body := line["message"].(map[string]any)
	if message != "" {
		body["id"] = message
	}
	if model != "" {
		body["model"] = model
	}
	if usage != nil {
		body["usage"] = usage
	}
	return line
}

func claudeTokens(output, input, cacheWrite, cacheRead any) map[string]any {
	return map[string]any{"output_tokens": output, "input_tokens": input, "cache_creation_input_tokens": cacheWrite, "cache_read_input_tokens": cacheRead,
		"cache_creation": map[string]any{"ephemeral_5m_input_tokens": 1}, "service_tier": "standard"}
}

func claudeUsageOf(session domain.RecordedSession) map[string]*domain.RecordedUsage {
	out := map[string]*domain.RecordedUsage{}
	for _, item := range session.Items {
		out[item.ID] = item.Usage
	}
	return out
}

// The usage of each answer is read from its records: which answer a record is
// of, and the four counts. A record that names no answer, a notice Claude
// Code wrote itself and a count that is not a whole number are read as no
// usage or as zero, and none of them makes the record unreadable.
func TestClaudeRecordsReadTheUsageOfEachAnswer(t *testing.T) {
	projects := t.TempDir()
	text := []any{map[string]any{"type": "text", "text": "ok"}}
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start"),
		claudeAnswer("a1", "s1", 1, "/work/app", "msg_1", "claude-test", claudeTokens(7, 3, 100, 2000), []any{map[string]any{"type": "thinking", "thinking": "..."}}),
		claudeAnswer("a2", "s1", 2, "/work/app", "msg_1", "claude-test", claudeTokens(7, 3, 100, 2000), bashCall("call-1")),
		claudeUser("u2", "s1", "p1", 3, "/work/app", "main", toolResult("call-1", "done")),
		// A total cxt wrote of a whole session names no answer.
		claudeAnswer("a3", "s1", 4, "/work/app", "", "claude-test", claudeTokens(1000000, 0, 0, 0), text),
		claudeAnswer("a4", "s1", 5, "/work/app", "msg_2", "<synthetic>", claudeTokens(0, 0, 0, 0), text),
		claudeAnswer("a5", "s1", 6, "/work/app", "msg_3", "claude-test", claudeTokens(12.5, "many", -4, 9), text),
		claudeAnswer("a6", "s1", 7, "/work/app", "msg_4", "claude-test", "not an object", text),
		claudeAnswer("a7", "s1", 8, "/work/app", "msg_5", "claude-test", nil, text),
	)
	batch := readClaude(t, projects)
	if len(batch.Unread) != 0 {
		t.Fatalf("unread: %+v", batch.Unread)
	}
	session := sessionByID(t, batch, "s1")
	if !session.UsageRead {
		t.Fatal("the usage of a Claude Code session is read")
	}
	want := map[string]*domain.RecordedUsage{
		"u1": nil, "u2": nil, "a3": nil, "a4": nil, "a6": nil, "a7": nil,
		"a1": {MessageID: "msg_1", Output: 7, Input: 3, CacheWrite: 100, CacheRead: 2000},
		"a2": {MessageID: "msg_1", Output: 7, Input: 3, CacheWrite: 100, CacheRead: 2000},
		"a5": {MessageID: "msg_3", CacheRead: 9},
	}
	if got := claudeUsageOf(session); !reflect.DeepEqual(got, want) {
		t.Fatalf("usage:\n got %+v\nwant %+v", got, want)
	}
	// The blocks of a record with usage are read as before.
	if commands := session.Items[3].Commands; len(commands) != 1 || commands[0].StartedMs != claudeMs(2) {
		t.Fatalf("the command of the answer: %+v", commands)
	}
	// The answer written as two records is counted once.
	report, records := domain.BuildSegmentReportWithRecords(domain.SegmentInputs{
		Git:      domain.GitRecords{Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main"}}},
		Sessions: batch.Sessions,
	})
	if len(report.Sessions) != 1 || len(records[0].Usage) != 1 {
		t.Fatalf("usage slots: %+v", records[0].Usage)
	}
	if slot := records[0].Usage[0]; slot.Messages != 2 || slot.Output != 7 || slot.Input != 3 || slot.CacheWrite != 100 || slot.CacheRead != 2009 || slot.FirstOrdinal != 1 || slot.LastOrdinal != 6 {
		t.Fatalf("slot: %+v", slot)
	}
}

// A sub-agent's file is a session of its own, with its own usage; the
// parent's record of the agent's result carries no usage of it.
func TestClaudeRecordsReadTheUsageOfASubSession(t *testing.T) {
	projects := t.TempDir()
	text := []any{map[string]any{"type": "text", "text": "ok"}}
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start"),
		claudeAnswer("a1", "s1", 1, "/work/app", "msg_parent", "claude-test", claudeTokens(5, 1, 0, 0), text),
	)
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1", "subagents", "agent-helper.jsonl"),
		claudeUser("h1", "s1", "", 2, "/work/app", "main", "sub task"),
		claudeAnswer("h2", "s1", 3, "/work/app", "msg_sub", "claude-test", claudeTokens(40, 2, 0, 0), text),
	)
	batch := readClaude(t, projects)
	sub := sessionByID(t, batch, "helper")
	if !sub.Sub || !sub.UsageRead || sub.Items[1].Usage == nil || sub.Items[1].Usage.Output != 40 {
		t.Fatalf("the sub-session's usage: %+v", sub)
	}
	if parent := sessionByID(t, batch, "s1"); parent.Items[1].Usage.Output != 5 {
		t.Fatalf("the parent's usage: %+v", parent.Items[1].Usage)
	}
}

// outputBySlot adds up a session's output tokens by slot of time, as the
// report of one repository counts them.
func outputBySlot(t *testing.T, batch domain.SessionRecordBatch, root, id string) map[string]int64 {
	t.Helper()
	report, records := domain.BuildSegmentReportWithRecords(domain.SegmentInputs{
		Git:      domain.GitRecords{Root: root, Worktrees: []domain.RecordedWorktree{{Root: root, Main: true, Current: "main"}}},
		Sessions: batch.Sessions,
	})
	out := map[string]int64{}
	for index, session := range report.Sessions {
		if session.ID != id {
			continue
		}
		for _, slot := range records[index].Usage {
			out[slot.At] += slot.Output
		}
	}
	return out
}

func readClaudeIn(t *testing.T, projects string, folders ...string) domain.SessionRecordBatch {
	t.Helper()
	batch, err := NewClaudeRecords(projects).ReadSessionRecords(context.Background(), domain.SessionRecordScope{Folders: folders})
	if err != nil {
		t.Fatal(err)
	}
	return batch
}

// One session file whose work went from one repository to another is read
// whole for both. Each counts every answer of it, at the same slots, so the
// server, which takes the largest of a session's repositories for each slot,
// counts each answer once and not twice.
func TestClaudeRecordsCountASessionAcrossTwoRepositoriesAlike(t *testing.T) {
	projects := t.TempDir()
	text := []any{map[string]any{"type": "text", "text": "ok"}}
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start here"),
		claudeAnswer("a1", "s1", 1, "/work/app", "msg_1", "claude-test", claudeTokens(10, 0, 0, 0), text),
		claudeUser("u2", "s1", "p2", 30, "/other/repo", "main", "go on there"),
		claudeAnswer("a2", "s1", 31, "/other/repo", "msg_2", "claude-test", claudeTokens(20, 0, 0, 0), text),
		claudeAnswer("a3", "s1", 32, "/other/repo", "msg_2", "claude-test", claudeTokens(20, 0, 0, 0), text),
	)
	here := outputBySlot(t, readClaudeIn(t, projects, "/work/app"), "/work/app", "s1")
	there := outputBySlot(t, readClaudeIn(t, projects, "/other/repo"), "/other/repo", "s1")
	want := map[string]int64{"2031-01-02T03:00:00Z": 30}
	if !reflect.DeepEqual(here, want) || !reflect.DeepEqual(there, want) {
		t.Fatalf("output by slot: here %v, there %v, want %v in each", here, there, want)
	}
}

// A session that went on from another folder is written into a file under
// each project folder, the later one beginning with a copy of earlier
// records. Where the folders are two repositories, each reads its own file:
// the copied answers are counted in both, at the same slots, and the
// largest of the two for each slot is every answer once.
func TestClaudeRecordsCountASessionFileInTwoFoldersOnce(t *testing.T) {
	projects := t.TempDir()
	text := []any{map[string]any{"type": "text", "text": "ok"}}
	// 03:00 and 03:15 are two slots; the copy keeps each record's time.
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start"),
		claudeAnswer("a1", "s1", 1, "/work/app", "msg_1", "claude-test", claudeTokens(10, 0, 0, 0), text),
		claudeAnswer("a2", "s1", 2, "/work/app", "msg_2", "claude-test", claudeTokens(20, 0, 0, 0), text),
	)
	writeClaudeFile(t, filepath.Join(projects, "-other-repo", "s1.jsonl"),
		claudeAnswer("a1", "s1", 1, "/other/repo", "msg_1", "claude-test", claudeTokens(10, 0, 0, 0), text),
		claudeAnswer("a2", "s1", 2, "/other/repo", "msg_2", "claude-test", claudeTokens(20, 0, 0, 0), text),
		claudeUser("u2", "s1", "p2", 600, "/other/repo", "main", "go on here"),
		claudeAnswer("a3", "s1", 601, "/other/repo", "msg_3", "claude-test", claudeTokens(40, 0, 0, 0), text),
		claudeAnswer("a4", "s1", 1000, "/other/repo", "msg_4", "claude-test", claudeTokens(80, 0, 0, 0), text),
	)
	here := outputBySlot(t, readClaudeIn(t, projects, "/work/app"), "/work/app", "s1")
	there := outputBySlot(t, readClaudeIn(t, projects, "/other/repo"), "/other/repo", "s1")
	if !reflect.DeepEqual(here, map[string]int64{"2031-01-02T03:00:00Z": 30}) || !reflect.DeepEqual(there, map[string]int64{"2031-01-02T03:00:00Z": 70, "2031-01-02T03:15:00Z": 80}) {
		t.Fatalf("output by slot: here %v, there %v", here, there)
	}
	largest, summed := map[string]int64{}, int64(0)
	for _, side := range []map[string]int64{here, there} {
		for at, output := range side {
			largest[at] = max(largest[at], output)
			summed += output
		}
	}
	total := int64(0)
	for _, output := range largest {
		total += output
	}
	// Every answer once: 10 + 20 + 40 + 80. Summing the repositories would
	// count the copied answers twice.
	if total != 150 || summed != 180 {
		t.Fatalf("the largest of each slot adds up to %d, the sum to %d", total, summed)
	}
	// Where both files work in one repository they are one session, and
	// each answer is counted once there too.
	both := outputBySlot(t, readClaudeIn(t, projects, "/work/app", "/other/repo"), "/work/app", "s1")
	if !reflect.DeepEqual(both, map[string]int64{"2031-01-02T03:00:00Z": 70, "2031-01-02T03:15:00Z": 80}) {
		t.Fatalf("one repository holding both folders: %v", both)
	}
}

// The Claude Code reader's cache has a layout of its own: an entry an earlier
// cxt wrote, which holds no usage, is read again from the file, while the
// version that also guards the Codex cache stays what it was.
func TestClaudeCacheOfAnEarlierLayoutIsReadAgain(t *testing.T) {
	projects, cache := t.TempDir(), t.TempDir()
	text := []any{map[string]any{"type": "text", "text": "ok"}}
	path := filepath.Join(projects, "-work-app", "s1.jsonl")
	writeClaudeFile(t, path,
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start"),
		claudeAnswer("a1", "s1", 1, "/work/app", "msg_1", "claude-test", claudeTokens(10, 1, 0, 0), text),
	)
	cached := NewClaudeRecords(projects).WithCache(cache)
	read := func() domain.RecordedSession {
		t.Helper()
		batch, err := cached.ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		return sessionByID(t, batch, "s1")
	}
	if session := read(); session.Items[1].Usage == nil || session.Items[1].Usage.Output != 10 {
		t.Fatalf("the first read: %+v", session.Items)
	}
	entry := cacheFile(cache, "claude", path)
	var kept claudeFileCache
	if !loadCache(entry, &kept) || kept.Layout != claudeCacheLayout || kept.Version != recordCacheVersion || recordCacheVersion != 3+windowsRecordCaches {
		t.Fatalf("the cache entry: version %d, layout %d", kept.Version, kept.Layout)
	}
	// An entry of the same layout is used as it is: one that holds other
	// usage than the file gives that usage.
	kept.Items[1].Usage = &domain.RecordedUsage{MessageID: "msg_1", Output: 99}
	storeCache(entry, kept)
	if session := read(); session.Items[1].Usage.Output != 99 {
		t.Fatalf("an entry of this layout was not used: %+v", session.Items[1].Usage)
	}
	// The entry an earlier cxt wrote has no layout and no usage.
	kept.Layout, kept.Items[1].Usage = 0, nil
	storeCache(entry, kept)
	if session := read(); session.Items[1].Usage == nil || session.Items[1].Usage.Output != 10 {
		t.Fatalf("an entry of an earlier layout was used: %+v", session.Items[1].Usage)
	}
	if !loadCache(entry, &kept) || kept.Layout != claudeCacheLayout || kept.Items[1].Usage == nil {
		t.Fatalf("the entry was not made again: layout %d, %+v", kept.Layout, kept.Items[1].Usage)
	}
	if strings.Contains(entry, "codex") {
		t.Fatal("the Claude entry is a Codex one")
	}
}
