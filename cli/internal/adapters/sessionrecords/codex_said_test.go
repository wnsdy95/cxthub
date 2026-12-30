package sessionrecords

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A Codex item has a folder only where a command ran, so a thread is where it
// began until then. What was converted or copied into a thread is told by the
// names of its turns and by a time before the thread was made.
func TestMarksOfCodexThreads(t *testing.T) {
	scope, home := saidPlaces(t)
	at := func(second int) int64 { return claudeMs(second) }
	thread := func(id, folder string, origin any, second int) map[string]any {
		row := codexThreadRow(id, folder, origin, "paginated")
		row["created_at_ms"] = at(second)
		return row
	}
	fixture := &codexFixture{
		threads: []map[string]any{
			thread("here", home+"/app", nil, 0),
			thread("both", home+"/app", nil, 0),
			thread("converted", home+"/app", nil, 0),
			thread("copied", home+"/app", nil, 20),
			thread("clone", home+"/other", "git@example.test:team/app.git", 0),
			thread("child", home+"/plain", nil, 0),
		},
		edges: []map[string]any{{"parent_thread_id": "both", "child_thread_id": "child"}},
		items: []map[string]any{
			codexMessage("here", "turn-here-1", "i1", at(0), "begin"), codexCommand("here", "turn-here-2", "i1", at(20), at(10), at(20), home+"/app/pkg", nil, nil), codexMessage("here", "turn-here-3", "i1", at(30), "more"),
			codexMessage("both", "turn-both-1", "i1", at(0), "begin"), codexCommand("both", "turn-both-2", "i1", at(20), at(10), at(20), home+"/other", nil, nil), codexMessage("both", "turn-both-3", "i1", at(30), "more"),
			codexMessage("converted", "rollout-2", "item-1", at(0), "begin"), codexMessage("converted", "turn-converted-1", "i1", at(30), "more"),
			codexMessage("copied", "turn-copied-1", "i1", at(0), "begin"), codexMessage("copied", "turn-copied-2", "i1", at(30), "more"),
			codexMessage("clone", "turn-clone-1", "i1", at(0), "begin"), codexCommand("clone", "turn-clone-2", "i1", at(20), at(20), at(20), home+"/other/pkg", nil, nil),
			codexMessage("child", "turn-child-1", "i1", at(5), "look"), codexCommand("child", "turn-child-2", "i1", at(20), at(20), at(20), home+"/app", nil, nil), codexCommand("child", "turn-child-3", "i1", at(30), at(30), at(30), home+"/app", nil, nil),
		},
	}
	scope.Origin = testScope.Origin
	files := codexHome(t, "state_5.sqlite", "thread_history_1.sqlite")
	for name, reader := range map[string]*CodexRecords{
		"without a cache": {home: files, rows: fixture.rows, normalize: testNormalize},
		"with one":        {home: files, rows: fixture.rows, normalize: testNormalize, cache: t.TempDir(), now: time.Now},
	} {
		batch, err := reader.ReadSessionRecords(context.Background(), scope)
		if err != nil {
			t.Fatal(err)
		}
		for id, want := range map[string]string{
			"here":      "0@0 1@10 2@30",
			"both":      "2@30",
			"converted": "1@30",
			"copied":    "1@30",
			"clone":     "0@0 1@20",
			"child":     "1@20 2@30",
		} {
			if got := marksOf(t, batch, scope, id); got != want {
				t.Errorf("%s, %s: %q, want %q", name, id, got, want)
			}
		}
	}
	if domain.SaidSinceMs > at(0) {
		t.Fatal("the times of this test are before the marks begin")
	}
}
