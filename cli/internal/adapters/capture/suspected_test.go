package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// suspectedTestValue makes a synthetic value of n characters from seed, with
// upper case, lower case and digits, so that no source file holds a literal
// that looks like a secret.
func suspectedTestValue(seed string, n int) string {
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

func TestFindSuspectedFindsEachKindOnce(t *testing.T) {
	env, setting, run := suspectedTestValue("env", 24), suspectedTestValue("setting", 18), suspectedTestValue("run", 48)
	text := "export SERVICE_" + "TOKEN=" + env + "\n" +
		"db:\n  pass" + "word: " + setting + "\n" +
		"blob " + run + " end\n" +
		// A value found by two rules is counted under the first kind.
		"API_" + "KEY=" + run + "\n" +
		// Plain hexadecimal, a commit number, a UUID and short words are none.
		strings.Repeat("ab12", 16) + " 2f1c9a7e-5b3d-4e8f-9a01-23456789abcd tokens: many\n"
	found := map[string]SuspectedKind{}
	FindSuspected(text, found)
	want := map[string]SuspectedKind{env: SuspectedEnv, setting: SuspectedAssignment, run: SuspectedEnv}
	if !reflect.DeepEqual(found, want) {
		t.Fatalf("found %d strings, kinds %v; want %v", len(found), kindsOf(found), kindsOf(want))
	}
}

func kindsOf(found map[string]SuspectedKind) []SuspectedKind {
	var kinds []SuspectedKind
	for _, kind := range SuspectedKinds {
		for _, k := range found {
			if k == kind {
				kinds = append(kinds, k)
			}
		}
	}
	return kinds
}

// What the standard scrub masks is never suspected: it is masked already.
func TestSuspectedInDocLooksAfterTheStandardScrub(t *testing.T) {
	defer func(previous func(string) ScrubOptions) { LoadScrubOptions = previous }(LoadScrubOptions)
	LoadScrubOptions = func(string) ScrubOptions { return ScrubOptions{Tier: ScrubOff} }
	known := "gh" + "p_" + suspectedTestValue("github", 36)
	run := suspectedTestValue("doc-run", 44)
	doc := domain.CIRDocument{Events: []domain.Event{
		{Kind: "message", Blocks: []domain.ContentBlock{{Type: "text", Text: "token " + known + " and " + run}}},
		{Kind: "tool_result", Output: map[string]interface{}{"text": "postgres://app:" + suspectedTestValue("url", 20) + "@db.invalid/x"}},
		// The bytes of an image are not text.
		{Kind: "message", Input: map[string]interface{}{"media_type": "image/png", "data": suspectedTestValue("image", 64)}},
	}}
	found := SuspectedInDoc(doc, t.TempDir())
	if len(found) != 1 || found[run] != SuspectedEntropy {
		t.Fatalf("found %d strings, kinds %v", len(found), kindsOf(found))
	}
}

func TestSuspectedFilters(t *testing.T) {
	if !SuspectedPathLike("src/"+suspectedTestValue("p", 40)+"/x") || SuspectedPathLike(suspectedTestValue("p", 40)) {
		t.Fatal("path-like")
	}
	for _, value := range []string{"<your-api-key-123>", "xxxxxxxx1234", "${SECRET_1}", "EXAMPLE_KEY_123", "getenv(KEY1)"} {
		if !SuspectedPlaceholder(value) {
			t.Fatalf("%q is a stand-in", value)
		}
	}
	if SuspectedPlaceholder(suspectedTestValue("real", 30)) {
		t.Fatal("a value is no stand-in")
	}
	root := t.TempDir()
	listed := suspectedTestValue("listed", 20)
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte(listed+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	registered, err := SuspectedRegistered(root, []string{listed, suspectedTestValue("other", 20)})
	if err != nil || len(registered) != 1 || !registered[listed] {
		t.Fatalf("registered %d, %v", len(registered), err)
	}
}

// The count changes nothing of what is uploaded: the scrub of each tier
// gives what it gave before the count existed, and so does the fingerprint
// of the masking policy. The expected digests were taken from the code before
// this change.
func TestScrubOutputIsUnchangedByTheCount(t *testing.T) {
	text := "export SERVICE_" + "TOKEN=" + suspectedTestValue("env", 24) + " pass" + "word: " + suspectedTestValue("setting", 18) +
		" blob " + suspectedTestValue("run", 48) + " Bear" + "er " + suspectedTestValue("bearer", 24) +
		" https://app:" + suspectedTestValue("url", 16) + "@db.invalid/x"
	doc := domain.CIRDocument{Events: []domain.Event{
		{Kind: "message", Blocks: []domain.ContentBlock{{Type: "text", Text: text}}},
		{Kind: "tool_call", Input: map[string]interface{}{"command": text}},
		{Kind: "tool_result", Output: []interface{}{text, map[string]interface{}{"media_type": "image/png", "data": text}}},
	}}
	want := map[ScrubTier]string{
		ScrubOff:      "50e39e7d410e337a1a8387301c4e3ccfda2b8badd291ab03dfc89e7bdf3fc407",
		ScrubStandard: "b4eee359ad666ac8ed8e2ab440471a1341d37fbad9a6fc4307d272037c836591",
		ScrubStrict:   "fca58eabed9fdd85e193fa696b005c13bf60d6efa952c30498fe47867b05349c",
	}
	for _, tier := range []ScrubTier{ScrubOff, ScrubStandard, ScrubStrict} {
		raw, err := json.Marshal(Scrub(doc, tier))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != want[tier] {
			t.Errorf("the %s scrub changed: %s", tier, got)
		}
	}
	defer func(previous func(string) ScrubOptions) { LoadScrubOptions = previous }(LoadScrubOptions)
	LoadScrubOptions = func(string) ScrubOptions { return ScrubOptions{Tier: ScrubStrict, MinLen: 6} }
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte("synthetic-listed-value-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ScrubPolicyFingerprint(root); err != nil || got != "8f7bdf3c86f32fb1545d60e2ad7329588908469504215112e7c2b87d92001bd1" {
		t.Errorf("the fingerprint of the masking policy changed: %s %v", got, err)
	}
}
