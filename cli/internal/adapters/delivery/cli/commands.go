package cli

import (
	"fmt"
	"strings"
	"unicode"
)

// commandEntry is one line of `cxt help`. The help, `cxt help <command>`, the
// package comment of cmd/cxt (doc.go) and the Commands section of the CLI
// repository's README are all rendered from commandCatalog, so none of them
// can say something the others do not.
type commandEntry struct {
	// names are the commands this line documents; "archive|unarchive" is two.
	names []string
	// usage is the form of the command after "cxt ".
	usage string
	// summary says what the command does, in one line.
	summary string
	// notes are further lines printed under the summary. In summaries and
	// notes, `backticks` mark literal text: help prints it plain, Markdown as code.
	notes []string
	// reference is the heading of docs/CLI.md that describes the command.
	reference string
}

type commandGroup struct {
	title   string
	note    string // printed after the title in `cxt help`
	footer  string // printed under the group's last line
	entries []commandEntry
}

// sessionsTitle is the group of the session commands, each of which is also
// a verb of `cxt segments`.
const sessionsTitle = "Sessions"

var commandCatalog = []commandGroup{
	{title: "Getting started", entries: []commandEntry{
		{names: []string{"setup"}, usage: "setup [remote-url]", reference: "`cxt setup`",
			summary: "set everything up in this folder: .cxt → login → repository connection → Git hooks → agent hooks and MCP server → team settings",
			notes:   []string{"(safe to rerun; use `--no-login` to skip login, `--git-remote <name>` when the Git remote to follow is not origin)"}},
		{names: []string{"init"}, usage: "init [--no-hooks] [--remote <url>]", reference: "`cxt init`",
			summary: "set up .cxt in this folder and install the Git hooks"},
		{names: []string{"repo"}, usage: "repo create <url>", reference: "`cxt repo create`",
			summary: "set up .cxt and connect a server repository"},
		{names: []string{"login"}, usage: "login [token|-t <token>] [--server <server-url>]", reference: "`cxt login`",
			summary: "authenticate before connecting, or with origin"},
		{names: []string{"logout"}, usage: "logout", reference: "`cxt logout`",
			summary: "remove the saved origin credential"},
		{names: []string{"remote"}, usage: "remote add origin <url>", reference: "`cxt remote`",
			summary: "connect the server repository URL"},
		{names: []string{"remote"}, usage: "remote set-endpoint <name> <api-url>", reference: "`cxt remote`",
			summary: "verify and save another transport endpoint"},
		{names: []string{"remote"}, usage: "remote [-v]", reference: "`cxt remote`",
			summary: "list configured remotes"},
		{names: []string{"remote"}, usage: "remote remove <name>", reference: "`cxt remote`",
			summary: "remove a configured remote"},
	}},
	{title: sessionsTitle, note: "`cxt` reads what Claude Code and Codex recorded, and Git; hooks only wake that reading",
		footer: "(every command of this group is also `cxt segments <command>`)", entries: []commandEntry{
			{names: []string{"segments"}, usage: "segments [--json]", reference: "`cxt segments`",
				summary: "show the sessions of this folder cut at their commits, without writes"},
			{names: []string{"doctor"}, usage: "doctor [--json]", reference: "`cxt segments doctor`",
				summary: "read this computer and the server and say what does not fit, each with the command that puts it right; changes nothing"},
			{names: []string{"push"}, usage: "push [claude|codex <session>] [--json]", reference: "`cxt segments push`",
				summary: "upload the sessions to the server now, or the one session named, with their token counts; a copy of what was sent is kept under .cxt/sessions"},
			{names: []string{"push"}, usage: "push claude|codex <session> --drop-missing [--json]", reference: "`cxt segments push`",
				summary: "replace the server's report of one session although it holds records the tool's files here no longer have; those records are dropped from the server"},
			{names: []string{"push"}, usage: "push --usage [claude|codex <session>] [--json]", reference: "`cxt segments push`",
				summary: "send only the token counts of sessions already on the server, so that your token activity shows the days before cxt 0.3.4; no conversation is uploaded"},
			{names: []string{"log"}, usage: "log [claude|codex <session>] [--json]", reference: "`cxt segments log`",
				summary: "show what .cxt/sessions keeps about the uploads: every session with its last upload, or one session's whole log"},
			{names: []string{"remove"}, usage: "remove claude|codex <session> --yes [--json]", reference: "`cxt segments remove` and `cxt segments allow`",
				summary: "remove a session from the server for every reader, with the sessions it spawned; it is not uploaded again until it is allowed again"},
			{names: []string{"allow"}, usage: "allow claude|codex <session> [--json]", reference: "`cxt segments remove` and `cxt segments allow`",
				summary: "take back the removal of a session and upload it again"},
			{names: []string{"resend"}, usage: "resend claude|codex <session> [--json]", reference: "`cxt segments refresh`, `archive`, `unarchive` and `resend`",
				summary: "send the copy kept under .cxt/sessions again, for a session the tool no longer holds"},
			{names: []string{"resend"}, usage: "resend claude|codex <session> --drop-missing [--json]", reference: "`cxt segments refresh`, `archive`, `unarchive` and `resend`",
				summary: "send the copy again although the server's report holds records the copy does not have; those records are dropped from the server"},
			{names: []string{"archive", "unarchive"}, usage: "archive|unarchive claude|codex <session>", reference: "`cxt segments refresh`, `archive`, `unarchive` and `resend`",
				summary: "hide a session from lists, the search and the summaries on the server, or bring it back"},
			{names: []string{"refresh"}, usage: "refresh", reference: "`cxt segments refresh`, `archive`, `unarchive` and `resend`",
				summary: "ask the server to read the repository from GitHub again, so that a push it has not seen opens what it explains"},
			{names: []string{"fork"}, usage: "fork --at <commit> --branch <name> [--json]", reference: "`cxt segments fork`",
				summary: "make a Git branch at a commit; a session started on it is told what its newest commits did"},
			{names: []string{"fork"}, usage: "fork claude|codex <session> [--at <commit>] [--to claude|codex] [--branch <name>] [--json]", reference: "`cxt segments fork`",
				summary: "continue a session's conversation, up to the commit, as a new session of a tool in this folder"},
		}},
	{title: "Configuration", entries: []commandEntry{
		{names: []string{"settings"}, usage: "settings pull|list|restore [n]", reference: "`cxt settings`",
			summary: "apply team defaults, list backups, or restore a backup"},
		{names: []string{"secrets"}, usage: "secrets push|pull [-p <passphrase>] [--remember] [--rotate (push only)] [--force (pull only)]", reference: "`cxt secrets`",
			summary: "share .cxtsecrets with end-to-end encryption"},
		{names: []string{"secrets"}, usage: "secrets suspected --count [--json] [--timings]", reference: "`cxt secrets`",
			summary: "count the strings that look like secrets in this repository's sessions, without showing any"},
		{names: []string{"secrets"}, usage: "secrets suspected [show <code> [--reveal]]", reference: "`cxt secrets`",
			summary: "list the strings masked as suspected secrets, and answer about them in a terminal, or let the agent ask you (`cxt config secrets.suspected ask`)"},
		{names: []string{"secrets"}, usage: "secrets add --suspected <code>", reference: "`cxt secrets`",
			summary: "add a string masked as a suspected secret to the team's encrypted .cxtsecrets, once a person said so"},
		{names: []string{"secrets"}, usage: "secrets suspected mask <code>", reference: "`cxt secrets`",
			summary: "keep the strings of a question masked and be asked about them no more"},
		{names: []string{"secrets"}, usage: "secrets suspected --scan-uploaded", reference: "`cxt secrets`",
			summary: "look for suspected secrets in the conversations uploaded before the setting was turned on, too"},
		{names: []string{"hooks"}, usage: "hooks install|uninstall", reference: "`cxt hooks`",
			summary: "manage Git hooks manually"},
		{names: []string{"hooks"}, usage: "hooks install|uninstall --user", reference: "`cxt hooks`",
			summary: "add, or remove and keep off, the agent hooks in ~/.claude/settings.json and ~/.codex/hooks.json"},
		{names: []string{"config"}, usage: "config <key> [value]", reference: "`cxt config`",
			summary: "inspect or set segments.auto, capture.identity, secrets.scrub, secrets.suspected, secrets.redact, secrets.minlen"},
		{names: []string{"update"}, usage: "update [--check|--undo]", reference: "`cxt update`",
			summary: "install the newest signed release now; `--check` shows what automatic updates found, `--undo` puts the previous program back"},
		{names: []string{"update"}, usage: "update auto [on|off|ask]", reference: "`cxt update`",
			summary: "say whether automatic updates are on, or turn them on or off; `ask` asks once, in a terminal"},
		{names: []string{"hook"}, usage: "hook --provider claude|codex --event <event>", reference: "`cxt hook`",
			summary: "what the agent hooks run (integration use)"},
		{names: []string{"version", "--version"}, usage: "version | --version", reference: "Global information",
			summary: "print the cxt version"},
		{names: []string{"help"}, usage: "help | -h | --help", reference: "Global information",
			summary: "show this help"},
	}},
}

const (
	// usageColumn is the width of the usage column of `cxt help`; a longer
	// usage puts its summary on the next line.
	usageColumn = 24
	helpTitle   = "cxt — your coding-agent sessions, kept with the Git commits they produced"
	helpUsage   = "usage: cxt <command> [flags]"
)

// renderUsage is the text of `cxt help`.
func renderUsage() string {
	var b strings.Builder
	b.WriteString(helpTitle + "\n" + helpUsage + "\n")
	indent := strings.Repeat(" ", 2+usageColumn+2)
	for _, g := range commandCatalog {
		b.WriteString("\n  " + g.title)
		if g.note != "" {
			b.WriteString(" (" + plain(g.note) + ")")
		}
		b.WriteString(":\n")
		for _, e := range g.entries {
			if len([]rune(e.usage)) <= usageColumn {
				fmt.Fprintf(&b, "  %-*s  %s\n", usageColumn, e.usage, plain(e.summary))
			} else {
				fmt.Fprintf(&b, "  %s\n%s%s\n", e.usage, indent, plain(e.summary))
			}
			for _, n := range e.notes {
				b.WriteString(indent + plain(n) + "\n")
			}
		}
		if g.footer != "" {
			b.WriteString(indent + plain(g.footer) + "\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// entriesFor returns the help lines of one command, for `cxt help <command>`.
// `segments` is the whole group of session commands.
func entriesFor(name string) []commandEntry {
	var out []commandEntry
	for _, g := range commandCatalog {
		for _, e := range g.entries {
			for _, n := range e.names {
				if n == name || (name == "segments" && g.title == sessionsTitle) {
					out = append(out, e)
					break
				}
			}
		}
	}
	return out
}

// renderCommandHelp is the text of `cxt help <command>` and `cxt <command> -h`:
// the parser's usage, the command's lines of the catalog, and where the CLI
// reference describes it.
func renderCommandHelp(name, usage string) string {
	var b strings.Builder
	b.WriteString("usage: " + usage + "\n")
	entries := entriesFor(name)
	if len(entries) == 0 {
		return strings.TrimSuffix(b.String(), "\n")
	}
	b.WriteString("\n")
	var references []string
	for _, e := range entries {
		fmt.Fprintf(&b, "  cxt %s\n      %s\n", e.usage, plain(e.summary))
		for _, n := range e.notes {
			b.WriteString("      " + plain(n) + "\n")
		}
		if len(references) == 0 || references[len(references)-1] != e.reference {
			references = append(references, e.reference)
		}
	}
	quoted := make([]string, len(references))
	for i, r := range references {
		quoted[i] = `"` + plain(r) + `"`
	}
	fmt.Fprintf(&b, "\nSee %s in the CLI reference (docs/CLI.md).", listOf(quoted))
	return b.String()
}

// listOf joins items as a sentence does: "a", "a and b", "a, b and c". Some
// headings of the reference contain "and" themselves.
func listOf(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// plain is catalog text as `cxt help` prints it.
func plain(s string) string { return strings.ReplaceAll(s, "`", "") }

// GeneratedBy is the command that rewrites every file rendered from
// commandCatalog: cmd/cxt/doc.go and the Commands section of the CLI
// repository's README. `go generate ./cmd/cxt` runs it.
const GeneratedBy = "go test ./cmd/cxt -run TestDocsUpToDate -fixdocs"

// referenceURL is docs/CLI.md in the CLI repository.
const referenceURL = "https://github.com/wnsdy95/cxthub-cli/blob/main/docs/CLI.md"

// ModulePath is the path of the CLI's Go module, which go install takes.
const ModulePath = "github.com/wnsdy95/cxthub-cli"

// DocGo is the source of cmd/cxt/doc.go: the package comment that pkg.go.dev
// and go doc show for the cxt command.
func DocGo() string {
	var b strings.Builder
	b.WriteString("// Code generated by \"" + GeneratedBy + "\"; DO NOT EDIT.\n")
	b.WriteString("// Edit commandCatalog in internal/adapters/delivery/cli/commands.go instead.\n\n")
	b.WriteString(`// Cxt keeps your coding-agent sessions with the Git commits they produced.
//
// It reads what Claude Code and Codex recorded on this computer, and Git,
// cuts each session at the commits it made, and uploads the result to your
// team's CXTHub server, where a session becomes readable once the commits it
// explains are pushed.
//
// Install the newest release with:
//
//	go install ` + ModulePath + `/cmd/cxt@latest
//
// Use @main instead of @latest for the newest commit of the CLI repository.
//
// Usage:
//
//	` + strings.TrimPrefix(helpUsage, "usage: ") + `
//
// The commands are:
//
`)
	lines := strings.Split(renderUsage(), "\n")[3:] // after the title, the usage line and the blank line
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			b.WriteString("//\n")
			continue
		}
		// gofmt removes the indent that every line of a code block shares,
		// so the two spaces of `cxt help` go and a tab takes their place.
		b.WriteString("//\t" + strings.TrimPrefix(l, "  ") + "\n")
	}
	b.WriteString(`//
// Every command prints its own usage with "cxt help <command>" or -h, and
// rejects unknown flags before it changes anything. The [CLI reference]
// describes each command in full.
//
// [CLI reference]: ` + referenceURL + `
package main
`)
	return b.String()
}

// Markers of the generated Commands section in the CLI repository's README.
const (
	ReadmeBegin = "<!-- Commands: generated by \"" + GeneratedBy + "\"; do not edit. -->"
	ReadmeEnd   = "<!-- End of generated commands. -->"
)

// MarkdownCommands is the Commands section of the CLI repository's README,
// between ReadmeBegin and ReadmeEnd. Links point at the headings of
// docs/CLI.md.
func MarkdownCommands() string {
	var b strings.Builder
	for i, g := range commandCatalog {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("### " + g.title + "\n\n")
		if g.note != "" {
			b.WriteString(capitalize(markdownText(g.note)) + ".\n\n")
		}
		for _, e := range g.entries {
			fmt.Fprintf(&b, "- [`cxt %s`](docs/CLI.md#%s): %s", e.usage, Slug(e.reference), markdownText(e.summary))
			for _, n := range e.notes {
				b.WriteString(" " + markdownText(n))
			}
			b.WriteString("\n")
		}
		if g.footer != "" {
			b.WriteString("\n" + capitalize(markdownText(strings.Trim(g.footer, "()"))) + ".\n")
		}
	}
	return b.String()
}

// markdownText keeps catalog text literal in Markdown: `backticked` parts
// become code spans and the rest is escaped, since GitHub would drop <name>
// as an unknown HTML tag.
func markdownText(s string) string {
	escape := strings.NewReplacer("\\", "\\\\", "<", "&lt;", ">", "&gt;", "*", "\\*", "_", "\\_", "[", "\\[")
	parts := strings.Split(s, "`")
	for i := range parts {
		if i%2 == 0 {
			parts[i] = escape.Replace(parts[i])
		}
	}
	return strings.Join(parts, "`")
}

// capitalize upper-cases the first letter, unless the text starts with a code span.
func capitalize(s string) string {
	r := []rune(s)
	if len(r) == 0 || r[0] == '`' {
		return s
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// Slug is the anchor GitHub gives a Markdown heading: the text in lower case,
// with every letter, digit, mark, hyphen and underscore kept in any script,
// each space turned into a hyphen and everything else dropped. A heading that
// repeats an earlier one gets "-1", "-2" and so on; Anchors does that.
func Slug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case unicode.IsLetter(r), unicode.IsNumber(r), unicode.IsMark(r), r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	return b.String()
}

// Anchors returns the anchors GitHub gives the headings of a document, in order.
func Anchors(headings []string) []string {
	seen := map[string]int{}
	out := make([]string, len(headings))
	for i, h := range headings {
		slug := Slug(h)
		if n, ok := seen[slug]; ok {
			seen[slug] = n + 1
			out[i] = fmt.Sprintf("%s-%d", slug, n+1)
			continue
		}
		seen[slug] = 0
		out[i] = slug
	}
	return out
}
