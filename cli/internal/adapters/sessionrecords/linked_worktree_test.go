package sessionrecords

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// key spells a folder as cxt gives folders to the readers and in scopes
// (platform.FolderKey): C:/... on Windows.
func key(parts ...string) string {
	return platform.FolderKey(filepath.Join(parts...))
}

// linkedCheckouts makes, under a new folder, a repository with a main
// worktree app and a linked worktree feature, another repository other, and
// a link to the folder holding all three, as a Windows junction to it would
// be. It returns the folder and the link.
func linkedCheckouts(t *testing.T) (real, link string) {
	t.Helper()
	base := t.TempDir()
	real = filepath.Join(base, "real")
	for _, dir := range []string{
		filepath.Join(real, "app", ".git", "worktrees", "feature"),
		filepath.Join(real, "app", "pkg"),
		filepath.Join(real, "feature"),
		filepath.Join(real, "other", ".git"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(real, "feature", ".git"):                                  "gitdir: " + filepath.Join(real, "app", ".git", "worktrees", "feature") + "\n",
		filepath.Join(real, "app", ".git", "worktrees", "feature", "commondir"): "../..\n",
	}
	for path, text := range files {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link = filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("links cannot be made here: %v", err)
	}
	return real, link
}

func TestClaudeRecordsFindSessionsInAWorktreeReachedThroughALink(t *testing.T) {
	real, link := linkedCheckouts(t)
	app, feature := key(real, "app"), key(real, "feature")
	projects := t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-link-app", "linked.jsonl"),
		claudeUser("l1", "linked", "p1", 0, filepath.Join(link, "app", "pkg"), "main", "work through the link"),
	)
	writeClaudeFile(t, filepath.Join(projects, "-link-feature", "feature.jsonl"),
		claudeUser("f1", "feature", "p1", 0, filepath.Join(link, "feature"), "feature", "the linked worktree too"),
	)
	writeClaudeFile(t, filepath.Join(projects, "-link-other", "other.jsonl"),
		claudeUser("o1", "other", "p1", 0, filepath.Join(link, "other"), "main", "another repository behind the same link"),
	)
	writeClaudeFile(t, filepath.Join(projects, "-link-gone", "gone.jsonl"),
		claudeUser("g1", "gone", "p1", 0, filepath.Join(link, "gone"), "main", "a folder that is not there"),
	)
	writeClaudeFile(t, filepath.Join(projects, "-real-app", "direct.jsonl"),
		claudeUser("d1", "direct", "p1", 0, filepath.Join(real, "app"), "main", "the worktree as Git names it"),
	)
	scope := domain.SessionRecordScope{Folders: []string{app, feature}}
	batch, err := NewClaudeRecords(projects).ReadSessionRecords(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, session := range batch.Sessions {
		ids = append(ids, session.ID)
	}
	slices.Sort(ids)
	if want := []string{"direct", "feature", "linked"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("sessions = %v, want %v", ids, want)
	}
	aliases := batch.FolderAliases()
	slices.SortFunc(aliases, func(a, b domain.FolderAlias) int { return strings.Compare(a.Folder, b.Folder) })
	want := []domain.FolderAlias{{Folder: key(link, "app"), Root: app}, {Folder: key(link, "feature"), Root: feature}}
	if !reflect.DeepEqual(aliases, want) {
		t.Fatalf("aliases = %+v, want %+v", aliases, want)
	}

	// Records in the worktrees as Git names them find no alias.
	direct := domain.SessionRecordScope{Folders: []string{app, feature}}
	only := t.TempDir()
	writeClaudeFile(t, filepath.Join(only, "-real-app", "direct.jsonl"),
		claudeUser("d1", "direct", "p1", 0, filepath.Join(real, "app", "pkg"), "main", "inside"),
	)
	batch, err = NewClaudeRecords(only).ReadSessionRecords(context.Background(), direct)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Sessions) != 1 || len(batch.FolderAliases()) != 0 {
		t.Fatalf("sessions = %d, aliases = %+v", len(batch.Sessions), batch.FolderAliases())
	}
}

func TestALinkToAnotherRepositoryIsNotAWorktree(t *testing.T) {
	real, link := linkedCheckouts(t)
	memo := newScopeMemo(domain.SessionRecordScope{Folders: []string{key(real, "app")}})
	if memo.holds(key(link, "other")) || memo.holds(key(link, "feature")) {
		t.Fatal("a folder outside the scope's worktrees was held")
	}
	if !memo.holds(key(link, "app", "pkg")) {
		t.Fatal("the scope's worktree through the link was not held")
	}
	if len(memo.aliases) != 1 || memo.aliases[0] != (domain.FolderAlias{Folder: key(link, "app"), Root: key(real, "app")}) {
		t.Fatalf("aliases = %+v", memo.aliases)
	}
}

func TestCodexRecordsFindThreadsInAWorktreeReachedThroughALink(t *testing.T) {
	real, link := linkedCheckouts(t)
	app, feature := key(real, "app"), key(real, "feature")
	home := codexHome(t, "state_5.sqlite", "thread_history_1.sqlite")
	fixture := &codexFixture{
		threads: []map[string]any{
			codexThreadRow("by-start-folder", filepath.Join(link, "app", "pkg"), nil, "paginated"),
			codexThreadRow("by-command-folder", "/home/dev", nil, "paginated"),
			codexThreadRow("other", filepath.Join(link, "other"), nil, "paginated"),
		},
		items: []map[string]any{
			codexCommand("by-command-folder", "t1", "i1", 2000, nil, nil, filepath.Join(link, "feature"), nil, nil),
		},
	}
	reader := &CodexRecords{home: home, rows: fixture.rows, normalize: testNormalize}
	batch, err := reader.ReadSessionRecords(context.Background(), domain.SessionRecordScope{Folders: []string{app, feature}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, session := range batch.Sessions {
		ids = append(ids, session.ID)
	}
	slices.Sort(ids)
	if want := []string{"by-command-folder", "by-start-folder"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("threads = %v, want %v", ids, want)
	}
	aliases := batch.FolderAliases()
	slices.SortFunc(aliases, func(a, b domain.FolderAlias) int { return strings.Compare(a.Folder, b.Folder) })
	want := []domain.FolderAlias{{Folder: key(link, "app"), Root: app}, {Folder: key(link, "feature"), Root: feature}}
	if !reflect.DeepEqual(aliases, want) {
		t.Fatalf("aliases = %+v, want %+v", aliases, want)
	}
}
