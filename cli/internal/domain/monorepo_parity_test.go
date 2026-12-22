//go:build monorepo

package domain

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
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
	// Verification caches are module-local. Keep the wire formats, builder and
	// identical semantic fixture suites aligned while allowing different readers.
	for _, name := range []string{
		"conversation_manifest.go", "conversation_manifest_build.go", "conversation_manifest_test.go",
		"document_identity_json.go", "document_identity_json_test.go",
		// The code these check differs between the two sides; what it must do does not.
		"canonical_stream_test.go", "document_representation_publication_test.go",
		filepath.Join("testdata", "doc_finalization_vectors.json"),
		"shared_rule_vectors_test.go", filepath.Join("testdata", "shared_rule_vectors.json"),
	} {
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

// Every doctor finding about updating cxt is in the changelog's entry and in
// the doctor table of docs/CLI.md, so an administrator who reads either
// learns what doctor reports.
func TestUpdateDoctorCodesAreDocumented(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(dir, "..", "..", ".."))
	source, err := os.ReadFile(filepath.Join(root, "cli", "internal", "domain", "self_update.go"))
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	for _, match := range regexp.MustCompile(`Code: "(cxt-[a-z-]+)"`).FindAllStringSubmatch(string(source), -1) {
		codes[match[1]] = true
	}
	if len(codes) < 5 {
		t.Fatalf("found only %v in self_update.go", codes)
	}
	for _, doc := range []string{"CHANGELOG.md", filepath.Join("docs", "CLI.md")} {
		raw, err := os.ReadFile(filepath.Join(root, doc))
		if err != nil {
			t.Fatal(err)
		}
		for code := range codes {
			if !strings.Contains(string(raw), "`"+code+"`") {
				t.Errorf("%s does not name the doctor finding %s", doc, code)
			}
		}
	}
}

// The page that offers a downgrade with the installer says that automatic
// updates install the newer release again, and how to keep the downgrade.
func TestDowngradeSaysWhatAutomaticUpdatesDo(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "..", "..", "..", "docs", "INSTALLATION.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(raw), "## Update or downgrade")
	section, _, _ = strings.Cut(section, "\n## ")
	if !found || !strings.Contains(section, "downgrade") {
		t.Fatal("docs/INSTALLATION.md has no section on downgrading")
	}
	for _, want := range []string{"automatic updates", "cxt update auto off", "cxt update --undo"} {
		if !strings.Contains(section, want) {
			t.Errorf("the downgrade section does not say %q", want)
		}
	}
}
