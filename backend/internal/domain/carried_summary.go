package domain

import "strings"

// A summary read along a branch is given to another session: a CLI puts it
// into the conversation of a session that starts on that branch, and an
// agent reads it through the session tools. What a summary records of the
// work is kept. What was true only for the session that wrote it is left out:
// the lines the provider wrote around its compaction summary for the session
// it compacted, the reminders the coding tool put into it, that session's own
// requests, tasks and plans, and what it was asked after the summary. The
// stored summary is not changed; the web and the commit reads of summaries
// give it as it was written.
//
// The projection is the CLI's (SummaryForAnotherSession in
// cli/internal/domain/carried_summary.go), rule for rule, so that every CLI,
// old ones included, and every agent reading the session tools is given the
// same text. The lists are shared with the CLI and the web through
// schemas/fixtures/harness-text-v1.json (summary_projection), and its
// summary_projection_cases hold both projections to the same output. The CLI
// applies the projection itself, for servers that do not; applying it again
// changes nothing.

// providerContinuationPrefix starts the line a provider writes above its
// compaction summary.
const providerContinuationPrefix = "This session is being continued from a previous conversation"

// summaryOpenerPrefixes start the line a provider writes above its compaction
// summary, which is false for any session but the one it compacted.
var summaryOpenerPrefixes = []string{
	providerContinuationPrefix,
	codexSummaryPrefix,
}

// codexSummaryPrefix starts the line Codex writes above the summary it makes
// of a conversation when it compacts it itself.
const codexSummaryPrefix = "Another language model started to solve this problem and produced a summary of its thinking process"

// codexDroppedHeadings start the headings of such a summary that stand over what
// the person asked for and what was still to do, in lower case. Codex asks for
// it without naming a heading, so these are the words of what it asks for and
// those close to them.
var codexDroppedHeadings = []string{
	"user request",
	"user's request",
	"original request",
	"primary request",
	"all user messages",
	"current request",
	"latest request",
	"current task",
	"current work",
	"what remains",
	"what is left",
	"what's left",
	"what's next",
	"remaining",
	"next step",
	"next action",
	"clear next step",
	"immediate next step",
	"optional next step",
	"pending",
	"open task",
	"outstanding",
	"to do",
	"to-do",
	"todo",
}

// providerContinuationEndings complete providerContinuationPrefix into the
// whole opening lines a provider writes. Such a line begins a summary anew, so
// no numbered section of the text before it runs past it.
var providerContinuationEndings = []string{
	".",
	" that ran out of context.",
	" that ran out of context. The summary below covers the earlier portion of the conversation.",
}

// summaryClosingPrefixes start the paragraphs a provider writes below its
// compaction summary, at the left margin after the last numbered section:
// where that session's transcript is, an order to go on without asking, and a
// note on the messages kept after it.
var summaryClosingPrefixes = []string{
	"If you need specific details from before compaction",
	"Continue the conversation from where it left off",
	"Please continue the conversation from where we left it off",
	"The messages after this summary are the most recent messages from before compaction",
}

// summaryDroppedSectionPrefixes start the titles of the numbered sections
// that record the other session's own requests, tasks and plans, compared in
// lower case with the title's surrounding '*', '#', ':' and spaces removed.
var summaryDroppedSectionPrefixes = []string{
	"primary request",
	"all user messages",
	"pending tasks",
	"open tasks",
	"current work",
	"optional next step",
}

// The lines a CLI writes into the conversation digest it keeps after, or in
// place of, a provider's compaction summary.
const (
	digestFallbackHeader   = "Conversation digest (extractive fallback; provider compaction summary unavailable):"
	digestDeltaHeader      = "Conversation after the summary above:"
	digestDeltaMarker      = "[cxt conversation delta v1]"
	digestUsersHeader      = "Recent user intent:"
	digestAssistantsHeader = "Recent assistant outcomes:"
)

const (
	systemReminderOpen  = "<system-reminder>"
	systemReminderClose = "</system-reminder>"
)

// Carried returns the body as it is given to another session: the summary
// text projected by CarriedSummaryText, the key facts as they are, and the
// open tasks no longer marked as the tool's own list. Whatever the tool's
// list said was left to do was left to do for that session, at that time.
func (b AnchoredSummaryBody) Carried() AnchoredSummaryBody {
	out := b.Canonical()
	out.Summary = CarriedSummaryText(b.Summary)
	out.TasksAuthoritative = false
	return out
}

// TellsAnotherSession reports whether a body, as Carried gives it, tells
// another session anything: a key fact, or a summary text with a line other
// than the headings a summary and a CLI's digest are written under. Its open
// tasks do not count: they were the other session's, and no CLI gives a
// session another one's tasks.
func (b AnchoredSummaryBody) TellsAnotherSession() bool {
	if len(b.KeyFacts) > 0 {
		return true
	}
	for _, line := range strings.Split(b.Summary, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !summaryHeading(trimmed) {
			return true
		}
	}
	return false
}

// summaryHeading reports whether a trimmed line only heads what follows it:
// the "Summary:" line a provider writes above its numbered sections, or a
// line a CLI writes into its digest.
func summaryHeading(trimmed string) bool {
	switch trimmed {
	case "Summary:", digestFallbackHeader, digestDeltaHeader, digestDeltaMarker, digestUsersHeader, digestAssistantsHeader:
		return true
	}
	return false
}

// CarriedSummaryText returns what another session is given of a summary: its
// record of work. The sections of work (concepts, files, errors, problem
// solving) and the assistant outcomes of the CLI's digest of the
// conversation after the summary are kept. Left out are the provider's
// closing paragraphs, the numbered sections with a title
// summaryDroppedSectionPrefixes names, the provider's opening line with the
// "Summary:" line under it, the reminder blocks that have their lines to
// themselves, and the whole "Recent user intent" list of the digest: what that
// session was asked, by its person or by its parent, was asked of that
// session. A digest left with no line goes, and one stored after a summary
// under the header of a digest that stands in for an unavailable summary is
// given the header of the conversation after one.
func CarriedSummaryText(summary string) string {
	summary = withConversationDeltaHeader(withoutProviderClosing(summary))
	summary = withoutUserIntent(summary)
	summary = withoutDroppedSections(withoutCodexTasks(summary))
	summary = withoutProviderFrame(withoutSystemReminders(summary))
	return strings.TrimSpace(withoutEmptyDigest(summary))
}

// withoutProviderClosing cuts the provider's closing block: from the first
// line at the left margin, after the summary's last numbered section at the
// left margin, that opens one of the closing paragraphs, up to the CLI's
// digest that follows the summary, or the end. A line in a section before
// the last, or an indented one, that quotes such a paragraph is kept.
func withoutProviderClosing(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	lastSection := -1
	for index, line := range lines {
		if strings.TrimSpace(line) == digestDeltaMarker {
			break
		}
		if indent, _, ok := numberedSectionLine(line); ok && indent == 0 {
			lastSection = index
		}
	}
	out := make([]string, 0, len(lines))
	cutting, cut := false, false
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == digestDeltaMarker {
			cutting = false
		} else if !cutting && index > lastSection && atLeftMargin(line) && startsWithAny(trimmed, summaryClosingPrefixes) {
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

// withConversationDeltaHeader gives the digest that follows a summary, after
// the CLI's marker, the header of the conversation after one. A CLI that
// wrote it before the two had their own headers wrote the header of a digest
// that stands in for an unavailable summary, which the summary above it shows
// is not so.
func withConversationDeltaHeader(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	changed := false
	for index := 1; index < len(lines); index++ {
		if strings.TrimSpace(lines[index-1]) == digestDeltaMarker && strings.TrimSpace(lines[index]) == digestFallbackHeader {
			lines[index] = strings.Replace(lines[index], digestFallbackHeader, digestDeltaHeader, 1)
			changed = true
		}
	}
	if !changed {
		return summary
	}
	return strings.Join(lines, "")
}

// withoutUserIntent drops the "Recent user intent" lists of the CLI's digest:
// the heading, its items and the blank lines after it. Its other lists are
// kept. A text without such a list is given back as it is.
func withoutUserIntent(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	// at is where in out the heading of the list being read stands.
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
		case trimmed == digestUsersHeader || trimmed == digestAssistantsHeader:
			closeList()
			heading, at = trimmed, len(out)
		case at >= 0 && strings.HasPrefix(trimmed, "- "):
			if heading == digestUsersHeader {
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

// withoutDroppedSections drops the numbered sections whose title is dropped.
// A numbered line indented at most 3 spaces starts a section, unless it is
// indented deeper than the section it is in: a numbered list inside a section
// stays inside it, whether that section is dropped or kept. A section ends at
// the next section, or where the digest or another provider summary begins;
// the blank line that set that part apart, if it went with a dropped
// section, is put back.
func withoutDroppedSections(summary string) string {
	if summary == "" {
		return ""
	}
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	sectionIndent, skipping := -1, false
	for _, line := range lines {
		if indent, title, ok := numberedSectionLine(line); ok && (sectionIndent < 0 || indent <= sectionIndent) {
			sectionIndent, skipping = indent, startsWithAny(title, summaryDroppedSectionPrefixes)
		} else if summaryPartBoundary(strings.TrimSpace(line)) {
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
	if !strings.HasPrefix(leftTrimmedText(summary), codexSummaryPrefix) {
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
		if _, title, ok := numberedSectionLine(line); ok {
			return numbered, title
		}
		return 0, ""
	}
	return level, strings.ToLower(strings.Trim(line, "*#: "))
}

// summaryPartBoundary reports whether a trimmed line starts a part of a
// stored summary that no numbered section of the part before runs into: the
// CLI's digest, by its marker or either header, or a provider's whole opening
// line.
func summaryPartBoundary(trimmed string) bool {
	return trimmed == digestDeltaMarker || trimmed == digestFallbackHeader || trimmed == digestDeltaHeader || providerContinuationHeader(trimmed)
}

func providerContinuationHeader(trimmed string) bool {
	rest, found := strings.CutPrefix(trimmed, providerContinuationPrefix)
	if !found {
		return false
	}
	for _, ending := range providerContinuationEndings {
		if rest == ending {
			return true
		}
	}
	return false
}

// numberedSectionLine reads a line such as "7. Pending Tasks:": its indent,
// and its title in lower case without the surrounding '*', '#', ':' and
// spaces. A line indented more than 3 spaces is no section title, and neither
// is one that does not start with its number.
func numberedSectionLine(line string) (indent int, title string, ok bool) {
	line = strings.TrimRight(line, "\r\n")
	trimmed := strings.TrimLeft(line, " ")
	indent = len(line) - len(trimmed)
	if indent > 3 {
		return 0, "", false
	}
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" || trimmed[0] < '1' || trimmed[0] > '9' {
		return 0, "", false
	}
	digits := 1
	for digits < len(trimmed) && trimmed[digits] >= '0' && trimmed[digits] <= '9' {
		digits++
	}
	if digits+1 >= len(trimmed) || trimmed[digits] != '.' || trimmed[digits+1] != ' ' {
		return 0, "", false
	}
	return indent, strings.ToLower(strings.Trim(strings.TrimSpace(trimmed[digits+2:]), "*#: ")), true
}

func atLeftMargin(line string) bool {
	return line != "" && line[0] != ' ' && line[0] != '\t'
}

// withoutSystemReminders removes each reminder block that has its lines to
// itself: text the coding tool put around the conversation, such as the tools
// used before a compaction. A block runs from a line that starts with
// <system-reminder> at the left margin to the first line, the same one
// included, whose text ends with </system-reminder>. The tags quoted inside a
// line, an indented block, a block without its closing line, and one that
// runs into a numbered section or the CLI's digest, are text of the summary
// and are kept.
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
			if _, _, section := numberedSectionLine(lines[index]); section || summaryPartBoundary(trimmed) {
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
// that stands first under it, or first in the text.
func withoutProviderFrame(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	top, changed := true, false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case startsWithAny(trimmed, summaryOpenerPrefixes):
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

// withoutEmptyDigest drops a CLI's digest that ends the text with no line
// under its header: the header, and the marker before it.
func withoutEmptyDigest(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		switch strings.TrimSpace(lines[index]) {
		case "":
			continue
		case digestFallbackHeader, digestDeltaHeader:
			if index > 0 && strings.TrimSpace(lines[index-1]) == digestDeltaMarker {
				index--
			}
		case digestDeltaMarker:
		default:
			return summary
		}
		return strings.TrimRight(strings.Join(lines[:index], ""), " \t\r\n")
	}
	return summary
}
