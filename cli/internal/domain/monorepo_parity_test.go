//go:build monorepo

package domain

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestConversationManifestWireAndFixtureParity(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// Go tests run in the package directory, including builds using -trimpath.
	root := filepath.Clean(filepath.Join(dir, "..", "..", ".."))
	// Verification caches are module-local. Keep the wire format, builder and
	// identical semantic fixture suite aligned while allowing different readers.
	for _, name := range []string{"conversation_manifest.go", "conversation_manifest_build.go", "conversation_manifest_test.go"} {
		backend, err := os.ReadFile(filepath.Join(root, "backend", "internal", "domain", name))
		if err != nil {
			t.Fatal(err)
		}
		cli, err := os.ReadFile(filepath.Join(root, "cli", "internal", "domain", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(backend, cli) {
			t.Fatalf("independent wire/fixture drift: %s", name)
		}
	}
}

// releaseKeys returns the public keys of a key list, sorted: the field after
// the key type on each line that is not a comment. It reads a .pub list and
// an allowed_signers file alike.
func releaseKeys(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		i := slices.IndexFunc(fields, func(f string) bool { return f == "ssh-ed25519" || f == "sk-ssh-ed25519@openssh.com" })
		if i < 0 || i+1 >= len(fields) {
			t.Fatalf("%s: %q holds no ssh-ed25519 or sk-ssh-ed25519@openssh.com key", path, line)
		}
		keys = append(keys, fields[i]+" "+fields[i+1])
	}
	slices.Sort(keys)
	return keys
}

// The keys the cxt program trusts for a release statement are the keys
// distrib/allowed_signers lists for checking one by hand.
func TestReleaseSignersMatchAllowedSigners(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(dir, "..", "..", ".."))
	program := releaseKeys(t, filepath.Join(root, "cli", "internal", "adapters", "selfupdate", "release_signers.pub"))
	allowed := releaseKeys(t, filepath.Join(root, "distrib", "allowed_signers"))
	if !slices.Equal(program, allowed) {
		t.Fatalf("release_signers.pub trusts %v, distrib/allowed_signers %v", program, allowed)
	}
}
