package sessionrecords

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The narrowed reader gives the repository's sessions that reading every
// file gives: in a worktree as Git names it, in a linked worktree, through
// a link, in a folder the session moved into, from a file whose folders are
// written with escapes or spaces, split over two project folders, and their
// sub-sessions. Only what is outside the repository is left undecoded.
func TestClaudeRecordsNarrowedFindsWhatReadingEveryFileFinds(t *testing.T) {
	real, link := linkedCheckouts(t)
	app, feature := key(real, "app"), key(real, "feature")
	other := filepath.Join(real, "other")
	projects := t.TempDir()
	call := []any{map[string]any{"type": "tool_use", "id": "call-1", "name": "Task", "input": map[string]any{"prompt": "help"}}}
	escaped := strings.ReplaceAll(strings.ReplaceAll(filepath.ToSlash(filepath.Join(real, "app")), "/", `\/`), "a", `\u0061`)
	files := map[string][]any{
		filepath.Join(projects, "-real-app", "direct.jsonl"): {
			claudeUser("d1", "direct", "p1", 0, filepath.Join(real, "app"), "main", "in the main worktree"),
			claudeAssistant("d2", "direct", 1, filepath.Join(real, "app"), "main", call),
		},
		filepath.Join(projects, "-real-feature", "feature.jsonl"): {
			claudeUser("f1", "feature", "p1", 0, filepath.Join(real, "feature"), "feature", "in the linked worktree"),
		},
		filepath.Join(projects, "-link-app", "linked.jsonl"): {
			claudeUser("l1", "linked", "p1", 0, filepath.Join(link, "app", "pkg"), "main", "through the link"),
		},
		filepath.Join(projects, "-elsewhere", "moved.jsonl"): {
			claudeUser("m1", "moved", "p1", 0, filepath.Join(real, "elsewhere"), "main", "started elsewhere"),
			claudeUser("m2", "moved", "p2", 5, filepath.Join(real, "app"), "main", "then worked in the repository"),
		},
		filepath.Join(projects, "-escaped", "escaped.jsonl"): {
			`{"type":"user","uuid":"e1","sessionId":"escaped","promptId":"p1","timestamp":"` + claudeTime(0) + `","cwd":"` + escaped + `","gitBranch":"main","message":{"role":"user","content":"escaped"}}` + "\n",
		},
		filepath.Join(projects, "-spaced", "spaced.jsonl"): {
			`{"type": "user", "uuid": "s1", "sessionId": "spaced", "promptId": "p1", "timestamp": "` + claudeTime(0) + `", "cwd" : "` + filepath.ToSlash(filepath.Join(real, "app")) + `", "gitBranch": "main", "message": {"role": "user", "content": "spaced"}}` + "\n",
		},
		// One session in two project folders: the file outside the
		// repository is read with the one inside it.
		filepath.Join(projects, "-real-app", "split.jsonl"): {
			claudeUser("x2", "split", "p2", 10, filepath.Join(real, "app"), "main", "went on in the repository"),
		},
		filepath.Join(projects, "-real-other", "split.jsonl"): {
			claudeUser("x1", "split", "p1", 0, other, "main", "began in another repository"),
		},
		filepath.Join(projects, "-real-other", "other.jsonl"): {
			claudeUser("o1", "other", "p1", 0, other, "main", "another repository"),
			claudeAssistant("o2", "other", 1, other, "main", call),
		},
		filepath.Join(projects, "-gone", "gone.jsonl"): {
			claudeUser("g1", "gone", "p1", 0, filepath.Join(real, "gone"), "main", "a folder that is not there"),
		},
		// A file with no folder is read as before.
		filepath.Join(projects, "-none", "none.jsonl"): {"not a record\n"},
		filepath.Join(projects, "-real-app", "direct", "subagents", "agent-helper.jsonl"): {
			claudeUser("h1", "direct", "", 2, filepath.Join(real, "app"), "main", "a sub-session in the repository"),
		},
		filepath.Join(projects, "-real-other", "other", "subagents", "agent-helper.jsonl"): {
			claudeUser("h1", "other", "", 2, other, "main", "a sub-session in another repository"),
		},
		filepath.Join(projects, "-real-other", "other", "subagents", "agent-into.jsonl"): {
			claudeUser("i1", "other", "", 2, filepath.Join(real, "feature"), "feature", "a sub-session of another repository's session, in this one"),
		},
	}
	for path, lines := range files {
		writeClaudeFile(t, path, lines...)
	}
	scope := domain.SessionRecordScope{Folders: []string{app, feature}}
	every, err := NewClaudeRecords(projects).ReadSessionRecords(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	narrowed, err := NewClaudeRecords(projects).Narrowed().ReadSessionRecords(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, session := range every.Sessions {
		ids = append(ids, session.ID)
	}
	slices.Sort(ids)
	if want := []string{"direct", "escaped", "feature", "helper", "into", "linked", "moved", "spaced", "split"}; !slices.Equal(ids, want) {
		t.Fatalf("reading every file found %v, want %v", ids, want)
	}
	if !reflect.DeepEqual(narrowed.Sessions, every.Sessions) || !reflect.DeepEqual(narrowed.Calls, every.Calls) ||
		!reflect.DeepEqual(narrowed.FolderAliases(), every.FolderAliases()) {
		t.Fatalf("narrowed:\n%+v\nevery file:\n%+v", narrowed.Sessions, every.Sessions)
	}
	// The file without a folder was decoded, so what could not be read in
	// it is still said.
	unread := func(batch domain.SessionRecordBatch) []string {
		var sources []string
		for _, each := range batch.Unread {
			sources = append(sources, filepath.Base(each.Source))
		}
		return sources
	}
	if !slices.Contains(unread(narrowed), "none.jsonl") || !reflect.DeepEqual(unread(narrowed), unread(every)) {
		t.Fatalf("unread: narrowed %v, every file %v", unread(narrowed), unread(every))
	}
}

// A folder is found wherever the scan's chunks cut its key or its value.
func TestClaudeFileFoldersAcrossChunks(t *testing.T) {
	dir := t.TempDir()
	folder := "/work/app"
	record := `{"type":"user","cwd":"` + folder + `","uuid":"u"}` + "\n"
	for _, cut := range []int{1, 3, 5, 6, 8, 12, len(record) - 3} {
		// Padding puts the cut that many bytes into the record.
		padding := claudeScanChunk - cut
		path := filepath.Join(dir, "cut.jsonl")
		raw := strings.Repeat("x", padding-1) + "\n" + record
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		folders, ok := claudeFileFolders(path, nil)
		if !ok || !reflect.DeepEqual(folders, []string{key(folder)}) {
			t.Fatalf("cut %d: %v %v", cut, folders, ok)
		}
	}
}

// A folder that is enough ends the scan; without one every folder is given.
func TestClaudeFileFoldersStopsAtAFolderThatIsEnough(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	raw := `{"cwd":"/work/other"}` + "\n" + `{"cwd":"/work/app"}` + "\n" + `{"cwd":"/work/third"}` + "\n"
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	for enough, want := range map[string]int{"/work/app": 1, "/work/none": 3} {
		folders, ok := claudeFileFolders(path, func(folder string) bool { return folder == key(enough) })
		if !ok || len(folders) != want || want == 1 && folders[0] != key(enough) {
			t.Fatalf("%s: %v %v", enough, folders, ok)
		}
	}
}
