package main

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// suspectedCmdValue makes a synthetic value of n characters from seed, with
// upper case, lower case and digits, so that no source file holds a literal
// that looks like a secret.
func suspectedCmdValue(seed string, n int) string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	var b strings.Builder
	sum := sha256.Sum256([]byte(seed))
	for b.Len() < n {
		for _, c := range sum {
			if b.Len() == n {
				break
			}
			b.WriteByte(alphabet[int(c)%len(alphabet)])
		}
		sum = sha256.Sum256(sum[:])
	}
	return "Q7" + b.String()[2:]
}

// The count, from the entry point: it counts each kind and each filter,
// prints no value or any part of one, and writes nothing.
func TestSecretsSuspectedCountPrintsCountsOnlyAndWritesNothing(t *testing.T) {
	base, repo, _ := segmentsTestFixture(t)
	env := suspectedCmdValue("env", 24)
	setting := suspectedCmdValue("setting", 18)
	run := suspectedCmdValue("run", 48)
	pathRun := suspectedCmdValue("path-a", 16) + "/" + suspectedCmdValue("path-b", 16) + "/" + suspectedCmdValue("path-c", 16)
	stand := "your_" + "token_here123"
	tracked := suspectedCmdValue("tracked", 28)
	listed := suspectedCmdValue("listed", 26)
	known := "gh" + "p_" + suspectedCmdValue("github", 36)
	secrets := []string{env, setting, run, pathRun, stand, tracked, listed, known}

	// A tracked file holds one value; .cxtsecrets, not tracked, lists another.
	if err := os.WriteFile(filepath.Join(repo, "settings.txt"), []byte("checked in "+tracked+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mainTestGit(t, repo, "add", "settings.txt")
	commit := exec.Command("git", "-C", repo, "commit", "-m", "settings")
	commit.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_DATE=2031-01-02T03:00:30Z", "GIT_COMMITTER_DATE=2031-01-02T03:00:30Z")
	if out, err := commit.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(repo, ".cxtsecrets"), []byte(listed+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := strings.Join([]string{
		"export SERVICE_" + "TOKEN=" + env,
		"db:\n  pass" + "word: " + setting,
		"blob " + run + " end",
		"mount " + pathRun + " here",
		"export API_" + "TOKEN=" + stand,
		"export AUTH_" + "TOKEN=" + tracked,
		"export PRIVATE_" + "TOKEN=" + listed,
		"token " + known,
		// A token the standard scrub masks, after a secret name: its mark
		// is no value.
		"export GH_" + "TOKEN=" + known,
	}, "\n")
	line := func(kind, uuid, at string, content any) string {
		raw, err := json.Marshal(map[string]any{"type": kind, "uuid": uuid, "sessionId": "secrets", "promptId": "s1", "timestamp": "2031-01-02T03:00:" + at + "Z", "cwd": repo, "gitBranch": "main", "message": map[string]any{"content": content}})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw) + "\n"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	session := line("user", "s1", "20.000", text) + line("assistant", "s2", "21.000", []any{map[string]any{"type": "text", "text": "noted " + env}})
	if err := os.WriteFile(filepath.Join(home, ".claude", "projects", "-synthetic", "secrets.jsonl"), []byte(session), 0o600); err != nil {
		t.Fatal(err)
	}

	before := segmentsTestTree(t, base)
	asJSON := segmentsTestRun(t, "secrets", "suspected", "--count", "--json")
	table := segmentsTestRun(t, "secrets", "suspected", "--count")
	// --timings writes to standard error only.
	if timed := segmentsTestRun(t, "secrets", "suspected", "--count", "--timings"); timed != table {
		t.Fatalf("--timings changed the output:\n%s", timed)
	}
	if diff := segmentsTestTreeDiff(before, segmentsTestTree(t, base)); diff != "" {
		t.Fatalf("the count changed a file in the repository or the home directory:\n%s", diff)
	}

	for _, out := range []string{asJSON, table} {
		for _, value := range secrets {
			if strings.Contains(out, value) {
				t.Fatalf("the output holds a test value:\n%s", out)
			}
			// Nor any part of one: no six characters of a value in a row.
			for i := 0; value != stand && i+6 <= len(value); i++ {
				if strings.Contains(out, value[i:i+6]) {
					t.Fatalf("the output holds part of a test value:\n%s", out)
				}
			}
		}
	}

	var count domain.SuspectedCount
	if err := json.Unmarshal([]byte(asJSON), &count); err != nil {
		t.Fatalf("output is not a count: %v\n%s", err, asJSON)
	}
	if count.Version != domain.SuspectedCountVersion || count.Tier != "standard" || count.Sessions < 1 {
		t.Fatalf("count = %+v", count)
	}
	kinds := map[string]domain.SuspectedKindCount{}
	for _, kind := range count.Kinds {
		kinds[kind.Kind] = kind
	}
	// The listed value is masked before the count reads, and the standard
	// token is masked by the standard scrub, so neither is found.
	want := map[string]domain.SuspectedKindCount{
		"env_assignment":    {Kind: "env_assignment", Found: 3, Sessions: 1, AfterPathLike: 3, AfterPlaceholder: 2, AfterWords: 2, AfterTracked: 1, AfterRegistered: 1, RemainingSessions: 1},
		"config_assignment": {Kind: "config_assignment", Found: 1, Sessions: 1, AfterPathLike: 1, AfterPlaceholder: 1, AfterWords: 1, AfterTracked: 1, AfterRegistered: 1, RemainingSessions: 1},
		"entropy_run":       {Kind: "entropy_run", Found: 2, Sessions: 1, AfterPathLike: 1, AfterPlaceholder: 1, AfterWords: 1, AfterTracked: 1, AfterRegistered: 1, RemainingSessions: 1},
	}
	for name, w := range want {
		if kinds[name] != w {
			t.Fatalf("%s = %+v, want %+v\n%s", name, kinds[name], w, asJSON)
		}
	}
	if count.Total.Found != 6 || count.Total.AfterRegistered != 3 || count.Total.RemainingSessions != 1 {
		t.Fatalf("total = %+v", count.Total)
	}
	// What is left of the random-looking strings: the run, from a
	// person's message, of no separator.
	for _, left := range count.Left {
		if left.Kind != "entropy_run" {
			continue
		}
		if len(left.ByShape) != 1 || left.ByShape[0] != (domain.SuspectedBucket{Name: "unbroken", Count: 1, Sessions: 1}) ||
			len(left.BySource) != 1 || left.BySource[0] != (domain.SuspectedBucket{Name: "user_prompt", Count: 1, Sessions: 1}) {
			t.Fatalf("left = %+v", left)
		}
	}
	for _, want := range []string{"random-looking string", "total", "left in", "What is left of random-looking string", "a person's message"} {
		if !strings.Contains(table, want) {
			t.Fatalf("table has no %q:\n%s", want, table)
		}
	}
}

// A passphrase "suspected" does not turn a push or a pull into the count: the
// command goes on to the repository's server, which this one has not set.
func TestSecretsPushAndPullTakeThePassphraseSuspected(t *testing.T) {
	segmentsTestFixture(t)
	for _, args := range [][]string{
		{"secrets", "push", "-p", "suspected"},
		{"secrets", "-p", "suspected", "push"},
		{"secrets", "pull", "-p", "suspected"},
		{"secrets", "-p", "suspected", "pull", "--force"},
	} {
		// What the command says with any other passphrase.
		other := slices.Clone(args)
		other[slices.Index(other, "suspected")] = "another"
		_, want := segmentsTestRunErr(t, other...)
		out, err := segmentsTestRunErr(t, args...)
		if want == nil || err == nil || err.Error() != want.Error() || out != "" {
			t.Errorf("cxt %v: error %v, want %v; printed %q", args, err, want, out)
		}
	}
}
