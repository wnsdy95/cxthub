package domain

import (
	"regexp"
	"strings"
)

// The functions in this file prepare a stored summary for a session other
// than the one that wrote it. Each one reads text and returns text, keeps
// what it does not recognise, and gives its input back when it changes
// nothing, so applying one twice gives what applying it once gave. The
// server projects the summaries it answers with the same lists
// (schemas/fixtures/harness-text-v1.json); this copy keeps a CLI correct
// against a server that does not.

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
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	header, kept, dropped, changed := -1, 0, 0, false
	closeUsers := func() {
		if header >= 0 && kept == 0 && dropped > 0 {
			out = append(out[:header], out[header+1:]...)
		}
		header, kept, dropped = -1, 0, 0
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == extractiveFallbackUsersHeader:
			closeUsers()
			header = len(out)
		case header >= 0 && strings.HasPrefix(trimmed, "- "):
			if !UserIntentText(strings.TrimPrefix(trimmed, "- ")) {
				dropped, changed = dropped+1, true
				continue
			}
			kept++
		case trimmed != "":
			closeUsers()
		}
		out = append(out, line)
	}
	closeUsers()
	if !changed {
		return summary
	}
	return strings.Join(out, "")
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
// another session wrote: without the provider's closing paragraphs, the user
// intent items a tool or another agent wrote, the sections of the writer's
// own requests, tasks and plans, the provider's opening line (with the
// "Summary:" line under it) and every complete <system-reminder> block. The
// sections of work (concepts, files, errors, problem solving) and the
// conversation after the summary are kept.
func SummaryForAnotherSession(summary string) string {
	summary = WithoutHarnessIntent(WithoutProviderContinuation(summary))
	summary = WithoutNumberedSections(summary, OtherSessionSection)
	return withoutProviderFrame(withoutSystemReminders(summary))
}

const (
	systemReminderOpen  = "<system-reminder>"
	systemReminderClose = "</system-reminder>"
)

// withoutSystemReminders removes every complete <system-reminder> block: text
// the tool put around the conversation, such as the tools used before a
// compaction. A block without its closing tag is kept.
func withoutSystemReminders(text string) string {
	for offset := 0; offset < len(text); {
		start := strings.Index(text[offset:], systemReminderOpen)
		if start < 0 {
			break
		}
		start += offset
		end := strings.Index(text[start:], systemReminderClose)
		if end < 0 {
			break
		}
		end += start + len(systemReminderClose)
		// A block that has its lines to itself takes its line end with it.
		if (start == 0 || text[start-1] == '\n') && end < len(text) && text[end] == '\n' {
			end++
		}
		text = text[:start] + text[end:]
		offset = start
	}
	return text
}

// withoutProviderFrame drops the provider's opening line (which tells the
// session it compacted that it is being continued) and a "Summary:" line
// that is the first line of the text under it.
func withoutProviderFrame(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	opened, changed := false, false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case startsWithAny(trimmed, SummaryOpenerPrefixes):
			opened, changed = true, true
			continue
		case opened && trimmed == "":
			continue
		case opened && trimmed == "Summary:":
			opened = false
			continue
		}
		opened = false
		out = append(out, line)
	}
	if !changed {
		return summary
	}
	return strings.TrimSpace(strings.Join(out, ""))
}

// summarySectionsByUse names, by the start of their titles, the sections of
// work a provider writes, the least useful to another session first: the
// files a session touched, the errors it met, the concepts it used (whose
// top-level items are also given as key facts), and the problems it solved.
var summarySectionsByUse = []string{"files", "errors", "key technical concepts", "problem solving"}

// FitSummarySections drops whole sections of work from a summary, the least
// useful first (summarySectionsByUse), until it is at most room bytes. It
// stops when no such section is left; what is still too long is the caller's
// to cut.
func FitSummarySections(summary string, room int) string {
	for _, prefix := range summarySectionsByUse {
		if len(summary) <= room {
			break
		}
		summary = WithoutNumberedSections(summary, func(title string) bool { return strings.HasPrefix(title, prefix) })
	}
	return summary
}

// accountName matches the folder name of an account: anything up to a
// separator, a space, a quote or punctuation that ends a path in prose.
const accountName = `[^/\\\s"'<>:;,()\[\]{}` + "`" + `*|]+`

var (
	// A home folder under /Users or /home, or C:\Users, written with
	// either separator, with a doubled backslash as JSON writes it. Only a
	// path that starts there is a home: app/home/page.tsx is a project path.
	personalHome = regexp.MustCompile(`(^|[^\w.~/\\-]|//)(?:/Users|/home)/` + accountName +
		`|(^|[^\w])[A-Za-z]:(?:\\{1,2}|/)Users(?:\\{1,2}|/)` + accountName)
	// A folder name a coding tool derives from a working folder, which spells
	// the account: -home-<name>-… or -Users-<name>-…, also with a drive letter.
	encodedFolderName = regexp.MustCompile(`([/\\])(?:[A-Za-z]-)?-(?:Users|home)-[\w.-]+`)
)

// wellKnownHomes are home folders that name no account and are masked for
// every writer.
var wellKnownHomes = []string{"/root"}

// WithoutLocalPaths writes the home folders of a writer as ~ and the folder
// names coding tools derive from a working folder as <project>: homes are the
// exact home folders the writer knows, and /root, /Users/<name>, /home/<name>
// and C:\Users\<name> are masked for anyone. A path is masked only where it
// starts, not where it continues another path.
func WithoutLocalPaths(text string, homes ...string) string {
	for _, home := range append(append([]string(nil), homes...), wellKnownHomes...) {
		text = withoutHome(text, home)
	}
	text = encodedFolderName.ReplaceAllString(text, "${1}<project>")
	return personalHome.ReplaceAllString(text, "${1}${2}~")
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
