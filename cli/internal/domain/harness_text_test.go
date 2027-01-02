package domain

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/testutil"
)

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
	Cases                  []harnessTextCase       `json:"cases"`
	SummaryProjectionCases []summaryProjectionCase `json:"summary_projection_cases"`
}

// A summary projection case is a stored summary and what another session is
// given of it, by the CLI and by the server alike.
type summaryProjectionCase struct {
	Name   string `json:"name"`
	Input  string `json:"input"`
	Output string `json:"output"`
}

// A case states what the text rules give for one user-role text. calls and
// report are for the web, which shows a task notification as a sub-agent's
// report when its tool-use id names an agent call.
type harnessTextCase struct {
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
}

func readHarnessTextFixture(t *testing.T) harnessTextFixture {
	t.Helper()
	raw, err := os.ReadFile(testutil.RepositoryPath(t, "schemas", "fixtures", "harness-text-v1.json"))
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

func TestHarnessTextFollowsTheSharedFixture(t *testing.T) {
	fixture := readHarnessTextFixture(t)
	for _, list := range []struct {
		name       string
		got, wants []string
	}{
		{"user_text_prefixes", harnessTextPrefixes, fixture.UserTextPrefixes},
		{"summary_projection.opener_prefixes", SummaryOpenerPrefixes, fixture.SummaryProjection.OpenerPrefixes},
		{"summary_projection.closing_prefixes", SummaryClosingPrefixes, fixture.SummaryProjection.ClosingPrefixes},
		{"summary_projection.dropped_section_prefixes", SummaryDroppedSectionPrefixes, fixture.SummaryProjection.DroppedSectionPrefixes},
		{"summary_projection.codex_dropped_headings", codexDroppedHeadings, fixture.SummaryProjection.CodexDroppedHeadings},
	} {
		if !reflect.DeepEqual(list.got, list.wants) {
			t.Errorf("%s:\n got %q\nwant %q", list.name, list.got, list.wants)
		}
	}
	for _, value := range []struct{ name, got, want string }{
		{"forwarded.envelope", forwardedEnvelope, fixture.Forwarded.Envelope},
		{"forwarded.agent", agentMessageOpen, fixture.Forwarded.Agent},
		{"forwarded.session", crossSessionMessageOpen, fixture.Forwarded.Session},
		{"forwarded.coordinator", coordinatorMessage, fixture.Forwarded.Coordinator},
		{"forwarded.stub", CrossSessionStub, fixture.Forwarded.Stub},
		{"forwarded.stub_sender", CrossSessionStubSender, fixture.Forwarded.StubSender},
		{"harness_author_prefix", HarnessAuthorPrefix, fixture.HarnessAuthorPrefix},
		{"workflow_prefixes.user_request", workflowUserRequestPrefix, fixture.WorkflowPrefixes.UserRequest},
		{"workflow_prefixes.any", workflowMessagePrefix, fixture.WorkflowPrefixes.Any},
	} {
		if value.got != value.want {
			t.Errorf("%s = %q, the fixture has %q", value.name, value.got, value.want)
		}
	}
	if !HarnessAuthor(ClaudeCodeHarnessAuthor) {
		t.Errorf("%q does not start with the harness author prefix", ClaudeCodeHarnessAuthor)
	}

	names := map[string]bool{}
	for _, entry := range fixture.Cases {
		if entry.Name == "" || names[entry.Name] {
			t.Fatalf("case name %q is empty or repeated", entry.Name)
		}
		names[entry.Name] = true
		t.Run(entry.Name, func(t *testing.T) {
			if entry.Harness == nil {
				t.Fatal("the case does not say whether the text is harness text")
			}
			if got := HarnessText(entry.Text); got != *entry.Harness {
				t.Errorf("HarnessText = %v, want %v", got, *entry.Harness)
			}
			from, forwarded := ForwardedAgentMessage(entry.Text)
			if want := entry.Forwarded != nil; forwarded != want || (want && from != *entry.Forwarded) {
				t.Errorf("ForwardedAgentMessage = (%q, %v), want forwarded %v from %q", from, forwarded, want, valueOr(entry.Forwarded))
			}
			switch entry.Workflow {
			case "", "user_request", "any":
			default:
				t.Fatalf("workflow %q is neither user_request nor any", entry.Workflow)
			}
			if got, want := WorkflowMessage(entry.Text), entry.Workflow != ""; got != want {
				t.Errorf("WorkflowMessage = %v, want %v", got, want)
			}
			if got, want := WorkflowUserRequest(entry.Text), entry.Workflow == "user_request"; got != want {
				t.Errorf("WorkflowUserRequest = %v, want %v", got, want)
			}
			if (entry.AgentAuthor == nil) != (entry.HarnessAuthor == nil) {
				t.Fatal("agent_author and harness_author come together")
			}
			if entry.AgentAuthor != nil && HarnessAuthor(*entry.AgentAuthor) != *entry.HarnessAuthor {
				t.Errorf("HarnessAuthor(%q) = %v, want %v", *entry.AgentAuthor, !*entry.HarnessAuthor, *entry.HarnessAuthor)
			}
			if entry.Report != nil && (entry.Calls == nil || !*entry.Harness) {
				t.Error("a report case is a task notification with its loaded calls")
			}
		})
	}
}

func valueOr(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
