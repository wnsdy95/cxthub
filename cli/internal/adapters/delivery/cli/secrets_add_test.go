package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/capture"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// racingRemote has a teammate push just before each of the first pushes.
type racingRemote struct {
	*secretsTestRemote
	race func(try int) bool
	try  int
}

func (r *racingRemote) PushSecrets(ctx context.Context, repo string, raw []byte, rotate bool, expect, revision string) (string, error) {
	r.try++
	if r.race != nil && r.race(r.try) {
		var env map[string]any
		_ = json.Unmarshal(r.raw, &env)
		r.revision += "x"
		env["revision"] = r.revision
		r.raw, _ = json.Marshal(env)
	}
	return r.secretsTestRemote.PushSecrets(ctx, repo, raw, rotate, expect, revision)
}

const secretsAddPass, secretsAddRepo = "amber orbit violet meadow", "test-repository"

func secretsAddFolder(t *testing.T) (cwd string, remote *racingRemote, list func() string) {
	t.Helper()
	cwd, remote = t.TempDir(), &racingRemote{secretsTestRemote: &secretsTestRemote{}}
	return cwd, remote, func() string {
		t.Helper()
		if remote.raw == nil {
			return "none"
		}
		plain, _, _, err := fetchSecrets(context.Background(), remote, secretsAddRepo, secretsAddPass)
		if err != nil {
			t.Fatal(err)
		}
		return plain
	}
}

func readSecretsFile(t *testing.T, cwd string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(cwd, ".cxtsecrets"))
	if errors.Is(err, os.ErrNotExist) {
		return "none"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func teammatePushes(t *testing.T, remote *racingRemote, plain string) {
	t.Helper()
	revision := remote.revision
	if revision == "" {
		revision = "absent"
	}
	if _, _, err := sendSecrets(context.Background(), remote.secretsTestRemote, secretsAddRepo, secretsAddPass, []byte(plain), false, "", revision); err != nil {
		t.Fatal(err)
	}
}

func TestSecretsAddFollowsTheEditingRevision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	add := func(cwd string, remote secretsRemote, values ...string) error {
		return addSecrets(ctx, secretsLockForTest, remote, cwd, secretsAddRepo, secretsAddPass, values)
	}
	// No list anywhere: it is created. Then a teammate adds to it.
	cwd, remote, list := secretsAddFolder(t)
	if err := add(cwd, remote, "synthetic-one", "synthetic-two"); err != nil || readSecretsFile(t, cwd) != "synthetic-one\nsynthetic-two\n" {
		t.Fatalf("%v: %q", err, readSecretsFile(t, cwd))
	}
	teammatePushes(t, remote, "synthetic-one\nsynthetic-two\nof a teammate")
	if err := add(cwd, remote, "synthetic-three", "synthetic-one"); err != nil || readSecretsFile(t, cwd) != "synthetic-one\nsynthetic-two\nof a teammate\nsynthetic-three\n" {
		t.Fatalf("%v: %q", err, readSecretsFile(t, cwd))
	}
	// What was recorded is what push and pull go on from.
	if err := syncSecrets(ctx, secretsLockForTest, remote, cwd, secretsAddRepo, "push", secretsAddPass, false, false); err != nil {
		t.Fatal(err)
	}
	// Listed already: nothing is sent, and the newest list is taken.
	writes := remote.writes
	teammatePushes(t, remote, "synthetic-one\nmore")
	if err := add(cwd, remote, "synthetic-one"); err != nil || remote.writes != writes+1 || readSecretsFile(t, cwd) != "synthetic-one\nmore" {
		t.Fatalf("%v: %d writes", err, remote.writes-writes)
	}
	// Others push at the same moment: tried again twice, then given up.
	remote.try, remote.race = 0, func(try int) bool { return try <= 2 }
	if err := add(cwd, remote, "synthetic-four"); err != nil || remote.try != 3 || !strings.HasSuffix(list(), "synthetic-four\n") {
		t.Fatalf("%v after %d tries", err, remote.try)
	}
	before := readSecretsFile(t, cwd)
	remote.try, remote.race = 0, func(int) bool { return true }
	if err := add(cwd, remote, "synthetic-five"); !secretsConflict(err) || remote.try != 3 || readSecretsFile(t, cwd) != before {
		t.Fatalf("%v after %d tries", err, remote.try)
	}
}

func TestSecretsAddSendsNoDraft(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	refuse := func(name, cwd string, remote *racingRemote, pass, want string) {
		t.Helper()
		file, writes := readSecretsFile(t, cwd), remote.writes
		err := addSecrets(ctx, secretsLockForTest, remote, cwd, secretsAddRepo, pass, []string{"synthetic-new"})
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "synthetic-new") || strings.Contains(err.Error(), "baseline") {
			t.Errorf("%s: %v", name, err)
		}
		if remote.writes != writes || readSecretsFile(t, cwd) != file {
			t.Errorf("%s: something was sent or written", name)
		}
	}
	write := func(cwd, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cwd, ".cxtsecrets"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cwd, remote, _ := secretsAddFolder(t)
	write(cwd, "my own")
	refuse("never shared, no list on the server", cwd, remote, secretsAddPass, "never pushed or pulled")
	teammatePushes(t, remote, "of the team\n")
	refuse("never shared, a list on the server", cwd, remote, secretsAddPass, "never pushed or pulled")
	if err := os.Remove(filepath.Join(cwd, ".cxtsecrets")); err != nil {
		t.Fatal(err)
	}
	refuse("another passphrase", cwd, remote, "other words than these", "")
	if err := addSecrets(ctx, secretsLockForTest, remote, cwd, secretsAddRepo, secretsAddPass, []string{"synthetic-new"}); err != nil || readSecretsFile(t, cwd) != "of the team\nsynthetic-new\n" {
		t.Fatalf("a list on the server and no file here: %v", err)
	}
	write(cwd, "of the team\nsynthetic-new\nmy draft\n")
	refuse("edits not pushed", cwd, remote, secretsAddPass, "edits you have not pushed")
	write(cwd, "of the team\nsynthetic-new\n")
	remote.fail = errors.New("server unavailable")
	refuse("offline", cwd, remote, secretsAddPass, "server unavailable")
	remote.fail = nil
	// The file is edited while the list is sent: the edit stays.
	remote.race = func(int) bool { write(cwd, "typed meanwhile"); return false }
	if err := addSecrets(ctx, secretsLockForTest, remote, cwd, secretsAddRepo, secretsAddPass, []string{"synthetic-late"}); err == nil || readSecretsFile(t, cwd) != "typed meanwhile" {
		t.Errorf("an edit made meanwhile is lost: %v", err)
	}
}

func TestSecretsAddKeepsTheEncodingOfTheList(t *testing.T) {
	for name, c := range map[string]struct{ content, want string }{
		"empty":                     {"", "new\n"},
		"no line end":               {"# keys\nold", "# keys\nold\nnew\n"},
		"Windows line ends":         {"old\r\n", "old\r\nnew\r\n"},
		"UTF-16, as PowerShell has": {"\xff\xfeo\x00\r\x00\n\x00", "\xff\xfeo\x00\r\x00\n\x00n\x00e\x00w\x00\r\x00\n\x00"},
		"UTF-16, big end first":     {"\xfe\xff\x00o\x00\n", "\xfe\xff\x00o\x00\n\x00n\x00e\x00w\x00\n"},
		"a byte order mark":         {"\xef\xbb\xbfold\n", "\xef\xbb\xbfold\nnew\n"},
	} {
		got, changed, err := capture.AddSecretLines([]byte(c.content), []string{"new", "new"})
		if err != nil || !changed || string(got) != c.want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
		if again, changed, err := capture.AddSecretLines(got, []string{"new"}); err != nil || changed || !bytes.Equal(again, got) {
			t.Errorf("%s: added twice", name)
		}
	}
	for _, value := range []string{"", " led", "a\nb", "#comment"} {
		if _, _, err := capture.AddSecretLines(nil, []string{value}); err == nil || value != "" && strings.Contains(err.Error(), value) {
			t.Errorf("%q: %v", value, err)
		}
	}
	if _, _, err := capture.AddSecretLines([]byte("\xb0\xa1\xb3\xaa"), []string{"new"}); err == nil {
		t.Error("a list in another encoding is changed")
	}
}

// Nobody said so: the string stays masked with its question open, the words
// say that it was not added, and nothing is sent. An answer about another string is none about this one.
func TestSecretsAddNeedsThePersonsAnswer(t *testing.T) {
	asked := suspectedAskedForTest()[:1]
	asked[0].Strings[1].Answer = domain.SuspectedTeamKey
	fake, out := &suspectedQuestionsFake{asked: asked, refused: []domain.SuspectedRefusal{{Session: "claude/s", Ref: "S-AAAA.1", Answer: domain.SuspectedTeamKey, Why: domain.SuspectedAutomatic}}}, &bytes.Buffer{}
	c := &Container{Suspected: fake}
	terminal := suspectedTerminal{in: strings.NewReader(""), out: out, session: "claude/s"}
	err := runSecretsAdd(context.Background(), c, "/work", "s-aaaa.1", terminal)
	if err == nil || !strings.Contains(err.Error(), "was not added to the team keys: "+suspectedDoubts[domain.SuspectedAutomatic]) || !strings.Contains(err.Error(), "cxt secrets add --suspected S-AAAA.1") {
		t.Errorf("%v", err)
	}
	if fake.answers != nil {
		t.Errorf("answers %v", fake.answers)
	}
	// What was answered in another way is not changed.
	fake.refused, asked[0].Strings[0].Answer = nil, domain.SuspectedNotSecret
	if err := runSecretsAdd(context.Background(), c, "/work", "S-AAAA.1", terminal); err == nil || fake.answers != nil {
		t.Errorf("%v, answers %v", err, fake.answers)
	}
	for _, goos := range []string{"linux", "windows"} {
		if text := noSecretsPassphrase(goos).Error(); !strings.Contains(text, "Never type or ask for it in a conversation") {
			t.Error(text)
		}
	}
}

func TestSecretsAddTakesACodeAndNoPassphrase(t *testing.T) {
	for _, args := range [][]string{{"add"}, {"add", "S-AAAA"}, {"add", "--suspected"}, {"add", "--suspected="}, {"add", "--suspected", "S-AAAA", "--force"}, {"push", "--suspected", "S-AAAA"}} {
		if _, _, err := parseCommand("secrets", args); err == nil {
			t.Errorf("%v is taken", args)
		}
	}
	if _, _, err := parseCommand("secrets", []string{"add", "--suspected", "S-AAAA"}); err != nil {
		t.Error(err)
	}
	_, _, err := parseCommand("secrets", []string{"add", "--suspected", "S-AAAA", "-p", "synthetic words here"})
	if err == nil || !strings.Contains(err.Error(), "command line is recorded") || strings.Contains(err.Error(), "synthetic") {
		t.Error(err)
	}
}

// Every command that writes the list first sees to it that Git ignores it.
func TestSecretsAreWrittenOnlyWhereGitIgnoresThem(t *testing.T) {
	ctx := context.Background()
	git := func(cwd string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	cwd, remote, _ := secretsAddFolder(t)
	teammatePushes(t, remote, "synthetic-team\n")
	git(cwd, "init", "-q")
	pull := func() error {
		return syncSecrets(ctx, secretsLockForTest, remote, cwd, secretsAddRepo, "pull", secretsAddPass, false, false)
	}
	ignore := filepath.Join(cwd, ".gitignore")
	if err := os.WriteFile(ignore, []byte("!.cxtsecrets\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := pull(); err == nil || !strings.Contains(err.Error(), "Git does not ignore .cxtsecrets") || readSecretsFile(t, cwd) != "none" {
		t.Fatalf("written where a .gitignore takes it back in: %v", err)
	}
	if err := os.Remove(ignore); err != nil {
		t.Fatal(err)
	}
	if err := pull(); err != nil || readSecretsFile(t, cwd) != "synthetic-team\n" {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", cwd, "status", "--porcelain", "--", ".cxtsecrets").Output(); err != nil || len(out) != 0 {
		t.Errorf("Git sees the list: %s %v", out, err)
	}
	git(cwd, "add", "-f", ".cxtsecrets")
	teammatePushes(t, remote, "synthetic-later\n")
	if err := pull(); err == nil || !strings.Contains(err.Error(), "git rm --cached") || readSecretsFile(t, cwd) != "synthetic-team\n" {
		t.Errorf("written while tracked: %v", err)
	}
}
