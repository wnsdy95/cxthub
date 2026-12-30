package capture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A title is masked by the rules of the conversation. One that holds a value
// named as a secret or a suspected string is left out as a whole, as nobody is
// asked about it.
func TestTitleMaskLeavesOutWhatItWouldHaveToAskAbout(t *testing.T) {
	root, before := t.TempDir(), LoadScrubOptions
	defer func() { LoadScrubOptions = before }()
	LoadScrubOptions = func(string) ScrubOptions { return ScrubOptions{Redact: "***", Tier: ScrubStandard} }
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte("listed-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mask, err := TitleMask(root)
	if err != nil {
		t.Fatal(err)
	}
	for title, want := range map[string]string{
		"Main work session":                                   "Main work session",
		"Try listed-value":                                    "Try ***",
		"Use ghp_" + strings.Repeat("a1", 18):                 "Use «redacted:github-token»",
		"Set DB_PASSWORD=" + suspectedTestValue("env", 20):    "",
		"Why does " + suspectedTestValue("run", 44) + " fail": "",
		"Set the password of the account on the login page":   "Set the password of the account on the login page",
	} {
		if got := mask(title); got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
	if err := os.WriteFile(filepath.Join(root, SecretsFile), []byte{0xff, 0xfe, 0x00}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := TitleMask(root); err == nil {
		t.Error("a list that cannot be read masks nothing, and says nothing")
	}
}
