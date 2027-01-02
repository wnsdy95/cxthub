package domain

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"testing"
)

// harnessTextFixture is schemas/fixtures/harness-text-v1.json, which the CLI,
// the server and the web each hold their copy of these rules to.
type harnessTextFixture struct {
	Version          int      `json:"version"`
	UserTextPrefixes []string `json:"user_text_prefixes"`
	Forwarded        struct {
		Envelope    string `json:"envelope"`
		Agent       string `json:"agent"`
		Session     string `json:"session"`
		Coordinator string `json:"coordinator"`
		Stub        string `json:"stub"`
		StubSender  string `json:"stub_sender"`
	} `json:"forwarded"`
	HarnessAuthorPrefix string   `json:"harness_author_prefix"`
	AgentExchangeTools  []string `json:"agent_exchange_tools"`
	SummaryProjection   struct {
		OpenerPrefixes         []string `json:"opener_prefixes"`
		ClosingPrefixes        []string `json:"closing_prefixes"`
		DroppedSectionPrefixes []string `json:"dropped_section_prefixes"`
		CodexDroppedHeadings   []string `json:"codex_dropped_headings"`
	} `json:"summary_projection"`
	WorkflowPrefixes struct {
		UserRequest string `json:"user_request"`
		Any         string `json:"any"`
	} `json:"workflow_prefixes"`
	Cases []struct {
		Name          string            `json:"name"`
		Text          string            `json:"text"`
		Harness       *bool             `json:"harness"`
		Forwarded     *string           `json:"forwarded"`
		Workflow      string            `json:"workflow"`
		AgentAuthor   *string           `json:"agent_author"`
		HarnessAuthor *bool             `json:"harness_author"`
		Calls         map[string]string `json:"calls"`
		Report        *struct {
			CallID string `json:"call_id"`
			Title  string `json:"title"`
			Badge  string `json:"badge"`
			Text   string `json:"text"`
		} `json:"report"`
	} `json:"cases"`
	// A summary projection case is a stored summary and what another session
	// is given of it, by the server and by the CLI alike.
	SummaryProjectionCases []struct {
		Name   string `json:"name"`
		Input  string `json:"input"`
		Output string `json:"output"`
	} `json:"summary_projection_cases"`
}

func readHarnessTextFixture(t *testing.T) harnessTextFixture {
	t.Helper()
	// The backend's own repository holds schemas/ beside backend/, as this
	// repository does.
	raw, err := os.ReadFile("../../../schemas/fixtures/harness-text-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var fixture harnessTextFixture
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("harness-text-v1.json: %v", err)
	}
	if fixture.Version != 1 || len(fixture.Cases) == 0 {
		t.Fatalf("harness-text-v1.json: version %d with %d cases", fixture.Version, len(fixture.Cases))
	}
	return fixture
}

// The server's copies of the shared lists are the fixture's, and its text
// rules give every case of the fixture what the fixture says.
func TestAgentExchangeRulesFollowTheSharedFixture(t *testing.T) {
	fixture := readHarnessTextFixture(t)
	tools := make([]string, 0, len(agentExchangeTools))
	for name := range agentExchangeTools {
		tools = append(tools, name)
	}
	sort.Strings(tools)
	wantTools := append([]string{}, fixture.AgentExchangeTools...)
	sort.Strings(wantTools)
	for _, list := range []struct {
		name       string
		got, wants []string
	}{
		{"agent_exchange_tools", tools, wantTools},
		{"user_text_prefixes", harnessTextPrefixes, fixture.UserTextPrefixes},
		{"summary_projection.opener_prefixes", summaryOpenerPrefixes, fixture.SummaryProjection.OpenerPrefixes},
		{"summary_projection.closing_prefixes", summaryClosingPrefixes, fixture.SummaryProjection.ClosingPrefixes},
		{"summary_projection.dropped_section_prefixes", summaryDroppedSectionPrefixes, fixture.SummaryProjection.DroppedSectionPrefixes},
		{"summary_projection.codex_dropped_headings", codexDroppedHeadings, fixture.SummaryProjection.CodexDroppedHeadings},
	} {
		if !reflect.DeepEqual(list.got, list.wants) {
			t.Errorf("%s:\n got %q\nwant %q", list.name, list.got, list.wants)
		}
	}
	for name, pair := range map[string][2]string{
		"forwarded.envelope":    {forwardedEnvelope, fixture.Forwarded.Envelope},
		"forwarded.agent":       {agentMessageOpen, fixture.Forwarded.Agent},
		"forwarded.session":     {crossSessionMessageOpen, fixture.Forwarded.Session},
		"forwarded.coordinator": {coordinatorMessage, fixture.Forwarded.Coordinator},
		"forwarded.stub":        {crossSessionStub, fixture.Forwarded.Stub},
		"forwarded.stub_sender": {CrossSessionStubSender, fixture.Forwarded.StubSender},
		"harness_author_prefix": {HarnessAuthorPrefix, fixture.HarnessAuthorPrefix},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s: %q, the fixture says %q", name, pair[0], pair[1])
		}
	}
	for _, tool := range fixture.AgentExchangeTools {
		if !AgentExchangeTool(tool) {
			t.Errorf("%s is not an agent exchange", tool)
		}
	}
	for _, tool := range []string{"shell", "unknown:Bash", "unknown:subAgentActivity", "Agent", ""} {
		if AgentExchangeTool(tool) {
			t.Errorf("%q is taken for an agent exchange", tool)
		}
	}
	for _, c := range fixture.Cases {
		if c.Harness == nil {
			t.Fatalf("%s: the case says nothing of harness", c.Name)
		}
		if got := HarnessText(c.Text); got != *c.Harness {
			t.Errorf("%s: HarnessText = %v, want %v", c.Name, got, *c.Harness)
		}
		from, forwarded := ForwardedAgentMessage(c.Text)
		if forwarded != (c.Forwarded != nil) || (c.Forwarded != nil && from != *c.Forwarded) {
			t.Errorf("%s: ForwardedAgentMessage = (%q, %v), want %v", c.Name, from, forwarded, c.Forwarded)
		}
		if (c.AgentAuthor == nil) != (c.HarnessAuthor == nil) {
			t.Fatalf("%s: agent_author and harness_author come together", c.Name)
		}
		if c.AgentAuthor != nil && HarnessAuthor(*c.AgentAuthor) != *c.HarnessAuthor {
			t.Errorf("%s: HarnessAuthor(%q) = %v, want %v", c.Name, *c.AgentAuthor, !*c.HarnessAuthor, *c.HarnessAuthor)
		}
		// A search hit on the case's text is titled as its marks say, and an
		// unmarked user message as the text rules read it.
		speaker := ConversationSpeaker(RoleUser, c.AgentAuthor != nil, stringOr(c.AgentAuthor), c.Text)
		want := string(RoleUser)
		switch {
		case c.AgentAuthor != nil && *c.HarnessAuthor, c.AgentAuthor == nil && *c.Harness:
			want = ConversationSpeakerNotice
		case c.AgentAuthor != nil, c.Forwarded != nil:
			want = ConversationSpeakerAgent
		}
		if speaker != want {
			t.Errorf("%s: titled %q, want %q", c.Name, speaker, want)
		}
	}
}

func stringOr(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// A search hit is titled by who said the message.
func TestConversationSpeakerNamesNoticesAndAgents(t *testing.T) {
	for name, c := range map[string]struct {
		role   Role
		agent  bool
		author string
		text   string
		want   string
	}{
		"a person's words":                  {RoleUser, false, "", "Fix the parser", "user"},
		"an answer":                         {RoleAssistant, false, "", "Fixed.", "assistant"},
		"a Codex notice":                    {RoleSystem, false, "", "Approval mode changed.", "notice"},
		"provider instructions":             {RoleDeveloper, false, "", "Be brief.", "notice"},
		"a marked notice":                   {RoleUser, true, "harness:claude-code", "Base directory for this skill.", "notice"},
		"a hand-back":                       {RoleUser, true, "a1", "Done.", "agent"},
		"a parent's request":                {RoleUser, true, "parent-session", "Review the parser.", "agent"},
		"a Codex agent's message":           {RoleAssistant, true, "/root/reviewer", "Looks fine.", "agent"},
		"an unmarked notice":                {RoleUser, false, "", "<task-notification>\n<status>completed</status>", "notice"},
		"an unmarked hand-back":             {RoleUser, false, "", "<agent-message from=\"a1\">\nDone.", "agent"},
		"notice text in an answer":          {RoleAssistant, false, "", "<system-reminder>", "assistant"},
		"an agent message a notice mimics":  {RoleUser, true, "a1", "<task-notification>", "agent"},
		"a person quoting a forwarded text": {RoleUser, false, "", "Why did <agent-message from=\"a1\"> fail?", "user"},
		"a compaction summary":              {RoleUser, false, "", "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. Fix the parser.", "summary"},
		"a summary after leading space":     {RoleUser, false, "", "\n This session is being continued from a previous conversation.", "summary"},
		"a person quoting the opening line": {RoleUser, false, "", "Why does it say This session is being continued from a previous conversation?", "user"},
		"an agent passing a summary on":     {RoleUser, true, "a1", "This session is being continued from a previous conversation.", "agent"},
		"a branch seed summary":             {RoleUser, false, "", "[cxt seed] Branch-switch context: main -> topic\n\nSummary:\n1. Fix the parser.", "summary"},
		"a resumed seed summary":            {RoleUser, false, "", "[cxt] This session was resumed from a branch context seed. 12 events were omitted.", "summary"},
		"a seed after leading space":        {RoleUser, false, "", " \ufeff\n[cxt seed] Branch-switch context: main", "summary"},
		"a person quoting a seed line":      {RoleUser, false, "", "What is [cxt seed] Branch-switch context: for?", "user"},
		"an incomplete seed line":           {RoleUser, false, "", "[cxt seed] Branch-switch context", "user"},
	} {
		if got := ConversationSpeaker(c.role, c.agent, c.author, c.text); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// In a Claude sub-session, what is on the user's side and is neither the
// tool's notice nor marked otherwise came from the parent.
func TestSubSessionSpeakerTakesTheUnmarkedUserSideForTheParent(t *testing.T) {
	for name, c := range map[string]struct {
		role   Role
		agent  bool
		author string
		text   string
		want   string
	}{
		"the parent's request, converted before the marks": {RoleUser, false, "", "Review the parser.", "agent"},
		"a workflow's relay":           {RoleUser, false, "", "[Workflow harness — computed task] Review the parser.", "agent"},
		"the parent's request, marked": {RoleUser, true, "parent-session", "Review the parser.", "agent"},
		"a coordinator message":        {RoleUser, false, "", "The coordinator sent a message while you were working:\nStop.", "agent"},
		"an unmarked notice":           {RoleUser, false, "", "[Request interrupted by user]", "notice"},
		"a marked notice":              {RoleUser, true, "harness:claude-code", "Base directory for this skill.", "notice"},
		"a system message":             {RoleSystem, false, "", "Approval mode changed.", "notice"},
		"the sub-agent's answer":       {RoleAssistant, false, "", "Reviewed.", "assistant"},
		"a compaction summary":         {RoleUser, false, "", "This session is being continued from a previous conversation that ran out of context.\n\nSummary:\n1. Review the parser.", "summary"},
		"a branch seed summary":        {RoleUser, false, "", "[cxt seed] Branch-switch context: main -> topic", "summary"},
		"a resumed seed summary":       {RoleUser, false, "", "\n[cxt] This session was resumed from a branch context seed. 12 events were omitted.", "summary"},
	} {
		if got := SubSessionSpeaker(c.role, c.agent, c.author, c.text); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// The agent fields of a canonical event come first, so they are read from
// the beginning of an event too large to read whole.
func TestAgentMarksAreReadFromTheBeginningOfACanonicalEvent(t *testing.T) {
	encode := func(event CIREvent) []byte {
		t.Helper()
		raw, err := canonicalInputEventJSON(event)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	text := []ContentBlock{{Type: "text", Text: "Done."}}
	handBack := encode(CIREvent{Kind: EventMessage, Seq: 3, Role: RoleUser, Blocks: text, AgentMessage: true, AgentAuthor: "a1"})
	notice := encode(CIREvent{Kind: EventMessage, Seq: 4, Role: RoleUser, Blocks: text, AgentMessage: true, AgentAuthor: "harness:claude-code"})
	unnamed := encode(CIREvent{Kind: EventMessage, Seq: 5, Role: RoleUser, Blocks: text, AgentMessage: true})
	prompt := encode(CIREvent{Kind: EventMessage, Seq: 6, Role: RoleUser, Blocks: text})
	call := encode(CIREvent{Kind: EventToolCall, Seq: 7, CallID: "toolu_1", ToolName: "unknown:Agent", Input: map[string]any{"prompt": "Review."}})
	for name, c := range map[string]struct {
		raw    []byte
		agent  bool
		author string
	}{
		"a hand-back":                         {handBack, true, "a1"},
		"a hand-back read in part":            {handBack[:len(`{"agent_author":"a1","agent_message":true`)], true, "a1"},
		"a notice":                            {notice, true, "harness:claude-code"},
		"an agent message without its author": {unnamed, true, ""},
		"a person's words":                    {prompt, false, ""},
		"a tool call":                         {call, false, ""},
		"a part that ends inside the author":  {handBack[:len(`{"agent_author":"a`)], false, ""},
		"a part that ends before the flag":    {handBack[:len(`{"agent_author":"a1","agent_message"`)], false, ""},
		"nothing":                             {nil, false, ""},
		"no object":                           {[]byte(`[1]`), false, ""},
	} {
		agent, author := CIREventAgentMarks(c.raw)
		if agent != c.agent || author != c.author {
			t.Errorf("%s (%s): (%v, %q), want (%v, %q)", name, c.raw, agent, author, c.agent, c.author)
		}
	}
	if !bytes.HasPrefix(handBack, []byte(`{"agent_author":"a1","agent_message":true,`)) {
		t.Fatalf("the canonical form no longer begins with the agent fields: %s", handBack)
	}
}
