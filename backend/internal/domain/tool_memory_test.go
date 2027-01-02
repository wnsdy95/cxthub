package domain

import (
	"reflect"
	"strings"
	"testing"
)

const testMemoryOpener = "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\n"

func TestCompactionsAreFoundInTheirConversation(t *testing.T) {
	message := func(index int, role Role, text string) DocEventIndex {
		return DocEventIndex{Index: index, Role: string(role), Text: text}
	}
	events := []DocEventIndex{message(0, RoleUser, "Plan the parser."), message(1, RoleUser, " \n"+testMemoryOpener+"1. Concepts"), {Index: 2}, message(3, RoleAssistant, testMemoryOpener), message(4, RoleUser, "It says: "+testMemoryOpener)}
	if found := FindCompactions(events, events); !reflect.DeepEqual(found, DocCompactions{Summaries: []int{1}, Spoke: 3}) {
		t.Fatalf("in one document: %+v", found)
	}
	if found := FindCompactions(events[:3], nil); !reflect.DeepEqual(found, DocCompactions{Spoke: -1}) {
		t.Fatalf("in a document without one: %+v", found)
	}
	for _, opener := range CompactionSummaryOpeners() {
		if opener != strings.ToLower(opener) || opener == "" {
			t.Fatalf("an opener is not as the index keeps texts: %q", opener)
		}
	}
}

func TestWhoIsGivenAToolMemory(t *testing.T) {
	first, second := HashContent([]byte("first")), HashContent([]byte("second"))
	docs := map[ContentHash]DocCompactions{first: {Summaries: []int{4}, Spoke: 1}, second: {Summaries: []int{2, 7}, Spoke: 0}}
	body := AnchoredSessionBody{Content: &AnchoredContent{Parts: []AnchoredContentPart{{Doc: first, Events: 10}, {Doc: second, Events: 10}}, Events: 20}}
	compactions, known := body.Compactions(docs)
	if !known || !compactions.Bounded || !reflect.DeepEqual(compactions.At, []int{4, 12, 17}) {
		t.Fatalf("the memories of the conversation: %+v %v", compactions, known)
	}
	if _, known := body.Compactions(map[ContentHash]DocCompactions{first: docs[first]}); known {
		t.Fatal("a document nothing is known of was passed over")
	}
	for _, test := range []struct {
		name  string
		open  [][2]int
		until int
		at    int
		found bool
	}{
		{"everything is open", [][2]int{{0, 20}}, 20, 17, true},
		{"the newest stands where it is not open", [][2]int{{0, 15}}, 15, 12, true},
		{"what stands before the newest is open up to it and not it", [][2]int{{0, 17}}, 17, 12, true},
		{"the newest retells a part that is not open", [][2]int{{0, 6}, {8, 20}}, 6, 4, true},
		{"the beginning is not open", [][2]int{{2, 20}}, 0, 0, false},
		{"none is open", [][2]int{{0, 3}}, 3, 0, false},
		{"nothing is open", nil, 0, 0, false},
	} {
		until := compactions.OpenTo(test.open)
		at, found := compactions.Newest(until)
		if until != test.until || at != test.at || found != test.found {
			t.Errorf("%s: open to %d, memory %d %v", test.name, until, at, found)
		}
	}
	// One that may tell of another session is given to nobody else, whatever
	// is open.
	for name, change := range map[string]func(*AnchoredSessionBody, map[ContentHash]DocCompactions){
		"copied records": func(body *AnchoredSessionBody, _ map[ContentHash]DocCompactions) { body.CopiedRecords = 1 },
		"a named source": func(body *AnchoredSessionBody, _ map[ContentHash]DocCompactions) {
			body.CopiedFrom = []string{"session-0"}
		},
		"a memory before the agent spoke": func(_ *AnchoredSessionBody, docs map[ContentHash]DocCompactions) {
			docs[first] = DocCompactions{Summaries: []int{0, 4}, Spoke: 1}
		},
		"an agent that never spoke": func(_ *AnchoredSessionBody, docs map[ContentHash]DocCompactions) {
			docs[first], docs[second] = DocCompactions{Summaries: []int{4}, Spoke: -1}, DocCompactions{Spoke: -1}
		},
	} {
		body, changed := body, map[ContentHash]DocCompactions{first: docs[first], second: docs[second]}
		change(&body, changed)
		if compactions, known := body.Compactions(changed); !known || compactions.OpenTo([][2]int{{0, 20}}) != 0 {
			t.Errorf("%s: %+v", name, compactions)
		}
	}
	if none, known := (AnchoredSessionBody{}).Compactions(nil); !known || none.OpenTo([][2]int{{0, 5}}) != 0 {
		t.Fatalf("a session without a conversation: %+v", none)
	}
}

func TestWithheldMemoriesAreNotOpen(t *testing.T) {
	access := AnchoredContentAccess{Events: 30, Open: [][2]int{{0, 10}, {12, 20}, {25, 26}}, Withheld: []int{0, 4, 5, 19, 25}}
	given := access.Given()
	if !reflect.DeepEqual(given.Open, [][2]int{{1, 4}, {6, 10}, {12, 19}}) || given.Withheld != nil {
		t.Fatalf("given: %+v", given)
	}
	if !reflect.DeepEqual(access.Open, [][2]int{{0, 10}, {12, 20}, {25, 26}}) || !access.Withholds(19) || access.Withholds(18) {
		t.Fatalf("the access itself changed: %+v", access)
	}
	if same := (AnchoredContentAccess{Open: [][2]int{{0, 3}}}).Given(); !reflect.DeepEqual(same.Open, [][2]int{{0, 3}}) {
		t.Fatalf("without one: %+v", same)
	}
}

func TestToolMemoryTellsAnotherSession(t *testing.T) {
	var memory ToolMemory
	if !memory.Tells([]ContentBlock{{Type: "text", Text: testMemoryOpener + "Summary:\n1. Primary Request and Intent:\n   Make the parser.\n\n2. Key Technical Concepts:\n   - The limit is 30.\n\n7. Pending Tasks:\n   - Ask about the limit."}}) {
		t.Fatal("a memory with a fact tells nothing")
	}
	if memory.Cut || !strings.Contains(memory.Text, "The limit is 30.") || strings.Contains(memory.Text, "Make the parser") || strings.Contains(memory.Text, "Ask about") || strings.Contains(memory.Text, "being continued") {
		t.Fatalf("as another session is given it: %+v", memory)
	}
	if memory.Tells([]ContentBlock{{Type: "text", Text: testMemoryOpener + "1. Primary Request and Intent:\n   Make the parser.\n"}}) {
		t.Fatalf("only the session's own request: %q", memory.Text)
	}
}

func TestMemoryExcerptKeepsEverySection(t *testing.T) {
	line := "   - a fact of the work that is worth a line\n"
	text := "1. Concepts:\n" + strings.Repeat(line, 40) + "\n2. Files:\n   1. a list inside the section\n" + strings.Repeat(line, 40) + "\n3. Errors:\n   - none\n"
	short, cut := MemoryExcerpt(text, 600)
	if !cut || len([]rune(short)) > 600 || len([]rune(short)) < 450 {
		t.Fatalf("%d characters, cut %v", len([]rune(short)), cut)
	}
	if !strings.HasPrefix(short, "1. Concepts:\n") || !strings.Contains(short, "\n\n2. Files:\n   1. a list") || !strings.HasSuffix(short, "\n\n3. Errors:\n   - none") || strings.Count(short, " …") != 2 {
		t.Fatalf("the excerpt:\n%s", short)
	}
	if same, cut := MemoryExcerpt("short", 600); cut || same != "short" {
		t.Fatalf("a short one: %q %v", same, cut)
	}
	for _, room := range []int{0, 1, 2, 3, 10, 50} {
		for _, text := range []string{text, strings.Repeat("\u00e9", 80), strings.Repeat("1. a\n", 40)} {
			if short, cut := MemoryExcerpt(text, room); !cut || len([]rune(short)) > room {
				t.Fatalf("room %d: %d characters: %q", room, len([]rune(short)), short)
			}
		}
	}
}
