package sessionrecords

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Reading the commands' folders in ranges of rows finds the threads one
// statement finds, and gives way to that statement when it cannot.
func TestCodexRecordsInRangesFindTheSameThreads(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 program not available")
	}
	for _, rowless := range []bool{false, true} {
		home := t.TempDir()
		run := func(name, script string) {
			if out, err := exec.Command("sqlite3", filepath.Join(home, name), script).CombinedOutput(); err != nil {
				t.Fatalf("sqlite3: %v\n%s", err, out)
			}
		}
		var threads, items strings.Builder
		want := 0
		for thread := 0; thread < 40; thread++ {
			fmt.Fprintf(&threads, "INSERT INTO threads VALUES ('t%02d','/elsewhere',NULL,1,'items');\n", thread)
			for item := 0; item < 7; item++ {
				cwd := "/elsewhere"
				// The one command in the repository is at another place in
				// each such thread.
				if thread%4 == 0 && item == thread%7 {
					cwd = testScope.Folders[0]
					want++
				}
				raw, _ := json.Marshal(map[string]any{"type": "commandExecution", "cwd": cwd})
				fmt.Fprintf(&items, "INSERT INTO thread_items VALUES ('t%02d','u','i%d',%d,1,'%s','commandExecution',NULL,NULL);\n", thread, item, item, raw)
			}
		}
		run("state_1.sqlite", "CREATE TABLE threads (id TEXT PRIMARY KEY, cwd TEXT, git_origin_url TEXT, created_at_ms INTEGER, history_mode TEXT);\n"+
			"CREATE TABLE thread_spawn_edges (parent_thread_id TEXT, child_thread_id TEXT);\n"+threads.String())
		table := "CREATE TABLE thread_items (thread_id TEXT, turn_id TEXT, item_id TEXT, rollout_ordinal INTEGER, created_at_ms INTEGER, item_json TEXT, item_type TEXT, started_at_ms INTEGER, completed_at_ms INTEGER, PRIMARY KEY (thread_id, turn_id, item_id))"
		if rowless {
			table += " WITHOUT ROWID"
		}
		run("thread_history_1.sqlite", table+";\n"+items.String())

		one, err := NewCodexRecords(home, testNormalize).ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		reader := NewCodexRecords(home, testNormalize).InRanges()
		if got := len(reader.rowRanges(context.Background(), filepath.Join(home, "thread_history_1.sqlite"), 4)); rowless && got != 0 || !rowless && got != 4 {
			t.Fatalf("rowless %v: %d ranges", rowless, got)
		}
		ranged, err := reader.ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		if len(one.Sessions) != want || !reflect.DeepEqual(ranged, one) {
			t.Fatalf("rowless %v: %d sessions, want %d; in ranges:\n%+v\none statement:\n%+v", rowless, len(one.Sessions), want, ranged, one)
		}

		// A range that fails gives way to one statement.
		rows := reader.rows
		reader.rows = func(ctx context.Context, database, query string, row func(json.RawMessage) error) error {
			if strings.Contains(query, "rowid <") {
				return errors.New("a range failed")
			}
			return rows(ctx, database, query, row)
		}
		again, err := reader.ReadSessionRecords(context.Background(), testScope)
		if err != nil || !reflect.DeepEqual(again, one) {
			t.Fatalf("after a failed range: %v\n%+v", err, again)
		}
	}
}
