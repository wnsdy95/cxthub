package hook

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/agenthooks"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// The repositories these tests make have no origin; main compares the
// origin a repository has now with the one it was listed with.
func setUpListed(ctx context.Context) func(agenthooks.Repository) bool {
	return func(repo agenthooks.Repository) bool {
		state := gitctx.InspectContextRoot(ctx, repo.Path)
		return state.GitRepository && state.Initialized && repo.Origin == ""
	}
}

func listedHere(ctx context.Context, cwd string) bool {
	state := gitctx.InspectContextRoot(ctx, cwd)
	return state.Initialized && agenthooks.Listed("", state.Root, state.WorktreeRoot)
}

// placed makes a Git repository at parent/name, set up or not, and lists it
// as cxt setup does when list is set.
func placed(t *testing.T, parent, name string, setUp, list bool) string {
	t.Helper()
	repo := gitRepository(t, setUp)
	path := filepath.Join(parent, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(repo, path); err != nil {
		t.Fatal(err)
	}
	if list {
		if err := agenthooks.AddRepository(context.Background(), path, ""); err != nil {
			t.Fatal(err)
		}
	}
	return agenthooks.Canonical(path)
}

// wired is a handler as main wires it, with what it woke and which
// repository each summary was read for.
type wired struct {
	h         *Handler
	woken     []string
	summaries map[string]*hookSummaries
}

func newWired(own inbound.BranchSummaries) *wired {
	w := &wired{summaries: map[string]*hookSummaries{}}
	w.h = NewHandler().WithSegmentCollector(func(dir string) { w.woken = append(w.woken, dir) }).
		WithRepositories(func(ctx context.Context, cwd string) ([]string, string) {
			return agenthooks.Targets(ctx, cwd, agenthooks.MaxHookRepositories, setUpListed(ctx))
		}, agenthooks.OthersUnder, listedHere, func(repo string) inbound.BranchSummaries {
			if w.summaries[repo] == nil {
				w.summaries[repo] = &hookSummaries{text: "SUMMARY OF " + filepath.Base(repo)}
			}
			return w.summaries[repo]
		}).
		WithOnce(agenthooks.Claim, func(string, string) bool { return false }, nil)
	if own != nil {
		w.h.WithBranchSummaries(own)
	}
	return w
}

const aboveSession = "55555555-5555-4555-8555-555555555555"

// A session started in a folder above one set-up repository, with no other
// repository there, wakes its collector at the end of a turn and is given
// its summaries; the note says the session runs above it.
func TestAHookAboveOneRepositoryActsForIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	projects := t.TempDir()
	only := placed(t, projects, "only", true, true)
	_ = os.MkdirAll(filepath.Join(projects, "notes"), 0o755)

	for _, provider := range []domain.ProviderKind{domain.ProviderClaude, domain.ProviderCodex} {
		w := newWired(nil)
		w.h.FromUserSettings()
		if err := run(t, w.h, provider, "Stop", hookPayload{Cwd: projects, SessionID: aboveSession}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(w.woken, []string{only}) {
			t.Fatalf("%s: woke %v", provider, w.woken)
		}
		var out bytes.Buffer
		if err := run(t, w.h, provider, "SessionStart", hookPayload{Cwd: projects, SessionID: aboveSession}, &out); err != nil {
			t.Fatal(err)
		}
		if text := givenContext(t, out.Bytes(), "SessionStart"); text != "SUMMARY OF only" {
			t.Fatalf("%s: summary %q", provider, text)
		}
		in := w.summaries[only].inputs
		if len(in) != 1 || in[0].Cwd != only || !in[0].Above || !in[0].SessionStart {
			t.Fatalf("%s: asked %+v", provider, in)
		}
		// Let the next provider's identical input past the claim.
		t.Setenv("HOME", t.TempDir())
		_ = agenthooks.AddRepository(context.Background(), only, "")
	}
}

// Above several repositories, or above one beside a clone that is not set
// up, a session is woken for each listed one and given no summary: none of
// them is surely the one it works in.
func TestAHookAboveSeveralRepositoriesGivesNoSummary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	projects := t.TempDir()
	first := placed(t, projects, "first", true, true)
	placed(t, projects, "unlisted-private", false, false)
	w := newWired(nil)
	if err := run(t, w.h, domain.ProviderCodex, "SessionEnd", hookPayload{Cwd: projects, SessionID: aboveSession}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w.woken, []string{first}) {
		t.Fatalf("woke %v", w.woken)
	}
	var out bytes.Buffer
	if err := run(t, w.h, domain.ProviderCodex, "SessionStart", hookPayload{Cwd: projects, SessionID: aboveSession}, &out); err != nil || out.Len() != 0 || len(w.summaries) != 0 {
		t.Fatalf("beside another clone: %v %q %v", err, out.String(), w.summaries)
	}

	second := placed(t, projects, "group/second", true, true)
	gone := placed(t, projects, "gone", true, true)
	if err := os.RemoveAll(filepath.Join(gone, ".cxt")); err != nil {
		t.Fatal(err)
	}
	w = newWired(nil)
	if err := run(t, w.h, domain.ProviderClaude, "Stop", hookPayload{Cwd: projects, SessionID: aboveSession}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(w.woken)
	if want := []string{first, second}; !reflect.DeepEqual(w.woken, want) {
		t.Fatalf("several: woke %v, want %v", w.woken, want)
	}
	out.Reset()
	if err := run(t, w.h, domain.ProviderClaude, "UserPromptSubmit", hookPayload{Cwd: projects, SessionID: aboveSession}, &out); err != nil || out.Len() != 0 || len(w.summaries) != 0 {
		t.Fatalf("several gave a summary: %v %q", err, out.String())
	}
	// A folder with no listed repository below it is left alone.
	w = newWired(nil)
	if err := run(t, w.h, domain.ProviderCodex, "Stop", hookPayload{Cwd: t.TempDir()}, &bytes.Buffer{}); err != nil || len(w.woken) != 0 {
		t.Fatalf("an unrelated folder: %v %v", err, w.woken)
	}
}

// A clone of its own inside a listed repository (vendored, scratch, a
// submodule) wakes the repository that holds it, and is never given that
// repository's summaries.
func TestAHookInANestedCloneWakesButNeverSummarizesTheHolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	outer := placed(t, t.TempDir(), "private", true, true)
	nested := placed(t, outer, "vendor/lib", false, false)
	for _, provider := range []domain.ProviderKind{domain.ProviderClaude, domain.ProviderCodex} {
		w := newWired(nil)
		w.h.FromUserSettings()
		if err := run(t, w.h, provider, "Stop", hookPayload{Cwd: nested, SessionID: aboveSession}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(w.woken, []string{outer}) {
			t.Fatalf("%s: woke %v", provider, w.woken)
		}
		for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
			var out bytes.Buffer
			if err := run(t, w.h, provider, event, hookPayload{Cwd: nested, SessionID: aboveSession}, &out); err != nil || out.Len() != 0 || len(w.summaries) != 0 {
				t.Fatalf("%s %s: the holder's summary was given: %q", provider, event, out.String())
			}
		}
	}
}

// In a set-up repository a hook acts for that repository alone. One that
// runs in every folder (Codex, the user-level entry) acts there only when
// the repository is listed: a clone that brings a .cxt folder of its own is
// not acted for. The project's own entry acts as before.
func TestAHookInsideARepositoryActsOnlyWhereItMay(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	listed := placed(t, t.TempDir(), "listed", true, true)
	sub := filepath.Join(listed, "src")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	brought := placed(t, t.TempDir(), "brought", true, false)

	type hookCase struct {
		provider domain.ProviderKind
		user     bool
	}
	for _, hc := range []hookCase{{domain.ProviderClaude, false}, {domain.ProviderClaude, true}, {domain.ProviderCodex, false}} {
		for _, cwd := range []string{listed, sub} {
			w := newWired(&hookSummaries{text: "OWN SUMMARY"})
			if hc.user {
				w.h.FromUserSettings()
			}
			if err := run(t, w.h, hc.provider, "Stop", hookPayload{Cwd: cwd}, &bytes.Buffer{}); err != nil || !reflect.DeepEqual(w.woken, []string{cwd}) {
				t.Fatalf("%+v in %s: woke %v (%v)", hc, cwd, w.woken, err)
			}
		}
		w := newWired(&hookSummaries{text: "OWN SUMMARY"})
		if hc.user {
			w.h.FromUserSettings()
		}
		if err := run(t, w.h, hc.provider, "Stop", hookPayload{Cwd: brought}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		everywhere := hc.user || hc.provider == domain.ProviderCodex
		if acted := len(w.woken) == 1; acted == everywhere {
			t.Fatalf("%+v in a clone that brought its .cxt: woke %v", hc, w.woken)
		}
	}
	// A hook that runs in every folder writes nothing into such a clone,
	// at any event: no .gitignore, no exclude line.
	tracked := placed(t, t.TempDir(), "tracked", true, false)
	for _, provider := range []domain.ProviderKind{domain.ProviderClaude, domain.ProviderCodex} {
		for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"} {
			w := newWired(&hookSummaries{text: "OWN SUMMARY"})
			w.h.FromUserSettings()
			if err := run(t, w.h, provider, event, hookPayload{Cwd: tracked, SessionID: aboveSession}, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(tracked, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf("a .gitignore was written into an unlisted clone: %v", err)
	}
	if exclude, _ := os.ReadFile(filepath.Join(tracked, ".git", "info", "exclude")); strings.Contains(string(exclude), ".cxt") {
		t.Fatalf("an exclude line was written into an unlisted clone: %q", exclude)
	}
}

// Claude Code runs the user-level and the project-level entry for one event,
// with the same input. Only one of them acts.
func TestTheUserAndTheProjectHookActOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := placed(t, t.TempDir(), "repo", true, true)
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
		if acted := len(woken) + len(summaries.inputs); acted != 1 {
			t.Fatalf("%s: acted %d times (woke %v, asked %d)", event, acted, woken, len(summaries.inputs))
		}
	}

	// Where the hook cannot tell that the project's entry runs (no
	// CLAUDE_PROJECT_DIR), the claim lets the first give the summary and
	// the second not. Both wake the collector at the end of a turn: the
	// collector merges a second wake, and a claim there would swallow the
	// next turn's end that comes with the same input.
	for i, event := range []string{"SessionStart", "UserPromptSubmit", "Stop"} {
		var woken []string
		summaries := &hookSummaries{text: "SUMMARY"}
		payload := hookPayload{Cwd: repo, SessionID: "88888888-8888-4888-8888-88888888888" + string(rune('0'+i))}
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
