package hook

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The other tests say what a session on a computer is given, also when they
// run in a cloud session.
func TestMain(m *testing.M) {
	os.Unsetenv("CLAUDE_CODE_REMOTE")
	os.Exit(m.Run())
}

// A session in a cloud container is told, when it begins and before the rest of
// the note, how cxt can read its title. It is told once: not when it goes on or
// was compacted, and not when it has a title. Nothing else is told.
func TestHandlerTellsACloudSessionHowItsTitleIsRead(t *testing.T) {
	cwd := gitRepository(t, true)
	for name, c := range map[string]struct {
		provider     domain.ProviderKind
		event, cloud string
		how, title   string
		told         bool
	}{
		"a cloud session begins":     {domain.ProviderClaude, "SessionStart", "true", "startup", "", true},
		"it goes on":                 {domain.ProviderClaude, "SessionStart", "true", "resume", "", false},
		"it was compacted":           {domain.ProviderClaude, "SessionStart", "true", "compact", "", false},
		"it was cleared":             {domain.ProviderClaude, "SessionStart", "true", "clear", "", false},
		"nothing says how it starts": {domain.ProviderClaude, "SessionStart", "true", "", "", false},
		"it has a title":             {domain.ProviderClaude, "SessionStart", "true", "startup", "Main work session", false},
		"a prompt in it":             {domain.ProviderClaude, "UserPromptSubmit", "true", "", "", false},
		"on a computer":              {domain.ProviderClaude, "SessionStart", "", "startup", "", false},
		"another tool":               {domain.ProviderCodex, "SessionStart", "true", "startup", "", false},
	} {
		t.Setenv("CLAUDE_CODE_REMOTE", c.cloud)
		var output bytes.Buffer
		h := NewHandler().WithBranchSummaries(&hookSummaries{text: "SUMMARY"})
		if err := run(t, h, c.provider, c.event, hookPayload{Cwd: cwd, SessionID: "44444444-4444-4444-8444-444444444444", Source: c.how, Title: c.title}, &output); err != nil {
			t.Fatal(err)
		}
		want := "SUMMARY"
		if c.told {
			// Before the summary, whose own text says that it asks for nothing.
			want = cloudTitleNote + "\n\n" + want
		}
		if got := givenContext(t, output.Bytes(), c.event); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if strings.ContainsAny(cloudTitleNote, "\n\r") {
		t.Error("the note is more than one line")
	}
}

// TestCloudTitleNoteCountsAgainstTheSummary: what a hook gives has one bound,
// so the summary is told how much the note and a question took of it.
func TestCloudTitleNoteCountsAgainstTheSummary(t *testing.T) {
	const question = "Suspected secret S-KHEB: what should cxt do?"
	cwd := gitRepository(t, true)
	for name, c := range map[string]struct {
		cloud, pending string
		taken          int
	}{
		"nothing before it":       {"", "", 0},
		"the note":                {"true", "", domain.TextUnits(cloudTitleNote + contextBreak)},
		"a question":              {"", question, domain.TextUnits(question + contextBreak)},
		"a question and the note": {"true", question, domain.TextUnits(question+contextBreak) + domain.TextUnits(cloudTitleNote+contextBreak)},
	} {
		t.Setenv("CLAUDE_CODE_REMOTE", c.cloud)
		summaries := &hookSummaries{text: "SUMMARY"}
		var output bytes.Buffer
		h := NewHandler().WithBranchSummaries(summaries)
		h.pending = c.pending
		if err := run(t, h, domain.ProviderClaude, "SessionStart", hookPayload{Cwd: cwd, SessionID: "44444444-4444-4444-8444-444444444444", Source: "startup"}, &output); err != nil {
			t.Fatal(err)
		}
		if len(summaries.inputs) != 1 || summaries.inputs[0].Taken != c.taken {
			t.Errorf("%s: %+v, want %d taken", name, summaries.inputs, c.taken)
		}
	}
}
