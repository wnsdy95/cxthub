package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// gitRepository makes a Git repository. With setUp it carries the mark that
// `cxt setup` writes.
func gitRepository(t *testing.T, setUp bool) string {
	t.Helper()
	repo := t.TempDir()
	cmd := exec.Command("git", "-C", repo, "init", "-q", "-b", "main")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if setUp {
		if _, err := gitctx.NewSetupMarker().MarkSetUp(context.Background(), repo); err != nil {
			t.Fatal(err)
		}
	}
	return repo
}

// hookSummaries gives one text, like the service that reads the branch's
// summary, and records what emit answered.
type hookSummaries struct {
	inputs   []inbound.BranchSummaryInput
	text     string
	err      error
	after    error // once the summary was written
	emitted  []error
	deadline bool
}

func (f *hookSummaries) DeliverBranchSummary(ctx context.Context, in inbound.BranchSummaryInput, emit func(string) error) error {
	f.inputs = append(f.inputs, in)
	_, f.deadline = ctx.Deadline()
	if f.err != nil || f.text == "" {
		return f.err
	}
	err := emit(f.text)
	f.emitted = append(f.emitted, err)
	return errors.Join(err, f.after)
}

type hookWriter func([]byte) (int, error)

func (f hookWriter) Write(raw []byte) (int, error) { return f(raw) }

// givenContext reads what the hook wrote for the tool.
func givenContext(t *testing.T, raw []byte, event string) string {
	t.Helper()
	var out struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.HookSpecificOutput.HookEventName != event {
		t.Fatalf("what the hook wrote for %s: %q (%v)", event, raw, err)
	}
	return out.HookSpecificOutput.AdditionalContext
}

func run(t *testing.T, h *Handler, provider domain.ProviderKind, event string, payload hookPayload, out *bytes.Buffer) error {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	h.stdin = bytes.NewReader(raw)
	if out != nil {
		h.stdout = out
	}
	return h.Run(provider, event)
}

// The summary along the session's branch is what a hook gives the tool, at
// the start of a session and at each prompt.
func TestHandlerGivesTheBranchSummary(t *testing.T) {
	for _, provider := range []domain.ProviderKind{domain.ProviderCodex, domain.ProviderClaude} {
		for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
			t.Run(string(provider)+"/"+event, func(t *testing.T) {
				cwd := gitRepository(t, true)
				const session = "11111111-1111-4111-8111-111111111111"
				summaries := &hookSummaries{text: "SUMMARY ALONG THE BRANCH"}
				var output bytes.Buffer
				h := NewHandler().WithBranchSummaries(summaries)
				payload := hookPayload{Cwd: cwd, SessionID: session}
				if err := run(t, h, provider, event, payload, &output); err != nil {
					t.Fatal(err)
				}
				if text := givenContext(t, output.Bytes(), event); text != "SUMMARY ALONG THE BRANCH" {
					t.Fatalf("what the tool was given: %s", text)
				}
				// The service is told whether the session starts: only then
				// does it give the note on the CXTHub MCP tools.
				want := []inbound.BranchSummaryInput{{Cwd: cwd, Provider: provider, SessionID: session, SessionStart: event == "SessionStart"}}
				if !reflect.DeepEqual(summaries.inputs, want) || !summaries.deadline || !reflect.DeepEqual(summaries.emitted, []error{nil}) {
					t.Fatalf("what was asked: %+v deadline=%v emitted=%v", summaries.inputs, summaries.deadline, summaries.emitted)
				}

				// Nothing to give: the hook writes nothing.
				summaries.text = ""
				output.Reset()
				if err := run(t, h, provider, event, payload, &output); err != nil || output.Len() != 0 || len(summaries.inputs) != 2 {
					t.Fatalf("nothing to give: %v %q", err, output.String())
				}
			})
		}
	}
}

// roomySummaries fills the room the hook leaves it.
type roomySummaries struct{}

func (roomySummaries) DeliverBranchSummary(_ context.Context, in inbound.BranchSummaryInput, emit func(string) error) error {
	return emit(strings.Repeat("s", domain.HookContextMaxText-in.Taken))
}

// What a hook gives is never longer than what the tool takes. A line that
// asks the person something goes out whole, and the summary has what it
// leaves.
func TestHandlerGivesTheSummaryTheRoomTheLinesLeave(t *testing.T) {
	cwd := gitRepository(t, true)
	line := strings.Repeat("\uac00 ", 2000) + "?"
	h := NewHandler().WithBranchSummaries(roomySummaries{}).WithLines(func(context.Context, domain.ProviderKind, string, string, bool) (string, func()) {
		return line, func() {}
	})
	var output bytes.Buffer
	if err := run(t, h, domain.ProviderClaude, "SessionStart", hookPayload{Cwd: cwd, SessionID: "44444444-4444-4444-8444-444444444444"}, &output); err != nil {
		t.Fatal(err)
	}
	if text := givenContext(t, output.Bytes(), "SessionStart"); domain.TextUnits(text) != domain.HookContextMaxText || !strings.HasPrefix(text, line+"\n\ns") {
		t.Fatalf("%d characters: %.60q", domain.TextUnits(text), text)
	}
}

// Every line a session is to be told goes out in one answer, in order, and only
// what was given is remembered.
func TestHandlerGivesSeveralLines(t *testing.T) {
	cwd := gitRepository(t, true)
	lines, told := map[string]string{"a": "FIRST", "b": "", "c": "THIRD"}, ""
	give := func(name string) Line {
		return func(context.Context, domain.ProviderKind, string, string, bool) (string, func()) {
			if lines[name] == "" {
				return "", nil
			}
			return lines[name], func() { told += name }
		}
	}
	h := NewHandler().WithLines(give("a"), give("b"), give("c"))
	payload := hookPayload{Cwd: cwd, SessionID: "55555555-5555-4555-8555-555555555555"}
	var output bytes.Buffer
	if err := run(t, h, domain.ProviderClaude, "UserPromptSubmit", payload, &output); err != nil {
		t.Fatal(err)
	}
	if text := givenContext(t, output.Bytes(), "UserPromptSubmit"); text != "FIRST\n\nTHIRD" || told != "ac" {
		t.Fatalf("given %q, told %q", text, told)
	}
	h.stdout, told = hookWriter(func([]byte) (int, error) { return 0, errors.New("output closed") }), ""
	if err := run(t, h, domain.ProviderClaude, "UserPromptSubmit", payload, nil); err == nil || told != "" {
		t.Fatalf("lines that did not reach the tool: %v, told %q", err, told)
	}
}

// A summary that could not be read, or did not reach the tool, is reported
// and left to the service to try again.
func TestHandlerReportsABranchSummaryThatWasNotGiven(t *testing.T) {
	offline, closed := errors.New("server unreachable"), errors.New("output closed")
	cwd := gitRepository(t, true)
	payload := hookPayload{Cwd: cwd, SessionID: "22222222-2222-4222-8222-222222222222"}

	summaries := &hookSummaries{err: offline}
	var output bytes.Buffer
	h := NewHandler().WithBranchSummaries(summaries)
	if err := run(t, h, domain.ProviderClaude, "UserPromptSubmit", payload, &output); !errors.Is(err, offline) || output.Len() != 0 {
		t.Fatalf("an unreachable server: %v %q", err, output.String())
	}

	summaries.err, summaries.text = nil, "SUMMARY ALONG THE BRANCH"
	h.stdout = hookWriter(func([]byte) (int, error) { return 0, closed })
	if err := run(t, h, domain.ProviderClaude, "UserPromptSubmit", payload, nil); !errors.Is(err, closed) || len(summaries.emitted) != 1 || !errors.Is(summaries.emitted[0], closed) {
		t.Fatalf("a text that did not reach the tool: %v %v", err, summaries.emitted)
	}
	// A short write is not a text that reached the tool either.
	h.stdout = hookWriter(func(raw []byte) (int, error) { return len(raw) - 1, nil })
	if err := run(t, h, domain.ProviderClaude, "UserPromptSubmit", payload, nil); err == nil || len(summaries.emitted) != 2 || summaries.emitted[1] == nil {
		t.Fatalf("a short write: %v %v", err, summaries.emitted)
	}
	if strings.Contains(output.String(), "SUMMARY") {
		t.Fatalf("output: %q", output.String())
	}
}

// The end of a turn and the end of a session wake the collector: a commit and
// a push usually happen in the middle of a turn, and the rest of the turn is
// recorded after the Git hooks ran. The start of a session and a prompt give
// the summary and wake nothing: nothing was recorded since the last turn
// ended. A hook is only what wakes the collector, which reads the tool's own
// records.
func TestTheEndOfATurnWakesTheCollector(t *testing.T) {
	cwd := gitRepository(t, true)
	for _, provider := range []domain.ProviderKind{domain.ProviderClaude, domain.ProviderCodex} {
		for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"} {
			var woken []string
			summaries := &hookSummaries{err: errors.New("server unreachable")}
			h := NewHandler().WithBranchSummaries(summaries).WithSegmentCollector(func(dir string) { woken = append(woken, dir) })
			err := run(t, h, provider, event, hookPayload{Cwd: cwd, SessionID: "33333333-3333-4333-8333-333333333333"}, &bytes.Buffer{})
			// Only the start of a session and a prompt ask for the summary;
			// only the two ends wake the collector, once, for the session's folder.
			asks := event == "SessionStart" || event == "UserPromptSubmit"
			want := []string{cwd}
			if asks {
				want = nil
			}
			if !reflect.DeepEqual(woken, want) {
				t.Fatalf("%s %s woke %v, want %v", provider, event, woken, want)
			}
			if (len(summaries.inputs) == 1) != asks || (err != nil) != asks {
				t.Fatalf("%s %s asked %d times and returned %v", provider, event, len(summaries.inputs), err)
			}
		}
	}
	// An event cxt does not handle wakes nothing.
	var woken []string
	h := NewHandler().WithSegmentCollector(func(dir string) { woken = append(woken, dir) })
	if err := run(t, h, domain.ProviderClaude, "PreToolUse", hookPayload{Cwd: cwd}, &bytes.Buffer{}); err != nil || len(woken) != 0 {
		t.Fatalf("an unhandled event: %v %v", err, woken)
	}
}

// The tools' hooks are registered for every folder. cxt acts only where
// `cxt setup` or `cxt init` wrote its mark.
func TestHandlerActsOnlyWhereCxtWasSetUp(t *testing.T) {
	notSetUp := gitRepository(t, false)
	residue := gitRepository(t, false)
	if err := os.Mkdir(filepath.Join(residue, ".cxt"), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	for name, cwd := range map[string]string{"a repository that was not set up": notSetUp, "a bare .cxt directory": residue, "a folder outside Git": outside} {
		var woken []string
		summaries := &hookSummaries{text: "SUMMARY"}
		var output bytes.Buffer
		h := NewHandler().WithBranchSummaries(summaries).WithSegmentCollector(func(dir string) { woken = append(woken, dir) })
		for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"} {
			if err := run(t, h, domain.ProviderCodex, event, hookPayload{Cwd: cwd, SessionID: "44444444-4444-4444-8444-444444444444"}, &output); err != nil {
				t.Fatalf("%s: %s: %v", name, event, err)
			}
		}
		if len(woken) != 0 || len(summaries.inputs) != 0 || output.Len() != 0 {
			t.Fatalf("%s: woke %v, asked %d times, wrote %q", name, woken, len(summaries.inputs), output.String())
		}
	}
	if _, err := os.Stat(filepath.Join(notSetUp, ".cxt")); !os.IsNotExist(err) {
		t.Fatalf("a hook created .cxt in a repository that was not set up: %v", err)
	}
	// Codex's hook runs in every folder and writes nothing there. The
	// project's own entry keeps a .cxt directory left behind out of Git, and
	// it is still not a mark.
	if exclude, _ := os.ReadFile(filepath.Join(residue, ".git", "info", "exclude")); strings.Contains(string(exclude), ".cxt/") {
		t.Fatalf("a hook that runs in every folder wrote into a repository: %q", exclude)
	}
	if err := run(t, NewHandler(), domain.ProviderClaude, "Stop", hookPayload{Cwd: residue}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	exclude, err := os.ReadFile(filepath.Join(residue, ".git", "info", "exclude"))
	if err != nil || !strings.Contains(string(exclude), ".cxt/") {
		t.Fatalf("a leftover .cxt directory is not ignored by Git: %v %q", err, exclude)
	}
}

// What a tool passes that is not the expected JSON is not an error.
func TestHandlerReadsAnUnexpectedPayloadAsEmpty(t *testing.T) {
	cwd := gitRepository(t, true)
	t.Chdir(cwd)
	var woken []string
	h := NewHandler().WithSegmentCollector(func(dir string) { woken = append(woken, dir) })
	h.stdin, h.stdout = strings.NewReader("{not json"), &bytes.Buffer{}
	if err := h.Run(domain.ProviderClaude, "Stop"); err != nil {
		t.Fatal(err)
	}
	// Without a folder in the payload the hook's own folder is the session's.
	if len(woken) != 1 {
		t.Fatalf("woke %v", woken)
	}
}

// A hook in a Git checkout where cxt is not set up starts its adoption, and
// nothing else; a set-up repository and a folder outside Git start none.
func TestHandlerStartsTheAdoptionOfACheckoutNotSetUp(t *testing.T) {
	notSetUp := gitRepository(t, false)
	setUp := gitRepository(t, true)
	for name, want := range map[string]bool{notSetUp: true, setUp: false, t.TempDir(): false} {
		var adopted []string
		h := NewHandler().WithAdopt(func(worktree string) { adopted = append(adopted, worktree) }, nil)
		if err := run(t, h, domain.ProviderCodex, "SessionStart", hookPayload{Cwd: name}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		real, _ := filepath.EvalSymlinks(name)
		if want && (len(adopted) != 1 || adopted[0] != real) || !want && len(adopted) != 0 {
			t.Fatalf("%s: adopted %v", name, adopted)
		}
	}
	if _, err := os.Stat(filepath.Join(notSetUp, ".cxt")); !os.IsNotExist(err) {
		t.Fatalf("the hook itself made .cxt: %v", err)
	}
}

// The first session in a checkout cxt connected is told so once, beside the
// summary it is given.
func TestHandlerTellsTheSessionOfAnAdoption(t *testing.T) {
	repo := gitRepository(t, true)
	notices := map[string]string{}
	real, _ := filepath.EvalSymlinks(repo)
	notices[real] = "cxt connected this checkout"
	take := func(worktree string) string {
		text := notices[worktree]
		delete(notices, worktree)
		return text
	}
	summaries := &hookSummaries{text: "SUMMARY"}
	h := NewHandler().WithBranchSummaries(summaries).WithAdopt(nil, take)
	var out bytes.Buffer
	if err := run(t, h, domain.ProviderClaude, "SessionStart", hookPayload{Cwd: repo, SessionID: "55555555-5555-4555-8555-555555555555"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := givenContext(t, out.Bytes(), "SessionStart"); !strings.HasPrefix(got, "cxt connected this checkout\n\n") || !strings.Contains(got, "SUMMARY") {
		t.Fatalf("given %q", got)
	}
	out.Reset()
	summaries.text = ""
	if err := run(t, h, domain.ProviderClaude, "UserPromptSubmit", hookPayload{Cwd: repo}, &out); err != nil || out.Len() != 0 {
		t.Fatalf("told twice: %q %v", out.String(), err)
	}
}

// The line about suspected secrets goes out in the one answer the tool reads,
// before the summary, also when there is no summary or its server fails, and
// counts as told only once it reached the tool.
func TestHandlerSaysThatSuspectedSecretsWait(t *testing.T) {
	cwd := gitRepository(t, true)
	payload := hookPayload{Cwd: cwd, SessionID: "33333333-3333-4333-8333-333333333333"}
	offline, closed := errors.New("server unreachable"), errors.New("output closed")
	summaries := &hookSummaries{text: "SUMMARY"}
	line, told, starts := "3 STRINGS WAIT", 0, []bool{}
	h := NewHandler().WithBranchSummaries(summaries).WithLines(func(_ context.Context, provider domain.ProviderKind, at, session string, start bool) (string, func()) {
		if provider != domain.ProviderClaude || at != cwd || session != payload.SessionID {
			t.Errorf("asked for %s %s %s", provider, at, session)
		}
		starts = append(starts, start)
		return line, func() { told++ }
	})
	var output bytes.Buffer
	for index, c := range []struct {
		event, summary string
		fails          error
		want           string
	}{{"SessionStart", "SUMMARY", nil, "3 STRINGS WAIT\n\nSUMMARY"}, {"UserPromptSubmit", "", nil, "3 STRINGS WAIT"}, {"UserPromptSubmit", "SUMMARY", offline, "3 STRINGS WAIT"}} {
		summaries.text, summaries.err = c.summary, c.fails
		output.Reset()
		if err := run(t, h, domain.ProviderClaude, c.event, payload, &output); !errors.Is(err, c.fails) {
			t.Fatal(err)
		}
		if text := givenContext(t, output.Bytes(), c.event); text != c.want || told != index+1 {
			t.Errorf("%s gives %q, told %d times", c.event, text, told)
		}
	}
	if !reflect.DeepEqual(starts, []bool{true, false, false}) {
		t.Errorf("starts: %v", starts)
	}
	// A summary that fails after a part of it was written took the line along.
	summaries.text, summaries.err, summaries.after, told = "NOTE", nil, offline, 0
	output.Reset()
	if err := run(t, h, domain.ProviderClaude, "SessionStart", payload, &output); !errors.Is(err, offline) || told != 1 || givenContext(t, output.Bytes(), "SessionStart") != "3 STRINGS WAIT\n\nNOTE" {
		t.Errorf("%v, told %d times: %s", err, told, &output)
	}
	summaries.after, starts, told = nil, starts[:3], 0
	h.stdout = hookWriter(func([]byte) (int, error) { return 0, closed })
	for _, text := range []string{"SUMMARY", ""} {
		summaries.text = text
		if err := run(t, h, domain.ProviderClaude, "UserPromptSubmit", payload, nil); !errors.Is(err, closed) || told != 0 {
			t.Errorf("a line that did not reach the tool: %v, told %d", err, told)
		}
	}
	// The end of a turn says nothing.
	if err := run(t, h, domain.ProviderClaude, "Stop", payload, &output); err != nil || len(starts) != 5 {
		t.Errorf("the end of a turn: %v, asked %d times", err, len(starts))
	}
}
