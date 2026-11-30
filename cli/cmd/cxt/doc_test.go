package main

import (
	"flag"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	delivcli "github.com/wnsdy95/cxthub-cli/internal/adapters/delivery/cli"
	"github.com/wnsdy95/cxthub-cli/internal/testutil"
)

var fixDocs = flag.Bool("fixdocs", false, "rewrite doc.go and the Commands section of the CLI repository's README")

// The package comment of cxt (doc.go, which pkg.go.dev shows) and the command
// list of the CLI repository's README are rendered from the same catalog as
// `cxt help`. This test fails when either file is stale; with -fixdocs it
// rewrites them (`go generate ./cmd/cxt`).
func TestDocsUpToDate(t *testing.T) {
	want := delivcli.DocGo()
	formatted, err := format.Source([]byte(want))
	if err != nil || string(formatted) != want {
		t.Fatalf("the generated doc.go is not what gofmt makes of it (err=%v):\n%s", err, formatted)
	}
	checkGenerated(t, "doc.go", want)

	readme := readmePath(t)
	raw, err := os.ReadFile(readme)
	if err != nil {
		t.Fatal(err)
	}
	text := normalizeNewlines(string(raw))
	begin := strings.Index(text, delivcli.ReadmeBegin)
	end := strings.Index(text, delivcli.ReadmeEnd)
	if begin < 0 || end < begin {
		t.Fatalf("%s has no generated Commands section (%q ... %q)", readme, delivcli.ReadmeBegin, delivcli.ReadmeEnd)
	}
	updated := text[:begin] + delivcli.ReadmeBegin + "\n\n" + delivcli.MarkdownCommands() + "\n" + text[end:]
	checkGenerated(t, readme, updated)
}

// normalizeNewlines lets a checkout that turned line ends into CRLF compare
// equal; a rewrite writes LF.
func normalizeNewlines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

func checkGenerated(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err == nil && normalizeNewlines(string(got)) == want {
		return
	}
	if *fixDocs {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("rewrote %s", path)
		return
	}
	t.Errorf("%s is stale; run: go generate ./cmd/cxt (that is, %s) from the module root", path, delivcli.GeneratedBy)
}

// readmePath is the README the CLI repository publishes: the template in the
// monorepo, the root README in the exported repository.
func readmePath(t *testing.T) string {
	t.Helper()
	root := testutil.RepositoryPath(t)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
		return filepath.Join(root, "README.md") // exported: the module is the repository
	}
	return filepath.Join(root, "distrib", "repository-templates", "cli", "README.md")
}

// The README names the Go version that go.mod requires, which go install needs.
func TestReadmeStatesModuleGoVersion(t *testing.T) {
	mod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^go ([0-9][0-9.]*)$`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("go.mod has no go directive")
	}
	readme, err := os.ReadFile(readmePath(t))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Go " + string(m[1]) + " or later"; !strings.Contains(string(readme), want) {
		t.Errorf("the CLI repository's README does not say %q, which go.mod requires", want)
	}
}

// versionOf came after v0.3.0, whose go install build prints `cxt dev`. The
// README's `@latest` can be that tag (a back-filled v0.3.0), so it says so
// next to what `cxt version` prints.
func TestReadmeSaysWhichVersionsPrintDev(t *testing.T) {
	readme, err := os.ReadFile(readmePath(t))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(readme)), " ")
	for _, want := range []string{
		"`cxt version` prints the module version that `go install` recorded",
		"v0.3.0 and earlier print `cxt dev`",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the CLI repository's README does not say %q", want)
		}
	}
}

// The install line of the package comment is the module of this repository.
func TestDocInstallsThisModule(t *testing.T) {
	mod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mod), "\nmodule "+delivcli.ModulePath+"\n") {
		t.Fatalf("go.mod does not declare module %s", delivcli.ModulePath)
	}
	if !strings.Contains(delivcli.DocGo(), "go install "+delivcli.ModulePath+"/cmd/cxt@latest") {
		t.Error("doc.go does not show go install of this command")
	}
}
