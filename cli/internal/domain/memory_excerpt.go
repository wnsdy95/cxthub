package domain

import (
	"slices"
	"strings"
	"unicode"
)

// MemoryExcerpt shortens a tool's memory to at most room characters. It is
// written in numbered sections, and the last ones say as much as the first, so
// each of them keeps its beginning: the short ones whole, and the long ones as
// much as each other. It says whether anything was left out.
func MemoryExcerpt(text string, room int) (string, bool) {
	if len([]rune(text)) <= room {
		return text, false
	}
	var sections [][]rune
	var section strings.Builder
	ends := func() {
		if whole := strings.TrimRight(section.String(), " \t\r\n"); whole != "" {
			sections = append(sections, []rune(whole))
		}
		section.Reset()
	}
	depth := -1
	for _, line := range strings.SplitAfter(text, "\n") {
		if indent, _, ok := numberedLine(line); ok && (depth < 0 || indent <= depth) {
			ends()
			depth = indent
		}
		section.WriteString(line)
	}
	ends()
	// Two line breaks stand between two sections.
	left := room - 2*(len(sections)-1)
	if left < len(sections) {
		return clippedRunes([]rune(text), room), true
	}
	order := make([]int, len(sections))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(a, b int) int { return len(sections[a]) - len(sections[b]) })
	kept := make([]string, len(sections))
	for done, index := range order {
		share := left / (len(sections) - done)
		if len(sections[index]) > share {
			kept[index] = clippedRunes(sections[index], share)
			left -= share
			continue
		}
		kept[index] = string(sections[index])
		left -= len(sections[index])
	}
	return strings.Join(kept, "\n\n"), true
}

// clippedRunes returns the beginning of a text that is longer than room, with
// a sign that it goes on: up to the end of a line or a word where one ends in
// the last third.
func clippedRunes(text []rune, room int) string {
	if room < 2 {
		return string(text[:max(room, 0)])
	}
	end := room - 2
	for _, ends := range []func(rune) bool{func(r rune) bool { return r == '\n' }, unicode.IsSpace} {
		at := end
		for at > end*2/3 && !ends(text[at]) {
			at--
		}
		if at > end*2/3 {
			end = at
			break
		}
	}
	return strings.TrimRightFunc(string(text[:end]), unicode.IsSpace) + " …"
}
