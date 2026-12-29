package capture

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// withLocalPaths makes ScrubDoc see the given checkouts, home and options for
// the length of a test.
func withLocalPaths(t *testing.T, roots []string, home string, opt ScrubOptions) {
	t.Helper()
	paths, options := LoadLocalPaths, LoadScrubOptions
	LoadLocalPaths = func(string) ([]string, string) { return roots, home }
	LoadScrubOptions = func(string) ScrubOptions { return opt }
	t.Cleanup(func() { LoadLocalPaths, LoadScrubOptions = paths, options })
}

func pathsDoc() domain.CIRDocument {
	image := "iVBORw0KGgo/Users/alex/code/repo/AAAA"
	return domain.CIRDocument{Envelope: domain.Envelope{Cwd: "/Users/alex/code/repo"}, Events: []domain.Event{
		msgEvent("look at /Users/alex/code/repo/src/a.go"),
		{Kind: domain.EventToolCall, Input: map[string]interface{}{
			"file_path": "/Users/alex/code/repo/.claude/worktrees/fix/src/a.go",
			"command":   "cd /Users/alex/code/repo && GH_TOKEN=ghp_" + strings.Repeat("a1B2", 9) + " gh api user",
			"cwd":       "/Users/alex/code/repo",
			"edits":     []interface{}{map[string]interface{}{"path": "/Users/alex/notes.md", "n": 3}},
		}},
		{Kind: domain.EventToolResult, Output: []interface{}{
			map[string]interface{}{"type": "text", "text": "Output too large. Full output saved to: /Users/alex/.claude/projects/-Users-alex-code-repo/s1/tool-results/t1.txt"},
			map[string]interface{}{"type": "image", "source": map[string]interface{}{"type": "base64", "media_type": "image/png", "data": image}},
			"data:image/png;base64," + image,
		}},
		{Kind: domain.EventCompaction, Blocks: []domain.ContentBlock{{Type: "text", Text: "If you need specifics, read the full transcript at: /Users/alex/.claude/projects/-Users-alex-code-repo/s1.jsonl"}}},
		{Kind: domain.EventReasoning, Locked: &domain.LockedBlob{Provider: "claude", Scheme: "signature", Blob: "/Users/alex/code/repo"}, RedactedSummary: "edited /Users/alex/code/repo/src/a.go"},
	}}
}

func TestScrubDocHidesLocalPathsAndStillScrubsSecrets(t *testing.T) {
	withLocalPaths(t, []string{"/Users/alex/code/repo"}, "/Users/alex", ScrubOptions{})
	in := pathsDoc()
	out := ScrubDoc(in, "/Users/alex/code/repo")

	if got := out.Events[0].Blocks[0].Text; got != "look at src/a.go" {
		t.Errorf("message = %q", got)
	}
	call := out.Events[1].Input
	if call["file_path"] != "src/a.go" || call["cwd"] != "." {
		t.Errorf("tool input = %#v", call)
	}
	if command := call["command"].(string); !strings.HasPrefix(command, "cd . && GH_TOKEN=«redacted:github-token»") {
		t.Errorf("command = %q: the path is to be hidden and the token still masked", command)
	}
	if got := call["edits"].([]interface{})[0].(map[string]interface{})["path"]; got != "~/notes.md" {
		t.Errorf("nested path = %q", got)
	}
	result := out.Events[2].Output.([]interface{})
	if got := result[0].(map[string]interface{})["text"]; got != "Output too large. Full output saved to: ~/.claude/projects/<project>/s1/tool-results/t1.txt" {
		t.Errorf("large-output notice = %q", got)
	}
	if got := result[1].(map[string]interface{})["source"].(map[string]interface{})["data"]; got != "iVBORw0KGgo/Users/alex/code/repo/AAAA" {
		t.Errorf("image bytes changed: %q", got)
	}
	if got := result[2]; got != "data:image/png;base64,iVBORw0KGgo/Users/alex/code/repo/AAAA" {
		t.Errorf("data URL changed: %q", got)
	}
	if got := out.Events[3].Blocks[0].Text; got != "If you need specifics, read the full transcript at: ~/.claude/projects/<project>/s1.jsonl" {
		t.Errorf("summary notice = %q", got)
	}
	if out.Events[4].Locked.Blob != "/Users/alex/code/repo" || out.Events[4].RedactedSummary != "edited src/a.go" {
		t.Errorf("reasoning = %#v / %q", out.Events[4].Locked, out.Events[4].RedactedSummary)
	}
	// What was read is not changed, the same input gives the same output, and
	// scrubbing it again changes nothing.
	if !reflect.DeepEqual(in, pathsDoc()) {
		t.Error("ScrubDoc changed its input")
	}
	if again := ScrubDoc(pathsDoc(), "/Users/alex/code/repo"); !reflect.DeepEqual(again, out) {
		t.Error("ScrubDoc is not deterministic")
	}
	if twice := ScrubDoc(out, "/Users/alex/code/repo"); !reflect.DeepEqual(twice, out) {
		t.Error("ScrubDoc is not idempotent")
	}
}

func TestScrubDocHidesPathsWithScrubOffAndKeepsThemWhenAsked(t *testing.T) {
	withLocalPaths(t, []string{"/Users/alex/code/repo"}, "/Users/alex", ScrubOptions{Tier: ScrubOff})
	out := ScrubDoc(pathsDoc(), "/Users/alex/code/repo")
	if got := out.Events[1].Input["command"].(string); !strings.HasPrefix(got, "cd . && GH_TOKEN=ghp_") {
		t.Errorf("secrets.scrub off: command = %q", got)
	}

	withLocalPaths(t, []string{"/Users/alex/code/repo"}, "/Users/alex", ScrubOptions{KeepLocalPaths: true})
	out = ScrubDoc(pathsDoc(), "/Users/alex/code/repo")
	if got := out.Events[0].Blocks[0].Text; got != "look at /Users/alex/code/repo/src/a.go" {
		t.Errorf("segments.hide_paths off: message = %q", got)
	}
	if got := out.Events[1].Input["command"].(string); !strings.Contains(got, "«redacted:github-token»") {
		t.Errorf("segments.hide_paths off: the token is still to be masked: %q", got)
	}
}

func TestScrubSecretsRedactTildeThenScrubDocDoesNotReplaceTwice(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte("/Users/alex\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withLocalPaths(t, []string{"/Users/alex/code/repo"}, "/Users/alex", ScrubOptions{Redact: "~"})
	raw, _, err := ScrubSecrets([]byte("/Users/alex/code/repo/src/a.go and /Users/alex/notes.md"), root)
	if err != nil {
		t.Fatal(err)
	}
	out := ScrubDoc(domain.CIRDocument{Events: []domain.Event{msgEvent(string(raw))}}, root)
	if got := out.Events[0].Blocks[0].Text; got != "src/a.go and ~/notes.md" {
		t.Errorf("got %q", got)
	}
}

// The tool's own memory is scrubbed as a conversation is, named secrets and all.
func TestScrubNativeMemoryMasksNamed(t *testing.T) {
	made := suspectedTestValue("memory", 24)
	line := "the DB_" + "PASSWORD=" + made + " of staging"
	out, err := ScrubNativeMemory(t.TempDir(), domain.NativeMemory{Text: line, AutoLoadedPrefix: line, Structured: map[string]string{"notes": line}})
	want := "the DB_" + "PASSWORD=" + namedMark + " of staging"
	if err != nil || out.Text != want || out.AutoLoadedPrefix != want || out.Structured["notes"] != want {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestScrubNativeMemoryHidesLocalPaths(t *testing.T) {
	withLocalPaths(t, []string{"/home/alex/repo"}, "/home/alex", ScrubOptions{})
	out, err := ScrubNativeMemory(t.TempDir(), domain.NativeMemory{Text: "build with /home/alex/repo/Makefile, cache in /home/alex/.cache"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "build with Makefile, cache in ~/.cache" {
		t.Errorf("got %q", out.Text)
	}
}
