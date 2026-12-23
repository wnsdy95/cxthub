package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// claudeCommit gives the records of a Claude Code session that writes a file
// and commits it, and makes that commit.
func (f *suspectedCmdFixture) claudeCommit(name, at string) (sha string, records []suspectedCmdRecord) {
	f.t.Helper()
	file := filepath.Join(f.repo, name+".txt")
	if err := os.WriteFile(file, []byte(name), 0o600); err != nil {
		f.t.Fatal(err)
	}
	f.t.Setenv("GIT_AUTHOR_DATE", "2031-01-02T04:00:"+at+"3Z")
	f.t.Setenv("GIT_COMMITTER_DATE", "2031-01-02T04:00:"+at+"3Z")
	mainTestGit(f.t, f.repo, "add", name+".txt")
	mainTestGit(f.t, f.repo, "commit", "-m", name)
	head, err := exec.Command("git", "-C", f.repo, "rev-parse", "HEAD").Output()
	if err != nil {
		f.t.Fatal(err)
	}
	sha = strings.TrimSpace(string(head))
	call := func(id, tool string, input map[string]any) []any {
		return []any{map[string]any{"type": "tool_use", "id": name + id, "name": tool, "input": input}}
	}
	result := func(id, text string) []any {
		return []any{map[string]any{"type": "tool_result", "tool_use_id": name + id, "content": text}}
	}
	return sha, []suspectedCmdRecord{{"user", name + "1", name, at + "0", "please make " + name},
		{"assistant", name + "2", "", at + "1", call("w", "Write", map[string]any{"file_path": file, "content": name})}, {"user", name + "3", name, at + "1", result("w", "written")},
		{"assistant", name + "4", "", at + "2", call("c", "Bash", map[string]any{"command": "git commit"})}, {"user", name + "5", name, at + "4", result("c", "[main "+sha[:7]+"] "+name)},
		{"assistant", name + "6", "", at + "5", "made " + name}}
}

// The commits of the part a fork copied stay with the session they were made
// in: a Claude Code session made from either tool counts those made in it, and
// no other.
func TestAForkToClaudeCodeDoesNotClaimTheCommitsItCopied(t *testing.T) {
	for _, from := range []string{"claude", "codex"} {
		t.Run(from, func(t *testing.T) {
			f := newCodexForkTest(t, true)
			first, records := f.claudeCommit("first", "1")
			f.write("source", records...)
			f.run("push")
			source := "source"
			if from == "codex" {
				source, first = f.resume(f.fork("claude", "source", first))
				f.run("push")
			}
			var forked domain.SessionForkResult
			if err := json.Unmarshal([]byte(f.run("fork", from, source, "--at", first, "--to", "claude", "--json")), &forked); err != nil || forked.SessionPath == "" {
				t.Fatalf("fork: %v %+v", err, forked)
			}
			id := strings.TrimSuffix(filepath.Base(forked.SessionPath), ".jsonl")
			commits := func() (out []string) {
				f.run("push")
				var body domain.AnchoredSessionBody
				if err := json.Unmarshal([]byte(f.fake.held[id]), &body); err != nil {
					t.Fatalf("the fork is not on the server: %v", err)
				}
				for _, segment := range body.Segments {
					for _, commit := range segment.Commits {
						out = append(out, commit.SHA)
					}
				}
				return out
			}
			if got := commits(); len(got) != 0 {
				t.Errorf("a fork in which nothing was done has the commits %v", got)
			}
			second, more := f.claudeCommit("second", "3")
			f.projects = filepath.Dir(forked.SessionPath)
			f.write(id, more...)
			if got := commits(); !reflect.DeepEqual(got, []string{second}) {
				t.Errorf("the fork has the commits %v, not %s alone", got, second)
			}
			if document := f.document(id); !strings.Contains(document, "please make first") || !strings.Contains(document, "please make second") {
				t.Errorf("the conversation is not whole:\n%s", document)
			}
		})
	}
}
