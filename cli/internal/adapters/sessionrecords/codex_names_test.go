package sessionrecords

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// codexSaidBody is a message of a person as Codex writes it, with a picture
// beside its text, and a part of no known shape.
func codexSaidBody(parts ...string) map[string]any {
	content := []any{map[string]any{"type": "localImage", "path": "/tmp/shot.png"}, "of no kind"}
	for _, part := range parts {
		content = append(content, map[string]any{"type": "text", "text": part, "text_elements": []any{}})
	}
	return map[string]any{"type": "userMessage", "clientId": "c", "content": content}
}

// invented is a key nobody has, in two halves so that no scanner takes it for
// one.
const invented = "ghp_Zx81QmT7vK2p" + "R9sLw4Yb6NcE3hJd5UfAg0Vt"

// Codex makes a name of the message itself when the model gives it none, and
// cuts a name. Neither the message nor half a key is a title.
func TestANameMadeOfAMessageIsNoTitle(t *testing.T) {
	home := codexHome(t, "state_5.sqlite", "thread_history_1.sqlite")
	fixture := &codexFixture{}
	want := map[string]string{}
	add := func(id, name, title string, messages ...string) {
		thread := codexThreadRow(id, "/work/app", nil, "paginated")
		thread["name"] = name
		fixture.threads = append(fixture.threads, thread)
		want[id] = title
		for index, message := range messages {
			fixture.items = append(fixture.items, codexMessage(id, "t1", string(rune('a'+index)), int64(1000+index), message))
		}
		fixture.items = append(fixture.items, codexOther(id, "t1", "z", "agentMessage", 2000))
	}
	const orders = "Refund order 1182 for Mina Park, she wrote that her card was charged twice last week."
	add("made", "Refund a double charge", "Refund a double charge", orders)
	add("begins-as-the-message", "Refund order 1182", "Refund order 1182", orders)
	add("cut", "Refund order 1182 for Mina Park, she wrote that her card wa\u2026", "", orders)
	add("cut-another-way", "Refund order 1182 for Mina Park...", "", orders)
	add("cut-and-said-nowhere", "Something else that was cut her\u2026", "", orders)
	add("the-message", "Is the shop open on Monday?", "", "Is the shop open on Monday?")
	add("a-later-message", "Tell Mina Park about the visit", "", "List the files.", "Tell Mina Park about [the visit](https://example.test/a/b?c=1)")
	add("half-a-key", "Set up release: "+invented[:20], "", "Prepare the release with "+invented+" as the token.")
	add("half-a-key-in-other-words", "Release with token="+invented[:17], "", "Prepare the release with "+invented+" as the token.")
	add("half-a-key-up-to-a-dash", "Rotate 7f3a91c2-5d0e-4b86", "", "Rotate 7f3a91c2-5d0e-4b86-a1c9 before Friday.")
	add("a-whole-word", "Rename legacy_api2 in src", "Rename legacy_api2 in src", "Give src/legacy_api2/main.go and legacy_api2_test.go a better name.")
	add("without-a-message", "Nightly report", "")
	// Codex gives a fork the name and none of the messages.
	add("fork", "Is the shop open on Monday?", "", "Something else: fix the spelling.")
	// The messages of a thread elsewhere are read only when its name is one
	// that counts here.
	elsewhere := func(id, name, message string) {
		thread := codexThreadRow(id, "/somewhere/else", nil, "paginated")
		thread["name"] = name
		fixture.threads = append(fixture.threads, thread)
		fixture.items = append(fixture.items, codexMessage(id, "t1", "a", 1000, message))
	}
	add("fork-of-one-elsewhere", "Is the gate open?", "", "Something else again.")
	elsewhere("elsewhere", "Is the gate open?", "Is the gate open?")
	elsewhere("another-elsewhere", "A name of its own", "What is it about?")
	unread := codexThreadRow("unread", "/work/app", nil, "paginated")
	unread["name"] = "Cannot be compared"
	fixture.threads, want["unread"] = append(fixture.threads, unread), ""
	fixture.items = append(fixture.items, codexOther("unread", "t1", "a", "userMessage", 1000))
	batch := readCodex(t, home, fixture)
	for id, title := range want {
		if got := sessionByID(t, batch, id).Title().Text; got != title {
			t.Errorf("%s: %q, want %q", id, got, title)
		}
	}
	for _, query := range fixture.queries {
		if strings.HasPrefix(query, codexSaidQuery) && (strings.Contains(query, "'another-elsewhere'") || !strings.Contains(query, "'elsewhere'")) {
			t.Errorf("compared: %s", query)
		}
	}
	// Without a history nothing can be compared.
	fixture.fail = map[string]error{codexSaidQuery: os.ErrPermission}
	for _, session := range readCodex(t, home, fixture).Sessions {
		if got := session.Title(); got.Text != "" {
			t.Errorf("%s, while the messages cannot be read: %+v", session.ID, got)
		}
	}
}

// Codex gives a fork the name of the thread it is made of, which may be one
// that nobody else is ever shown. The report gives that name no place, until
// the fork gets a name of its own.
func TestTheNameOfACodexForkHasNoPlace(t *testing.T) {
	const parents = `{"id":"parent","thread_name":"Work for Mina","updated_at":"1970-01-01T00:00:02Z"}
`
	at := func(ordinal int) *int { return &ordinal }
	for step, c := range map[string]struct {
		name, index string
		want        *int
	}{
		"forked":                      {"Work for Mina", `{"id":"fork","thread_name":"Work for Mina","updated_at":"1970-01-01T00:00:04Z"}`, nil},
		"forked, with no line for it": {"Work for Mina", "", nil},
		"forked, then named anew":     {"Orders page", `{"id":"fork","thread_name":"Orders page","updated_at":"1970-01-01T00:00:07Z"}`, at(1)},
	} {
		home := codexHome(t, "state_5.sqlite", "thread_history_1.sqlite")
		if err := os.WriteFile(filepath.Join(home, codexNamesIndex), []byte(parents+c.index+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		parent, fork := codexThreadRow("parent", "/work/app", nil, "paginated"), codexThreadRow("fork", "/work/app", nil, "paginated")
		parent["name"], fork["name"] = "Work for Mina", c.name
		batch := readCodex(t, home, &codexFixture{threads: []map[string]any{parent, fork}, items: []map[string]any{
			codexMessage("parent", "t1", "i1", 1000, "Sum up what Mina asked for"), codexOther("parent", "t1", "i2", "agentMessage", 3000),
			codexMessage("fork", "t2", "i3", 5000, "Fix the spelling"), codexOther("fork", "t2", "i4", "agentMessage", 6000), codexOther("fork", "t2", "i5", "agentMessage", 8000),
		}})
		report := domain.BuildSegmentReport(domain.SegmentInputs{Git: domain.GitRecords{Root: "/work/app"}, Sessions: batch.Sessions})
		titles := map[string]*domain.SessionTitle{}
		for _, session := range report.Sessions {
			titles[session.ID] = session.Title
		}
		if got := titles["parent"]; got == nil || got.Text != "Work for Mina" || got.AtOrdinal == nil || *got.AtOrdinal != 0 {
			t.Errorf("%s: the parent: %+v", step, got)
		}
		if got := titles["fork"]; got == nil || got.Text != c.name || (got.AtOrdinal == nil) != (c.want == nil) || c.want != nil && *got.AtOrdinal != *c.want {
			t.Errorf("%s: the fork: %+v", step, got)
		}
	}
}

// Of a message in Markdown Codex keeps the text and the code.
func TestANameIsToldFromTheMessageItWasMadeOf(t *testing.T) {
	const fence = "```"
	for name, c := range map[string]struct {
		name, message string
		want          bool
	}{
		"as it is":              {"Fix the bug", "Fix the bug", true},
		"with spaces and lines": {"Fix the bug now", "\n  Fix\tthe\nbug \u3000 now \n", true},
		"emphasis and code":     {"Tell Dana the price: 1,200 euros", "Tell **Dana** the _price_: `1,200` euros", true},
		"a heading":             {"Orders Make the page", "# Orders\n\nMake the page", true},
		"a link":                {"See the visit now", "See [the visit](https://example.test/a_(b)?c=1 \"Visit\") now", true},
		"a link by its name":    {"See the visit now", "See [the visit][v1] now\n\n[v1]: https://example.test/visit", true},
		"a picture":             {"See the shot", "See ![the shot](/tmp/shot-1.png)", true},
		"an address":            {"See https://example.test/a", "See <https://example.test/a>", true},
		"a list":                {"Fix this first then that", "Fix this\n1. first\n2. then that", true},
		"code":                  {"Explain func main() {}", "Explain\n" + fence + "go\nfunc main() {}\n" + fence, true},
		"a tag":                 {"Make it bold", "Make <b class=\"x\">it</b> bold", true},
		"a block of HTML":       {"Fix this", "<div>\nold text\n</div>\n\nFix this", true},
		"a type in code":        {"Return List<String> from the file", "Return `List<String>` from [the file](src/a1.go)", true},
		"Korean":                {"\uc8fc\ubb38 \ud398\uc774\uc9c0\ub97c \uace0\uccd0 \uc918", "**\uc8fc\ubb38 \ud398\uc774\uc9c0**\ub97c \uace0\uccd0 \uc918", true},
		"no letter":             {"\U0001f44d", "\U0001f44d", true},
		"after 2000 characters": {"Fix the bug", "Fix the bug" + strings.Repeat(" ", 2000) + "of yesterday", true},
		"some of its words":     {"Fix the bug", "Fix the bug of yesterday", false},
		"words left out":        {"Fix bug", "Fix the bug", false},
		"another case":          {"Fix The Bug", "Fix the bug", false},
		"a picture's text":      {"\U0001f44e", "\U0001f44d", false},
		"another text":          {"Correct a fault", "Fix the bug", false},
	} {
		if got := codexNameIsWords(c.name, []string{codexSaid([]string{c.message})}); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	// An editor puts what it knows before the request, which is all of the
	// message that Codex makes a name of, and a message can have parts.
	said := codexSaid([]string{"# Context from my IDE setup:\n\n## Open tabs:\n- a.go\n\n## My request for Codex:\nFix the bug\n", "in a.go"})
	if said != "Fix the bug in a.go" {
		t.Errorf("a request with its context: %q", said)
	}
}

// A name is compared once, with a statement of its own, and again when it is
// another one. One that could not be compared yet is none until it can be.
func TestCodexRecordsCompareANameOnce(t *testing.T) {
	d := newCodexTestDatabases(t)
	d.write(d.state, "ALTER TABLE threads ADD COLUMN name TEXT;\n"+threadRow("t-1", "/work/app", nil, "paginated")+"UPDATE threads SET name = 'Is the shop open?';")
	d.write(d.history, d.upsert("t-1", "turn-1", "said", 11000, nil, nil, codexSaidBody("Is the **shop**", "open?")))
	readers := d.readers()
	title := func(step string, compared int) string {
		t.Helper()
		got, counted := readers.read(step, testScope)
		if counted.statements["said"] != compared || len(got.Unread) != 0 {
			t.Fatalf("%s: %s, not read %+v", step, counted, got.Unread)
		}
		return sessionByID(t, got, "t-1").Title().Text
	}
	if first, again := title("the message", 1), title("nothing changed", 0); first != "" || again != "" {
		t.Fatalf("the message as the name: %q, %q", first, again)
	}
	failing := true
	readers.counter.fail = func(query string) error {
		if failing && strings.HasPrefix(query, codexSaidQuery) {
			return os.ErrPermission
		}
		return nil
	}
	d.write(d.state, "UPDATE threads SET name = 'Opening hours';")
	batch, err := readers.cached.ReadSessionRecords(t.Context(), testScope)
	if err != nil || sessionByID(t, batch, "t-1").Title() != (domain.RecordedTitle{}) {
		t.Fatalf("a name that could not be compared: %+v %v", batch.Sessions, err)
	}
	failing = false
	if first, again := title("another name", 1), title("nothing changed again", 0); first != "Opening hours" || again != first {
		t.Fatalf("another name: %q, %q", first, again)
	}
	d.write(d.history, d.upsert("t-1", "turn-2", "more", 12000, nil, nil, codexSaidBody("And on Sunday?")))
	if got := title("the thread goes on", 0); got != "Opening hours" {
		t.Fatalf("the thread goes on: %q", got)
	}
}
