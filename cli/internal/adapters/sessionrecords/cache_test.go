package sessionrecords

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/testenv"
)

// The cache is only a shortcut: with it a reader gives exactly what it gives
// without it, and reads again whatever changed.
func TestClaudeRecordsWithCacheGiveTheSameAndReadOnlyWhatChanged(t *testing.T) {
	projects, cache := t.TempDir(), filepath.Join(t.TempDir(), "cache")
	dir := filepath.Join(projects, "-work-app")
	parent := filepath.Join(dir, "parent.jsonl")
	writeClaudeFile(t, parent,
		claudeUser("u1", "parent", "p1", 0, "/work/app", "main", "delegate"),
		claudeAssistant("a1", "parent", 1, "/work/app", "main", []any{map[string]any{"type": "tool_use", "id": "spawn-1", "name": "Agent", "input": map[string]any{}}}),
		claudeAssistant("a2", "parent", 2, "/work/app", "main", bashCall("call-1")),
		claudeUser("u2", "parent", "p1", 5, "/work/app", "main", toolResult("call-1", "[main abc1234] first")),
		"<not a session record>\n",
		claudeAssistant("a3", "parent", 6, "/work/app", "main", agentCall("wf-call", "Workflow")),
		claudeWorkflowResult("u3", "parent", 7, "wf-call", "a3", "wf_1"),
	)
	sub := filepath.Join(dir, "parent", "subagents", "agent-helper.jsonl")
	writeClaudeFile(t, sub, claudeUser("s1", "parent", "", 3, "/work/app", "main", "sub task"))
	writeClaudeFile(t, filepath.Join(dir, "parent", "subagents", "agent-helper.meta.json"), `{"toolUseId":"spawn-1"}`)
	worker := filepath.Join(dir, "parent", "subagents", "workflows", "wf_1", "agent-worker.jsonl")
	writeClaudeFile(t, worker, claudeUser("w1", "parent", "", 8, "/work/app", "main", "workflow task"))
	other := filepath.Join(dir, "other.jsonl")
	writeClaudeFile(t, other, claudeUser("o1", "other", "p1", 9, "/work/app", "main", "another session"))

	read := func(reader *ClaudeRecords) domain.SessionRecordBatch {
		t.Helper()
		batch, err := reader.ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		return batch
	}
	plain := read(NewClaudeRecords(projects))
	cached := NewClaudeRecords(projects).WithCache(cache)
	first := read(cached)
	if !reflect.DeepEqual(first, plain) {
		t.Fatalf("with a cache:\n got %+v\nwant %+v", first, plain)
	}
	// The spawning call is found through the cache as without it, and so
	// is the call that started a workflow's run.
	spawnedAt := func(batch domain.SessionRecordBatch) [2][2]string {
		t.Helper()
		helper, inRun := sessionByID(t, batch, "helper"), sessionByID(t, batch, "worker")
		return [2][2]string{{helper.SpawnItem, helper.SpawnCall}, {inRun.SpawnItem, inRun.SpawnCall}}
	}
	if got := spawnedAt(first); got != [2][2]string{{"a1", "spawn-1"}, {"a3", "wf-call"}} {
		t.Fatalf("spawned at %v", got)
	}
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 4 {
		t.Fatalf("cache entries: %v %v", entries, err)
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err != nil || (testenv.HasPermissionBits() && info.Mode().Perm() != 0o600) {
			t.Fatalf("cache entry %s: %v %v", entry.Name(), info, err)
		}
	}
	// Entries of layout 2 keep the runs a file's results name and what a
	// command's text says of where it ran and with which message; one of an
	// earlier layout holds neither and is read again.
	var kept claudeFileCache
	if !loadCache(cacheFile(cache, "claude", parent), &kept) || kept.Layout != 3 || claudeCacheLayout != 3 || kept.Version != recordCacheVersion ||
		!reflect.DeepEqual(kept.Runs, map[string]claudeRun{"wf_1": {Call: "wf-call", Record: "a3"}}) {
		t.Fatalf("the parent's cache entry: version %d, layout %d, runs %v", kept.Version, kept.Layout, kept.Runs)
	}

	// Unchanged files are answered from the cache: make them unreadable and
	// the answer is still the same.
	stamps := map[string]time.Time{}
	for _, path := range []string{parent, sub, other} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		stamps[path] = info.ModTime()
	}
	garble := func(path string) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		// Same size and time, other bytes: only a reader that goes back to the
		// file would notice.
		if err := os.WriteFile(path, make([]byte, info.Size()), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamps[path], stamps[path]); err != nil {
			t.Fatal(err)
		}
	}
	garble(parent)
	garble(other)
	if again := read(cached); !reflect.DeepEqual(again, plain) || spawnedAt(again) != spawnedAt(plain) {
		t.Fatalf("unchanged files were read again:\n got %+v\nwant %+v", again, plain)
	}

	// A file that grew is read again, the others are not.
	writeClaudeFile(t, other,
		claudeUser("o1", "other", "p1", 9, "/work/app", "main", "another session"),
		claudeUser("o2", "other", "p2", 12, "/work/app", "main", "it went on"),
	)
	grown := read(cached)
	if session := sessionByID(t, grown, "other"); len(session.Items) != 2 || session.Items[1].ID != "o2" {
		t.Fatalf("the grown session: %+v", session)
	}
	if session := sessionByID(t, grown, "parent"); len(session.Items) != 6 || len(session.Items[3].Commands) != 1 {
		t.Fatalf("the unchanged session: %+v", session)
	}
	// What could not be read is reported from the cache too.
	if len(grown.Unread) != len(plain.Unread) || len(plain.Unread) == 0 {
		t.Fatalf("unread: %+v, without a cache %+v", grown.Unread, plain.Unread)
	}

	// A cache entry that cannot be read means reading the file again.
	writeClaudeFile(t, other, claudeUser("o1", "other", "p1", 9, "/work/app", "main", "another session"))
	for _, entry := range entries {
		if err := os.WriteFile(filepath.Join(cache, entry.Name()), []byte("not a cache entry"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if session := sessionByID(t, read(cached), "other"); len(session.Items) != 1 {
		t.Fatalf("after a broken cache: %+v", session)
	}
	// Without a cache nothing is written anywhere.
	if _, err := os.Stat(filepath.Join(projects, "cache")); !os.IsNotExist(err) {
		t.Fatalf("a reader without a cache wrote one: %v", err)
	}
}
