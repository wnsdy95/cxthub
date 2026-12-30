package sessionrecords

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// marksOf are the marks of one session of the batch as "ordinal@second", in
// seconds of claudeTime.
func marksOf(t *testing.T, batch domain.SessionRecordBatch, scope domain.SessionRecordScope, id string) string {
	t.Helper()
	git := domain.GitRecords{Origin: scope.Origin}
	for _, folder := range scope.Folders {
		git.Worktrees = append(git.Worktrees, domain.RecordedWorktree{Root: folder})
	}
	for _, session := range domain.BuildSegmentReport(domain.SegmentInputs{Git: git, Sessions: batch.Sessions}).Sessions {
		if session.ID != id {
			continue
		}
		var out []string
		for _, mark := range session.Said {
			at, err := time.Parse(time.RFC3339Nano, mark.From)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%d@%d", mark.FirstOrdinal, (at.UnixMilli()-claudeMs(0))/1000))
		}
		return strings.Join(out, " ")
	}
	t.Fatalf("no report of session %s", id)
	return ""
}

func queueLine(operation string, second int, content string) claudeLine {
	line := claudeLine{"type": "queue-operation", "operation": operation, "timestamp": claudeTime(second), "sessionId": "s1"}
	if content != "" {
		line["content"] = content
	}
	return line
}

func queuedAttachment(second int, inner string) claudeLine {
	attachment := map[string]any{"type": "queued_command", "prompt": "and the tests"}
	if inner != "" {
		attachment["timestamp"] = inner
	}
	return claudeLine{"type": "attachment", "uuid": "q1", "sessionId": "s1", "timestamp": claudeTime(second), "attachment": attachment}
}

// A message counts from when it was written, not from when the agent got to
// it, whichever way Claude Code wrote it down.
func TestClaudeMessagesThatWaitedCountFromWhenTheyWereWritten(t *testing.T) {
	user := func(id, turn string, second int, content any) claudeLine {
		return claudeUser(id, "s1", turn, second, "/work/app", "main", content)
	}
	first := user("u1", "p1", 0, "begin")
	for _, tc := range []struct {
		name  string
		lines []any
		want  string
	}{
		{"none waited", []any{first, user("u2", "p2", 20, "go on"), user("u3", "p3", 30, "and on")}, "0@0 1@20 2@30"},
		{"delivered in a turn", []any{first, user("u2", "p2", 20, "go on"), queuedAttachment(10, ""), user("u3", "p2", 30, toolResult("c", "x")), user("u4", "p3", 40, "more")}, "0@0 1@10 3@40"},
		{"the message's own time", []any{first, user("u2", "p2", 20, "go on"), queuedAttachment(25, claudeTime(5)), user("u3", "p2", 30, toolResult("c", "x")), user("u4", "p3", 40, "more")}, "0@0 1@5 3@40"},
		{"a sub-agent's report", []any{first, user("u2", "p2", 20, "go on"),
			queueLine("enqueue", 6, "<task-notification>done</task-notification>"), queueLine("remove", 25, "<task-notification>done</task-notification>"), user("u3", "p2", 30, toolResult("c", "x")), user("u4", "p3", 40, "more")}, "0@0 1@6 3@40"},
		{"it began the next turn", []any{first, queueLine("enqueue", 7, "go on"), queueLine("dequeue", 20, ""), user("u2", "p2", 21, "go on"), user("u3", "p3", 30, "more")}, "0@0 1@7 2@30"},
		{"told by its text among others", []any{first, queueLine("enqueue", 7, "one"), queueLine("enqueue", 9, "two"), queueLine("dequeue", 20, ""), user("u2", "p2", 21, []any{map[string]any{"type": "text", "text": "two"}}), user("u3", "p3", 30, "one"), user("u4", "p4", 40, "three")}, "0@0 1@7 3@40"},
		{"its text is not in the queue", []any{first, queueLine("enqueue", 7, "one"), queueLine("enqueue", 9, "two"), queueLine("dequeue", 20, ""), user("u2", "p2", 21, "one two"), user("u3", "p3", 30, "more")}, "0@0 1@7 2@30"},
		{"the queue does not say its text", []any{first, queueLine("enqueue", 7, ""), queueLine("dequeue", 20, ""), user("u2", "p2", 21, "go on"), queueLine("dequeue", 25, ""), user("u3", "p3", 30, "more")}, "0@0 1@7 2@30"},
		{"a time that cannot be read", []any{first, with(queueLine("enqueue", 7, "go on"), "timestamp", "soon"), user("u2", "p2", 21, "go on"), user("u3", "p3", 30, "more")}, "2@30"},
		{"the time it was sent", []any{first, with(user("u2", "p2", 20, "go on"), "sentAtMs", claudeMs(8)), user("u3", "p3", 30, "more")}, "0@0 1@8 2@30"},
		{"sent before the day of the marks", []any{first, with(user("u2", "p2", 20, "go on"), "sentAtMs", domain.SaidSinceMs-1), user("u3", "p3", 30, "more")}, "2@30"},
		{"copied by cxt", []any{with(first, "cxtCopied", "conversation"), user("u2", "p2", 20, "go on")}, "1@20"},
		{"copied by Claude Code", []any{with(user("u0", "p0", 0, "begin"), "forkedFrom", map[string]any{"sessionId": "s0", "messageUuid": "u0"}), user("u2", "p2", 20, "go on")}, "1@20"},
	} {
		projects := t.TempDir()
		path := filepath.Join(projects, "-work-app", "s1.jsonl")
		writeClaudeFile(t, path, tc.lines...)
		if got := marksOf(t, readClaude(t, projects), testScope, "s1"); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		narrow, err := NewClaudeRecords(projects).Narrowed().ReadSessionRecords(context.Background(), testScope)
		if got := marksOf(t, narrow, testScope, "s1"); err != nil || got != tc.want {
			t.Errorf("%s, decoded at once: %q %v, want %q", tc.name, got, err, tc.want)
		}

		// Read in as many parts as it has lines, through the cache, it is the
		// same: what waited is remembered between them.
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		cached, batch := NewClaudeRecords(projects).WithCache(t.TempDir()), domain.SessionRecordBatch{}
		lines := strings.SplitAfter(string(content), "\n")
		for index := range lines {
			if err := os.WriteFile(path, []byte(strings.Join(lines[:index+1], "")), 0o600); err != nil {
				t.Fatal(err)
			}
			if batch, err = cached.ReadSessionRecords(context.Background(), testScope); err != nil {
				t.Fatal(err)
			}
		}
		if got := marksOf(t, batch, testScope, "s1"); got != tc.want {
			t.Errorf("%s, through the cache: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestClaudeKeepsNoTextOfAMessageThatWaits(t *testing.T) {
	projects, cache := t.TempDir(), t.TempDir()
	path := filepath.Join(projects, "-work-app", "s1.jsonl")
	writeClaudeFile(t, path, claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "begin"), queueLine("enqueue", 7, "a synthetic message"))
	if _, err := NewClaudeRecords(projects).WithCache(cache).ReadSessionRecords(context.Background(), testScope); err != nil {
		t.Fatal(err)
	}
	var kept claudeFileCache
	if !loadCache(cacheFile(cache, "claude", path), &kept) || !reflect.DeepEqual(kept.Queue, claudeQueue{Waiting: []claudeWaiting{{AtMs: claudeMs(7), Text: claudeTextKey("a synthetic message")}}}) {
		t.Fatalf("the queue in the cache: %+v", kept.Queue)
	}
	if raw, err := os.ReadFile(cacheFile(cache, "claude", path)); err != nil || strings.Contains(string(raw), "synthetic") {
		t.Fatalf("the cache holds the text: %v", err)
	}
}

// saidPlaces are real folders: a repository with a second worktree, another
// repository, one of its clones, and a folder of none that holds them all.
func saidPlaces(t *testing.T) (scope domain.SessionRecordScope, home string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"app/.git/worktrees/side", "app/pkg", "side", "unlisted", "other/.git", "other/pkg", "plain", "app/lib/inner/.git", "app/lib/inner/src", "other/.git/worktrees/tree", "other/tree", "other/inner/.git"} {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(folder)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range map[string]string{"side/.git": "gitdir: " + filepath.Join(home, "app", ".git", "worktrees", "side") + "\n", "unlisted/.git": "gitdir: " + filepath.Join(home, "app", ".git", "worktrees", "side") + "\n",
		"app/.git/worktrees/side/commondir": "../..\n", "other/tree/.git": "gitdir: " + filepath.Join(home, "other", ".git", "worktrees", "tree") + "\n", "other/.git/worktrees/tree/commondir": "../..\n"} {
		if err := os.WriteFile(filepath.Join(home, filepath.FromSlash(path)), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	home = platform.FolderKey(home)
	return domain.SessionRecordScope{Folders: []string{home + "/app", home + "/side"}}, home
}

func TestClaudeTurnsInAnotherRepositoryAreClosed(t *testing.T) {
	scope, home := saidPlaces(t)
	for _, tc := range []struct {
		name    string
		folders []string
		want    string
	}{
		{"this one alone", []string{"app", "app/pkg", "side"}, "0@0 1@10 2@20"},
		{"a folder of none", []string{"", "app", "plain", "app"}, "0@0 1@10 2@20 3@30"},
		{"another repository", []string{"app", "other/pkg", "app"}, "2@20"},
		{"another repository inside this one", []string{"app", "app/lib/inner/src", "app/lib"}, "2@20"},
		{"another repository, then a folder of none", []string{"other", "app", "plain", "app"}, "3@30"},
		{"a folder that is gone", []string{"app", "gone", "app"}, "2@20"},
	} {
		projects := t.TempDir()
		var lines []any
		for index, folder := range tc.folders {
			lines = append(lines, claudeUser(fmt.Sprintf("u%d", index), "s1", fmt.Sprintf("p%d", index), index*10, strings.TrimRight(home+"/"+folder, "/"), "main", "go on"))
		}
		writeClaudeFile(t, filepath.Join(projects, "-work", "s1.jsonl"), lines...)
		batch, err := NewClaudeRecords(projects).ReadSessionRecords(context.Background(), scope)
		if err != nil {
			t.Fatal(err)
		}
		if got := marksOf(t, batch, scope, "s1"); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Claude Code begins the file of a session that goes on from another folder
// with a copy of the records so far, and writes the new folder on each.
func TestClaudeRecordsCopiedFromAnotherRepositoryAreClosed(t *testing.T) {
	scope, home := saidPlaces(t)
	read := func(t *testing.T, projects string) string {
		t.Helper()
		batch, err := NewClaudeRecords(projects).ReadSessionRecords(context.Background(), scope)
		if err != nil {
			t.Fatal(err)
		}
		return marksOf(t, batch, scope, "s1")
	}
	in := func(folder string, from, to int) []any {
		var lines []any
		for index := from; index < to; index++ {
			lines = append(lines, claudeUser(fmt.Sprintf("u%d", index), "s1", fmt.Sprintf("p%d", index), index*10, home+"/"+folder, "main", "go on"))
		}
		return lines
	}
	for _, id := range []string{"s1", "s0"} {
		projects := t.TempDir()
		writeClaudeFile(t, filepath.Join(projects, "-work-other", id+".jsonl"), in("other", 0, 2)...)
		writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), in("app", 0, 4)...)
		if got := read(t, projects); got != "2@20 3@30" {
			t.Errorf("copied from %s: %q", id, got)
		}
		// The other way round nothing here was said there.
		projects = t.TempDir()
		writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), in("app", 0, 2)...)
		writeClaudeFile(t, filepath.Join(projects, "-work-other", id+".jsonl"), in("other", 0, 4)...)
		if got := read(t, projects); got != "0@0 1@10" {
			t.Errorf("copied to %s: %q", id, got)
		}
	}
	// When it went on in both, nothing says where the beginning was said.
	for _, id := range []string{"s1", "s0"} {
		projects := t.TempDir()
		writeClaudeFile(t, filepath.Join(projects, "-work-other", id+".jsonl"), append(in("other", 0, 2), in("other", 9, 10)...)...)
		writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), in("app", 0, 4)...)
		if got := read(t, projects); got != "2@20 3@30" {
			t.Errorf("shared with %s, which went on: %q", id, got)
		}
	}
	// The sessions of a file that was in both, and of one in a checkout inside
	// this one, are here too. They went on later, so the copies are s1's.
	projects := t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s0.jsonl"), append(append(in("app", 0, 1), in("other", 1, 2)...), in("app", 9, 10)...)...)
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), in("app", 0, 4)...)
	if got := read(t, projects); got != "2@20 3@30" {
		t.Errorf("copied from a session of both: %q", got)
	}
	projects = t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-work-app-lib-inner", "s0.jsonl"), append(in("app/lib/inner", 0, 2), in("app/lib/inner", 9, 10)...)...)
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), in("app", 0, 4)...)
	if got := read(t, projects); got != "2@20 3@30" {
		t.Errorf("copied from a checkout inside this one: %q", got)
	}
	projects = t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-work", "s1.jsonl"), in("plain", 0, 2)...)
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), in("app", 0, 4)...)
	if got := read(t, projects); got != "0@0 1@10 2@20 3@30" {
		t.Errorf("copied from a folder of none: %q", got)
	}
}

// A sub-agent's folder of none is as uncertain as that of the session that
// began it.
func TestClaudeSubAgentsAreClosedByWhereTheirSessionWas(t *testing.T) {
	scope, home := saidPlaces(t)
	for name, tc := range map[string]struct{ parent, want string }{
		"in this repository":        {"/app", "0@5 1@15"},
		"in another one as well":    {"/other", "1@15"},
		"in another one altogether": {"", "1@15"},
	} {
		projects := t.TempDir()
		main := []any{claudeUser("u1", "s1", "p1", 0, home+tc.parent, "main", "begin")}
		if tc.parent != "" {
			main = append(main, claudeUser("u2", "s1", "p2", 30, home+"/app", "main", "go on"))
			writeClaudeFile(t, filepath.Join(projects, "-work", "s1.jsonl"), main...)
		}
		writeClaudeFile(t, filepath.Join(projects, "-work", "s1", "subagents", "agent-a1.jsonl"),
			claudeUser("v1", "s1", "p1", 5, home+"/plain", "main", "look"), claudeUser("v2", "s1", "p2", 15, home+"/app", "main", "look here"))
		batch, err := NewClaudeRecords(projects).ReadSessionRecords(context.Background(), scope)
		if err != nil {
			t.Fatal(err)
		}
		if got := marksOf(t, batch, scope, "a1"); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestFoldersThatMayBeAnotherRepositorys(t *testing.T) {
	scope, home := saidPlaces(t)
	memo := newScopeMemo(scope)
	for folder, want := range map[string]bool{"": false, home + "/app/pkg": false, home + "/side": false, home + "/unlisted": false, home + "/app/gone": false, home + "/app/lib": false, home + "/app/lib/inner": true, home + "/app/lib/inner/src": true, home: false, home + "/plain": false,
		home + "/other": true, home + "/other/pkg": true, home + "/gone": true, "work/app": true, "//server/share": true} {
		if got := memo.foreign(folder); got != want {
			t.Errorf("%q: %v", folder, got)
		}
	}
	// A thread that is here by the remote address began in a clone of its own.
	thread := domain.RecordedSession{Scope: domain.SessionScopeOriginURL, StartFolder: home + "/other/pkg", Items: []domain.RecordedItem{{Folder: home + "/other"}, {Folder: home + "/other/tree"}, {Folder: home + "/other/inner"}, {Folder: home + "/gone"}}}
	if got := memo.foreignFolders(thread); !reflect.DeepEqual(got, []string{home + "/other/inner", home + "/gone"}) {
		t.Errorf("a thread of another clone: %v", got)
	}
}

// By its name a folder reached through a link is nowhere near the checkout it
// is in.
func TestFoldersReachedThroughALinkAreWhereItLeads(t *testing.T) {
	scope, home := saidPlaces(t)
	for link, to := range map[string]string{"link": "other/pkg", "app/inlink": "other/pkg", "app/lib/deep": "plain/on", "plain/on": "../other/pkg", "side/back": "app/pkg", "app/out": "plain", "home": "", "app/broken": "nowhere", "app/round": "app/round", "other/own": "other/tree", "other/away": "plain/on", "other/third": "app/lib/inner", "other/lost": "nowhere"} {
		if !strings.HasPrefix(to, "..") {
			to = filepath.Join(filepath.FromSlash(home), filepath.FromSlash(to))
		}
		if err := os.Symlink(to, filepath.Join(filepath.FromSlash(home), filepath.FromSlash(link))); err != nil {
			t.Skipf("links cannot be made here: %v", err)
		}
	}
	memo := newScopeMemo(scope)
	for folder, want := range map[string]bool{"/link": true, "/app/inlink": true, "/app/inlink/gone": true, "/app/lib/deep": true, "/plain/on": true, "/side/back": false, "/app/out": false, "/app/out/gone": false, "/home/app/pkg": false, "/home/side/back": false,
		"/home/app/inlink": true, "/home/plain": false, "/app/broken": true, "/app/broken/gone": true, "/app/round": true} {
		if got := memo.foreign(home + folder); got != want {
			t.Errorf("%s: %v", folder, got)
		}
	}
	thread := domain.RecordedSession{Scope: domain.SessionScopeOriginURL, StartFolder: home + "/other/pkg", Items: []domain.RecordedItem{{Folder: home + "/other/own"}, {Folder: home + "/other/away"}, {Folder: home + "/other/third"}, {Folder: home + "/other/lost"}, {Folder: home + "/other/third/src"}}}
	if got := memo.foreignFolders(thread); !reflect.DeepEqual(got, []string{home + "/other/third", home + "/other/lost", home + "/other/third/src"}) {
		t.Errorf("a thread of another clone: %v", got)
	}
}

func TestClaudePersonTextIsReadTheSameWay(t *testing.T) {
	for raw, want := range map[string]struct {
		person bool
		text   string
	}{
		`{"content":"go on"}`: {true, "go on"},
		`{"content":[{"type":"text","text":"go"},{"type":"image"},{"type":"text","text":"on"}]}`: {true, "go\non"},
		`{"content":[{"type":"tool_result","tool_use_id":"c"},{"type":"text","text":"on"}]}`:     {false, ""},
		`{"content":[{"type":"image"}]}`: {true, ""},
	} {
		line := []byte(`{"type":"user","uuid":"u","timestamp":"` + claudeTime(1) + `","message":` + raw + `}`)
		if !json.Valid(line) {
			t.Fatal(raw)
		}
		slow := parseClaudeLine(line)
		quick, ok := strictLine(line, nil)
		if slow.person != want.person || slow.text != claudeTextKey(want.text) || ok && (quick.person != slow.person || quick.text != slow.text) {
			t.Errorf("%s: %v %q, in one pass %v %v %q", raw, slow.person, slow.text, ok, quick.person, quick.text)
		}
	}
}
