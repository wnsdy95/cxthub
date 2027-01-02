package domain

import (
	"regexp"
	"slices"
	"strings"
)

// The functions in this file prepare a stored summary for a session other
// than the one that wrote it. Each one reads text and returns text, keeps
// what it does not recognise, and gives its input back when it changes
// nothing, so applying one twice gives what applying it once gave. The
// server projects the summaries it answers the same way, with the same lists
// (schemas/fixtures/harness-text-v1.json), whose summary_projection_cases
// hold SummaryForAnotherSession and the server to the same output; this copy
// keeps a CLI correct against a server that does not project.

// WithoutProviderContinuation cuts the paragraphs a provider writes under its
// compaction summary for the session it compacted: where that session's
// transcript is, an order to go on without asking, and a note on the messages
// kept after it. They are no record of work and are false anywhere else. The
// cut starts at the first line at the left margin, after the summary's last
// numbered section at the left margin, that opens one of those paragraphs
// (SummaryClosingPrefixes), and ends at the cxt conversation delta that
// follows the summary, or at the end. An indented line, or one inside a
// section before the last, that quotes such a paragraph is kept.
func WithoutProviderContinuation(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	lastSection := -1
	for index, line := range lines {
		if strings.TrimSpace(line) == extractiveFallbackDeltaMarker {
			break
		}
		if indent, _, ok := numberedLine(line); ok && indent == 0 {
			lastSection = index
		}
	}
	out := make([]string, 0, len(lines))
	cutting, cut := false, false
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == extractiveFallbackDeltaMarker {
			cutting = false
		} else if !cutting && index > lastSection && atLeftMargin(line) && startsWithAny(trimmed, SummaryClosingPrefixes) {
			cutting, cut = true, true
		}
		if !cutting {
			out = append(out, line)
		}
	}
	if !cut {
		return summary
	}
	return strings.TrimRight(strings.Join(out, ""), " \t\r\n")
}

// WithoutNumberedSections drops the numbered sections whose title drop
// accepts. drop is given the title as numberedMemorySectionTitle reads it: in
// lower case, without the number and the surrounding '*', '#', ':' and
// spaces. A numbered line indented at most three spaces starts a section
// unless it is indented deeper than the section it is in, so a numbered list
// inside a section stays inside it. A section ends at the next section, at
// the cxt conversation delta, at either header of an extractive digest, or at
// a provider's continuation header.
func WithoutNumberedSections(summary string, drop func(title string) bool) string {
	if summary == "" {
		return ""
	}
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	sectionIndent, skipping := -1, false
	for _, line := range lines {
		if indent, title, ok := numberedLine(line); ok && (sectionIndent < 0 || indent <= sectionIndent) {
			sectionIndent, skipping = indent, drop(title)
		} else if summaryPartBoundary(strings.TrimSpace(line)) {
			// The blank line that set the part apart went with the dropped
			// section; it is put back.
			if skipping && len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
				out = append(out, "\n")
			}
			sectionIndent, skipping = -1, false
		}
		if !skipping {
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, ""))
}

// withoutCodexTasks drops, from a summary Codex wrote, what stands under a
// heading over what was asked or still to do (codexDroppedHeadings), up to the
// next heading that is not below it. Codex numbers no sections: a heading is a Markdown one,
// a line all in bold, or a numbered line, at the left margin. Any other text is
// given back as it is.
func withoutCodexTasks(summary string) string {
	if !strings.HasPrefix(leftTrimmedText(summary), CodexSummaryPrefix) {
		return summary
	}
	out := make([]string, 0, 64)
	dropping := 0
	for _, line := range strings.SplitAfter(summary, "\n") {
		if level, title := summaryHeadingLine(line); level > 0 && (dropping == 0 || level <= dropping) {
			if dropping = 0; startsWithAny(title, codexDroppedHeadings) {
				dropping = level
			}
		}
		if dropping == 0 {
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}

// summaryHeadingLine reads a heading at the left margin: how deep it is, the
// number signs of a Markdown one and more for the others, and its title in
// lower case without the signs around it. The depth is 0 for any other line.
func summaryHeadingLine(line string) (level int, title string) {
	const bold, numbered = 7, 8
	if !atLeftMargin(line) {
		return 0, ""
	}
	line = strings.TrimSpace(line)
	signs := len(line) - len(strings.TrimLeft(line, "#"))
	switch {
	case signs > 0 && signs <= 6 && strings.HasPrefix(line[signs:], " "):
		level = signs
	case len(line) > 4 && strings.HasPrefix(line, "**") && strings.HasSuffix(strings.TrimRight(line, ":"), "**"):
		level = bold
	default:
		if _, title, ok := numberedLine(line); ok {
			return numbered, title
		}
		return 0, ""
	}
	return level, strings.ToLower(strings.Trim(line, "*#: "))
}

// summaryPartBoundary reports whether a trimmed line starts a part of a
// stored summary that no numbered section of the part before runs into.
func summaryPartBoundary(trimmed string) bool {
	return trimmed == extractiveFallbackDeltaMarker || trimmed == extractiveFallbackHeader ||
		trimmed == extractiveConversationDeltaHeader || isProviderContinuationHeader(trimmed)
}

func numberedLine(line string) (indent int, title string, ok bool) {
	body := strings.TrimRight(line, "\r\n")
	title, ok = numberedMemorySectionTitle(body)
	return len(body) - len(strings.TrimLeft(body, " ")), title, ok
}

func atLeftMargin(line string) bool {
	return line != "" && line[0] != ' ' && line[0] != '\t'
}

// UserIntentText reports whether user-role text that carries no mark of its
// own is what the session was asked: the person's words, or in a sub-session
// the parent's message to it (the coordinator line, which names no sender).
// A notice the tool wrote, a sub-agent's report and another session's message
// are not.
func UserIntentText(text string) bool {
	if HarnessText(text) {
		return false
	}
	from, forwarded := ForwardedAgentMessage(text)
	return !forwarded || from == ""
}

// WithoutHarnessIntent drops, from the user lines of a cxt conversation
// digest, the items a tool or another agent wrote (UserIntentText), for
// digests stored before such text was told apart when they were made. A user
// heading left with no item is dropped with them.
func WithoutHarnessIntent(summary string) string {
	return withoutDigestItems(summary, func(heading, item string) bool {
		return heading == extractiveFallbackUsersHeader && !UserIntentText(item)
	})
}

// LastAssistantOutcome is the last answer in a cxt conversation digest, empty
// for a text that holds none.
func LastAssistantOutcome(summary string) string {
	last, answers := "", false
	for _, line := range strings.Split(summary, "\n") {
		line = strings.TrimSpace(line)
		if item, ok := strings.CutPrefix(line, "- "); ok && answers {
			last = item
		} else if line != "" {
			answers = line == extractiveFallbackAssistantsHeader
		}
	}
	return last
}

// withoutDigestItems drops the items of the lists of a cxt conversation
// digest (its user lines and its assistant outcomes) that drop names. A
// heading left with no item goes with them, and so do the blank lines after
// it. A text from which nothing is dropped is given back as it is.
func withoutDigestItems(summary string, drop func(heading, item string) bool) string {
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	heading, at, kept, dropped, changed := "", -1, 0, 0, false
	closeList := func() {
		// Only blank lines follow the heading of a list whose items all went.
		if at >= 0 && kept == 0 && dropped > 0 {
			out = out[:at]
		}
		heading, at, kept, dropped = "", -1, 0, 0
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == extractiveFallbackUsersHeader || trimmed == extractiveFallbackAssistantsHeader:
			closeList()
			heading, at = trimmed, len(out)
		case at >= 0 && strings.HasPrefix(trimmed, "- "):
			if drop(heading, strings.TrimPrefix(trimmed, "- ")) {
				dropped, changed = dropped+1, true
				continue
			}
			kept++
		case trimmed != "":
			closeList()
		}
		out = append(out, line)
	}
	closeList()
	if !changed {
		return summary
	}
	return strings.TrimRight(strings.Join(out, ""), " \t\r\n")
}

// OtherSessionSection reports whether a numbered section title, read as
// WithoutNumberedSections gives it, records the writing session's own
// requests, tasks or plans (SummaryDroppedSectionPrefixes): the person's
// request and rules, every message the person sent, the open tasks, the work
// in hand and the next step. They were that session's and are no instruction
// for another one.
func OtherSessionSection(title string) bool {
	return startsWithAny(title, SummaryDroppedSectionPrefixes)
}

// SummaryForAnotherSession returns what a session is given of a summary
// another session wrote: its record of work. The sections of work (concepts,
// files, errors, problem solving) and the assistant outcomes of the
// conversation after the summary are kept. Left out are the provider's
// closing paragraphs, the sections of the writer's own requests, tasks and
// plans, the provider's opening line with the "Summary:" line under it, the
// reminder blocks around them, and the user lines of the conversation after
// the summary: what that session was asked, by its person or by its parent,
// was asked of that session. A conversation digest left with no line goes,
// and one stored after a summary under the header of a digest that stands in
// for an unavailable summary is given the header of the conversation after
// one.
func SummaryForAnotherSession(summary string) string {
	summary = withConversationDeltaHeader(WithoutProviderContinuation(summary))
	summary = withoutDigestItems(summary, func(heading, _ string) bool { return heading == extractiveFallbackUsersHeader })
	summary = WithoutNumberedSections(withoutCodexTasks(summary), OtherSessionSection)
	summary = withoutProviderFrame(withoutSystemReminders(summary))
	return strings.TrimSpace(withoutEmptyDigest(summary))
}

const (
	systemReminderOpen  = "<system-reminder>"
	systemReminderClose = "</system-reminder>"
)

// withoutSystemReminders removes each reminder block that has its lines to
// itself: text the tool put around the conversation, such as the tools used
// before a compaction. A block runs from a line at the left margin that
// starts with <system-reminder> to the first line, the same one included,
// that ends with </system-reminder>. The tags quoted inside a line, an
// indented block, a block without its closing line, and one that runs into a
// numbered section or a cxt digest, are text of the summary and are kept.
func withoutSystemReminders(text string) string {
	lines := strings.SplitAfter(text, "\n")
	out := make([]string, 0, len(lines))
	changed := false
	for index := 0; index < len(lines); index++ {
		if end := systemReminderEnd(lines, index); end >= 0 {
			index, changed = end, true
			continue
		}
		out = append(out, lines[index])
	}
	if !changed {
		return text
	}
	return strings.Join(out, "")
}

// systemReminderEnd returns the line that closes the reminder block opened at
// lines[start], or -1 when no block opens there.
func systemReminderEnd(lines []string, start int) int {
	if !strings.HasPrefix(lines[start], systemReminderOpen) {
		return -1
	}
	for index := start; index < len(lines); index++ {
		trimmed := strings.TrimSpace(lines[index])
		if index > start {
			if _, _, section := numberedLine(lines[index]); section || summaryPartBoundary(trimmed) {
				return -1
			}
		}
		if strings.HasSuffix(trimmed, systemReminderClose) {
			return index
		}
	}
	return -1
}

// withoutProviderFrame drops the provider's opening line, which tells the
// session it compacted that it is being continued, and the "Summary:" line
// that stands first under it, or first in the text when a server dropped the
// opening line already.
func withoutProviderFrame(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	top, changed := true, false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case startsWithAny(trimmed, SummaryOpenerPrefixes):
			top, changed = true, true
			continue
		case top && trimmed == "":
			continue
		case top && trimmed == "Summary:":
			top, changed = false, true
			continue
		}
		top = false
		out = append(out, line)
	}
	if !changed {
		return summary
	}
	return strings.TrimSpace(strings.Join(out, ""))
}

// withConversationDeltaHeader gives the conversation digest that follows a
// summary, after the cxt marker, the header of the conversation after one. A
// CLI that wrote it before the two had their own headers wrote the header of
// a digest that stands in for an unavailable summary, which the summary
// above it shows is not so.
func withConversationDeltaHeader(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	changed := false
	for index := 1; index < len(lines); index++ {
		if strings.TrimSpace(lines[index-1]) == extractiveFallbackDeltaMarker && strings.TrimSpace(lines[index]) == extractiveFallbackHeader {
			lines[index] = strings.Replace(lines[index], extractiveFallbackHeader, extractiveConversationDeltaHeader, 1)
			changed = true
		}
	}
	if !changed {
		return summary
	}
	return strings.Join(lines, "")
}

// withoutEmptyDigest drops a cxt conversation digest that ends the text with
// no line under its header: the header, and the marker before it.
func withoutEmptyDigest(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		trimmed := strings.TrimSpace(lines[index])
		switch trimmed {
		case "":
			continue
		case extractiveFallbackHeader, extractiveConversationDeltaHeader:
			if index > 0 && strings.TrimSpace(lines[index-1]) == extractiveFallbackDeltaMarker {
				index--
			}
		case extractiveFallbackDeltaMarker:
		default:
			return summary
		}
		return strings.TrimRight(strings.Join(lines[:index], ""), " \t\r\n")
	}
	return summary
}

// accountName matches the folder name of an account: anything up to a
// separator, a space, a quote or punctuation that ends a path in prose.
const accountName = `[^/\\\s"'<>:;,()\[\]{}` + "`" + `*|]+`

var (
	// A home folder on a Windows drive, C:\Users\<name>, written with either
	// separator or with a doubled backslash as JSON writes it, and Users in
	// any case, as Windows reads it.
	driveHome = regexp.MustCompile(`(^|[^\w])[A-Za-z]:(?:\\{1,2}|/)(?i:users)(?:\\{1,2}|/)` + accountName)
	// A home folder under /Users or /home, or C:\Users as Git Bash (/c/Users)
	// and WSL (/mnt/c/Users) write it. Only a path that starts there is a
	// home: app/home/page.tsx is a project path. A web route under /home is
	// taken for a home too, the price of never giving an account name.
	unixHome = regexp.MustCompile(`(^|[^\w.~/\\-]|//)(?:/Users|/home|(?:/mnt)?/[A-Za-z]/(?i:users))/` + accountName)
	// A folder name a coding tool derives from a working folder, which spells
	// the account: -home-<name>-… or -Users-<name>-…, also with a drive letter.
	encodedFolderName = regexp.MustCompile(`([/\\])(?:[A-Za-z]-)?-(?:Users|home)-[\w.-]+`)
)

// wellKnownHomes are home folders that name no account and are masked for
// every writer.
var wellKnownHomes = []string{"/root"}

// WithoutLocalPaths writes the home folders of a writer as ~ and the folder
// names coding tools derive from a working folder as <project>: homes are the
// exact home folders the writer knows (HomeSpellings), and /root,
// /Users/<name>, /home/<name> and C:\Users\<name> (also as Git Bash and WSL
// write it) are masked for anyone. A path is masked only where it starts, not
// where it continues another path. The writer's own home is hidden in the other
// ways tools write it, too (homeForm).
func WithoutLocalPaths(text string, homes ...string) string {
	return withoutLocalPaths(text, homes, homeForms(homes))
}

func withoutLocalPaths(text string, homes []string, forms []homeForm) string {
	for _, home := range append(append([]string(nil), homes...), wellKnownHomes...) {
		text = withoutHome(text, home)
	}
	// Each expression runs only where text holds what all its matches hold:
	// -Users- or -home-; users, in any case, before a separator; or /home/.
	// (?i) also takes a long s for s, so a text with one is searched whole.
	if strings.Contains(text, "-Users-") || strings.Contains(text, "-home-") {
		text = encodedFolderName.ReplaceAllString(text, "${1}<project>")
	}
	// Before the expressions below, which take a home that follows <project>.
	for _, form := range forms {
		text = form.hide(text)
	}
	if strings.Contains(text, "\u017f") {
		text = withoutAnyHome(driveHome, text)
		return withoutAnyHome(unixHome, text)
	}
	text = withoutAnyHomeAt(driveHome, text, driveHomeAt)
	return withoutAnyHomeAt(unixHome, text, unixHomeAt)
}

// driveHomeAt is where the first users folder begins that follows a drive's
// colon, as in all that driveHome matches, or -1.
func driveHomeAt(text string) int {
	for from := 0; ; {
		at := usersFolderAt(text[from:])
		if at < 0 {
			return -1
		}
		at += from
		before := strings.TrimSuffix(text[:at], "/")
		if len(before) == at {
			before = strings.TrimSuffix(strings.TrimSuffix(before, `\`), `\`)
		}
		if len(before) < at && strings.HasSuffix(before, ":") {
			return at
		}
		from = at + 1
	}
}

// unixHomeAt is where the first users or /home folder begins that a path can
// start at, as in all that unixHome matches, or -1: after no character of a
// path, after //, or for users after a drive's letter.
func unixHomeAt(text string) int {
	starts := func(at int) bool {
		return at == 0 || !pathByte(text[at-1]) || strings.HasSuffix(text[:at], "//")
	}
	home := -1
	for from := 0; ; {
		at := strings.Index(text[from:], "/home/")
		if at < 0 {
			break
		}
		if at += from; starts(at) {
			home = at
			break
		}
		from = at + 1
	}
	for from := 0; ; {
		at := usersFolderAt(text[from:])
		if at < 0 || home >= 0 && from+at > home {
			return home
		}
		at += from
		if at > 0 && text[at-1] == '/' && (starts(at-1) || at > 2 && asciiLetter(text[at-2]) && text[at-3] == '/') {
			return at
		}
		from = at + 1
	}
}

// withoutAnyHomeAt is withoutAnyHome run only on the words of text that at
// finds something in; every match of home holds what at finds. A match holds
// no white space but the one character before its path, and there the start
// of a word stands for that character: it is kept as it is either way.
func withoutAnyHomeAt(home *regexp.Regexp, text string, at func(string) int) string {
	const space = " \t\n"
	var out strings.Builder
	last := 0
	for from := 0; ; {
		found := at(text[from:])
		if found < 0 {
			break
		}
		start, end := from+strings.LastIndexAny(text[from:from+found], space)+1, len(text)
		if after := strings.IndexAny(text[from+found:], space); after >= 0 {
			end = from + found + after
		}
		out.WriteString(text[last:start])
		out.WriteString(withoutAnyHome(home, text[start:end]))
		from, last = end, end
	}
	if last == 0 {
		return text
	}
	out.WriteString(text[last:])
	return out.String()
}

// sharedFolders are folders under /Users or C:\Users that hold no account:
// macOS puts files every account shares in /Users/Shared, and Windows its
// Public and Default profiles beside the accounts.
var sharedFolders = []string{"shared", "public", "default", "all users"}

// withoutAnyHome writes the homes home matches as ~, its first group kept,
// and leaves a folder in sharedFolders as it is.
func withoutAnyHome(home *regexp.Regexp, text string) string {
	matches := home.FindAllStringSubmatchIndex(text, -1)
	if matches == nil {
		return text
	}
	var out strings.Builder
	out.Grow(len(text))
	last := 0
	for _, m := range matches {
		match := text[m[0]:m[1]]
		name := match[strings.LastIndexAny(match, `/\`)+1:]
		if slices.ContainsFunc(sharedFolders, func(shared string) bool { return strings.EqualFold(name, shared) }) {
			continue
		}
		out.WriteString(text[last:m[3]])
		out.WriteByte('~')
		last = m[1]
	}
	out.WriteString(text[last:])
	return out.String()
}

// HomeSpellings returns the ways tools write a home folder: as the system
// names it and, for a folder on a Windows drive, with forward slashes, with
// doubled backslashes as JSON writes it, and as Git Bash (/c/…) and WSL
// (/mnt/c/…) write it. No home gives none.
func HomeSpellings(home string) []string {
	if home = strings.TrimRight(home, `/\`); home == "" {
		return nil
	}
	if len(home) < 3 || home[1] != ':' || (home[2] != '\\' && home[2] != '/') || !asciiLetter(home[0]) {
		return []string{home}
	}
	slashed := strings.ReplaceAll(home, `\`, "/")
	drive := strings.ToLower(home[:1])
	return []string{home, strings.ReplaceAll(home, `\`, `\\`), slashed, "/" + drive + slashed[2:], "/mnt/" + drive + slashed[2:]}
}

func asciiLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// withoutHome writes home as ~ where it starts a path.
func withoutHome(text, home string) string {
	if home = strings.TrimRight(home, `/\`); len(home) < 2 {
		return text
	}
	var b strings.Builder
	rest := text
	for {
		at := strings.Index(rest, home)
		if at < 0 {
			break
		}
		end := at + len(home)
		before := len(text) - len(rest) + at
		if (before == 0 || !pathByte(text[before-1])) && (end == len(rest) || !nameByte(rest[end])) {
			b.WriteString(rest[:at])
			b.WriteByte('~')
		} else {
			b.WriteString(rest[:end])
		}
		rest = rest[end:]
	}
	if b.Len() == 0 {
		return text
	}
	b.WriteString(rest)
	return b.String()
}

func nameByte(c byte) bool {
	return c == '.' || c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func pathByte(c byte) bool {
	return nameByte(c) || c == '/' || c == '\\' || c == '~'
}
