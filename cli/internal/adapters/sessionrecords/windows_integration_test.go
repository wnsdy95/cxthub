//go:build windows && windowsintegration

package sessionrecords

// Integration tests that need Windows itself, with Git for Windows and the
// sqlite3 program on PATH. They run in the cli-windows-integration job of
// .github/workflows/ci.yml:
//
//	go test -tags windowsintegration -run Windows ./internal/adapters/sessionrecords

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// windowsGit runs Git for Windows in dir with no user or system settings.
func windowsGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(dir, "no-such-gitconfig"),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// windowsRepository makes a repository with one commit and a linked
// worktree, in folders whose names have a space, an apostrophe and a
// non-ASCII letter, and returns the main worktree and the linked one as the
// file system names them (with '\').
func windowsRepository(t *testing.T) (string, string) {
	t.Helper()
	// The runner's temporary folder may be named with 8.3 short names
	// (RUNNER~1), which Git does not print; the long names are the ones every
	// tool records.
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(temp, "José O'Brien work")
	main, linked := filepath.Join(base, "my repo"), filepath.Join(base, "my repo-feature")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	windowsGit(t, main, "init", "-q", "-b", "main")
	windowsGit(t, main, "commit", "-q", "--allow-empty", "-m", "first")
	windowsGit(t, main, "worktree", "add", "-q", "-b", "feature", linked)
	windowsGit(t, linked, "commit", "-q", "--allow-empty", "-m", "on feature")
	return main, linked
}

// Test 7 of the design's Windows integration tests: Git's worktree roots and
// every spelling of a folder Claude Code may record end up as one folder,
// and the linked worktree's HEAD log is read.
func TestWindowsClaudeFoldersInEveryFormAreInsideTheRepository(t *testing.T) {
	main, linked := windowsRepository(t)
	git, unread, err := gitctx.NewSessionGitRecords().ReadGitRecords(context.Background(), main)
	if err != nil {
		t.Fatal(err)
	}
	if len(unread) != 0 || !git.CaseInsensitive || len(git.Worktrees) != 2 {
		t.Fatalf("git records = %+v, unread = %+v", git, unread)
	}
	for _, worktree := range git.Worktrees {
		if strings.Contains(worktree.Root, `\`) || worktree.Root != platform.FolderKey(worktree.Root) {
			t.Errorf("worktree root %q is not in FolderKey form", worktree.Root)
		}
		if !worktree.Main && len(worktree.Made) == 0 {
			t.Errorf("the linked worktree's HEAD log was not read: %+v", worktree)
		}
	}
	scope := git.ScopeOf()

	// The forms one folder takes: as Claude Code records it, in lower case,
	// with '/', in the long-path form, with a trailing separator, and a
	// subfolder of each worktree.
	lower := strings.ToLower(main[:1]) + main[1:]
	inside := map[string]string{
		"backslash":    main,
		"lower drive":  lower,
		"lower names":  strings.ToLower(main),
		"slash":        filepath.ToSlash(main),
		"long path":    `\\?\` + main,
		"trailing":     main + `\`,
		"subfolder":    filepath.Join(main, "cli", "internal"),
		"linked":       linked,
		"linked sub":   filepath.Join(linked, "docs"),
		"linked slash": filepath.ToSlash(strings.ToUpper(linked)),
		"linked long":  `\\?\` + filepath.Join(linked, "docs"),
	}
	outside := map[string]string{
		"sibling": main + "-other",
		"parent":  filepath.Dir(main),
		"drive":   main[:3],
	}
	projects := filepath.Join(t.TempDir(), "projects")
	second := 0
	for name, folder := range inside {
		session := "in-" + strings.ReplaceAll(name, " ", "-")
		writeClaudeFile(t, filepath.Join(projects, "C--folder", session+".jsonl"), claudeUser("u-"+session, session, "p", second, folder, "main", "hello"))
		second++
	}
	for name, folder := range outside {
		session := "out-" + name
		writeClaudeFile(t, filepath.Join(projects, "C--folder", session+".jsonl"), claudeUser("u-"+session, session, "p", second, folder, "main", "hello"))
		second++
	}
	batch, err := NewClaudeRecords(projects).ReadSessionRecords(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	read := map[string]domain.RecordedSession{}
	for _, session := range batch.Sessions {
		read[session.ID] = session
	}
	for name, folder := range inside {
		session, ok := read["in-"+strings.ReplaceAll(name, " ", "-")]
		if !ok {
			t.Errorf("a session in %q (%s) was not read as inside the repository", folder, name)
			continue
		}
		if got := session.Items[0].Folder; got != platform.FolderKey(folder) || strings.Contains(got, `\`) {
			t.Errorf("the folder of %s is %q, want %q", name, got, platform.FolderKey(folder))
		}
	}
	for name, folder := range outside {
		if _, ok := read["out-"+name]; ok {
			t.Errorf("a session in %q (%s) was read as inside the repository", folder, name)
		}
	}
}

// codexWindowsDatabases writes Codex's two databases under home, with
// threads and commands whose folders are written as Codex writes them on
// Windows.
func codexWindowsDatabases(t *testing.T, home, repo string) (state, history string) {
	t.Helper()
	state, history = filepath.Join(home, "state_5.sqlite"), filepath.Join(home, "thread_history_1.sqlite")
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	sqlite := func(database, script string) {
		t.Helper()
		cmd := exec.Command("sqlite3", database)
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sqlite3: %v\n%s", err, out)
		}
	}
	sqlite(state, `PRAGMA journal_mode=WAL;
CREATE TABLE threads (id TEXT PRIMARY KEY, cwd TEXT NOT NULL, git_origin_url TEXT, created_at_ms INTEGER, history_mode TEXT, title TEXT);
CREATE TABLE thread_spawn_edges (parent_thread_id TEXT NOT NULL, child_thread_id TEXT NOT NULL PRIMARY KEY, status TEXT NOT NULL);
INSERT INTO threads VALUES ('by-start', `+quote(strings.ToLower(repo[:1])+repo[1:]+`\cli`)+`, NULL, 1000, 'paginated', 'synthetic');
INSERT INTO threads VALUES ('by-command', 'C:\Windows', NULL, 1100, 'paginated', 'synthetic');
INSERT INTO threads VALUES ('elsewhere', 'C:\Windows', NULL, 1200, 'paginated', 'synthetic');
`)
	sqlite(history, `PRAGMA journal_mode=WAL;
CREATE TABLE thread_items (thread_id TEXT NOT NULL, turn_id TEXT NOT NULL, item_id TEXT NOT NULL, rollout_ordinal INTEGER NOT NULL,
 created_at_ms INTEGER NOT NULL, item_json TEXT NOT NULL, item_type TEXT NOT NULL DEFAULT '', updated_at_ordinal INTEGER NOT NULL DEFAULT 0,
 started_at_ms INTEGER, completed_at_ms INTEGER, PRIMARY KEY (thread_id, turn_id, item_id));
INSERT INTO thread_items VALUES ('by-command','t1','a',1,2000,json_object('type','commandExecution','cwd',`+quote(`\\?\`+strings.ToUpper(repo))+`,'aggregatedOutput','ok'),'commandExecution',0,NULL,NULL);
INSERT INTO thread_items VALUES ('elsewhere','t1','a',1,2000,json_object('type','commandExecution','cwd','C:\Windows\Temp','aggregatedOutput','ok'),'commandExecution',0,NULL,NULL);
`)
	for _, database := range []string{state, history} {
		sqlite(database, "PRAGMA wal_checkpoint(TRUNCATE);")
		for _, leftover := range []string{database + "-wal", database + "-shm"} {
			if err := os.Remove(leftover); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
	}
	return state, history
}

// Test 6 of the design's Windows integration tests: Codex's databases under
// a home whose name has a space and an apostrophe, read idle (through the
// immutable URI), read while a writer keeps a write-ahead log, and without
// sqlite3 on PATH.
func TestWindowsCodexDatabasesAreReadIdleWhileWrittenAndWithoutSQLite(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Fatalf("the job installs sqlite3, and it is not on PATH: %v", err)
	}
	main, _ := windowsRepository(t)
	git, _, err := gitctx.NewSessionGitRecords().ReadGitRecords(context.Background(), main)
	if err != nil {
		t.Fatal(err)
	}
	scope := git.ScopeOf()
	home := filepath.Join(t.TempDir(), "Jane O'Doe", ".codex")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	_, history := codexWindowsDatabases(t, home, main)

	read := func(ctx context.Context) domain.SessionRecordBatch {
		t.Helper()
		batch, err := NewCodexRecords(home, gitctx.NormalizeRemoteURL).ReadSessionRecords(ctx, scope)
		if err != nil {
			t.Fatal(err)
		}
		return batch
	}
	ids := func(batch domain.SessionRecordBatch) string {
		var out []string
		for _, session := range batch.Sessions {
			out = append(out, session.ID)
		}
		return strings.Join(out, ",")
	}

	// Idle: no log beside the databases, so they are opened as immutable.
	immutable := 0
	idle := read(context.WithValue(context.Background(), sqliteImmutableKey{}, func() { immutable++ }))
	if len(idle.Unread) != 0 || ids(idle) != "by-command,by-start" {
		t.Fatalf("idle read: sessions %s, unread %+v", ids(idle), idle.Unread)
	}
	if immutable == 0 {
		t.Fatal("the idle databases were not opened through the immutable URI")
	}
	command := sessionByID(t, idle, "by-command").Items[0].Commands[0]
	if command.Folder != platform.FolderKey(`\\?\`+strings.ToUpper(main)) || strings.Contains(command.Folder, `\`) {
		t.Fatalf("command folder = %q", command.Folder)
	}

	// With the cache: the first read fills it through the cache's own
	// statements (codexRowOf), the second is answered from it. Both give
	// what the reader without a cache gave.
	cacheDir := filepath.Join(t.TempDir(), "cache")
	cached := NewCodexRecords(home, gitctx.NormalizeRemoteURL).WithCache(cacheDir)
	for round := 1; round <= 2; round++ {
		batch, err := cached.ReadSessionRecords(context.Background(), scope)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch.Unread) != 0 || ids(batch) != "by-command,by-start" {
			t.Fatalf("cached read %d: sessions %s, unread %+v", round, ids(batch), batch.Unread)
		}
		if got := sessionByID(t, batch, "by-command").Items[0].Commands[0].Folder; got != command.Folder {
			t.Fatalf("cached read %d: command folder = %q, want %q", round, got, command.Folder)
		}
	}
	if entries, err := os.ReadDir(cacheDir); err != nil || len(entries) == 0 {
		t.Fatalf("the cache kept nothing: %v", err)
	}

	// While a writer keeps the log: its newest item, still only in the log,
	// is read.
	writer := exec.Command("sqlite3", history)
	stdin, err := writer.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := writer.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = writer.Wait()
	}()
	if _, err := io.WriteString(stdin, "INSERT INTO thread_items VALUES ('by-start','t1','b',1,2500,json_object('type','agentMessage'),'agentMessage',0,NULL,NULL);\nSELECT 'committed';\n"); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || strings.TrimSpace(line) != "committed" {
		t.Fatalf("the writer did not commit: %q %v", line, err)
	}
	if info, err := os.Stat(history + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("the writer keeps no log: %v", err)
	}
	busy := read(context.Background())
	if len(busy.Unread) != 0 || len(sessionByID(t, busy, "by-start").Items) != 1 {
		t.Fatalf("read while written: %+v", busy)
	}

	// Without sqlite3: nothing is read, and that is said.
	t.Setenv("PATH", t.TempDir())
	missing := read(context.Background())
	if len(missing.Sessions) != 0 || len(missing.Unread) == 0 || missing.Unread[0].Reason != codexMissingSQLite {
		t.Fatalf("read without sqlite3: %+v", missing)
	}
}
