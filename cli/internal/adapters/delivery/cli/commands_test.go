package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/testutil"
)

// The catalog and the parser name the same commands.
func TestCatalogNamesEveryPublicCommand(t *testing.T) {
	documented := map[string]bool{}
	for _, g := range commandCatalog {
		for _, e := range g.entries {
			if e.usage == "" || e.summary == "" || e.reference == "" {
				t.Errorf("catalog line %+v lacks a usage, a summary or a reference", e)
			}
			for _, n := range e.names {
				documented[n] = true
				if _, spec := commandArgSpecs[n]; !spec && !segmentVerbs[n] && n != "help" {
					t.Errorf("catalog documents %q, which is not a command", n)
				}
			}
		}
	}
	for _, n := range publicCommandNames {
		if !documented[n] {
			t.Errorf("public command %q has no line in commandCatalog", n)
		}
	}
}

// flagPattern finds the flags in a usage or a note.
var flagPattern = regexp.MustCompile(`(?:^|[\s\[|(])(--?[a-z][a-z-]*)`)

func flagsIn(text string) map[string]bool {
	out := map[string]bool{}
	for _, m := range flagPattern.FindAllStringSubmatch(text, -1) {
		out[m[1]] = true
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// catalogFlags returns the flags the catalog shows for each command name.
func catalogFlags() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, g := range commandCatalog {
		for _, e := range g.entries {
			flags := flagsIn(e.usage + " " + plain(strings.Join(e.notes, " ")))
			for _, n := range e.names {
				if out[n] == nil {
					out[n] = map[string]bool{}
				}
				for f := range flags {
					out[n][f] = true
				}
			}
		}
	}
	return out
}

// Every flag the parser accepts is shown where the command is listed, and the
// list shows no flag the parser refuses.
func TestCatalogShowsEveryFlag(t *testing.T) {
	shown := catalogFlags()
	for name, spec := range commandArgSpecs {
		if name == "version" || name == "--version" {
			continue
		}
		got := map[string]bool{}
		for n, flags := range shown {
			if n == name || (name == "segments" && segmentVerbs[n]) {
				for f := range flags {
					got[f] = true
				}
			}
		}
		if want := sortedKeys(spec.flags); !reflect.DeepEqual(sortedKeys(got), want) {
			t.Errorf("cxt help shows the flags %v for cxt %s, which accepts %v", sortedKeys(got), name, want)
		}
	}
}

type markdownHeading struct {
	level int
	text  string
	body  string
}

// markdownHeadings returns the headings of a Markdown document with the text
// under each, up to the next heading. Lines in fenced code are not headings.
func markdownHeadings(doc string) []markdownHeading {
	var out []markdownHeading
	fenced := false
	heading := regexp.MustCompile(`^(#{1,6}) (.+)$`)
	for _, line := range strings.Split(strings.ReplaceAll(doc, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
		}
		if m := heading.FindStringSubmatch(line); m != nil && !fenced {
			out = append(out, markdownHeading{level: len(m[1]), text: strings.TrimSpace(m[2])})
			continue
		}
		if len(out) > 0 {
			out[len(out)-1].body += line + "\n"
		}
	}
	return out
}

func cliReference(t *testing.T) []markdownHeading {
	t.Helper()
	raw, err := os.ReadFile(testutil.RepositoryPath(t, "docs", "CLI.md"))
	if err != nil {
		t.Fatal(err)
	}
	return markdownHeadings(string(raw))
}

// Every line links to a heading of docs/CLI.md, and every command heading
// there is a command.
func TestCatalogReferencesExistInCLIReference(t *testing.T) {
	headings := cliReference(t)
	texts := make([]string, len(headings))
	for i, h := range headings {
		texts[i] = h.text
	}
	anchors := map[string]bool{}
	for _, a := range Anchors(texts) {
		anchors[a] = true
	}
	command := regexp.MustCompile("^`cxt (?:segments )?([a-z-]+)")
	for _, h := range headings {
		if c := command.FindStringSubmatch(h.text); c != nil {
			if _, spec := commandArgSpecs[c[1]]; !spec && !segmentVerbs[c[1]] {
				t.Errorf("docs/CLI.md has a heading for %q, which is not a command", c[1])
			}
		}
	}
	for _, g := range commandCatalog {
		for _, e := range g.entries {
			if !anchors[Slug(e.reference)] {
				t.Errorf("cxt %s refers to %q, which is not a heading of docs/CLI.md", e.usage, e.reference)
			}
		}
	}
}

// monorepoBlob is where docs/CLI.md links to the monorepo's other files.
const monorepoBlob = "https://github.com/wnsdy95/cxthub/blob/main/"

// headingAnchors are the anchors GitHub gives the headings of a Markdown file.
func headingAnchors(t *testing.T, path string) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, h := range markdownHeadings(string(raw)) {
		texts = append(texts, h.text)
	}
	anchors := map[string]bool{}
	for _, a := range Anchors(texts) {
		anchors[a] = true
	}
	return anchors
}

// docs/CLI.md is the only file of docs/ that the CLI repository carries, and
// pkg.go.dev, its README and `cxt help` send readers there. So a link to
// another file is an absolute URL into the monorepo, never a relative path,
// which would resolve only in one of the two repositories. In the monorepo
// each such file, and the heading a link names, exists.
func TestCLIReferenceLinksResolveInBothRepositories(t *testing.T) {
	reference := testutil.RepositoryPath(t, "docs", "CLI.md")
	raw, err := os.ReadFile(reference)
	if err != nil {
		t.Fatal(err)
	}
	// In the CLI repository the module is the repository root.
	_, statErr := os.Stat(testutil.RepositoryPath(t, "go.mod"))
	monorepo := os.IsNotExist(statErr)
	own := headingAnchors(t, reference)
	link := regexp.MustCompile(`(?m)\]\(([^()\s]+)\)|^\[[^\]]+\]:\s*(\S+)`)
	prose := fencedCode.ReplaceAllString(string(raw), "")
	checked := 0
	for _, m := range link.FindAllStringSubmatch(prose, -1) {
		target := m[1] + m[2]
		checked++
		file, anchor, _ := strings.Cut(target, "#")
		switch {
		case file == "":
			if !own[anchor] {
				t.Errorf("docs/CLI.md links to #%s, which is not one of its headings", anchor)
			}
		case strings.HasPrefix(file, monorepoBlob):
			if !monorepo {
				continue
			}
			path := filepath.FromSlash(strings.TrimPrefix(file, monorepoBlob))
			if _, err := os.Stat(testutil.RepositoryPath(t, path)); err != nil {
				t.Errorf("docs/CLI.md links to %s, which the monorepo does not have: %v", target, err)
				continue
			}
			if anchor != "" && strings.HasSuffix(path, ".md") && !headingAnchors(t, testutil.RepositoryPath(t, path))[anchor] {
				t.Errorf("docs/CLI.md links to %s, whose file has no such heading", target)
			}
		case strings.Contains(file, "://") || strings.HasPrefix(file, "mailto:"):
		default:
			t.Errorf("docs/CLI.md links to %q, a relative path that the CLI repository does not have; link to %s<path> instead", target, monorepoBlob)
		}
	}
	if checked < 5 {
		t.Fatalf("found %d links in docs/CLI.md; the reader of the links is broken", checked)
	}
}

// usageSamples are the values a usage line of docs/CLI.md is tried with, by
// the name of its placeholder.
var usageSamples = map[string]string{
	"session id": "session-1", "commit": "abc1234", "name": "topic", "event": "Stop",
	"repository-url": "https://example.test/acme/app", "remote-url": "https://example.test/acme/app",
	"https-api-endpoint": "https://api.example.test", "server-url": "https://example.test",
	"code": "S-7Q4K", "token": "token-value", "passphrase": "passphrase-value", "index": "0",
	"key": "segments.auto", "value": "true",
	"tool": "claude", "session": "session-1", "command": "push",
	"owner": "acme", "repository": "app", "url": "https://example.test/acme/app",
}

var (
	usagePlaceholder = regexp.MustCompile(`<([^<>]+)>`)
	bareOptional     = regexp.MustCompile(`\[([a-z][a-z-]*)\]`)
)

// usageArgs turns one usage line of docs/CLI.md into the arguments of its
// fullest form: every optional part given, the first of each choice taken and
// each placeholder replaced by a sample.
func usageArgs(t *testing.T, line string) []string {
	t.Helper()
	sample := func(name string) string {
		if strings.Contains(name, "|") {
			return strings.Split(name, "|")[0]
		}
		value, ok := usageSamples[name]
		if !ok {
			t.Fatalf("usage line %q has a placeholder %q with no sample; add one to usageSamples", line, name)
		}
		return value
	}
	line = usagePlaceholder.ReplaceAllStringFunc(line, func(m string) string { return sample(m[1 : len(m)-1]) })
	line = bareOptional.ReplaceAllStringFunc(line, func(m string) string { return sample(m[1 : len(m)-1]) })
	fields := strings.Fields(strings.NewReplacer("[", " ", "]", " ").Replace(line))
	for i, f := range fields {
		if strings.Contains(f, "|") && !strings.HasPrefix(f, "-") {
			fields[i] = strings.Split(f, "|")[0]
		}
	}
	return fields
}

func addFlags(m map[string]map[string]bool, key, line string) {
	if m[key] == nil {
		m[key] = map[string]bool{}
	}
	for f := range flagsIn(line) {
		m[key][f] = true
	}
}

// The usage at the top of each command section of docs/CLI.md is accepted by
// the parser, and its flags are the flags the command takes: none is missing
// and none is made up. The help shows the same flags for each command.
func TestCLIReferenceFlagsMatchArgumentSpecs(t *testing.T) {
	documented := map[string]map[string]bool{} // flags by spec command
	byName := map[string]map[string]bool{}     // flags by the name `cxt help` lists
	sections := 0
	for _, h := range cliReference(t) {
		if h.level != 3 || !strings.HasPrefix(h.text, "`cxt ") {
			continue
		}
		sections++
		block := regexp.MustCompile("(?s)```text\n(.*?)```").FindStringSubmatch(h.body)
		if block == nil {
			t.Errorf("section %s has no usage block", h.text)
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(block[1]), "\n") {
			if !strings.HasPrefix(line, "cxt ") {
				continue
			}
			args := usageArgs(t, line)
			command, rest := args[1], args[2:]
			name := command
			if command == "segments" && len(rest) > 0 && segmentVerbs[rest[0]] {
				name = rest[0]
			}
			if _, help, err := parseCommand(command, rest); err != nil || help {
				t.Errorf("docs/CLI.md shows %q, which the parser refuses as %q: %v", line, strings.Join(args, " "), err)
			}
			addFlags(documented, command, line)
			addFlags(byName, name, line)
		}
	}
	if sections < 15 {
		t.Fatalf("found %d command sections in docs/CLI.md; the reader of the reference is broken", sections)
	}
	for name, spec := range commandArgSpecs {
		if name == "version" || name == "--version" {
			continue
		}
		got, ok := documented[name]
		if !ok {
			t.Errorf("docs/CLI.md has no section with the usage of cxt %s", name)
			continue
		}
		if want := sortedKeys(spec.flags); !reflect.DeepEqual(sortedKeys(got), want) {
			t.Errorf("docs/CLI.md shows the flags %v for cxt %s, which accepts %v", sortedKeys(got), name, want)
		}
	}
	shown := catalogFlags()
	for name, flags := range byName {
		if got, want := sortedKeys(shown[name]), sortedKeys(flags); !reflect.DeepEqual(got, want) {
			t.Errorf("cxt help shows the flags %v for cxt %s, and docs/CLI.md shows %v", got, name, want)
		}
	}
}

// removedCommandsSection names the commands of earlier versions, which cxt
// no longer accepts.
const removedCommandsSection = "Coming from a version that captured"

var (
	fencedCode     = regexp.MustCompile("(?s)```[a-z]*\n(.*?)```")
	inlineCode     = regexp.MustCompile("`([^`\n]+)`")
	headingCommand = regexp.MustCompile("^`cxt ([a-z-]+)")
	plainWords     = regexp.MustCompile(`^[a-z][a-z-]*(\|[a-z][a-z-]*)*$`)
)

// refusal is the error cxt gives a command line before it runs anything, or
// nil when cxt would run it. Help it prints is discarded.
func refusal(t *testing.T, args []string) error {
	t.Helper()
	_, err := captureContractStdout(t, func() error {
		_, err := PreflightArgs(args)
		return err
	})
	return err
}

// Every command docs/CLI.md shows, in a code block or in a sentence, is one
// cxt accepts, and each flag a command's section names is one that command
// takes. A section that still names a removed or renamed command or flag
// fails here even when its usage block was updated.
func TestCLIReferenceShowsOnlyCommandsCxtAccepts(t *testing.T) {
	checked := 0
	for _, h := range cliReference(t) {
		if h.text == removedCommandsSection {
			continue
		}
		prose := h.body
		for _, block := range fencedCode.FindAllStringSubmatch(h.body, -1) {
			prose = strings.Replace(prose, block[0], "", 1)
			for _, line := range strings.Split(block[1], "\n") {
				line = strings.TrimSpace(line)
				if !strings.HasPrefix(line, "cxt ") {
					continue
				}
				checked++
				if err := refusal(t, usageArgs(t, line)); err != nil {
					t.Errorf("%s: docs/CLI.md shows %q, which cxt refuses: %v", h.text, line, err)
				}
			}
		}
		var flags map[string]commandFlagKind // the flags of the section's command
		if c := headingCommand.FindStringSubmatch(h.text); c != nil && h.level == 3 {
			flags = commandArgSpecs[c[1]].flags
		}
		for _, code := range inlineCode.FindAllStringSubmatch(prose, -1) {
			switch text := code[1]; {
			case strings.HasPrefix(text, "cxt "):
				checked++
				args := CanonicalArgs(usageArgs(t, text))
				if len(args) == 2 || len(args) == 3 && args[1] == "segments" && segmentVerbs[args[2]] {
					// A command named in a sentence, such as `cxt remove`.
					if _, ok := commandArgSpecs[args[1]]; !ok {
						t.Errorf("%s: docs/CLI.md names %q, which is not a command", h.text, text)
					}
					continue
				}
				if err := refusal(t, args); err != nil {
					t.Errorf("%s: docs/CLI.md says %q, which cxt refuses: %v", h.text, text, err)
				}
			case flags != nil && strings.HasPrefix(text, "-"):
				if _, ok := flags[strings.Fields(text)[0]]; !ok {
					t.Errorf("section %s names %q, which its command does not take", h.text, text)
				}
			}
		}
	}
	if checked < 60 {
		t.Fatalf("checked %d commands in docs/CLI.md; the reader of the reference is broken", checked)
	}
}

// usageKeys returns the commands a usage form shows, as "push" in `cxt help`
// and "segments push" in docs/CLI.md are both "segments push", with the
// subcommand when the form names one: "remote add", "settings pull".
func usageKeys(usage string) []string {
	var keys []string
	for _, alternative := range strings.Split(usage, " | ") {
		fields := strings.Fields(alternative)
		for _, command := range strings.Split(fields[0], "|") {
			switch {
			case segmentVerbs[command]:
				keys = append(keys, "segments "+command)
			case command == "segments" && len(fields) > 1 && segmentVerbs[fields[1]]:
				keys = append(keys, "segments "+fields[1])
			case len(fields) > 1 && plainWords.MatchString(fields[1]):
				for _, sub := range strings.Split(fields[1], "|") {
					keys = append(keys, command+" "+sub)
				}
			default:
				keys = append(keys, command)
			}
		}
	}
	return keys
}

// Each line of `cxt help` refers to a section of docs/CLI.md whose usage
// block shows that command.
func TestCatalogCommandsAreInTheUsageOfTheirSection(t *testing.T) {
	usage := map[string]map[string]bool{} // usage keys by heading
	for _, h := range cliReference(t) {
		block := regexp.MustCompile("(?s)```text\n(.*?)```").FindStringSubmatch(h.body)
		if block == nil {
			continue
		}
		usage[h.text] = map[string]bool{}
		for _, line := range strings.Split(block[1], "\n") {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "cxt "); ok {
				for _, k := range usageKeys(rest) {
					usage[h.text][k] = true
				}
			}
		}
	}
	for _, g := range commandCatalog {
		for _, e := range g.entries {
			for _, k := range usageKeys(e.usage) {
				if !usage[e.reference][k] {
					t.Errorf("cxt %s refers to %q, whose usage block does not show cxt %s", e.usage, e.reference, k)
				}
			}
		}
	}
	for usage, want := range map[string][]string{
		"push [claude|codex <session>] [--json]":   {"segments push"},
		"segments log claude|codex <session id>":   {"segments log"},
		"archive|unarchive claude|codex <session>": {"segments archive", "segments unarchive"},
		"settings pull|list|restore [n]":           {"settings pull", "settings list", "settings restore"},
		"remote add origin <url>":                  {"remote add"},
		"version | --version":                      {"version", "--version"},
		"config <key> [value]":                     {"config"},
	} {
		if got := usageKeys(usage); !reflect.DeepEqual(got, want) {
			t.Errorf("usageKeys(%q) = %q, want %q", usage, got, want)
		}
	}
}

func TestSlugIsTheAnchorGitHubGives(t *testing.T) {
	for heading, want := range map[string]string{
		"`cxt segments remove` and `cxt segments allow`":              "cxt-segments-remove-and-cxt-segments-allow",
		"`cxt segments refresh`, `archive`, `unarchive` and `resend`": "cxt-segments-refresh-archive-unarchive-and-resend",
		"Global information":   "global-information",
		"Café & résumé":        "café--résumé",
		"Ελληνικά κεφάλαια":    "ελληνικά-κεφάλαια",
		"snake_case and 1.2.3": "snake_case-and-123",
	} {
		if got := Slug(heading); got != want {
			t.Errorf("Slug(%q) = %q, want %q", heading, got, want)
		}
	}
	if got := Anchors([]string{"Notes", "Other", "Notes", "Notes"}); !reflect.DeepEqual(got, []string{"notes", "other", "notes-1", "notes-2"}) {
		t.Errorf("Anchors of repeated headings = %v", got)
	}
}

func TestCommandHelpShowsUsageLinesAndReference(t *testing.T) {
	help := renderCommandHelp("push", commandArgSpecs["segments"].usage)
	for _, want := range []string{"usage: " + segmentsUsage, "cxt push [claude|codex <session>] [--json]", `See "cxt segments push" in the CLI reference (docs/CLI.md).`} {
		if !strings.Contains(help, want) {
			t.Errorf("cxt help push does not contain %q:\n%s", want, help)
		}
	}
	help = renderCommandHelp("segments", commandArgSpecs["segments"].usage)
	for _, want := range []string{"cxt doctor [--json]", "cxt refresh",
		`See "cxt segments", "cxt segments doctor", "cxt segments push", "cxt segments log", "cxt segments remove and cxt segments allow", "cxt segments refresh, archive, unarchive and resend" and "cxt segments fork" in the CLI reference`} {
		if !strings.Contains(help, want) {
			t.Errorf("cxt help segments does not contain %q:\n%s", want, help)
		}
	}
	if got := listOf([]string{"a", "b"}); got != "a and b" {
		t.Errorf("listOf of two = %q", got)
	}
}

// `cxt <command> -h` prints what `cxt help <command>` prints, for every
// command of the catalog, also for `cxt help -h`, a session command at the top
// level and a verb of `cxt segments`.
func TestDashHPrintsTheCommandsOwnHelp(t *testing.T) {
	help := func(args ...string) string {
		t.Helper()
		out, err := captureContractStdout(t, func() error { return Run(nil, append([]string{"cxt"}, args...)) })
		if err != nil {
			t.Fatalf("cxt %s: %v", strings.Join(args, " "), err)
		}
		return out
	}
	group := help("help", "segments")
	for _, g := range commandCatalog {
		for _, e := range g.entries {
			for _, name := range e.names {
				if strings.HasPrefix(name, "-") {
					continue
				}
				want := help("help", name)
				forms := [][]string{{name, "-h"}, {name, "--help"}}
				if segmentVerbs[name] {
					forms = append(forms, []string{"segments", name, "-h"})
					if want == group {
						t.Errorf("cxt help %s prints the help of the whole Sessions group", name)
					}
					if !strings.Contains(want, "cxt "+e.usage) {
						t.Errorf("cxt help %s does not show %q:\n%s", name, "cxt "+e.usage, want)
					}
				}
				for _, form := range forms {
					if got := help(form...); got != want {
						t.Errorf("cxt %s prints\n%s\nbut cxt help %s prints\n%s", strings.Join(form, " "), got, name, want)
					}
				}
			}
		}
	}
}

func TestUsageIsRenderedFromTheCatalog(t *testing.T) {
	lines := strings.Split(usageText, "\n")
	if lines[0] != helpTitle || lines[1] != helpUsage {
		t.Fatalf("usage starts with %q", lines[:2])
	}
	for _, g := range commandCatalog {
		for _, e := range g.entries {
			if !strings.Contains(usageText, "  "+e.usage) || !strings.Contains(usageText, plain(e.summary)) {
				t.Errorf("usage text lacks %q", e.usage)
			}
		}
	}
}
