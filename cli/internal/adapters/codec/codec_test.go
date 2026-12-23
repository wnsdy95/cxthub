package codec

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// --- Synthetic Fixture (documented format, not actual session content) ---

func TestCodexContentUnionWireShape(t *testing.T) {
	visible, err := json.Marshal(codexContent{Type: "output_text", Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	if string(visible) != `{"text":"","type":"output_text"}` {
		t.Fatalf("empty visible content lost required text: %s", visible)
	}
	encrypted, err := json.Marshal(codexContent{Type: "encrypted_content", EncryptedContent: "ENC"})
	if err != nil {
		t.Fatal(err)
	}
	if string(encrypted) != `{"encrypted_content":"ENC","type":"encrypted_content"}` {
		t.Fatalf("encrypted content union is malformed: %s", encrypted)
	}
}

func TestCodexCompactedReplayEmitsVisibleTranscriptCompanions(t *testing.T) {
	doc := domain.CIRDocument{
		Envelope: domain.Envelope{
			CIRVersion:      domain.CIRVersionV2,
			SourceProvider:  domain.ProviderCodex,
			SessionOriginID: "roll-display",
			CapturedAt:      "2026-08-26T00:00:00Z",
		},
		Events: []domain.Event{{
			Kind: domain.EventCompaction, Ts: "2026-08-26T00:01:00Z",
			ReplacementComplete: true,
			Replacement: []domain.Event{
				{Kind: domain.EventMessage, Role: "user", Ts: "2026-08-26T00:00:01Z", Blocks: []domain.ContentBlock{{Type: "text", Text: "visible request"}}},
				{Kind: domain.EventMessage, Role: "assistant", Ts: "2026-08-26T00:00:02Z", Blocks: []domain.ContentBlock{{Type: "text", Text: "visible reply"}}},
				{Kind: domain.EventMessage, Role: "system", Ts: "2026-08-26T00:00:02Z", Blocks: []domain.ContentBlock{{Type: "text", Text: "hidden system runtime"}}},
				{Kind: domain.EventMessage, Role: "developer", Ts: "2026-08-26T00:00:02Z", Blocks: []domain.ContentBlock{{Type: "text", Text: "hidden developer runtime"}}},
				{Kind: domain.EventMessage, Role: "assistant", AgentMessage: true, AgentAuthor: "/root/reviewer", AgentRecipient: "/root", Ts: "2026-08-26T00:00:03Z", Blocks: []domain.ContentBlock{{Type: "text", Text: "provider-internal agent message"}}, Locked: &domain.LockedBlob{Provider: domain.ProviderCodex, Scheme: "encrypted_content", Blob: "ENC-AGENT"}},
			},
		}},
	}

	wire, err := NewCodexCodec().Encode(context.Background(), doc, domain.ProviderCodex)
	if err != nil {
		t.Fatal(err)
	}
	var display []codexEventMsg
	for _, rawLine := range strings.Split(strings.TrimSpace(string(wire)), "\n") {
		var line codexLine
		if err := json.Unmarshal([]byte(rawLine), &line); err != nil {
			t.Fatal(err)
		}
		if line.Type != "event_msg" {
			continue
		}
		var event codexEventMsg
		if err := json.Unmarshal(line.Payload, &event); err != nil {
			t.Fatal(err)
		}
		display = append(display, event)
	}
	if len(display) != 2 || display[0].Type != "user_message" || display[0].Message != "visible request" || display[1].Type != "agent_message" || display[1].Message != "visible reply" {
		t.Fatalf("compacted transcript companions = %+v\n%s", display, wire)
	}
	if strings.Contains(string(wire), `"message":"provider-internal agent message"`) {
		t.Fatalf("provider-internal agent item leaked into visible transcript:\n%s", wire)
	}
}

func TestCodexCompleteReplacementNeverSilentlyDropsUnsupportedEvent(t *testing.T) {
	doc := domain.CIRDocument{
		Envelope: domain.Envelope{CIRVersion: domain.CIRVersionV2, SourceProvider: domain.ProviderCodex},
		Events: []domain.Event{{
			Kind: domain.EventCompaction, ReplacementComplete: true,
			Replacement: []domain.Event{{Kind: domain.EventTurn, Role: "user"}},
		}},
	}
	if _, err := NewCodexCodec().Encode(context.Background(), doc, domain.ProviderCodex); err == nil {
		t.Fatal("unsupported replacement event was silently omitted")
	}
}

func mustJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func TestToolMappingBidirectional(t *testing.T) {
	fwd := map[string]string{
		"Bash":                      toolShell,
		"Edit":                      toolApplyPatch,
		"MultiEdit":                 toolApplyPatch,
		"Write":                     toolApplyPatch,
		"Read":                      toolReadFile,
		"LS":                        toolListDir,
		"Grep":                      toolGrep,
		"WebSearch":                 toolWebSearch,
		"TodoWrite":                 toolUpdatePlan,
		"shell":                     toolShell,
		"exec_command":              toolShell,
		"unified_exec":              toolShell,
		"write_stdin":               toolShell,
		"apply_patch":               toolApplyPatch,
		"write_file":                toolApplyPatch,
		"read_file":                 toolReadFile,
		"view_image":                toolReadFile,
		"NotebookEdit":              toolApplyPatch,
		"mcp__github__create_issue": "mcp:github:create_issue",
		"FancyUnknownTool":          "unknown:FancyUnknownTool",
	}
	for in, want := range fwd {
		if got := canonicalToolName(in); got != want {
			t.Errorf("canonicalToolName(%q)=%q want %q", in, got, want)
		}
	}
	// Reverse (for cross-encoding)
	if got := providerToolName(domain.ProviderClaude, toolShell); got != "Bash" {
		t.Errorf("reverse claude shell=%q want Bash", got)
	}
	if got := providerToolName(domain.ProviderCodex, toolReadFile); got != "shell" {
		t.Errorf("reverse codex read_file=%q want shell (downgrade)", got)
	}
	if got := providerToolName(domain.ProviderClaude, "mcp:github:create_issue"); got != "mcp__github__create_issue" {
		t.Errorf("reverse mcp=%q", got)
	}
	if got := providerToolName(domain.ProviderClaude, "unknown:FancyUnknownTool"); got != "FancyUnknownTool" {
		t.Errorf("reverse unknown=%q want FancyUnknownTool", got)
	}
}

// Schema compliance: nil output→"", reasoning cross_replayable=false, message includes role.
func TestSchemaConformance(t *testing.T) {
	tr := domain.Event{Kind: domain.EventToolResult, CallID: "c1", Output: nil}
	b := mustJSON(t, tr)
	if strings.Contains(b, "null") || !strings.Contains(b, `"output":""`) {
		t.Errorf("tool_result nil output must serialize as empty string, got %s", b)
	}
	rs := domain.Event{Kind: domain.EventReasoning, CrossReplayable: true,
		Locked: &domain.LockedBlob{Provider: domain.ProviderClaude, Scheme: "signature", Blob: "x"}}
	b = mustJSON(t, rs)
	if !strings.Contains(b, `"cross_replayable":false`) {
		t.Errorf("reasoning cross_replayable must be const false, got %s", b)
	}
	msg := domain.Event{Kind: domain.EventMessage, Role: "user", Blocks: []domain.ContentBlock{{Type: "text", Text: "hi"}}}
	b = mustJSON(t, msg)
	if !strings.Contains(b, `"role":"user"`) {
		t.Errorf("message must include role, got %s", b)
	}
}

// What Claude Code wrote on the user's side reaches a Codex fork as a user
// message, whether it is stored as role system or as a notice marked by its
// author, exactly as an unmarked one always did.
func TestClaudeNoticesReachACodexForkAsUserMessages(t *testing.T) {
	notice := domain.Event{Kind: domain.EventMessage, Role: "user", AgentMessage: true, AgentAuthor: domain.ClaudeCodeHarnessAuthor,
		Blocks: []domain.ContentBlock{{Type: "text", Text: "<task-notification>done</task-notification>"}}}
	system := domain.Event{Kind: domain.EventMessage, Role: "system", Blocks: []domain.ContentBlock{{Type: "text", Text: "a tool's note"}}}
	doc := domain.CIRDocument{Envelope: domain.Envelope{CIRVersion: domain.CIRVersionV2, SourceProvider: domain.ProviderClaude, SessionOriginID: "s1"},
		Events: []domain.Event{notice, system}}
	roles := func(doc domain.CIRDocument) []string {
		wire, err := NewCodexCodec().Encode(context.Background(), doc, domain.ProviderCodex)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, rawLine := range strings.Split(strings.TrimSpace(string(wire)), "\n") {
			var line codexLine
			if err := json.Unmarshal([]byte(rawLine), &line); err != nil {
				t.Fatal(err)
			}
			var item codexResponseItem
			if line.Type != "response_item" || json.Unmarshal(line.Payload, &item) != nil || item.Type != "message" {
				continue
			}
			out = append(out, item.Role+":"+item.Content[0].Type)
		}
		return out
	}
	if got := roles(doc); strings.Join(got, ",") != "user:input_text,user:input_text" {
		t.Fatalf("Codex messages of a Claude conversation = %v", got)
	}
	// A Codex conversation's own system message stays one.
	doc.Envelope.SourceProvider = domain.ProviderCodex
	doc.Events = []domain.Event{system}
	if got := roles(doc); strings.Join(got, ",") != "system:input_text" {
		t.Fatalf("Codex messages of a Codex conversation = %v", got)
	}
}

// Of another tool's conversation, a Codex session shows as the person's words
// what the person wrote: not the lines of the tool or of another agent, which
// only the model is given, and a slash command as it was typed.
func TestACodexForkShowsOnlyThePersonsWords(t *testing.T) {
	user := func(text string) domain.Event {
		return domain.Event{Kind: domain.EventMessage, Role: "user", Ts: "2026-12-20T10:00:00.000Z", Blocks: []domain.ContentBlock{{Type: "text", Text: text}}}
	}
	note := user("cxt left out the beginning")
	note.CompactSummary = true
	other := user("from another agent")
	other.AgentMessage = true
	events := []domain.Event{user("<local-command-caveat>Caveat: x</local-command-caveat>"), user("<command-name>/clear</command-name>\n<command-message>clear</command-message>\n<command-args></command-args>"),
		user("<local-command-stdout></local-command-stdout>"), user("<command-message>review</command-message>\n<command-name>/review</command-name>\n<command-args>the parser</command-args>"),
		note, other, user("why does <command-name> show up?")}
	// A message of another agent has a kind of its own in a Codex conversation.
	for provider, shows := range map[domain.ProviderKind]int{domain.ProviderClaude: 3, domain.ProviderCodex: 6} {
		doc := domain.CIRDocument{Envelope: domain.Envelope{CIRVersion: domain.CIRVersionV2, SourceProvider: provider, Fidelity: domain.FidelityFull, SessionOriginID: "s1"}, Events: events}
		wire, err := NewCodexCodec().Encode(context.Background(), doc, domain.ProviderCodex)
		if err != nil {
			t.Fatal(err)
		}
		var shown []string
		given := 0
		for _, rawLine := range strings.Split(strings.TrimSpace(string(wire)), "\n") {
			var line struct {
				Payload struct {
					Type    string `json:"type"`
					Message string `json:"message"`
				} `json:"payload"`
			}
			if err := json.Unmarshal([]byte(rawLine), &line); err != nil {
				t.Fatal(err)
			}
			switch line.Payload.Type {
			case "message":
				given++
			case "user_message":
				shown = append(shown, line.Payload.Message)
			}
		}
		if len(shown) != shows || (provider == domain.ProviderClaude && (given != len(events) || strings.Join(shown, "|") != "/review the parser|cxt left out the beginning|why does <command-name> show up?")) {
			t.Errorf("%s: %d messages given, shown %q", provider, given, shown)
		}
	}
}

// Codex takes no line without a time: a first line without one keeps the whole
// file out of its list, and any other line without one is left out of the
// conversation. Every line has a time, whatever the document lacks.
func TestEveryLineOfACodexSessionHasATime(t *testing.T) {
	message := func(seq int, role, text, ts string) domain.Event {
		return domain.Event{Kind: domain.EventMessage, Role: role, Seq: seq, Ts: ts, Blocks: []domain.ContentBlock{{Type: "text", Text: text}}}
	}
	const asked, answered, captured = "2026-12-20T10:00:00.000Z", "2026-12-20T10:00:05.000Z", "2026-12-22T06:00:00.000Z"
	conversation := []domain.Event{message(0, "user", "Plan the parser.", ""), message(1, "assistant", "Planned.", asked),
		message(2, "user", "Write it.", ""), message(3, "assistant", "Written.", answered), message(4, "user", "Thanks.", "")}
	compacted := []domain.Event{{Kind: domain.EventCompaction, Seq: 0, Replacement: conversation, ReplacementComplete: true}, message(1, "user", "Now the lexer.", "")}
	untimed := []domain.Event{message(0, "user", "Plan the parser.", ""), message(1, "assistant", "Planned.", "")}
	for name, test := range map[string]struct {
		captured string
		events   []domain.Event
		first    string
	}{
		"a session read from the server": {events: conversation, first: asked},
		"a session made now":             {captured: captured, events: conversation, first: captured},
		"events without any time":        {captured: captured, events: untimed, first: captured},
		"a compacted session":            {captured: captured, events: compacted, first: captured},
	} {
		for _, provider := range []domain.ProviderKind{domain.ProviderCodex, domain.ProviderClaude} {
			doc := domain.CIRDocument{Envelope: domain.Envelope{CIRVersion: domain.CIRVersionV1, SourceProvider: provider, Fidelity: domain.FidelityFull,
				SessionOriginID: "session-1", CapturedAt: test.captured, SourceModel: "model-1", ContextTokens: 10}, Events: test.events}
			wire, err := NewCodexCodec().Encode(context.Background(), doc, domain.ProviderCodex)
			if err != nil {
				t.Fatalf("%s from %s: %v", name, provider, err)
			}
			for number, line := range strings.Split(strings.TrimSpace(string(wire)), "\n") {
				var got struct {
					Timestamp string `json:"timestamp"`
					Type      string `json:"type"`
					Payload   struct {
						Timestamp string `json:"timestamp"`
					} `json:"payload"`
				}
				if err := json.Unmarshal([]byte(line), &got); err != nil {
					t.Fatal(err)
				}
				if got.Timestamp == "" {
					t.Fatalf("%s from %s: line %d has no time: %s", name, provider, number+1, line)
				}
				if number == 0 && (got.Type != "session_meta" || got.Timestamp != test.first || got.Payload.Timestamp != test.first) {
					t.Fatalf("%s from %s: first line %s", name, provider, line)
				}
			}
		}
	}
}
