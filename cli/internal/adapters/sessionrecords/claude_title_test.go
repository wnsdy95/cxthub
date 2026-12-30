package sessionrecords

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

const (
	titleSession = "s1"
	remoteEnv    = "cse_01Synthetic"
	remoteOwn    = "session_01Synthetic"
	remoteOther  = "session_01Another"
)

func customTitle(text any) claudeLine {
	return claudeLine{"type": "custom-title", "customTitle": text, "sessionId": titleSession}
}

func madeTitle(text any) claudeLine {
	return claudeLine{"type": "ai-title", "aiTitle": text, "sessionId": titleSession}
}

func titleUser(id string, second int) claudeLine {
	return claudeUser(id, titleSession, "p1", second, "/work/app", "main", "said")
}

// titleCall is a call of one of the tools whose answers name a session.
func titleCall(id, call, tool string, second int, input map[string]any) claudeLine {
	return claudeAssistant(id, titleSession, second, "/work/app", "main", []any{map[string]any{"type": "tool_use", "id": call, "name": tool, "input": input}})
}

func titleAnswer(id, call string, second int, content any) claudeLine {
	return claudeUser(id, titleSession, "p1", second, "/work/app", "main", toolResult(call, content))
}

func namesSession(id, title string) string {
	raw, _ := json.Marshal(map[string]any{"ccr": map[string]any{"id": id, "title": title}, "lineage": []any{}})
	return string(raw)
}

func readTitle(t *testing.T, remote string, lines ...any) domain.RecordedTitle {
	t.Helper()
	projects := t.TempDir()
	writeClaudeFile(t, filepath.Join(projects, "-work-app", titleSession+".jsonl"), lines...)
	batch, err := NewClaudeRecords(projects).WithRemoteSession(remote).ReadSessionRecords(context.Background(), testScope)
	if err != nil {
		t.Fatal(err)
	}
	return sessionByID(t, batch, titleSession).Title()
}

func TestClaudeRecordsReadTheTitleOfASession(t *testing.T) {
	person, tool := domain.SessionTitleByPerson, domain.SessionTitleByTool
	titled := func(text string, by domain.SessionTitleBy, item string) domain.RecordedTitle {
		return domain.RecordedTitle{Text: text, By: by, Item: item}
	}
	other := customTitle("Of another session")
	other["sessionId"] = "s2"
	for name, c := range map[string]struct {
		lines []any
		want  domain.RecordedTitle
	}{
		"none":                    {[]any{titleUser("u1", 0)}, domain.RecordedTitle{}},
		"before the first record": {[]any{madeTitle("Orders page"), titleUser("u1", 0)}, titled("Orders page", tool, "")},
		"after a record":          {[]any{titleUser("u1", 0), madeTitle("Orders page"), titleUser("u2", 1)}, titled("Orders page", tool, "u1")},
		"a person's over a later one the tool made": {[]any{titleUser("u1", 0), customTitle("Main work session"), titleUser("u2", 1), madeTitle("Orders page")},
			titled("Main work session", person, "u1")},
		"the last of several": {[]any{customTitle("First"), titleUser("u1", 0), customTitle("Second"), titleUser("u2", 1)}, titled("Second", person, "u1")},
		"written again at a later start": {[]any{titleUser("u1", 0), customTitle("Main work session"), titleUser("u2", 1), customTitle("Main work session")},
			titled("Main work session", person, "u1")},
		"another one, and the first again": {[]any{titleUser("u1", 0), customTitle("First"), customTitle("Second"), titleUser("u2", 1), customTitle("First")}, titled("First", person, "u2")},
		"an unfinished last line": {[]any{titleUser("u1", 0), customTitle("Main work session"), `{"type":"custom-title","customTitle":"Half`},
			titled("Main work session", person, "u1")},
		"not a text":                   {[]any{titleUser("u1", 0), customTitle("Main work session"), customTitle(7), customTitle(nil)}, titled("Main work session", person, "u1")},
		"empty, and blank":             {[]any{titleUser("u1", 0), madeTitle("Orders page"), madeTitle(""), customTitle(" \n\t")}, titled("Orders page", tool, "u1")},
		"of another session":           {[]any{titleUser("u1", 0), other}, domain.RecordedTitle{}},
		"far too long":                 {[]any{titleUser("u1", 0), customTitle(strings.Repeat("a", titleBytesLimit+1))}, domain.RecordedTitle{}},
		"lines and control characters": {[]any{titleUser("u1", 0), customTitle("Main\nwork\u202e \x1b[31msession")}, titled("Main work [31msession", person, "u1")},
	} {
		if got := readTitle(t, "", c.lines...); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

// The title a cloud session's app shows stands in no line of its own. It is
// read from an answer that is of this session, and never from another one.
func TestClaudeRecordsReadTheTitleTheAppShows(t *testing.T) {
	const get, set = claudeGetSessionTool, claudeSetTitleTool
	blocks := func(texts ...string) []any {
		out := make([]any, len(texts))
		for index, text := range texts {
			out[index] = map[string]any{"type": "text", "text": text}
		}
		return out
	}
	own := domain.RecordedTitle{Text: "Main work session", By: domain.SessionTitleByTool, Item: "a1"}
	answer := namesSession(remoteOwn, "Main work session")
	for name, c := range map[string]struct {
		remote, tool string
		input        map[string]any
		content      any
		want         domain.RecordedTitle
	}{
		"its own, asked without a session":          {"", get, map[string]any{}, blocks(answer), own},
		"its own, in the cloud session":             {remoteEnv, get, map[string]any{}, blocks(answer), own},
		"its own, asked by its identifier":          {remoteEnv, get, map[string]any{"session_id": remoteOwn}, answer, own},
		"its own, named by itself":                  {remoteEnv, set, map[string]any{"session_id": remoteOwn, "title": "Main work session"}, blocks(answer), own},
		"asked by an identifier, not known whose":   {"", get, map[string]any{"session_id": remoteOwn}, blocks(answer), domain.RecordedTitle{}},
		"asked with an empty one, not known whose":  {"", get, map[string]any{"session_id": nil}, blocks(answer), domain.RecordedTitle{}},
		"named, not known whose":                    {"", set, map[string]any{"session_id": remoteOwn, "title": "Main work session"}, blocks(answer), domain.RecordedTitle{}},
		"another session's":                         {remoteEnv, get, map[string]any{"session_id": remoteOther}, blocks(namesSession(remoteOther, "Elsewhere")), domain.RecordedTitle{}},
		"another session's, named":                  {remoteEnv, set, map[string]any{"session_id": remoteOther}, blocks(namesSession(remoteOther, "Elsewhere")), domain.RecordedTitle{}},
		"another's, though none was named":          {remoteEnv, get, map[string]any{}, blocks(namesSession(remoteOther, "Elsewhere")), domain.RecordedTitle{}},
		"wrapped in other text":                     {"", get, map[string]any{}, blocks("<other-session>" + answer + "</other-session>"), domain.RecordedTitle{}},
		"followed by other text":                    {"", get, map[string]any{}, blocks(answer + " and more"), domain.RecordedTitle{}},
		"of two parts":                              {"", get, map[string]any{}, blocks(answer, "more"), domain.RecordedTitle{}},
		"without an identifier of a session":        {"", get, map[string]any{}, blocks(namesSession("", "Main work session")), domain.RecordedTitle{}},
		"without a title":                           {"", get, map[string]any{}, blocks(namesSession(remoteOwn, "")), domain.RecordedTitle{}},
		"the same text as another tool's answer":    {"", "mcp__other__get_session", map[string]any{}, blocks(answer), domain.RecordedTitle{}},
		"the same text as what a command wrote out": {"", "Bash", map[string]any{"command": "cat answer.json"}, answer, domain.RecordedTitle{}},
	} {
		got := readTitle(t, c.remote, titleUser("u1", 0), titleCall("c1", "call-1", c.tool, 1, c.input), titleAnswer("a1", "call-1", 2, c.content), titleUser("u2", 3))
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
	// An answer whose call this file does not hold is not known to be this
	// session's.
	if got := readTitle(t, remoteEnv, titleUser("u1", 0), titleAnswer("a1", "call-1", 2, blocks(answer))); got.Text != "" {
		t.Errorf("an answer without its call: %+v", got)
	}
	// Between the name a person gave in the tool and the app's, the newer one
	// counts; both come before a title the tool made.
	asked := []any{titleCall("c1", "call-1", get, 1, map[string]any{}), titleAnswer("a1", "call-1", 2, blocks(answer))}
	after := append(append([]any{customTitle("Named before")}, asked...), madeTitle("Made after"))
	if got := readTitle(t, remoteEnv, after...); got != own {
		t.Errorf("a name before the app's title: %+v", got)
	}
	want := domain.RecordedTitle{Text: "Named after", By: domain.SessionTitleByPerson, Item: "a1"}
	if got := readTitle(t, remoteEnv, append(append([]any{}, asked...), customTitle("Named after"))...); got != want {
		t.Errorf("a name after the app's title: %+v", got)
	}
	// Claude Code writes the last name again at a later start. That is no new
	// name, and the app's title stays; another name is one.
	again := append(append([]any{titleUser("u1", 0), customTitle("Named before")}, asked...), titleUser("u2", 3), customTitle("Named before"))
	if got := readTitle(t, remoteEnv, again...); got != own {
		t.Errorf("the name before the app's title, written again: %+v", got)
	}
	want.Item = "u2"
	if got := readTitle(t, remoteEnv, append(again, customTitle("Named after"))...); got != want {
		t.Errorf("another name after that: %+v", got)
	}
}

// A session continued under its identifier in another file has the newest
// title of both, at a record of its own: the later file begins with a copy.
func TestClaudeRecordsReadTheTitleOfASessionInTwoFiles(t *testing.T) {
	early := []any{customTitle("Before"), titleUser("u1", 0), titleUser("u2", 1)}
	ask := titleCall("c1", "call-1", claudeGetSessionTool, 6, map[string]any{})
	shown := titleAnswer("a1", "call-1", 7, namesSession(remoteOwn, "Main work session"))
	for name, c := range map[string]struct {
		later []any
		want  domain.RecordedTitle
	}{
		"the app's title, then the same name": {[]any{titleUser("u1", 0), titleUser("u3", 5), ask, shown, customTitle("Before")}, domain.RecordedTitle{Text: "Main work session", By: domain.SessionTitleByTool, Item: "a1"}},
		"the same name, then the app's title": {[]any{customTitle("Before"), titleUser("u1", 0), titleUser("u3", 5), ask, shown}, domain.RecordedTitle{Text: "Main work session", By: domain.SessionTitleByTool, Item: "a1"}},
		"named again in the later file":       {[]any{customTitle("After"), titleUser("u1", 0), titleUser("u2", 1), titleUser("u3", 5)}, domain.RecordedTitle{Text: "After", By: domain.SessionTitleByPerson, Item: "u3"}},
		"named among its own records":         {[]any{titleUser("u1", 0), titleUser("u3", 5), titleUser("u4", 6), customTitle("After"), titleUser("u5", 7)}, domain.RecordedTitle{Text: "After", By: domain.SessionTitleByPerson, Item: "u4"}},
		"the same name":                       {[]any{customTitle("Before"), titleUser("u1", 0), titleUser("u3", 5)}, domain.RecordedTitle{Text: "Before", By: domain.SessionTitleByPerson}},
		"no name in the later file":           {[]any{titleUser("u1", 0), titleUser("u3", 5)}, domain.RecordedTitle{Text: "Before", By: domain.SessionTitleByPerson}},
	} {
		projects := t.TempDir()
		writeClaudeFile(t, filepath.Join(projects, "-work-app", titleSession+".jsonl"), early...)
		writeClaudeFile(t, filepath.Join(projects, "-work-app-feature", titleSession+".jsonl"), c.later...)
		if got := sessionByID(t, readClaude(t, projects), titleSession).Title(); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

// A cached read goes on from where it ended, also between a question for the
// title and its answer, and an entry of the layout before the titles, or one
// read as another cloud session's, is read again.
func TestClaudeRecordsKeepTheTitleInTheCache(t *testing.T) {
	projects, cache := t.TempDir(), t.TempDir()
	path := filepath.Join(projects, "-work-app", titleSession+".jsonl")
	read := func(remote string) domain.RecordedTitle {
		t.Helper()
		batch, err := NewClaudeRecords(projects).WithCache(cache).WithRemoteSession(remote).ReadSessionRecords(context.Background(), testScope)
		if err != nil {
			t.Fatal(err)
		}
		return sessionByID(t, batch, titleSession).Title()
	}
	entry := func() (kept claudeFileCache) {
		t.Helper()
		if !loadCache(cacheFile(cache, "claude", path), &kept) {
			t.Fatal("no cache entry")
		}
		return kept
	}
	lines := []any{titleUser("u1", 0), customTitle("Named"), titleCall("c1", "call-1", claudeGetSessionTool, 1, map[string]any{})}
	named := domain.RecordedTitle{Text: "Named", By: domain.SessionTitleByPerson, Item: "u1"}
	shown := domain.RecordedTitle{Text: "Main work session", By: domain.SessionTitleByTool, Item: "a1"}
	writeClaudeFile(t, path, lines...)
	for range 2 {
		if got := read(remoteEnv); got != named {
			t.Fatalf("before the answer: %+v", got)
		}
	}
	before := entry()
	lines = append(lines, titleAnswer("a1", "call-1", 2, namesSession(remoteOwn, "Main work session")))
	writeClaudeFile(t, path, lines...)
	for range 2 {
		if got := read(remoteEnv); got != shown {
			t.Fatalf("after the answer: %+v", got)
		}
	}
	if after := entry(); before.Offset == 0 || after.Offset <= before.Offset || !reflect.DeepEqual(before.Asked, map[string]bool{"call-1": true}) || len(after.Asked) != 0 {
		t.Fatalf("the entries: %+v, then %+v", before, after)
	}
	if got := read("cse_01Another"); got != named {
		t.Fatalf("read as another cloud session's: %+v", got)
	}
	// A read that goes on knows which name was written before.
	lines = append(lines, titleUser("u2", 3), customTitle("Named"))
	writeClaudeFile(t, path, lines...)
	if got := read(remoteEnv); got != shown {
		t.Fatalf("the name written again: %+v", got)
	}
	read("cse_01Another")
	// An earlier cxt left an entry without titles.
	stale := entry()
	stale.Layout, stale.Titles = 4, claudeTitles{}
	storeCache(cacheFile(cache, "claude", path), stale)
	if got := read("cse_01Another"); got != named || entry().Layout != claudeCacheLayout {
		t.Fatalf("after an entry of layout 4: %+v", got)
	}
}

// A name has its place among the items by the time it was given. One from before
// all of them, as a fork has of the thread it is made of, and one of which
// nothing says when it was given have none: only the owner is shown them.
func TestCodexRecordsReadTheNamesOfThreads(t *testing.T) {
	home := codexHome(t, "state_5.sqlite", "thread_history_1.sqlite")
	row := func(id string, name any) map[string]any {
		thread := codexThreadRow(id, "/work/app", nil, "paginated")
		thread["name"], thread["title"], thread["preview"] = name, "first message of "+id, "first message of "+id
		return thread
	}
	fixture := &codexFixture{threads: []map[string]any{row("named", "Main work session"), row("without-time", "Orders page"), row("unnamed", nil), row("empty", "")}}
	for _, thread := range []string{"named", "without-time", "unnamed", "empty"} {
		fixture.items = append(fixture.items, codexMessage(thread, "t1", "i1", 1000, "first message of "+thread), codexOther(thread, "t1", "i2", "agentMessage", 3000))
	}
	fixture.threads = append(fixture.threads, row("early", "Release notes"))
	fixture.items = append(fixture.items, codexMessage("early", "t1", "i1", 5000, "first message of early"), codexOther("early", "t1", "i2", "agentMessage", 6000))
	index := `{"id":"named","thread_name":"Earlier name","updated_at":"1970-01-01T00:00:00.500Z"}
{"id":"named","thread_name":"Main work session","updated_at":"1970-01-01T00:00:02Z"}
not a line of the index
{"id":"named","thread_name":"Main work session","updated_at":"1970-01-01T00:00:09Z"}
{"id":"without-time","thread_name":"Another name","updated_at":"1970-01-01T00:00:02Z"}
{"id":"early","thread_name":"Release notes","updated_at":"1970-01-01T00:00:02Z"}
`
	if err := os.WriteFile(filepath.Join(home, codexNamesIndex), []byte(index), 0o600); err != nil {
		t.Fatal(err)
	}
	batch := readCodex(t, home, fixture)
	want := map[string]domain.RecordedTitle{
		"named":        {Text: "Main work session", By: domain.SessionTitleByTool, Item: "t1/i1"},
		"without-time": {Text: "Orders page", By: domain.SessionTitleByTool},
		"early":        {Text: "Release notes", By: domain.SessionTitleByTool},
		"unnamed":      {}, "empty": {},
	}
	for id, title := range want {
		if got := sessionByID(t, batch, id).Title(); got != title {
			t.Errorf("%s: %+v, want %+v", id, got, title)
		}
	}
	for _, query := range fixture.queries {
		if strings.Contains(query, "title") || strings.Contains(query, "preview") {
			t.Errorf("asked for more than the name: %s", query)
		}
	}
}

// A Codex from before the names has no such column. That is no error, and with
// a cache it is asked once for each change of the thread list.
func TestCodexRecordsReadNamesOnlyWhereCodexKeepsThem(t *testing.T) {
	d := newCodexTestDatabases(t)
	d.write(d.state, threadRow("t-1", "/work/app", nil, "paginated"))
	var script strings.Builder
	d.items(&script, "t-1", "/work/app", 3)
	script.WriteString(d.upsert("t-1", "turn-1", "said", 11000, nil, nil, codexSaidBody("Please make the orders page")))
	d.write(d.history, script.String())
	readers := d.readers()
	title := func(step string, asked int) string {
		t.Helper()
		got, counted := readers.read(step, testScope)
		if counted.statements["names"] != asked || len(got.Unread) != 0 {
			t.Fatalf("%s: %s, not read %+v", step, counted, got.Unread)
		}
		return sessionByID(t, got, "t-1").Title().Text
	}
	if first, again := title("without the column", 1), title("nothing changed", 0); first != "" || again != "" {
		t.Fatalf("without the column: %q, %q", first, again)
	}
	d.write(d.state, "ALTER TABLE threads ADD COLUMN name TEXT;\nUPDATE threads SET name = 'Main work session', title = 'the first message';")
	if named, again := title("with a name", 1), title("nothing changed again", 0); named != "Main work session" || again != named {
		t.Fatalf("with a name: %q, %q", named, again)
	}
	// A list that cannot be read now leaves the names as they were.
	d.write(d.state, "UPDATE threads SET name = 'Another name';")
	readers.counter.fail = func(query string) error {
		if query == codexNamesQuery {
			return os.ErrPermission
		}
		return nil
	}
	batch, err := readers.cached.ReadSessionRecords(context.Background(), testScope)
	if err != nil || sessionByID(t, batch, "t-1").Title().Text != "Main work session" {
		t.Fatalf("while the list cannot be read: %+v %v", batch.Sessions, err)
	}
	readers.counter.fail = nil
	if got := title("read again", 1); got != "Another name" {
		t.Fatalf("read again: %q", got)
	}
}

// Claude Code gives a session begun by /clear or --fork-session the name of
// the one it was begun from, as a line before its first own record. Nobody
// else is to read that name for it, so the report gives it no place, however
// often the name is written, until the session gets a title of its own.
func TestANameCarriedOverFromAnotherSessionHasNoPlace(t *testing.T) {
	line := func(id, session string, second int) claudeLine {
		return claudeUser(id, session, "p"+id, second, "/work/app", "main", "said")
	}
	named := func(session, text string) claudeLine {
		return claudeLine{"type": "custom-title", "customTitle": text, "sessionId": session}
	}
	made := func(session, text string) claudeLine {
		return claudeLine{"type": "ai-title", "aiTitle": text, "sessionId": session}
	}
	copied := func(id string, second int) claudeLine {
		record := line(id, "s2", second)
		record["forkedFrom"] = map[string]any{"sessionId": titleSession, "messageUuid": id}
		return record
	}
	at := func(ordinal int) *int { return &ordinal }
	for name, c := range map[string]struct {
		lines []any
		text  string
		want  *int
	}{
		"cleared":                             {[]any{named("s2", "Work for Mina"), line("n1", "s2", 10), line("n2", "s2", 11)}, "Work for Mina", nil},
		"cleared, with a title the tool made": {[]any{made("s2", "Work for Mina"), line("n1", "s2", 10)}, "Work for Mina", nil},
		"cleared, and opened again":           {[]any{named("s2", "Work for Mina"), line("n1", "s2", 10), named("s2", "Work for Mina"), line("n2", "s2", 11)}, "Work for Mina", nil},
		"forked":                              {[]any{named("s2", "Work for Mina"), copied("o1", 1), copied("o2", 2), line("n1", "s2", 10)}, "Work for Mina", nil},
		"forked, the name after the copies":   {[]any{copied("o1", 1), copied("o2", 2), named("s2", "Work for Mina"), line("n1", "s2", 10)}, "Work for Mina", nil},
		"cleared, then named anew":            {[]any{named("s2", "Work for Mina"), line("n1", "s2", 10), named("s2", "Orders page"), line("n2", "s2", 11)}, "Orders page", at(0)},
		"forked, then named anew":             {[]any{named("s2", "Work for Mina"), copied("o1", 1), line("n1", "s2", 10), line("n2", "s2", 11), named("s2", "Orders page")}, "Orders page", at(1)},
	} {
		projects := t.TempDir()
		writeClaudeFile(t, filepath.Join(projects, "-work-app", titleSession+".jsonl"), named(titleSession, "Work for Mina"), line("o1", titleSession, 1), line("o2", titleSession, 2))
		writeClaudeFile(t, filepath.Join(projects, "-work-app", "s2.jsonl"), c.lines...)
		report := domain.BuildSegmentReport(domain.SegmentInputs{Git: domain.GitRecords{Root: "/work/app"}, Sessions: readClaude(t, projects).Sessions})
		var got *domain.SessionTitle
		for _, session := range report.Sessions {
			if session.ID == "s2" {
				got = session.Title
			}
		}
		if got == nil || got.Text != c.text || (got.AtOrdinal == nil) != (c.want == nil) || c.want != nil && *got.AtOrdinal != *c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
