package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"
)

const (
	// BranchCommitsRead is how many of a branch's newest commits a session is
	// told of, and BranchCommitsDetailed how many of them with their message
	// and files.
	BranchCommitsRead     = 8
	BranchCommitsDetailed = 3
	// BranchSummaryMaxText bounds what a hook tells a session of its branch,
	// with the note on the MCP tools, and HookContextMaxText all a hook gives.
	// Claude Code puts at most 10,000 characters of a hook into the
	// conversation; of a longer text it gives a short preview only. Both
	// count as TextUnits does.
	BranchSummaryMaxText = 8000
	HookContextMaxText   = 10000
)

// BranchCommit is a commit of a branch as this folder's Git tells of it.
type BranchCommit struct {
	SHA string
	// Date is the day of the commit, as 2026-12-25.
	Date    string
	Subject string
	// Body is the message under the subject.
	Body string
	// Files are the files it changed against its first parent; empty also
	// when Git could not name them.
	Files []string
}

// TextUnits is the length of a text in UTF-16 units, the characters a coding
// tool counts.
func TextUnits(text string) int {
	units := 0
	for _, letter := range text {
		units += utf16.RuneLen(letter)
	}
	return units
}

// ClipText cuts a text to at most room units, after a line or a sentence in
// its second half when there is one, else after a word, and marks the cut.
func ClipText(text string, room int) string {
	if TextUnits(text) <= room {
		return text
	}
	const mark = " …"
	room -= TextUnits(mark)
	if room <= 0 {
		return ""
	}
	end, units := 0, 0
	for index, letter := range text {
		if units += utf16.RuneLen(letter); units > room {
			end = index
			break
		}
	}
	cut := text[:end]
	at := strings.LastIndex(cut, "\n")
	for _, stop := range []string{". ", "! ", "? "} {
		at = max(at, strings.LastIndex(cut, stop)+1)
	}
	if at < len(cut)/2 {
		at = strings.LastIndex(cut, " ")
	}
	if at >= len(cut)/2 {
		cut = cut[:at]
	}
	return strings.TrimSpace(cut) + mark
}

// tableLeftOut stands where ClipAnswer left out a table.
const tableLeftOut = "(table left out)"

// ClipAnswer is ClipText for the answer of an agent. An answer that is too
// long is cut without its tables: they list what was done, mostly at its
// beginning, and what is open or was decided stands in the sentences around.
func ClipAnswer(text string, room int) string {
	if TextUnits(text) <= room {
		return text
	}
	if short := withoutTables(text); strings.Trim(strings.ReplaceAll(short, tableLeftOut, ""), " \n") != "" {
		text = short
	}
	return ClipText(text, room)
}

// tableRule is the line under a Markdown table's head.
var tableRule = regexp.MustCompile(`^\|?(?:\s*:?-+:?\s*\|)+(?:\s*:?-+:?\s*)?$`)

// withoutTables writes tableLeftOut for each Markdown table that is not
// inside a block of code.
func withoutTables(text string) string {
	lines := strings.Split(text, "\n")
	row := func(at int) bool {
		return at < len(lines) && strings.Contains(lines[at], "|") && strings.TrimSpace(lines[at]) != ""
	}
	var kept []string
	code := false
	for at := 0; at < len(lines); at++ {
		if strings.HasPrefix(strings.TrimSpace(lines[at]), "```") {
			code = !code
		}
		if code || !row(at) || at+1 == len(lines) || !tableRule.MatchString(strings.TrimSpace(lines[at+1])) {
			kept = append(kept, lines[at])
			continue
		}
		kept = append(kept, tableLeftOut)
		for at++; row(at + 1); at++ {
		}
	}
	return strings.Join(kept, "\n")
}

// foreignTextRead bounds how much of a text others wrote is read, in bytes.
// A session is given far less of it, and waits while it is read.
const foreignTextRead = 16 << 10

// readable is the beginning of a text without what a reader does not see:
// control characters, and marks that turn, hide or carry words unseen.
func readable(text string) string {
	return strings.Map(func(letter rune) rune {
		switch {
		case letter == '\n':
			return letter
		case letter == '\t':
			return ' '
		case unicode.In(letter, unicode.Zl, unicode.Zp):
			return '\n'
		case unicode.In(letter, unicode.Cc, unicode.Cf, unicode.Variation_Selector):
			return -1
		}
		return letter
	}, strings.ToValidUTF8(text[:min(len(text), foreignTextRead)], ""))
}

// reminderTag is the tag a coding tool puts around what a hook gives.
var reminderTag = regexp.MustCompile(`(?i)<(\s*/?\s*system-reminder[^>]*)>`)

// shown masks home folders (WithoutLocalPaths), and writes reminderTag in
// other brackets: as it is, it could end the place the text is given in.
func shown(text string) string {
	return reminderTag.ReplaceAllString(WithoutLocalPaths(text), "[$1]")
}

// PlainText is a text others wrote as a session is given it.
func PlainText(text string) string { return shown(readable(text)) }

// PlainLine is PlainText on one line.
func PlainLine(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(PlainText(text), "\n", " "))
}

var (
	commitComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	// commitNoise is a line that says who or what wrote the commit, not what
	// it does: a trailer, or a tool's signature.
	commitNoise = regexp.MustCompile(`(?i)^(?:(?:co-authored-by|signed-off-by|reviewed-by|claude-session|change-id|cc):.*|https://claude\.ai/code/\S*|[^\pL]*generated (?:with|by) \[.*|-{3,})$`)
)

// CommitText is the message under a commit's subject as a session is given
// it: PlainText without comments, trailers, tool signatures and empty lines.
func CommitText(message string) string {
	var lines []string
	for _, line := range strings.Split(commitComment.ReplaceAllString(readable(message), ""), "\n") {
		if line = strings.TrimSpace(line); line != "" && !commitNoise.MatchString(line) {
			lines = append(lines, line)
		}
	}
	return shown(strings.Join(lines, "\n"))
}

// FitCommitText cuts a commit's text to about room units and says whether
// anything is missing. A text with headings is not cut at its end alone: its
// first two sections, most often the problem and what was done about it,
// share the room, and the next ones follow while room is left.
func FitCommitText(text string, room int) (string, bool) {
	if TextUnits(text) <= room {
		return text, false
	}
	sections := commitSections(text)
	if len(sections) < 2 {
		return ClipText(text, room), true
	}
	const least = 120 // a section cut shorter says nothing
	var kept []string
	for index, section := range sections {
		share := room
		if index == 0 {
			share = room / 2
		} else if index > 1 && room < least {
			break
		}
		if section = ClipText(section, share); section != "" {
			kept, room = append(kept, section), room-TextUnits(section)-1
		}
	}
	return strings.Join(kept, "\n"), true
}

var commitHeading = regexp.MustCompile(`^#{1,4} `)

// commitSections splits a text before each heading that is not inside a
// block of code.
func commitSections(text string) []string {
	var sections []string
	code, start, at := false, 0, 0
	for _, line := range strings.SplitAfter(text, "\n") {
		if strings.HasPrefix(line, "```") {
			code = !code
		} else if at > start && !code && commitHeading.MatchString(line) {
			sections, start = append(sections, text[start:at-1]), at
		}
		at += len(line)
	}
	return append(sections, text[start:])
}

// CommitFiles tells in one line which files a commit changed: up to six by
// name, more as the four folders that hold the most of them. It is empty for
// a commit without files.
func CommitFiles(files []string) string {
	const (
		most, folders = 6, 4
		depth, room   = 3, 400
	)
	if len(files) == 0 {
		return ""
	}
	if len(files) <= most {
		if line := PlainLine("Files: " + strings.Join(files, ", ")); TextUnits(line) <= room {
			return line
		}
	}
	var names []string
	held := map[string]int{}
	for _, file := range files {
		parts := strings.Split(file, "/")
		parts = parts[:len(parts)-1]
		name := "(top folder)"
		if len(parts) > 0 {
			name = strings.Join(parts[:min(depth, len(parts))], "/")
		}
		if held[name]++; held[name] == 1 {
			names = append(names, name)
		}
	}
	sort.SliceStable(names, func(a, b int) bool { return held[names[a]] > held[names[b]] })
	others := ""
	if len(names) > folders {
		names, others = names[:folders], ", and others"
	}
	for index, name := range names {
		names[index] = fmt.Sprintf("%s (%d)", name, held[name])
	}
	return ClipText(PlainLine(fmt.Sprintf("Files (%d): %s", len(files), strings.Join(names, ", "))+others), room)
}
