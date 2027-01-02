package domain

import (
	"fmt"
	"strings"
	"testing"
)

func TestTextUnitsCountsAsTheToolDoes(t *testing.T) {
	// Three letters, two Hangul syllables and a character outside the basic
	// plane, which takes two.
	if got := TextUnits("abc\uac00\ub098\U0001f600"); got != 7 {
		t.Fatalf("%d units", got)
	}
}

func TestClipTextCutsAtALineASentenceOrAWord(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		room int
		want string
	}{
		"a text that fits":        {"One. Two.", 9, "One. Two."},
		"at a sentence":           {"The parser is in. It reads TOML files.", 30, "The parser is in. \u2026"},
		"at a line":               {"The parser is in\nIt reads TOML files", 30, "The parser is in \u2026"},
		"at a word":               {"A. The parser reads all the TOML files", 30, "A. The parser reads all the \u2026"},
		"inside a long word":      {strings.Repeat("a", 40), 12, strings.Repeat("a", 10) + " \u2026"},
		"Hangul, a unit a letter": {strings.Repeat("\uac00", 40), 12, strings.Repeat("\uac00", 10) + " \u2026"},
		"no room":                 {"The parser", 2, ""},
	} {
		if got := ClipText(c.text, c.room); got != c.want || TextUnits(got) > c.room {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A commit's message is given without what says who or what wrote it.
func TestCommitTextKeepsWhatTheCommitDoes(t *testing.T) {
	message := "## Problem\n<!-- say what\nwas wrong -->\nTables in /home/alex/app were\x1b[0m not read.\n\n\n" +
		"- Reviewed-by-hand lists stay\n\t- so does this\n---\n" +
		"\U0001f916 Generated with [A Tool](https://example.com)\n\nhttps://claude.ai/code/session_1\n" +
		"Co-Authored-By: A Tool <tool@example.com>\nSigned-off-by: Mina <mina@example.com>\nClaude-Session: https://claude.ai/code/session_1\n"
	if got, want := CommitText(message), "## Problem\nTables in ~/app were[0m not read.\n- Reviewed-by-hand lists stay\n- so does this"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

// A session waits while a message is read: of a huge one only the beginning
// is, up to a whole letter.
func TestCommitTextReadsTheBeginningOfAHugeMessage(t *testing.T) {
	text := CommitText("a" + strings.Repeat("\uac00", 1<<20))
	if len(text) > 16<<10 || len(text) < 15<<10 || strings.Trim(text, "a\uac00") != "" {
		t.Fatalf("%d bytes", len(text))
	}
	if line := PlainLine(strings.Repeat("in /home/alex/app ", 1<<16)); len(line) > 16<<10 || strings.Contains(line, "alex") {
		t.Fatalf("a line of %d bytes", len(line))
	}
}

// An answer that is too long loses its tables first; one that fits keeps them,
// and so does a block of code or a line with a |.
func TestClipAnswerLeavesTablesOutOfALongAnswer(t *testing.T) {
	table := "| Commit | What |\n| --- | :---: |\n| `a1b2c3d` | the parser |\n| `b2c3d4e` | its tests |"
	sentences := strings.Repeat("A sentence of the answer. ", 20)
	for name, c := range map[string]struct {
		text string
		room int
		want string
	}{
		"fits":               {"Done.\n\n" + table, 200, "Done.\n\n" + table},
		"first":              {table + "\n\nThe limit waits for your yes.", 80, "(table left out)\n\nThe limit waits for your yes."},
		"between":            {"Done:\n" + table + "\nOpen: the limit.", 60, "Done:\n(table left out)\nOpen: the limit."},
		"no outer lines":     {"a | b\n--- | ---\n1 | 2\n\nOpen: the limit.", 36, "(table left out)\n\nOpen: the limit."},
		"two":                {table + "\n\n" + table + "\n\nOpen.", 60, "(table left out)\n\n(table left out)\n\nOpen."},
		"indented":           {"- Done:\n  " + strings.ReplaceAll(table, "\n", "\n  ") + "\n- Open.", 40, "- Done:\n(table left out)\n- Open."},
		"nothing else":       {table, 40, ClipText(table, 40)},
		"a pipe, no table":   {"Run `a | b`.\n" + sentences, 60, ClipText("Run `a | b`.\n"+sentences, 60)},
		"a rule, no table":   {"Title\n---\n" + sentences, 60, ClipText("Title\n---\n"+sentences, 60)},
		"in a block":         {"```\n" + table + "\n```\n" + sentences, 90, ClipText("```\n"+table+"\n```\n"+sentences, 90)},
		"still too long":     {table + "\n" + sentences, 90, ClipText("(table left out)\n"+sentences, 90)},
		"no room":            {table + "\nOpen.", 2, ""},
		"a table at its end": {"Open: the limit.\n" + table, 60, "Open: the limit.\n(table left out)"},
	} {
		if got := ClipAnswer(c.text, c.room); got != c.want || TextUnits(got) > c.room {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Of a message in parts the first two share the room, whatever comes first
// in it; a message without parts is cut at its end.
func TestFitCommitTextGivesTheFirstTwoParts(t *testing.T) {
	problem, solution := "## Problem\n"+strings.Repeat("It was slow. ", 50), "## Solution\n"+strings.Repeat("It reads once. ", 50)
	code := "\n```\n# a comment, no heading\n```"
	if got, cut := FitCommitText("Short.", 900); got != "Short." || cut {
		t.Fatalf("a text that fits: %q %v", got, cut)
	}
	got, cut := FitCommitText(problem+"\n"+solution+"\n## Checks\nAll passed.", 600)
	if first, second, ok := strings.Cut(got, "\n## Solution\n"); !cut || !ok || TextUnits(got) > 600 || TextUnits(first) < 250 || TextUnits(second) < 200 || strings.Contains(got, "Checks") {
		t.Fatalf("two long parts: %v, %d units:\n%s", cut, TextUnits(got), got)
	}
	// What a short first part leaves goes to the next ones.
	got, cut = FitCommitText("## Problem\nIt was slow."+code+"\n## Solution\nIt reads once.\n## Checks\n"+strings.Repeat("One more passed. ", 60), 600)
	if !cut || !strings.HasPrefix(got, "## Problem\nIt was slow."+code+"\n## Solution\nIt reads once.\n## Checks\nOne more passed.") || TextUnits(got) > 600 || TextUnits(got) < 500 {
		t.Fatalf("short parts: %v, %d units:\n%s", cut, TextUnits(got), got)
	}
	if got, cut := FitCommitText(strings.Repeat("No parts here. ", 100), 300); !cut || TextUnits(got) > 300 || TextUnits(got) < 200 {
		t.Fatalf("a text without parts: %v %q", cut, got)
	}
}

func TestCommitFilesNamesFewFilesAndTheFoldersOfMany(t *testing.T) {
	if got := CommitFiles(nil); got != "" {
		t.Fatalf("no files: %q", got)
	}
	if got, want := CommitFiles([]string{"parser.go", "docs/a b.md"}), "Files: parser.go, docs/a b.md"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	files := []string{"README.md"}
	for folder, count := range []int{1, 5, 2, 3, 1} {
		for file := range count {
			files = append(files, fmt.Sprintf("src/app/part%d/deep/file%d.go", folder, file))
		}
	}
	if got, want := CommitFiles(files), "Files (13): src/app/part1 (5), src/app/part3 (3), src/app/part2 (2), (top folder) (1), and others"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	if got := CommitFiles([]string{strings.Repeat("long/", 200) + "a.go", "b.go"}); TextUnits(got) > 400 || !strings.HasPrefix(got, "Files (2): long/long/long (1)") {
		t.Fatalf("a long name: %q", got)
	}
}
