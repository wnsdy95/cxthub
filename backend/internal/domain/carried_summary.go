package domain

import (
	"regexp"
	"strings"
)

// A summary read along a branch is given to another session: a CLI puts it
// into the conversation of a session that starts on that branch, and an
// agent reads it through the session tools. What a summary records of the
// work is kept. What was true only for the session that wrote it is left out:
// the lines the provider wrote around its compaction summary for the session
// it compacted, the reminders the coding tool put into it, that session's own
// requests, tasks and plans, and the notices and forwarded messages an older
// CLI took for the person's words. The stored summary is not changed; the web
// and the commit reads of summaries give it as it was written.
//
// The lists are shared with the CLI and the web through
// schemas/fixtures/harness-text-v1.json (summary_projection). The CLI applies
// the same projection itself, for servers that do not; applying it again
// changes nothing.

// summaryOpenerPrefixes start the line a provider writes above its compaction
// summary, which is false for any session but the one it compacted.
var summaryOpenerPrefixes = []string{
	"This session is being continued from a previous conversation",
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

// systemReminderBlock is a reminder the coding tool put into the text: from
// an opening tag at the start of a line to the first closing tag after it.
var systemReminderBlock = regexp.MustCompile(`(?ms)^[ \t]*<system-reminder>.*?</system-reminder>[ \t]*\n?`)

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

// CarriedSummaryText leaves out of a summary text what another session must
// not be given as its own: every complete <system-reminder> block, the
// numbered sections with a title summaryDroppedSectionPrefixes names, the
// provider's opening line, the provider's closing paragraphs, and the items
// of the digest's "Recent user intent" that are a tool's notice or another
// agent's forwarded message. Sections 2 to 5 of a compaction summary and the
// digest's assistant outcomes are kept as they are.
func CarriedSummaryText(summary string) string {
	text := systemReminderBlock.ReplaceAllString(summary, "")
	text = withoutDroppedSections(text)
	text = withoutProviderOpener(text)
	text = withoutProviderClosing(text)
	text = withoutHarnessIntent(text)
	return withoutBlankRuns(text)
}

// withoutDroppedSections drops the numbered sections whose title is dropped.
// A numbered line indented at most 3 spaces starts a section, unless it is
// indented deeper than the section it is in: a numbered list inside a section
// stays inside it, whether that section is dropped or kept. A section ends at
// the next section, or where the digest or another provider summary begins.
func withoutDroppedSections(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	sectionIndent, skipping := -1, false
	for _, line := range lines {
		if indent, title, ok := numberedSectionLine(line); ok && (sectionIndent < 0 || indent <= sectionIndent) {
			sectionIndent, skipping = indent, droppedSectionTitle(title)
		} else if endsSection(strings.TrimSpace(line)) {
			sectionIndent, skipping = -1, false
		}
		if !skipping {
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}

func endsSection(trimmed string) bool {
	return trimmed == digestDeltaMarker || trimmed == digestFallbackHeader || trimmed == digestDeltaHeader || startsWithAny(trimmed, summaryOpenerPrefixes)
}

func droppedSectionTitle(title string) bool {
	return startsWithAny(title, summaryDroppedSectionPrefixes)
}

// numberedSectionLine reads a line such as "7. Pending Tasks:": its indent,
// and its title in lower case without the surrounding '*', '#', ':' and
// spaces. A line indented more than 3 spaces is no section title.
func numberedSectionLine(line string) (indent int, title string, ok bool) {
	line = strings.TrimRight(line, "\r\n")
	trimmed := strings.TrimLeft(line, " ")
	indent = len(line) - len(trimmed)
	if indent > 3 {
		return 0, "", false
	}
	trimmed = strings.TrimSpace(trimmed)
	digits := 0
	for digits < len(trimmed) && trimmed[digits] >= '0' && trimmed[digits] <= '9' {
		digits++
	}
	if digits == 0 || trimmed[0] == '0' || digits+1 >= len(trimmed) || trimmed[digits] != '.' || trimmed[digits+1] != ' ' {
		return 0, "", false
	}
	return indent, strings.ToLower(strings.Trim(trimmed[digits+2:], "*#: ")), true
}

// withoutProviderOpener drops the lines that open a provider's compaction
// summary.
func withoutProviderOpener(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if !startsWithAny(strings.TrimSpace(line), summaryOpenerPrefixes) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}

// withoutProviderClosing cuts the provider's closing block: from the first
// line at the left margin, after the summary's last numbered section, that
// opens one of the closing paragraphs, up to the CLI's digest that follows
// the summary, or the end. A line in a section, or an indented one, that
// quotes such a paragraph is kept.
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
	cutting := false
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == digestDeltaMarker {
			cutting = false
		} else if !cutting && index > lastSection && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && startsWithAny(trimmed, summaryClosingPrefixes) {
			cutting = true
		}
		if !cutting {
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}

// withoutHarnessIntent drops, from the user lines of a CLI's conversation
// digest, the items a coding tool or another agent wrote: digests made before
// a CLI told such text apart hold them as the person's words. A list left
// with no item loses its header too.
func withoutHarnessIntent(summary string) string {
	lines := strings.SplitAfter(summary, "\n")
	out := make([]string, 0, len(lines))
	// header is where in out the header of the list being read stands, while
	// none of its items is kept.
	inUsers, header := false, -1
	closeList := func() {
		if header >= 0 {
			out = append(out[:header], out[header+1:]...)
		}
		inUsers, header = false, -1
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == digestUsersHeader:
			closeList()
			inUsers, header = true, len(out)
		case !inUsers || trimmed == "":
		case strings.HasPrefix(trimmed, "- "):
			item := strings.TrimPrefix(trimmed, "- ")
			if _, forwarded := ForwardedAgentMessage(item); forwarded || HarnessText(item) {
				continue
			}
			header = -1
		default:
			closeList()
		}
		out = append(out, line)
	}
	closeList()
	return strings.Join(out, "")
}

// withoutBlankRuns keeps at most one empty line between two lines and trims
// the text. A line that holds only spaces counts as empty.
func withoutBlankRuns(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
