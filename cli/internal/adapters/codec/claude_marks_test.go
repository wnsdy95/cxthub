package codec

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/testutil"
)

// Every record in these tests is synthetic. They follow the shapes Claude Code
// writes: a user record's marks (isMeta, isSidechain, agentId, promptSource,
// origin) and a queued_command attachment.

// marked is what a user-side message event says about who wrote it.
type marked struct {
	Role, Author, Recipient, Text string
	Agent                         bool
}

func (m marked) String() string {
	raw, _ := json.Marshal(m)
	return string(raw)
}

var (
	markedPerson = func(text string) marked { return marked{Role: "user", Text: text} }
	markedNotice = func(text string) marked {
		return marked{Role: "user", Agent: true, Author: domain.ClaudeCodeHarnessAuthor, Text: text}
	}
	markedFrom = func(author, text string) marked { return marked{Role: "user", Agent: true, Author: author, Text: text} }
	markedTo   = func(recipient, text string) marked {
		return marked{Role: "user", Agent: true, Author: "parent-session", Recipient: recipient, Text: text}
	}
)

func markedOf(events []domain.Event) []marked {
	out := []marked{}
	for _, event := range events {
		if event.Kind != domain.EventMessage {
			continue
		}
		text := ""
		for _, block := range event.Blocks {
			text += block.Text
		}
		out = append(out, marked{Role: event.Role, Agent: event.AgentMessage, Author: event.AgentAuthor, Recipient: event.AgentRecipient, Text: text})
	}
	return out
}

// claudeTestRecord is a record line with the fields Claude Code writes on
// every record, and the ones given.
func claudeTestRecord(t *testing.T, kind string, fields map[string]any) string {
	t.Helper()
	record := map[string]any{"type": kind, "uuid": "u-" + kind, "sessionId": "parent-session", "timestamp": "2031-01-02T03:04:05.000Z", "cwd": "/work/app"}
	for key, value := range fields {
		record[key] = value
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func claudeUserText(t *testing.T, content any, fields map[string]any) string {
	t.Helper()
	all := map[string]any{"message": map[string]any{"role": "user", "content": content}}
	for key, value := range fields {
		all[key] = value
	}
	return claudeTestRecord(t, "user", all)
}

func claudeQueuedLine(t *testing.T, attachment map[string]any, fields map[string]any) string {
	t.Helper()
	all := map[string]any{"attachment": attachment}
	for key, value := range fields {
		all[key] = value
	}
	return claudeTestRecord(t, "attachment", all)
}

func decodeClaudeTest(t *testing.T, lines ...string) (domain.CIRDocument, []int) {
	t.Helper()
	return decodeClaudeWith(t, NewClaudeCodec(), lines...)
}

// decodeClaudeStubTest decodes as a repository whose segments.peer_messages
// is off does: another session's message is a stub.
func decodeClaudeStubTest(t *testing.T, lines ...string) (domain.CIRDocument, []int) {
	t.Helper()
	return decodeClaudeWith(t, NewClaudeCodec().WithPeerStubs(true), lines...)
}

func decodeClaudeWith(t *testing.T, c *ClaudeCodec, lines ...string) (domain.CIRDocument, []int) {
	t.Helper()
	doc, counts, err := c.DecodeAppendCounted(context.Background(), []byte(strings.Join(lines, "\n")+"\n"), domain.Envelope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return doc, counts
}

// crossSessionFramed is another session's words in the frame the codec puts
// them in when the tool wrote them without one.
func crossSessionFramed(from, name, words string) string {
	open := "<cross-session-message from=\"" + from + "\""
	if name != "" {
		open += " from-name=\"" + name + "\""
	}
	return "Another Claude session sent a message:\n" + open + ">\n" + words + "\n</cross-session-message>"
}

const (
	handBackText     = "Another Claude session sent a message:\n<agent-message from=\"a1\">\n[Subagent hand-back] The report follows:\n  Done.\n</agent-message>"
	crossSessionText = "Another Claude session sent a message:\n<cross-session-message from=\"bridge:session_X\" from-name=\"Review  bot\" from-mode=\"default\">\nPlease rebase onto main.\n</cross-session-message>"
	crossSessionStub = "[A message from another Claude session: Review bot]"
)

// A user record is the person's, the tool's or another agent's by its own
// marks first, then by the shared text rules, and in a sub-session's own
// file what neither names is the parent's message to the sub-agent.
func TestClaudeUserRecordsAreMarkedByWhoWroteThem(t *testing.T) {
	sub := map[string]any{"isSidechain": true, "agentId": "agent-1"}
	with := func(base map[string]any, more map[string]any) map[string]any {
		out := map[string]any{}
		for key, value := range base {
			out[key] = value
		}
		for key, value := range more {
			out[key] = value
		}
		return out
	}
	for _, tc := range []struct {
		name    string
		content any
		fields  map[string]any
		want    []marked
	}{
		{"origin human", "Fix the parser", map[string]any{"origin": map[string]any{"kind": "human"}, "promptSource": "sdk"}, []marked{markedPerson("Fix the parser")}},
		{"a sub-agent's hand-back", handBackText, map[string]any{"isMeta": true, "origin": map[string]any{"kind": "peer", "from": "a1", "name": "Fix the parser"}}, []marked{markedFrom("a1", handBackText)}},
		{"another session's message keeps its words", crossSessionText, map[string]any{"isMeta": true, "promptSource": "system",
			"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "Review  bot", "fromMode": "default", "body": "Please rebase onto main."}},
			[]marked{markedFrom("bridge:session_X", crossSessionText)}},
		{"another session without a name", "hello", map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_Y"}},
			[]marked{markedFrom("bridge:session_Y", crossSessionFramed("bridge:session_Y", "", "hello"))}},
		{"another session with a blank name", "hello", map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_Y", "name": " \n "}},
			[]marked{markedFrom("bridge:session_Y", crossSessionFramed("bridge:session_Y", "", "hello"))}},
		{"a stub stays a stub", crossSessionStub, map[string]any{"isMeta": true, "origin": map[string]any{"kind": "peer", "from": "bridge:session_X"}},
			[]marked{markedFrom("bridge:session_X", crossSessionStub)}},
		{"several blocks of another session each keep their words", []any{map[string]any{"type": "text", "text": "first"}, map[string]any{"type": "text", "text": "second"}},
			map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "n"}},
			[]marked{markedFrom("bridge:session_X", crossSessionFramed("bridge:session_X", "n", "first")), markedFrom("bridge:session_X", crossSessionFramed("bridge:session_X", "n", "second"))}},
		{"the coordinator", "The coordinator sent a message while you were working:\nStop.", with(sub, map[string]any{"isMeta": true, "origin": map[string]any{"kind": "coordinator"}}),
			[]marked{markedTo("agent-1", "The coordinator sent a message while you were working:\nStop.")}},
		{"a task notification", "<task-notification>\n<status>completed</status>\n</task-notification>", map[string]any{"origin": map[string]any{"kind": "task-notification"}},
			[]marked{markedNotice("<task-notification>\n<status>completed</status>\n</task-notification>")}},
		{"isMeta alone", "Base directory for this skill: /work/skills/review", map[string]any{"isMeta": true}, []marked{markedNotice("Base directory for this skill: /work/skills/review")}},
		{"promptSource system", "Stop hook feedback:\nThe tests failed.", map[string]any{"promptSource": "system"}, []marked{markedNotice("Stop hook feedback:\nThe tests failed.")}},
		{"a sub-session's request from its parent", "Review the parser change.", sub, []marked{markedTo("agent-1", "Review the parser change.")}},
		{"a workflow's relay of the person's request", "[Workflow harness — user request] The harness relays the request.\n  Fix it.", sub,
			[]marked{markedTo("agent-1", "[Workflow harness — user request] The harness relays the request.\n  Fix it.")}},
		{"a tool's text in a sub-session is a notice", "[Request interrupted by user for tool use]", sub, []marked{markedNotice("[Request interrupted by user for tool use]")}},
		{"a hand-back to a sub-agent names its sender", handBackText, sub, []marked{markedFrom("a1", handBackText)}},
		{"a sub-session record without agentId", "Review it.", map[string]any{"isSidechain": true}, []marked{markedPerson("Review it.")}},
		{"an origin kind not known here", "Fix the parser", map[string]any{"isSidechain": true, "agentId": "agent-1", "origin": map[string]any{"kind": "teammate"}}, []marked{markedPerson("Fix the parser")}},
		{"an origin given as text", "Fix the parser", map[string]any{"origin": "human"}, []marked{markedPerson("Fix the parser")}},
		{"a mark of another shape is lost alone", handBackText, map[string]any{"isMeta": "yes", "agentId": 7, "origin": map[string]any{"kind": "peer", "from": "a1", "name": 3}},
			[]marked{markedFrom("a1", handBackText)}},
		{"unmarked: an interrupt", "[Request interrupted by user]", nil, []marked{markedNotice("[Request interrupted by user]")}},
		{"unmarked: local command output", "<local-command-stdout>Set model to opus</local-command-stdout>", nil, []marked{markedNotice("<local-command-stdout>Set model to opus</local-command-stdout>")}},
		{"unmarked: a slash command", "<command-name>/model</command-name>", nil, []marked{markedPerson("<command-name>/model</command-name>")}},
		{"unmarked: an old hand-back", handBackText, nil, []marked{markedFrom("a1", handBackText)}},
		{"unmarked: another session's message", crossSessionText, nil, []marked{markedFrom("bridge:session_X", crossSessionText)}},
		{"unmarked: the coordinator in a main session", "The coordinator sent a message while you were working:\nStop.", nil,
			[]marked{{Role: "user", Agent: true, Author: "parent-session", Text: "The coordinator sent a message while you were working:\nStop."}}},
		{"text blocks are each the record's", []any{map[string]any{"type": "text", "text": "Fix it"}, map[string]any{"type": "tool_result", "tool_use_id": "call-1", "content": "ok"}},
			map[string]any{"origin": map[string]any{"kind": "human"}}, []marked{markedPerson("Fix it")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, counts := decodeClaudeTest(t, claudeUserText(t, tc.content, tc.fields))
			if got := markedOf(doc.Events); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got  %v\nwant %v", got, tc.want)
			}
			if len(counts) != 1 || counts[0] != len(doc.Events) {
				t.Fatalf("counts %v for %d events", counts, len(doc.Events))
			}
			if _, err := domain.CanonicalBytes(doc); err != nil {
				t.Fatalf("the document is no valid CIR: %v", err)
			}
		})
	}
}

// Where stubs are asked for (segments.peer_messages off), another Claude
// session's words are not kept whatever marks the record carries: its text is
// the stub, and whatever the other marks say, it is sent by its bridge sender
// with no recipient, the shape every reader knows a cross-session message by.
// A text is taken for a stub only when it is one stub line.
func TestClaudeAnotherSessionsWordsAreStubsWhenAsked(t *testing.T) {
	const words = "SECRET WORDS"
	envelope := "Another Claude session sent a message:\n<cross-session-message from=\"bridge:session_X\" from-name=\"n\">\n" + words + "\n</cross-session-message>"
	for _, tc := range []struct {
		name    string
		content any
		fields  map[string]any
		want    []marked
	}{
		{"isMeta alone", envelope, map[string]any{"isMeta": true}, []marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}},
		{"promptSource system alone", envelope, map[string]any{"promptSource": "system"}, []marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}},
		{"an origin kind not known here", envelope, map[string]any{"origin": map[string]any{"kind": "teammate"}}, []marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}},
		{"a bridge sender in an origin of another kind", words, map[string]any{"origin": map[string]any{"kind": "teammate", "from": "bridge:session_Z"}},
			[]marked{markedFrom("bridge:session_Z", "[A message from another Claude session: bridge:session_Z]")}},
		{"a bridge sender in a human origin", words, map[string]any{"origin": map[string]any{"kind": "human", "from": "bridge:session_Z", "name": "z"}},
			[]marked{markedFrom("bridge:session_Z", "[A message from another Claude session: z]")}},
		{"a body that begins like a stub", "[A message from another Claude session: x]\n" + words, map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "n"}},
			[]marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}},
		{"a one-line body that holds more than a stub", "[A message from another Claude session: x] " + words + "]", map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "n"}},
			[]marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}},
		{"the tag's attributes in another order", "<cross-session-message from-name=\"n\" from=\"bridge:session_X\">\n" + words, nil,
			[]marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}},
		{"the tag in a sub-session's file", "<cross-session-message from-name=\"n\" from=\"bridge:session_X\">\n" + words, map[string]any{"isSidechain": true, "agentId": "agent-1"},
			[]marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}},
		{"the tag without a sender", "<cross-session-message>\n" + words, nil, []marked{markedFrom("bridge:", "[A message from another Claude session]")}},
		{"the tag naming a sender of another form", "<cross-session-message from=\"session_X\">\n" + words, nil,
			[]marked{markedFrom("bridge:", "[A message from another Claude session: session_X]")}},
		{"a sub-agent's tag naming a bridge sender", "<agent-message from=\"bridge:session_X\">\n" + words, map[string]any{"isMeta": true},
			[]marked{markedFrom("bridge:session_X", "[A message from another Claude session: bridge:session_X]")}},
		{"a name with a bracket", words, map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "a]b"}},
			[]marked{markedFrom("bridge:session_X", "[A message from another Claude session: a b]")}},
		{"a stub without a sender stays a stub", "[A message from another Claude session]", map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X"}},
			[]marked{markedFrom("bridge:session_X", "[A message from another Claude session]")}},
		{"several blocks give one stub", []any{map[string]any{"type": "text", "text": "first"}, map[string]any{"type": "text", "text": "second"}},
			map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "n"}},
			[]marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}},
		// What only quotes the tag is the person's, and kept.
		{"a prompt that quotes the tag", "Why is <cross-session-message from=\"bridge:session_X\"> shown?", nil,
			[]marked{markedPerson("Why is <cross-session-message from=\"bridge:session_X\"> shown?")}},
		{"a sub-agent's hand-back", handBackText, map[string]any{"isMeta": true}, []marked{markedNotice(handBackText)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, _ := decodeClaudeStubTest(t, claudeUserText(t, tc.content, tc.fields))
			if got := markedOf(doc.Events); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got  %v\nwant %v", got, tc.want)
			}
		})
	}
	// A queued message is read by the same rule.
	queued := map[string]any{"type": "queued_command", "prompt": envelope, "isMeta": true}
	doc, _ := decodeClaudeStubTest(t, claudeQueuedLine(t, queued, nil))
	if got := markedOf(doc.Events); !reflect.DeepEqual(got, []marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}) {
		t.Fatalf("a queued message: %v", got)
	}
	// A stub comes back from a fork as the stub it is, also one that names
	// no sender.
	for _, content := range []string{envelope, "<cross-session-message>\n" + words} {
		doc, _ := decodeClaudeStubTest(t, claudeUserText(t, content, map[string]any{"isMeta": true}))
		records, wire := encodeClaudeTest(t, doc)
		if len(records) != 1 || records[0].Origin == nil || records[0].Origin.Kind != "peer" || !strings.HasPrefix(records[0].Origin.From, "bridge:") {
			t.Fatalf("a stub written back: %s", wire)
		}
		again, _ := decodeClaudeStubTest(t, strings.Split(strings.TrimSpace(string(wire)), "\n")...)
		if got := markedOf(again.Events); !reflect.DeepEqual(got, markedOf(doc.Events)) {
			t.Fatalf("after a fork: %v", got)
		}
	}
}

// By default another Claude session's message keeps its words, whatever
// marks the record carries, and is sent by its bridge sender with no
// recipient. A text the tool wrote in the frame that names the sender is kept
// as written; words without one are put in that frame, with the sender and
// name the marks give, so the session stays named wherever they are read.
func TestClaudeAnotherSessionsWordsAreKeptInTheirFrame(t *testing.T) {
	const words = "THE WORDS"
	envelope := "Another Claude session sent a message:\n<cross-session-message from=\"bridge:session_X\" from-name=\"n\">\n" + words + "\n</cross-session-message>"
	for _, tc := range []struct {
		name    string
		content any
		fields  map[string]any
		want    []marked
	}{
		{"isMeta alone", envelope, map[string]any{"isMeta": true}, []marked{markedFrom("bridge:session_X", envelope)}},
		{"promptSource system alone", envelope, map[string]any{"promptSource": "system"}, []marked{markedFrom("bridge:session_X", envelope)}},
		{"an origin kind not known here", envelope, map[string]any{"origin": map[string]any{"kind": "teammate"}}, []marked{markedFrom("bridge:session_X", envelope)}},
		{"a bridge sender in an origin of another kind", words, map[string]any{"origin": map[string]any{"kind": "teammate", "from": "bridge:session_Z"}},
			[]marked{markedFrom("bridge:session_Z", crossSessionFramed("bridge:session_Z", "", words))}},
		{"a bridge sender in a human origin", words, map[string]any{"origin": map[string]any{"kind": "human", "from": "bridge:session_Z", "name": "z"}},
			[]marked{markedFrom("bridge:session_Z", crossSessionFramed("bridge:session_Z", "z", words))}},
		{"a body that begins like a stub", "[A message from another Claude session: x]\n" + words, map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "n"}},
			[]marked{markedFrom("bridge:session_X", crossSessionFramed("bridge:session_X", "n", "[A message from another Claude session: x]\n"+words))}},
		// A tag no reader finds the sender in is put in the frame.
		{"the tag's attributes in another order", "<cross-session-message from-name=\"n\" from=\"bridge:session_X\">\n" + words, nil,
			[]marked{markedFrom("bridge:session_X", crossSessionFramed("bridge:session_X", "n", "<cross-session-message from-name=\"n\" from=\"bridge:session_X\">\n"+words))}},
		{"the tag in a sub-session's file", "<cross-session-message from-name=\"n\" from=\"bridge:session_X\">\n" + words, map[string]any{"isSidechain": true, "agentId": "agent-1"},
			[]marked{markedFrom("bridge:session_X", crossSessionFramed("bridge:session_X", "n", "<cross-session-message from-name=\"n\" from=\"bridge:session_X\">\n"+words))}},
		{"the tag without a sender", "<cross-session-message>\n" + words, nil, []marked{markedFrom("bridge:", crossSessionFramed("bridge:", "", "<cross-session-message>\n"+words))}},
		{"the tag naming a sender of another form", "<cross-session-message from=\"session_X\">\n" + words, nil,
			[]marked{markedFrom("bridge:", crossSessionFramed("bridge:", "", "<cross-session-message from=\"session_X\">\n"+words))}},
		{"a sub-agent's tag naming a bridge sender", "<agent-message from=\"bridge:session_X\">\n" + words, map[string]any{"isMeta": true},
			[]marked{markedFrom("bridge:session_X", "<agent-message from=\"bridge:session_X\">\n"+words)}},
		{"a name the tag could not hold as written", words, map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "say \"hi\" <to>\n you"}},
			[]marked{markedFrom("bridge:session_X", crossSessionFramed("bridge:session_X", "say hi to you", words))}},
		{"a name with a bracket", words, map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "a]b"}},
			[]marked{markedFrom("bridge:session_X", crossSessionFramed("bridge:session_X", "a]b", words))}},
		{"a stub stays a stub", "[A message from another Claude session: n]", map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X"}},
			[]marked{markedFrom("bridge:session_X", "[A message from another Claude session: n]")}},
		{"a prompt that quotes the tag", "Why is <cross-session-message from=\"bridge:session_X\"> shown?", nil,
			[]marked{markedPerson("Why is <cross-session-message from=\"bridge:session_X\"> shown?")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, _ := decodeClaudeTest(t, claudeUserText(t, tc.content, tc.fields))
			got := markedOf(doc.Events)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got  %v\nwant %v", got, tc.want)
			}
			// Every reader knows the kept text as that session's message.
			for _, event := range got {
				if !event.Agent || !strings.HasPrefix(event.Author, "bridge:") {
					continue
				}
				if _, forwarded := domain.ForwardedAgentMessage(event.Text); !forwarded {
					t.Fatalf("%q is not read as a forwarded message", event.Text)
				}
			}
		})
	}
	// A queued message is read by the same rule.
	queued := map[string]any{"type": "queued_command", "prompt": words, "origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "n"}}
	doc, _ := decodeClaudeTest(t, claudeQueuedLine(t, queued, nil))
	if got := markedOf(doc.Events); !reflect.DeepEqual(got, []marked{markedFrom("bridge:session_X", crossSessionFramed("bridge:session_X", "n", words))}) {
		t.Fatalf("a queued message: %v", got)
	}
	// The words come back from a fork as that session's message, and read
	// the same again.
	for _, content := range []string{envelope, words} {
		doc, _ := decodeClaudeTest(t, claudeUserText(t, content, map[string]any{"isMeta": true, "origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "n"}}))
		records, wire := encodeClaudeTest(t, doc)
		if len(records) != 1 || records[0].Origin == nil || records[0].Origin.Kind != "peer" || records[0].Origin.From != "bridge:session_X" {
			t.Fatalf("words written back: %s", wire)
		}
		again, _ := decodeClaudeTest(t, strings.Split(strings.TrimSpace(string(wire)), "\n")...)
		if got := markedOf(again.Events); !reflect.DeepEqual(got, markedOf(doc.Events)) {
			t.Fatalf("after a fork: %v", got)
		}
	}
}

// The forwarded envelope and the tag of another session's message are the
// shared fixture's.
func TestClaudeCrossSessionTextFollowsTheSharedFixture(t *testing.T) {
	raw, err := os.ReadFile(testutil.RepositoryPath(t, "schemas", "fixtures", "harness-text-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Forwarded struct {
			Envelope string `json:"envelope"`
			Session  string `json:"session"`
		} `json:"forwarded"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.Forwarded.Envelope != claudeForwardedEnvelope || fixture.Forwarded.Session != claudeCrossSessionTag+` from="` {
		t.Fatalf("fixture %+v; codec %q %q", fixture.Forwarded, claudeForwardedEnvelope, claudeCrossSessionTag)
	}
}

// A summary the tool wrote for a compaction stays what it was.
func TestClaudeCompactSummaryIsNotMarked(t *testing.T) {
	doc, _ := decodeClaudeTest(t, claudeUserText(t, "This session is being continued from a previous conversation.", map[string]any{"isCompactSummary": true, "isMeta": true}))
	if len(doc.Events) != 1 || !doc.Events[0].CompactSummary || doc.Events[0].AgentMessage || doc.Events[0].Role != "user" {
		t.Fatalf("compact summary: %+v", doc.Events)
	}
}

// Every case of the shared text rules, as a user record that carries no mark.
func TestClaudeUnmarkedRecordsFollowTheSharedTextRules(t *testing.T) {
	raw, err := os.ReadFile(testutil.RepositoryPath(t, "schemas", "fixtures", "harness-text-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name        string  `json:"name"`
			Text        string  `json:"text"`
			Harness     bool    `json:"harness"`
			Forwarded   *string `json:"forwarded"`
			Workflow    string  `json:"workflow"`
			AgentAuthor string  `json:"agent_author"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil || len(fixture.Cases) == 0 {
		t.Fatalf("fixture: %d cases, %v", len(fixture.Cases), err)
	}
	// The stub the codec keeps in place of another session's message is the
	// fixture's "cross-session stub" case, sent by that case's sender: the
	// web reads the session's name from that text.
	stub, sender := "", ""
	for _, tc := range fixture.Cases {
		if tc.Name == "cross-session stub" {
			stub, sender = tc.Text, tc.AgentAuthor
		}
	}
	if stub == "" || !strings.HasPrefix(sender, "bridge:") {
		t.Fatal("the fixture has no cross-session stub case with its bridge sender")
	}
	for _, tc := range fixture.Cases {
		want := markedPerson(tc.Text)
		switch {
		case tc.Harness:
			want = markedNotice(tc.Text)
		case tc.Forwarded != nil && domain.CrossSessionStubLine(tc.Text):
			// A stub is kept as it is.
			want = markedFrom(*tc.Forwarded, tc.Text)
		case tc.Forwarded != nil && strings.HasPrefix(*tc.Forwarded, "bridge:"):
			// Another session's message keeps its words, as written; where
			// stubs are asked for it is the stub. Every cross-session
			// message of the fixture is sent by the stub case's sender under
			// the name its stub gives.
			if *tc.Forwarded != sender {
				t.Fatalf("%s: sent by %q, not by the stub case's sender %q", tc.Name, *tc.Forwarded, sender)
			}
			want = markedFrom(sender, tc.Text)
			doc, _ := decodeClaudeStubTest(t, claudeUserText(t, tc.Text, nil))
			if got := markedOf(doc.Events); len(got) != 1 || got[0] != markedFrom(sender, stub) {
				t.Errorf("%s with stubs:\n got  %v\n want %v", tc.Name, got, markedFrom(sender, stub))
			}
		case tc.Forwarded != nil && *tc.Forwarded != "":
			want = markedFrom(*tc.Forwarded, tc.Text)
		case tc.Forwarded != nil, tc.Workflow != "":
			// The parent's message; in a main session's file it names no
			// sub-agent.
			want = marked{Role: "user", Agent: true, Author: "parent-session", Text: tc.Text}
		}
		doc, _ := decodeClaudeTest(t, claudeUserText(t, tc.Text, nil))
		got := markedOf(doc.Events)
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s:\n got  %v\n want %v", tc.Name, got, want)
		}
	}
}

// A queued message is given with the next request; its own marks say who
// wrote it, and the record it is queued in says in which session's file.
func TestClaudeQueuedMessagesAreReadAndMarked(t *testing.T) {
	queued := func(prompt any, more map[string]any) map[string]any {
		attachment := map[string]any{"type": "queued_command", "prompt": prompt, "commandMode": "prompt", "source_uuid": "s-1", "delivery_id": "d-1"}
		for key, value := range more {
			attachment[key] = value
		}
		return attachment
	}
	sub := map[string]any{"isSidechain": true, "agentId": "agent-1"}
	for _, tc := range []struct {
		name       string
		attachment map[string]any
		fields     map[string]any
		want       []marked
	}{
		{"typed by the person meanwhile", queued("also update the docs", map[string]any{"origin": map[string]any{"kind": "human"}, "humanTurn": true}), nil,
			[]marked{markedPerson("also update the docs")}},
		{"a sub-agent's report", queued("<agent-message from=\"a2\">\n[Subagent hand-back] The report follows:\n  Fixed.\n</agent-message>",
			map[string]any{"isMeta": true, "origin": map[string]any{"kind": "peer", "from": "a2", "handbackToolUseId": "toolu_1"}}), nil,
			[]marked{markedFrom("a2", "<agent-message from=\"a2\">\n[Subagent hand-back] The report follows:\n  Fixed.\n</agent-message>")}},
		{"another session's message", queued(crossSessionText, map[string]any{"origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "Review  bot"}}), nil,
			[]marked{markedFrom("bridge:session_X", crossSessionText)}},
		{"a background task's notice", queued("<task-notification>\n<status>completed</status>\n</task-notification>",
			map[string]any{"commandMode": "task-notification", "origin": map[string]any{"kind": "task-notification", "producer": "shell"}}), nil,
			[]marked{markedNotice("<task-notification>\n<status>completed</status>\n</task-notification>")}},
		{"a notice by its mode alone", queued("Background command finished.", map[string]any{"commandMode": "task-notification"}), nil,
			[]marked{markedNotice("Background command finished.")}},
		{"the coordinator in a sub-session", queued("Stop and report.", map[string]any{"origin": map[string]any{"kind": "coordinator"}}), sub,
			[]marked{markedTo("agent-1", "Stop and report.")}},
		{"a prompt of content blocks", queued([]any{map[string]any{"type": "text", "text": "first"}, map[string]any{"type": "image", "source": map[string]any{}}, map[string]any{"type": "text", "text": "second"}},
			map[string]any{"origin": map[string]any{"kind": "human"}}), nil, []marked{markedPerson("first"), markedPerson("second")}},
		{"an empty prompt", queued("", map[string]any{"origin": map[string]any{"kind": "human"}}), nil, []marked{}},
		{"a prompt of another shape", queued(42, nil), nil, []marked{}},
		{"another attachment", map[string]any{"type": "deferred_tools_record", "prompt": "not a message"}, nil, []marked{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, counts := decodeClaudeTest(t, claudeQueuedLine(t, tc.attachment, tc.fields))
			if got := markedOf(doc.Events); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got  %v\nwant %v", got, tc.want)
			}
			// The line is counted, with every event it gave.
			if len(counts) != 1 || counts[0] != len(doc.Events) {
				t.Fatalf("counts %v for %d events", counts, len(doc.Events))
			}
			for _, event := range doc.Events {
				if event.Ts != "2031-01-02T03:04:05.000Z" {
					t.Fatalf("event time %q", event.Ts)
				}
			}
		})
	}
	// An attachment line that cannot be read as a record gives nothing and
	// keeps its count; any other line still fails the run.
	broken := `{"type":"attachment","uuid":"q9","timestamp":12345,"attachment":{"type":"queued_command","prompt":"lost"}}`
	doc, counts := decodeClaudeTest(t, claudeUserText(t, "before", nil), broken, claudeUserText(t, "after", nil))
	if got := markedOf(doc.Events); !reflect.DeepEqual(got, []marked{markedPerson("before"), markedPerson("after")}) || !reflect.DeepEqual(counts, []int{1, 0, 1}) {
		t.Fatalf("a broken attachment: %v counts %v", got, counts)
	}
	if _, _, err := NewClaudeCodec().DecodeAppendCounted(context.Background(), []byte(`{"type":"user","timestamp":12345}`+"\n"), domain.Envelope{}, 0); err == nil {
		t.Fatal("a broken record was read")
	}
}

// claudeOut is a record as Encode writes it, with the marks read back.
type claudeOut struct {
	Type    string `json:"type"`
	IsMeta  bool   `json:"isMeta"`
	Message *struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Origin *struct {
		Kind string `json:"kind"`
		From string `json:"from"`
	} `json:"origin"`
}

func encodeClaudeTest(t *testing.T, doc domain.CIRDocument) ([]claudeOut, []byte) {
	t.Helper()
	wire, err := NewClaudeCodec().Encode(context.Background(), doc, domain.ProviderClaude)
	if err != nil {
		t.Fatal(err)
	}
	var out []claudeOut
	for _, line := range bytes.Split(bytes.TrimSpace(wire), []byte("\n")) {
		var record claudeOut
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		out = append(out, record)
	}
	return out, wire
}

func claudeTestMessage(role, text string) domain.Event {
	return domain.Event{Kind: domain.EventMessage, Role: role, Ts: "2031-01-02T03:04:05.000Z", Blocks: []domain.ContentBlock{{Type: "text", Text: text}}}
}

// A fork gets back what the model saw, on the user's side, with the marks
// Claude Code itself writes: a notice and another agent's message hidden as
// they were, and the parent's message to its sub-agent as the prompt it is.
func TestClaudeEncodeWritesTheMarksBack(t *testing.T) {
	notice := claudeTestMessage("user", "<task-notification>done</task-notification>")
	notice.AgentMessage, notice.AgentAuthor = true, domain.ClaudeCodeHarnessAuthor
	handBack := claudeTestMessage("user", handBackText)
	handBack.AgentMessage, handBack.AgentAuthor = true, "a1"
	request := claudeTestMessage("user", "Review the parser change.")
	request.AgentMessage, request.AgentAuthor, request.AgentRecipient = true, "parent-session", "agent-1"
	coordinator := claudeTestMessage("user", "The coordinator sent a message while you were working:\nStop.")
	coordinator.AgentMessage, coordinator.AgentAuthor = true, "parent-session"
	doc := domain.CIRDocument{Envelope: domain.Envelope{CIRVersion: domain.CIRVersionV2, SourceProvider: domain.ProviderClaude, SessionOriginID: "parent-session"},
		Events: []domain.Event{claudeTestMessage("user", "Fix the parser"), notice, handBack, request, coordinator, claudeTestMessage("system", "a system note")}}
	records, _ := encodeClaudeTest(t, doc)
	type shape struct {
		Type, Role string
		IsMeta     bool
		Origin     string
	}
	var got []shape
	for _, record := range records {
		s := shape{Type: record.Type, Role: record.Message.Role, IsMeta: record.IsMeta}
		if record.Origin != nil {
			s.Origin = record.Origin.Kind + ":" + record.Origin.From
		}
		got = append(got, s)
	}
	want := []shape{
		{Type: "user", Role: "user"},
		{Type: "user", Role: "user", IsMeta: true},
		{Type: "user", Role: "user", IsMeta: true, Origin: "peer:a1"},
		{Type: "user", Role: "user"},
		{Type: "user", Role: "user"},
		{Type: "user", Role: "user", IsMeta: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("records:\n got %+v\nwant %+v", got, want)
	}
	// A Codex conversation's agent message is no Claude Code peer.
	codex := doc
	codex.Envelope.SourceProvider = domain.ProviderCodex
	if records, _ := encodeClaudeTest(t, codex); records[2].Origin != nil || records[2].IsMeta {
		t.Fatalf("a Codex agent message: %+v", records[2])
	}
}

// What was decoded from native records and encoded again decodes to the same
// marks. Only a parent's message to its sub-agent comes back as a prompt: in
// the fork it is one.
func TestClaudeMarksSurviveDecodeEncodeDecode(t *testing.T) {
	sub := map[string]any{"isSidechain": true, "agentId": "agent-1"}
	lines := []string{
		claudeUserText(t, "Fix the parser", map[string]any{"origin": map[string]any{"kind": "human"}}),
		claudeUserText(t, "<task-notification>done</task-notification>", map[string]any{"origin": map[string]any{"kind": "task-notification"}}),
		claudeUserText(t, "Base directory for this skill: /work/skills/review", map[string]any{"isMeta": true}),
		claudeUserText(t, handBackText, map[string]any{"isMeta": true, "origin": map[string]any{"kind": "peer", "from": "a1"}}),
		claudeUserText(t, crossSessionText, map[string]any{"isMeta": true, "origin": map[string]any{"kind": "peer", "from": "bridge:session_X", "name": "Review  bot"}}),
		claudeUserText(t, "[Request interrupted by user]", nil),
		claudeQueuedLine(t, map[string]any{"type": "queued_command", "prompt": "<agent-message from=\"a2\">\nDone.\n</agent-message>", "origin": map[string]any{"kind": "peer", "from": "a2"}}, nil),
		claudeUserText(t, "Review the parser change.", sub),
	}
	first, _ := decodeClaudeTest(t, lines...)
	_, wire := encodeClaudeTest(t, first)
	second, _ := decodeClaudeTest(t, strings.Split(strings.TrimSpace(string(wire)), "\n")...)
	before, after := markedOf(first.Events), markedOf(second.Events)
	if len(before) != 8 || len(after) != 8 {
		t.Fatalf("messages: %d then %d", len(before), len(after))
	}
	if !reflect.DeepEqual(before[:7], after[:7]) {
		t.Fatalf("marks changed:\n before %v\n after  %v", before[:7], after[:7])
	}
	if before[7] != markedTo("agent-1", "Review the parser change.") || after[7] != markedPerson("Review the parser change.") {
		t.Fatalf("the parent's request: %v then %v", before[7], after[7])
	}
}

// A queued message that came between the results of one batch of calls is
// written after the batch's last result, so the fork holds every result of
// the batch right after its calls. Elsewhere the order is kept.
func TestClaudeEncodeWritesAQueuedMessageAfterTheBatchsResults(t *testing.T) {
	call := func(id string) domain.Event {
		return domain.Event{Kind: domain.EventToolCall, CallID: id, ToolName: "shell", ProviderToolName: "Bash", Input: map[string]any{"command": "true"}}
	}
	result := func(id string) domain.Event {
		return domain.Event{Kind: domain.EventToolResult, CallID: id, Output: "ok"}
	}
	queued := claudeTestMessage("user", "also update the docs")
	notice := claudeTestMessage("user", "<task-notification>done</task-notification>")
	notice.AgentMessage, notice.AgentAuthor = true, domain.ClaudeCodeHarnessAuthor
	order := func(events ...domain.Event) []string {
		doc := domain.CIRDocument{Envelope: domain.Envelope{CIRVersion: domain.CIRVersionV2, SourceProvider: domain.ProviderClaude}, Events: events}
		records, _ := encodeClaudeTest(t, doc)
		var out []string
		for _, record := range records {
			var blocks []struct {
				Type      string `json:"type"`
				Text      string `json:"text"`
				ID        string `json:"id"`
				ToolUseID string `json:"tool_use_id"`
			}
			_ = json.Unmarshal(record.Message.Content, &blocks)
			switch block := blocks[0]; block.Type {
			case "tool_use":
				out = append(out, "call "+block.ID)
			case "tool_result":
				out = append(out, "result "+block.ToolUseID)
			default:
				out = append(out, record.Message.Role+" "+block.Text)
			}
		}
		return out
	}
	got := order(call("c1"), call("c2"), result("c1"), queued, notice, result("c2"), claudeTestMessage("assistant", "done"))
	want := []string{"call c1", "call c2", "result c1", "result c2", "user also update the docs", "user <task-notification>done</task-notification>", "assistant done"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("between the results:\n got %v\nwant %v", got, want)
	}
	got = order(call("c1"), result("c1"), queued, claudeTestMessage("assistant", "done"))
	want = []string{"call c1", "result c1", "user also update the docs", "assistant done"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after the results:\n got %v\nwant %v", got, want)
	}
	// A call whose result never came holds nothing past the next record.
	got = order(call("c1"), queued, claudeTestMessage("assistant", "done"), call("c2"), result("c2"))
	want = []string{"call c1", "user also update the docs", "assistant done", "call c2", "result c2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("without a result:\n got %v\nwant %v", got, want)
	}
	got = order(call("c1"), queued)
	if !reflect.DeepEqual(got, []string{"call c1", "user also update the docs"}) {
		t.Fatalf("at the end: %v", got)
	}
}
