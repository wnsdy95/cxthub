package hook

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

func setUpPath(path string) bool {
	state := gitctx.InspectContextRoot(context.Background(), path)
	return state.GitRepository && state.Initialized
}

// listedRepository makes a set-up repository in parent/name and lists it as
// cxt setup does.
func listedRepository(t *testing.T, parent, name string) string {
	t.Helper()
	repo := gitRepository(t, true)
	path := filepath.Join(parent, name)
	if err := os.Rename(repo, path); err != nil {
		t.Fatal(err)
	}
	if err := agenthooks.AddRepository(context.Background(), path, setUpPath); err != nil {
		t.Fatal(err)
	}
	return agenthooks.Canonical(path)
}

// handlerAbove is a handler as main wires it, with what it woke and which
// repository each summary was read for.
func handlerAbove(woken *[]string, summariesFor map[string]*hookSummaries) *Handler {
	return NewHandler().WithSegmentCollector(func(dir string) { *woken = append(*woken, dir) }).
		WithRepositories(func(ctx context.Context, cwd string) []string {
			return agenthooks.Targets(ctx, cwd, agenthooks.MaxHookRepositories, setUpPath)
		}, func(repo string) inbound.BranchSummaries {
			if summariesFor[repo] == nil {
				summariesFor[repo] = &hookSummaries{text: "SUMMARY OF " + filepath.Base(repo)}
			}
			return summariesFor[repo]
		}).
		WithOnce(agenthooks.Claim, func(string, string) bool { return false }, nil)
}

// A session started in a folder above one set-up repository wakes its
// collector at the end of a turn and is given its summaries; above several,
// it wakes each and is given none.
func TestAHookAboveSetUpRepositoriesActsForThem(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	projects := t.TempDir()
	only := listedRepository(t, projects, "only")
	session := "55555555-5555-4555-8555-555555555555"

	for _, provider := range []domain.ProviderKind{domain.ProviderClaude, domain.ProviderCodex} {
		var woken []string
		summaries := map[string]*hookSummaries{}
		h := handlerAbove(&woken, summaries)
		if err := run(t, h, provider, "Stop", hookPayload{Cwd: projects, SessionID: session}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(woken, []string{only}) {
			t.Fatalf("%s: one repository below: woke %v", provider, woken)
		}
		var out bytes.Buffer
		if err := run(t, h, provider, "SessionStart", hookPayload{Cwd: projects, SessionID: session}, &out); err != nil {
			t.Fatal(err)
		}
		if text := givenContext(t, out.Bytes(), "SessionStart"); text != "SUMMARY OF only" {
			t.Fatalf("%s: summary %q", provider, text)
		}
		if in := summaries[only].inputs; len(in) != 1 || in[0].Cwd != only || in[0].SessionID != session || !in[0].SessionStart {
			t.Fatalf("%s: asked %+v", provider, in)
		}
	}

	other := listedRepository(t, projects, "other")
	// A repository listed but no longer set up is not acted for.
	gone := listedRepository(t, projects, "gone")
	if err := os.RemoveAll(filepath.Join(gone, ".cxt")); err != nil {
		t.Fatal(err)
	}
	var woken []string
	summaries := map[string]*hookSummaries{}
	h := handlerAbove(&woken, summaries)
	if err := run(t, h, domain.ProviderClaude, "SessionEnd", hookPayload{Cwd: projects, SessionID: session}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(woken)
	if want := []string{only, other}; !reflect.DeepEqual(woken, want) {
		t.Fatalf("several repositories below: woke %v, want %v", woken, want)
	}
	var out bytes.Buffer
	if err := run(t, h, domain.ProviderClaude, "UserPromptSubmit", hookPayload{Cwd: projects, SessionID: session}, &out); err != nil || out.Len() != 0 || len(summaries) != 0 {
		t.Fatalf("several repositories below gave a summary: %v %q %v", err, out.String(), summaries)
	}

	// A folder with no listed repository below it is left alone.
	woken = nil
	if err := run(t, h, domain.ProviderCodex, "Stop", hookPayload{Cwd: t.TempDir()}, &bytes.Buffer{}); err != nil || len(woken) != 0 {
		t.Fatalf("an unrelated folder: %v %v", err, woken)
	}
}

// In a set-up repository, and in a folder inside it, a hook acts for that
// repository alone, as before: a repository listed under it is not woken.
func TestAHookInsideARepositoryActsForItAlone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	outer := gitRepository(t, true)
	if err := agenthooks.AddRepository(context.Background(), outer, setUpPath); err != nil {
		t.Fatal(err)
	}
	inner := listedRepository(t, outer, "vendor-clone")
	sub := filepath.Join(outer, "src")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{outer, sub} {
		var woken []string
		summaries := map[string]*hookSummaries{}
		h := handlerAbove(&woken, summaries).WithBranchSummaries(&hookSummaries{text: "OWN SUMMARY"})
		if err := run(t, h, domain.ProviderClaude, "Stop", hookPayload{Cwd: cwd, SessionID: "66666666-6666-4666-8666-666666666666"}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(woken, []string{cwd}) {
			t.Fatalf("in %s woke %v (inner %s)", cwd, woken, inner)
		}
		var out bytes.Buffer
		if err := run(t, h, domain.ProviderClaude, "SessionStart", hookPayload{Cwd: cwd, SessionID: "66666666-6666-4666-8666-666666666666"}, &out); err != nil {
			t.Fatal(err)
		}
		if text := givenContext(t, out.Bytes(), "SessionStart"); text != "OWN SUMMARY" || len(summaries) != 0 {
			t.Fatalf("in %s: %q %v", cwd, text, summaries)
		}
	}
	// In a Git repository inside it that was not set up, the listed
	// repository that holds the folder is acted for.
	nested := gitRepository(t, false)
	nestedPath := filepath.Join(outer, "scratch")
	if err := os.Rename(nested, nestedPath); err != nil {
		t.Fatal(err)
	}
	var woken []string
	h := handlerAbove(&woken, map[string]*hookSummaries{})
	if err := run(t, h, domain.ProviderCodex, "Stop", hookPayload{Cwd: nestedPath}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{agenthooks.Canonical(outer)}; !reflect.DeepEqual(woken, want) {
		t.Fatalf("inside an unlisted clone woke %v, want %v", woken, want)
	}
}

// Claude Code runs the user-level and the project's entry for one event,
// with the same input. Only one of them acts.
func TestTheUserAndTheProjectHookActOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := gitRepository(t, true)
	payload := hookPayload{Cwd: repo, SessionID: "77777777-7777-4777-8777-777777777777"}
	for _, event := range []string{"Stop", "SessionEnd", "SessionStart", "UserPromptSubmit"} {
		var woken []string
		summaries := &hookSummaries{text: "SUMMARY"}
		var out bytes.Buffer
		project := NewHandler().WithSegmentCollector(func(dir string) { woken = append(woken, dir) }).WithBranchSummaries(summaries).
			WithOnce(agenthooks.Claim, func(string, string) bool { return true }, nil)
		user := NewHandler().WithSegmentCollector(func(dir string) { woken = append(woken, dir) }).WithBranchSummaries(summaries).
			WithOnce(agenthooks.Claim, func(string, string) bool { return true }, nil).FromUserSettings()
		// The project's entry is there: the user-level one steps aside,
		// whichever runs first.
		if err := run(t, user, domain.ProviderClaude, event, payload, &out); err != nil {
			t.Fatal(err)
		}
		if err := run(t, project, domain.ProviderClaude, event, payload, &out); err != nil {
			t.Fatal(err)
		}
		acted := len(woken) + len(summaries.inputs)
		if acted != 1 {
			t.Fatalf("%s: acted %d times (woke %v, asked %d)", event, acted, woken, len(summaries.inputs))
		}
	}

	// Where the hook cannot tell that the project's entry runs (no
	// CLAUDE_PROJECT_DIR), the claim lets the first give the summary and
	// the second not. Both wake the collector at the end of a turn: the
	// collector merges a second wake, and a claim there would swallow the
	// next turn's end that comes with the same input.
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop"} {
		var woken []string
		summaries := &hookSummaries{text: "SUMMARY"}
		payload := hookPayload{Cwd: repo, SessionID: "88888888-8888-4888-8888-88888888888" + string(rune('0'+len(event)%10))}
		for _, fromUser := range []bool{true, false} {
			h := NewHandler().WithSegmentCollector(func(dir string) { woken = append(woken, dir) }).WithBranchSummaries(summaries).
				WithOnce(agenthooks.Claim, func(string, string) bool { return false }, nil)
			if fromUser {
				h.FromUserSettings()
			}
			if err := run(t, h, domain.ProviderClaude, event, payload, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
		}
		want := 1
		if event == "Stop" {
			want = 2
		}
		if acted := len(woken) + len(summaries.inputs); acted != want {
			t.Fatalf("%s by claim: acted %d times, want %d", event, acted, want)
		}
	}
	// Two ends of turns with the same input, one after the other, each wake
	// the collector.
	var woken []string
	for i := 0; i < 2; i++ {
		h := NewHandler().WithSegmentCollector(func(dir string) { woken = append(woken, dir) }).
			WithOnce(agenthooks.Claim, func(string, string) bool { return false }, nil)
		if err := run(t, h, domain.ProviderClaude, "Stop", hookPayload{Cwd: repo, SessionID: "99999999-9999-4999-8999-999999999999"}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(woken) != 2 {
		t.Fatalf("two turns woke %v", woken)
	}
}
