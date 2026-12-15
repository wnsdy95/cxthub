package capture

import (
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
