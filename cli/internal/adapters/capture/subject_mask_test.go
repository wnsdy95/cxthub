package capture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A subject is masked by the rules of the conversation: listed values
// always, the known formats unless secrets.scrub is off, and paths never.
func TestSubjectMaskFollowsThePolicyOfTheConversation(t *testing.T) {
	root, before := t.TempDir(), LoadScrubOptions
	defer func() { LoadScrubOptions = before }()
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte("listed-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	token := "ghp_" + strings.Repeat("a1", 18)
	subject := "use listed-value and " + token + " in " + filepath.Join(root, "main.go")
	for tier, want := range map[ScrubTier]string{
		"":            "use *** and «redacted:github-token» in " + filepath.Join(root, "main.go"),
		ScrubStandard: "use *** and «redacted:github-token» in " + filepath.Join(root, "main.go"),
		ScrubOff:      "use *** and " + token + " in " + filepath.Join(root, "main.go"),
	} {
		LoadScrubOptions = func(string) ScrubOptions { return ScrubOptions{Redact: "***", Tier: tier} }
		mask, err := SubjectMask(root)
		if err != nil {
			t.Fatal(err)
		}
		if got := mask(subject); got != want {
			t.Errorf("tier %q: %q, want %q", tier, got, want)
		}
	}
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte{0xff, 0xfe, 0x00}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SubjectMask(root); err == nil {
		t.Error("a list that cannot be read masks nothing, and says nothing")
	}
}
