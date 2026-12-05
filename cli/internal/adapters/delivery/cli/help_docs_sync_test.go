package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/testutil"
)

// globalSection is the section of docs/CLI.md that shows version and help.
const globalSection = "Global information"

// referenceUsageKeys returns the commands the usage blocks of the command
// sections of docs/CLI.md show, as usageKeys names them.
func referenceUsageKeys(t *testing.T) map[string]bool {
	t.Helper()
	keys := map[string]bool{}
	for _, h := range cliReference(t) {
		if (h.level != 3 || !strings.HasPrefix(h.text, "`cxt ")) && h.text != globalSection {
			continue
		}
		block := regexp.MustCompile("(?s)```text\n(.*?)```").FindStringSubmatch(h.body)
		if block == nil {
			continue
		}
		for _, line := range strings.Split(block[1], "\n") {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "cxt "); ok {
				for _, k := range usageKeys(rest) {
					keys[k] = true
				}
			}
		}
	}
	return keys
}

// `cxt help` and docs/CLI.md show the same commands and subcommands: a
// command or subcommand in one of them and not in the other fails here, in
// either direction. (The flags are compared by TestCatalogShowsEveryFlag and
// TestCLIReferenceFlagsMatchArgumentSpecs, and the lines docs/CLI.md shows
// are run through the parser by TestCLIReferenceShowsOnlyCommandsCxtAccepts.)
func TestHelpAndCLIReferenceShowTheSameCommands(t *testing.T) {
	help := map[string]bool{}
	for _, g := range commandCatalog {
		for _, e := range g.entries {
			for _, k := range usageKeys(e.usage) {
				help[k] = true
			}
		}
	}
	reference := referenceUsageKeys(t)
	for _, k := range sortedKeys(help) {
		if !reference[k] {
			t.Errorf("cxt help shows cxt %s, which no usage block of docs/CLI.md shows", k)
		}
	}
	for _, k := range sortedKeys(reference) {
		if !help[k] {
			t.Errorf("docs/CLI.md shows cxt %s, which cxt help does not show", k)
		}
	}
	// Every command the parser takes is in both.
	for _, name := range publicCommandNames {
		found := false
		for k := range reference {
			if k == name || strings.HasPrefix(k, name+" ") || k == "segments "+name {
				found = true
			}
		}
		if !found {
			t.Errorf("cxt %s is a command, and no usage block of docs/CLI.md shows it", name)
		}
	}
}

// readmes are the READMEs whose text names cxt commands: the monorepo's and
// the CLI repository's, or, in the exported CLI repository, its own.
func readmes(t *testing.T) []string {
	t.Helper()
	root := testutil.RepositoryPath(t)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
		return []string{filepath.Join(root, "README.md")}
	}
	return []string{filepath.Join(root, "README.md"), filepath.Join(root, "distrib", "repository-templates", "cli", "README.md")}
}

// readmeCommand finds a command line in a README: inline code or a line of a
// code block that starts with cxt, without a trailing # comment.
var readmeCommand = regexp.MustCompile("^cxt( [^#]*)?")

// readmeOutputs are texts the READMEs quote as what cxt prints, not as
// commands.
var readmeOutputs = map[string]bool{"cxt dev": true}

// Every cxt command the READMEs show, in a code block or in a sentence, is
// one cxt accepts, with flags its command takes: a README that still shows a
// removed or renamed command or flag fails here.
func TestReadmesShowOnlyCommandsCxtAccepts(t *testing.T) {
	for _, path := range readmes(t) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		doc := strings.ReplaceAll(string(raw), "\r\n", "\n")
		// The generated Commands section is the catalog of cxt help, which
		// the tests above check against the parser.
		if begin, end := strings.Index(doc, ReadmeBegin), strings.Index(doc, ReadmeEnd); begin >= 0 && end > begin {
			doc = doc[:begin] + doc[end:]
		}
		var commands []string
		prose := doc
		for _, block := range fencedCode.FindAllStringSubmatch(doc, -1) {
			prose = strings.Replace(prose, block[0], "", 1)
			for _, line := range strings.Split(block[1], "\n") {
				if m := readmeCommand.FindString(strings.TrimSpace(line)); m != "" {
					commands = append(commands, strings.TrimSpace(m))
				}
			}
		}
		for _, code := range inlineCode.FindAllStringSubmatch(prose, -1) {
			if m := readmeCommand.FindString(code[1]); m != "" && m == code[1] {
				commands = append(commands, strings.TrimSpace(m))
			}
		}
		if len(commands) < 5 {
			t.Fatalf("found %d cxt commands in %s; the reader of the README is broken", len(commands), path)
		}
		for _, text := range commands {
			if readmeOutputs[text] {
				continue
			}
			args := CanonicalArgs(usageArgs(t, text))
			if len(args) == 2 || len(args) == 3 && args[1] == "segments" && segmentVerbs[args[2]] {
				// A command named alone, such as `cxt push`, runs as it is
				// when it needs nothing more; otherwise it names a command.
				if _, ok := commandArgSpecs[args[1]]; !ok && refusal(t, args) != nil {
					t.Errorf("%s names %q, which is not a command", filepath.Base(filepath.Dir(path))+"/"+filepath.Base(path), text)
				}
				continue
			}
			if err := refusal(t, args); err != nil {
				t.Errorf("%s shows %q, which cxt refuses: %v", filepath.Base(filepath.Dir(path))+"/"+filepath.Base(path), text, err)
			}
		}
	}
}
