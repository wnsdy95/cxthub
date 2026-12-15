package sessionrecords

import (
	"context"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func toolCall(id, name string, input map[string]any) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
}

// absolute names a file from the root the way a writing call on this system
// does: on Windows with a drive, without which a path is not absolute there.
func absolute(path string) string {
	if runtime.GOOS == "windows" {
		return "C:" + path
	}
	return path
}

// The files a session's writing calls name are kept on the item that made
// the calls, as folder keys; reading calls and calls without a file name
// nothing.
func TestClaudeRecordsKeepTheFilesAWritingCallNames(t *testing.T) {
	projects := t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "change two files"),
		claudeAssistant("a1", "s1", 1, "/work/app", "main", []any{
			toolCall("c1", "Edit", map[string]any{"file_path": absolute("/work/app/main.go"), "old_string": "a", "new_string": "b"}),
			toolCall("c2", "Write", map[string]any{"file_path": "docs/notes.md", "content": "x"}),
			toolCall("c3", "Read", map[string]any{"file_path": absolute("/work/app/README.md")}),
		}),
		claudeUser("u2", "s1", "p1", 2, "/work/app", "main", toolResult("c1", "ok")),
		claudeAssistant("a2", "s1", 3, "/work/app", "main", []any{
			toolCall("c4", "NotebookEdit", map[string]any{"notebook_path": absolute("/work/app/plot.ipynb"), "new_source": "x"}),
			toolCall("c5", "MultiEdit", map[string]any{"file_path": absolute("/work/app/sub/../lib.go")}),
			toolCall("c6", "Edit", map[string]any{}),
		}),
		claudeAssistant("a3", "s1", 4, "/work/app", "main", bashCall("c7")),
	)
	session := sessionByID(t, readClaude(t, projects), "s1")
	byID := map[string]domain.RecordedItem{}
	for _, item := range session.Items {
		byID[item.ID] = item
	}
	key := func(path string) string { return platform.FolderKey(filepath.Clean(filepath.FromSlash(path))) }
	if got, want := byID["a1"].Wrote(), []string{key(absolute("/work/app/main.go")), key("/work/app/docs/notes.md")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("first calls wrote %q, want %q", got, want)
	}
	if got, want := byID["a2"].Wrote(), []string{key(absolute("/work/app/plot.ipynb")), key(absolute("/work/app/lib.go"))}; !reflect.DeepEqual(got, want) {
		t.Fatalf("second calls wrote %q, want %q", got, want)
	}
	for _, id := range []string{"u1", "u2", "a3"} {
		if got := byID[id].Wrote(); got != nil {
			t.Fatalf("%s wrote %q", id, got)
		}
	}
}

// What the calls wrote comes back the same from the cache.
func TestClaudeRecordsKeepTheWrittenFilesInTheCache(t *testing.T) {
	projects, cache := t.TempDir(), t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "change a file"),
		claudeAssistant("a1", "s1", 1, "/work/app", "main", []any{
			toolCall("c1", "Edit", map[string]any{"file_path": absolute("/work/app/main.go")}),
		}),
	)
	read := func() domain.SessionRecordBatch {
		t.Helper()
		batch, err := NewClaudeRecords(projects).WithCache(cache).ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		return batch
	}
	first := read()
	second := read()
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("from the cache:\n got %+v\nwant %+v", second, first)
	}
	var kept claudeFileCache
	entries, _ := filepath.Glob(filepath.Join(cache, "*"))
	if len(entries) != 1 || !loadCache(entries[0], &kept) {
		t.Fatalf("cache entries: %v", entries)
	}
	if len(kept.Wrote) != len(kept.Items) || len(kept.Wrote) != 2 || kept.Wrote[0] != nil ||
		!reflect.DeepEqual(kept.Wrote[1], []string{platform.FolderKey(filepath.Clean(filepath.FromSlash(absolute("/work/app/main.go"))))}) {
		t.Fatalf("kept wrote %q", kept.Wrote)
	}
	if got := sessionByID(t, second, "s1").Items[1].Wrote(); len(got) != 1 {
		t.Fatalf("read from the cache wrote %q", got)
	}
}
