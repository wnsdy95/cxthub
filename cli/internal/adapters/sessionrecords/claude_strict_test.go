package sessionrecords

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// strictTestPick is one of the given pieces of JSON.
func strictTestPick(random *rand.Rand, of ...string) string { return of[random.Intn(len(of))] }

// strictTestText is a text a record may hold, as JSON. Its secrets are made
// up from numbers.
func strictTestText(random *rand.Rand) string {
	var b strings.Builder
	b.WriteByte('"')
	for range random.Intn(9) {
		switch random.Intn(17) {
		case 0:
			b.WriteString(`\n`)
		case 1:
			b.WriteString(`\u00e9\u20AC`)
		case 2:
			b.WriteString(strictTestPick(random, `\ud83d\ude00`, `\ud83d`, `\ude00x`, `\u017f`, `\u0000`))
		case 3:
			b.WriteString(strictTestPick(random, "é…", "\xff", "\xe2\x82", "ſecret", "\u2028"))
		case 4:
			fmt.Fprintf(&b, `API_TOKEN=%s%d `, "va"+"lue", random.Intn(400))
		case 5:
			fmt.Fprintf(&b, `\"password\": \"%s%d\", `, "ma"+"deup", random.Intn(400))
		case 6:
			b.WriteString("/work/app/" + strings.Repeat("aB3", 5+random.Intn(20)))
		case 7:
			for n := range 44 {
				b.WriteByte("aZ0bY1cX2dW3eV4fU5gT6hS7iR8jQ9kP-_"[(n*7+random.Intn(3))%34])
			}
		case 8:
			fmt.Fprintf(&b, "%07x ", 0xabc0000+random.Intn(99))
		case 9:
			b.WriteString(`\\\/\t\b\f\r\"`)
		case 10:
			b.WriteString("listed-value-1 ")
		case 11:
			b.WriteString(strictTestPick(random, "/Users/dev/x", "<cross-session-message from=\\\"bridge:a1\\\">", "Another Claude session sent a message:\\n"))
		case 12:
			b.WriteString(strictTestPick(random, `<task-notification>`, `<task-notification>\n<task-id>b1<\/task-id>\n<tool-use-id> call-1 </tool-use-id>`, `</task-notification>`, `<task-id>b2</task-id>`))
		default:
			b.WriteString("some words ")
		}
	}
	b.WriteByte('"')
	return b.String()
}

// strictTestValue is any JSON value.
func strictTestValue(random *rand.Rand, depth int) string {
	switch n := random.Intn(12); {
	case n < 5:
		return strictTestText(random)
	case n < 7 && depth < 4:
		return strictTestObject(random, depth, "command", "file_path", "notebook_path", "media_type", "data", "text", "type", "old_string", "runId", "agentId", "taskId", "backgroundTaskId", "senderTaskId")
	case n < 9 && depth < 4:
		var parts []string
		for range random.Intn(4) {
			parts = append(parts, strictTestValue(random, depth+1))
		}
		return "[" + strings.Join(parts, " , ") + "]"
	}
	if random.Intn(8) == 0 {
		return strictTestPick(random, "1e3", "2E-2", "1e999")
	}
	return strictTestPick(random, "0", "-12", "1.50", "true", "false", "null", "{}", "[ ]", "123456789012345678901234567890")
}

func strictTestObject(random *rand.Rand, depth int, names ...string) string {
	var parts []string
	at := random.Intn(len(names))
	for range random.Intn(4) {
		// Rarely the same name twice.
		if random.Intn(60) > 0 {
			at++
		}
		name := names[at%len(names)]
		if random.Intn(150) == 0 {
			name = strings.ToUpper(name)
		}
		parts = append(parts, fmt.Sprintf(`"%s": %s`, name, strictTestValue(random, depth+1)))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// strictTestLine is a line of a session file: mostly as Claude Code writes
// it, with now and then a field missing, twice, or of another type or name.
// said adds what tells when a record was said.
func strictTestLine(random *rand.Rand, number int, said bool) string {
	odd := func(field string, usual string) string {
		value := usual
		switch random.Intn(400) {
		case 0:
			return ""
		case 1:
			value = strictTestValue(random, 2)
		case 2:
			value = "null"
		case 3:
			return fmt.Sprintf(`"%s":%s,"%s":%s,`, field, strictTestValue(random, 3), field, usual)
		case 4:
			field = strings.ToUpper(field[:1]) + field[1:]
		case 5:
			field = strings.ReplaceAll(field, "s", `\u0073`)
		case 6:
			field = strings.ReplaceAll(field, "s", "ſ")
		}
		return fmt.Sprintf(`"%s":%s,`, field, value)
	}
	object := func(fields ...string) string {
		random.Shuffle(len(fields), func(i, j int) { fields[i], fields[j] = fields[j], fields[i] })
		return "{" + strings.TrimSuffix(strings.Join(fields, ""), ",") + "}"
	}
	quoted := func(text string) string { return `"` + text + `"` }
	kind := strictTestPick(random, "user", "user", "user", "assistant", "assistant", "assistant", "attachment", "system", "progress")
	if said && random.Intn(60) == 0 {
		kind = "queue-operation"
	}
	call := quoted(fmt.Sprintf("call-%d", number/3))
	block := func() string {
		switch strictTestPick(random, "text", "use", "use", "result", "result", "thinking", "other") {
		case "use":
			return object(odd("type", `"tool_use"`), odd("id", call), odd("name", quoted(strictTestPick(random, "Bash", "Read", "Write", "Edit", "Grep", "mcp__x"))),
				odd("input", strictTestObject(random, 1, "command", "file_path", "notebook_path", "content", "edits", "media_type", "data", "task_id", "agentId", "bash_id")))
		case "result":
			content := strictTestText(random)
			switch random.Intn(6) {
			case 0:
				content = "[" + object(odd("type", `"text"`), odd("text", strictTestText(random))) + "," + object(odd("type", `"text"`), odd("text", strictTestText(random))) + "]"
			case 1:
				content = `[{"type":"image","source":{"type":"base64","media_type":"image/png","data":` + strictTestText(random) + `}}]`
			case 2:
				content = strictTestValue(random, 1)
			}
			return object(odd("type", `"tool_result"`), odd("tool_use_id", call), odd("content", content), odd("is_error", strictTestPick(random, "true", "false")))
		case "thinking":
			return object(odd("type", `"thinking"`), odd("thinking", strictTestText(random)), odd("signature", strictTestText(random)))
		case "other":
			return object(odd("type", quoted(strictTestPick(random, "image", "redacted_thinking", ""))), odd("text", strictTestText(random)))
		}
		return object(odd("type", `"text"`), odd("text", strictTestText(random)))
	}
	content := strictTestText(random)
	if random.Intn(5) > 0 {
		var blocks []string
		for range random.Intn(4) {
			blocks = append(blocks, block())
		}
		content = "[" + strings.Join(blocks, ",") + "]"
	}
	usage := object(odd("input_tokens", fmt.Sprint(random.Intn(9))), odd("output_tokens", strictTestPick(random, "7", "0", "17", "120", "9", "3", "44", "5", "6", "8", strictTestPick(random, "-1", "1.0", "05", "12345678901234567"))), odd("cache_read_input_tokens", "3"), `"tier":"x",`)
	message := object(odd("role", quoted(strictTestPick(random, "user", "assistant", "system", ""))), odd("id", quoted(fmt.Sprintf("m%d", number/2))),
		odd("model", strictTestPick(random, `"synthetic-1"`, `"<synthetic>"`, `"\u003csynthetic>"`)), odd("usage", usage), odd("content", content))
	fields := []string{odd("type", quoted(kind)), odd("uuid", quoted(fmt.Sprintf("r%d", number))), odd("sessionId", `"session-1"`),
		odd("timestamp", quoted(fmt.Sprintf("2031-01-02T03:%02d:%02d.000Z", number/60%60, number%60))), odd("cwd", strictTestPick(random, `"/work/app"`, `"/work/app/pkg/"`)),
		odd("gitBranch", strictTestPick(random, `"main"`, `"HEAD"`)), odd("message", message)}
	for _, more := range []string{odd("version", `"1.0"`), odd("subtype", `"compact_boundary"`), odd("isCompactSummary", strictTestPick(random, "true", "false")), odd("isMeta", "true"),
		odd("entrypoint", `"cli"`), odd("cxtCopied", `"conversation"`), odd("promptId", quoted(fmt.Sprintf("p%d", number/5))), odd("sourceToolAssistantUUID", `"r1"`), odd("toolUseResult", strictTestValue(random, 1)),
		odd("isSidechain", "true"), odd("agentId", `"a1"`), odd("origin", strictTestPick(random, `{"kind":"peer","from":"bridge:b2"}`, `{"kind":"peer","from":"a1","senderTaskId":"a1"}`))} {
		if random.Intn(5) == 0 {
			fields = append(fields, more)
		}
	}
	if said && random.Intn(5) == 0 {
		fields = append(fields, odd("forkedFrom", `{"sessionId":"s0"}`))
	}
	if said && random.Intn(5) == 0 {
		fields = append(fields, odd("sentAtMs", strictTestPick(random, "1925000000000", "1925000000001", "1925000000002", "0", "12", strictTestPick(random, "-1", "1.5", `"5"`))))
	}
	if kind == "attachment" {
		fields = append(fields, `"attachment":{"type":"`+strictTestPick(random, "queued_command", "file")+`","prompt":`+strictTestText(random)+`},`)
	}
	line := object(fields...)
	switch random.Intn(40) {
	case 0:
		line = line[:random.Intn(len(line))]
	case 1:
		at := random.Intn(len(line))
		line = line[:at] + strictTestPick(random, ",", "}", "\"", "\\", "\x01", " ", "x") + line[at:]
	case 2:
		line = " \t" + line + " \r"
	}
	return strings.ReplaceAll(line, "\n", " ") + "\n"
}

// One pass over a line gives what decoding it level by level gives, or leaves
// the line alone.
func TestStrictLineReadsWhatTheDecoderReads(t *testing.T) {
	random := rand.New(rand.NewSource(11))
	strict, records, broken := 0, 0, 0
	for number := range 100000 {
		line := []byte(strictTestLine(random, number, true))
		got, ok := strictLine(line, nil)
		want := parseClaudeLine(line)
		if !json.Valid(line) {
			if broken++; ok {
				t.Fatalf("%q is no JSON and was read", line)
			}
		}
		if !ok {
			continue
		}
		strict++
		if want.bad || want.blank {
			t.Fatalf("%q was read, and the decoder reads nothing", line)
		}
		if got.conversation != want.conversation || got.peek != want.peek || got.queue != want.queue {
			t.Fatalf("%q: %+v, want %+v", line, got, want)
		}
		if !want.conversation {
			continue
		}
		records++
		if want.entry.UUID == "" || want.timeErr != nil {
			if (got.timeErr != nil) != (want.timeErr != nil) || got.entry.UUID != want.entry.UUID {
				t.Fatalf("%q: %+v, want %+v", line, got, want)
			}
			continue
		}
		want.entry.Message = nil
		for index := range want.blocks {
			block := &want.blocks[index]
			if block.Type == "tool_result" {
				block.tokens = claudeResultTokens(block.Content)
			} else {
				// What is read of a call is read of calls only.
				if block.Type != "tool_use" {
					block.Input = claudeToolInput{}
				}
			}
			block.Content = nil
			got.blocks[index].tokensRead = false
		}
		if len(want.blocks) == 0 {
			want.blocks, got.blocks = nil, nil
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q:\n%+v\nwant\n%+v", line, got, want)
		}
	}
	t.Logf("%d lines read in one pass, %d of them records, %d broken", strict, records, broken)
	if strict < 50000 || records < 30000 || broken == 0 {
		t.Fatalf("%d lines read in one pass, %d of them records, %d broken", strict, records, broken)
	}
}

// Looking through the lines as they are read finds what looking through the
// conversation finds, for any records of a session and any files it is in.
func TestLookingWhileReadingFindsWhatTheConversationHolds(t *testing.T) {
	random := rand.New(rand.NewSource(12))
	root := t.TempDir()
	loadPaths, loadOptions := capture.LoadLocalPaths, capture.LoadScrubOptions
	t.Cleanup(func() { capture.LoadLocalPaths, capture.LoadScrubOptions = loadPaths, loadOptions })
	capture.LoadLocalPaths = func(string) ([]string, string) { return []string{"/work/app"}, "/Users/dev" }
	options := capture.ScrubOptions{}
	capture.LoadScrubOptions = func(string) capture.ScrubOptions { return options }
	ctx := context.Background()
	compared, held, failed, asIs := 0, 0, 0, 0
	for round := range 700 {
		options = capture.ScrubOptions{PeerStubs: round%4 == 1, KeepLocalPaths: round%5 == 2}
		secrets := filepath.Join(root, capture.SecretsFile)
		if round%3 == 0 {
			if err := os.WriteFile(secrets, []byte("listed-value-1\nmadeup7\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		} else {
			_ = os.Remove(secrets)
		}
		files := []string{filepath.Join(root, "a", "session-1.jsonl"), filepath.Join(root, "b", "session-1.jsonl")}
		var one, two []string
		for number := range 1 + random.Intn(40) {
			one = append(one, strictTestLine(random, number, false))
		}
		two = append(two, one[:len(one)/2]...)
		for number := range random.Intn(30) {
			two = append(two, strictTestLine(random, 20+number, false))
		}
		writeClaudeContent(t, files[0], one...)
		writeClaudeContent(t, files[1], two...)
		index := NewClaudeLineIndex()
		index.LookAs(root)
		var ids []string
		seen := map[string]bool{}
		for _, path := range files {
			for _, item := range readClaudeFileInWindows(path, nil, index, 1<<random.Intn(16)).items {
				// Now and then a record the codec refuses to read.
				if !seen[item.ID] && random.Intn(6) > 0 {
					ids = append(ids, item.ID)
				}
				seen[item.ID] = true
			}
		}
		if round%50 == 7 {
			ids = append(ids, "gone")
		}
		if len(ids) == 0 {
			continue
		}
		session := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: files[0], Continued: files[1:]}
		// One record the codec refuses keeps a whole session from being
		// read, so the records are also asked about a few at a time.
		for first := 0; first < len(ids); first += 5 {
			few := ids[first:min(len(ids), first+5)]
			got, read, gotErr := NewClaudeContent().WithoutPatternScrub().WithLineIndex(index).SuspectedIn(ctx, root, session, few)
			parts, wantErr := NewClaudeContent().WithoutPatternScrub().ReadSessionParts(ctx, root, session, few, domain.SessionPartResume{})
			if (gotErr != nil) != (wantErr != nil) {
				t.Fatalf("round %d, %q: error %v, want %v", round, few, gotErr, wantErr)
			}
			if wantErr != nil {
				failed++
				continue
			}
			if !read {
				t.Fatalf("round %d: nothing was read", round)
			}
			want := capture.SuspectedInDoc(domain.SessionPartsConversation(parts.Parts), root)
			if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
				t.Fatalf("round %d, records %q: found %d, want %d\n%v\n%v", round, few, len(got), len(want), got, want)
			}
			compared, held = compared+1, held+len(want)
		}
		for _, file := range index.files {
			for _, look := range file.looks {
				if look.whole {
					asIs++
				}
			}
		}
	}
	t.Logf("%d comparisons, %d strings, %d refused by the codec, %d records looked through as read", compared, held, failed, asIs)
	if compared < 1000 || held < 1000 || failed == 0 || asIs < 1000 {
		t.Fatalf("%d comparisons, %d strings, %d refused by the codec, %d records looked through as read", compared, held, failed, asIs)
	}
}

// A value that the name of its field alone makes a secret is found too, in what
// a tool was given and in what it gave back.
func TestLookingWhileReadingFindsWhatAFieldNames(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "session-1.jsonl")
	pass, key, value := "pass"+"word", "api_"+"key", func(name string) string { return suspectedValue("field "+name, 13) }
	line := func(record, kind, block string) string {
		return `{"type":"` + kind + `","uuid":"` + record + `","sessionId":"session-1","timestamp":"2031-01-02T03:04:05Z","message":{"role":"` + kind + `","content":[` + block + `]}}` + "\n"
	}
	writeClaudeContent(t, path,
		line("r1", "assistant", `{"type":"tool_use","id":"c1","name":"mcp__db","input":{"host":"`+value("host")+`","`+pass+`":"`+value("one")+`","env":{"DB_`+strings.ToUpper(pass)+`":"`+value("two")+`"},"list":[{"`+key+`":"`+value("three")+`"}],"`+key+`":["`+value("list")+`"]}}`),
		line("r2", "user", `{"type":"tool_result","tool_use_id":"c1","content":[{"type":"text","text":"done"},{"type":"other","`+pass+`":"`+value("four")+`"}]}`))
	index := NewClaudeLineIndex()
	index.LookAs(root)
	var ids []string
	for _, item := range readClaudeFileInWindows(path, nil, index, 1<<12).items {
		ids = append(ids, item.ID)
	}
	session := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: path}
	got, read, err := NewClaudeContent().WithoutPatternScrub().WithLineIndex(index).SuspectedIn(context.Background(), root, session, ids)
	if err != nil || !read {
		t.Fatalf("read %v, %v", read, err)
	}
	parts, err := NewClaudeContent().WithoutPatternScrub().ReadSessionParts(context.Background(), root, session, ids, domain.SessionPartResume{})
	if err != nil {
		t.Fatal(err)
	}
	if want := capture.SuspectedInDoc(domain.SessionPartsConversation(parts.Parts), root); !reflect.DeepEqual(got, want) {
		t.Errorf("found %v, want %v", got, want)
	}
	for _, name := range []string{"one", "two", "three"} {
		if _, found := got[value(name)]; !found {
			t.Errorf("%s: not found", name)
		}
	}
	for _, name := range []string{"host", "list"} {
		if _, found := got[value(name)]; found {
			t.Errorf("%s: found", name)
		}
	}
}

// Files that were not looked through, or changed since, are left to a read of
// the conversation.
func TestLookingWhileReadingLeavesAChangedFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "session-1.jsonl")
	line := `{"type":"assistant","uuid":"r1","timestamp":"2031-01-02T03:04:05Z","message":{"role":"assistant","content":"said"}}`
	writeClaudeContent(t, path, line+"\n")
	session := domain.SessionRecordRanges{Provider: domain.ProviderClaude, ID: "session-1", Source: path}
	ask := func(index *ClaudeLineIndex, as string) bool {
		_, read, err := NewClaudeContent().WithLineIndex(index).SuspectedIn(context.Background(), as, session, []string{"r1"})
		if err != nil {
			t.Fatal(err)
		}
		return read
	}
	plain, looking := NewClaudeLineIndex(), NewClaudeLineIndex()
	readClaudeFileAtOnce(path, nil, plain)
	looking.LookAs(root)
	readClaudeFileAtOnce(path, nil, looking)
	if ask(nil, root) || ask(plain, root) || ask(looking, "/other") || !ask(looking, root) {
		t.Fatal("only the index that looked, as that repository, answers")
	}
	writeClaudeContent(t, path, line+"\n", line+"\n")
	if ask(looking, root) {
		t.Fatal("a changed file was answered for")
	}
}
