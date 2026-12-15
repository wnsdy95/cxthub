package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSecretsRejectsSymlink(t *testing.T) {
	repo := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secrets")
	if err := os.WriteFile(outside, []byte("should-not-load\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, SecretsFile)); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	// The file is not followed, and a list that cannot be read is an error:
	// masking with no values would upload the conversation in the clear.
	if got, err := LoadSecrets(repo); len(got) != 0 || err == nil {
		t.Fatalf("symlinked secrets: %q %v", got, err)
	}
}

func TestGenerateFromEnvRejectsSymlink(t *testing.T) {
	repo := t.TempDir()
	outside := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(outside, []byte("TOKEN=should-not-copy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, ".env")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if n, created, err := GenerateFromEnv(repo); created || n != 0 || err == nil {
		t.Fatalf("symlinked env generated secrets: n=%d created=%v err=%v", n, created, err)
	}
	if _, err := os.Lstat(filepath.Join(repo, SecretsFile)); !os.IsNotExist(err) {
		t.Fatalf("secrets file unexpectedly created: %v", err)
	}
}

// Asking for stubs in place of another Claude session's words is part of the
// masking policy, so turning it on or off builds the conversations again; the
// default leaves the fingerprint as it was before the setting existed.
func TestScrubPolicyFingerprintFollowsThePeerMessageSetting(t *testing.T) {
	root := t.TempDir()
	defer func(load func(string) ScrubOptions) { LoadScrubOptions = load }(LoadScrubOptions)
	LoadScrubOptions = func(string) ScrubOptions { return ScrubOptions{} }
	words, err := ScrubPolicyFingerprint(root)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	h.Write([]byte("capture-projection-v1\x00"))
	h.Write([]byte(`{"Redact":"","MinLen":0,"Tier":""}`))
	h.Write([]byte{0})
	if words != hex.EncodeToString(h.Sum(nil)) {
		t.Fatal("the default policy's fingerprint changed")
	}
	LoadScrubOptions = func(string) ScrubOptions { return ScrubOptions{PeerStubs: true} }
	stubs, err := ScrubPolicyFingerprint(root)
	if err != nil || stubs == words {
		t.Fatalf("stubs %q, words %q, %v", stubs, words, err)
	}
}
