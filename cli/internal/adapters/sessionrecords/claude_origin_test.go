package sessionrecords

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Each record keeps where Claude Code says it was written: "remote" and
// "remote_" with what started it are a cloud session, the terminal and the apps are a computer of the user's, and
// any other entrypoint, or none, says nothing.
func TestClaudeRecordsReadWhereEachRecordWasWritten(t *testing.T) {
	projects := t.TempDir()
	with := func(line claudeLine, entrypoint string) claudeLine {
		line["entrypoint"] = entrypoint
		return line
	}
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"),
		with(claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start"), "remote"),
		with(claudeAssistant("a1", "s1", 1, "/work/app", "main", "ok"), "cli"),
		with(claudeUser("u2", "s1", "p2", 2, "/work/app", "main", "again"), "claude-desktop"),
		with(claudeAssistant("a2", "s1", 3, "/work/app", "main", "ok"), "claude-vscode"),
		with(claudeUser("u3", "s1", "p3", 4, "/work/app", "main", "more"), "sdk-ts"),
		claudeAssistant("a3", "s1", 5, "/work/app", "main", "ok"),
		with(claudeUser("u4", "s1", "p4", 6, "/work/app", "main", "from the app"), "remote_desktop"),
		with(claudeAssistant("a4", "s1", 7, "/work/app", "main", "ok"), "remote_mobile"),
		with(claudeUser("u5", "s1", "p5", 8, "/work/app", "main", "almost"), "remoteish"),
	)
	session := sessionByID(t, readClaude(t, projects), "s1")
	want := map[string]domain.SessionOrigin{
		"u1": domain.SessionOriginCloud, "a1": domain.SessionOriginLocal, "u2": domain.SessionOriginLocal,
		"a2": domain.SessionOriginLocal, "u3": "", "a3": "",
		"u4": domain.SessionOriginCloud, "a4": domain.SessionOriginCloud, "u5": "",
	}
	if len(session.Items) != len(want) {
		t.Fatalf("items = %+v", session.Items)
	}
	for _, item := range session.Items {
		if item.Origin() != want[item.ID] {
			t.Errorf("%s: %q, want %q", item.ID, item.Origin(), want[item.ID])
		}
	}
}

// The read cache keeps where each record was written: a second read, from
// the cache, gives the same.
func TestClaudeRecordsKeepWhereEachRecordWasWrittenInTheCache(t *testing.T) {
	projects, cache := t.TempDir(), t.TempDir()
	user := claudeUser("u1", "s1", "p1", 0, "/work/app", "main", "start")
	user["entrypoint"] = "remote"
	writeClaudeFile(t, filepath.Join(projects, "-work-app", "s1.jsonl"), user, claudeAssistant("a1", "s1", 1, "/work/app", "main", "ok"))
	for run := 0; run < 2; run++ {
		batch, err := NewClaudeRecords(projects).WithCache(cache).ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		items := sessionByID(t, batch, "s1").Items
		if len(items) != 2 || items[0].Origin() != domain.SessionOriginCloud || items[1].Origin() != "" {
			t.Fatalf("read %d: %+v", run+1, items)
		}
	}
}
