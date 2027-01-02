package domain

import (
	"strings"
	"testing"
)

func TestMemoryExcerptKeepsEverySection(t *testing.T) {
	line := "   - a fact of the work that is worth a line\n"
	text := "1. Concepts:\n" + strings.Repeat(line, 40) + "\n2. Files:\n   1. a list inside the section\n" + strings.Repeat(line, 40) + "\n3. Errors:\n   - none\n"
	short, cut := MemoryExcerpt(text, 600)
	if !cut || len([]rune(short)) > 600 || len([]rune(short)) < 450 {
		t.Fatalf("%d characters, cut %v", len([]rune(short)), cut)
	}
	if !strings.HasPrefix(short, "1. Concepts:\n") || !strings.Contains(short, "\n\n2. Files:\n   1. a list") || !strings.HasSuffix(short, "\n\n3. Errors:\n   - none") || strings.Count(short, " …") != 2 {
		t.Fatalf("the excerpt:\n%s", short)
	}
	if same, cut := MemoryExcerpt("short", 600); cut || same != "short" {
		t.Fatalf("a short one: %q %v", same, cut)
	}
	for _, room := range []int{0, 1, 2, 3, 10, 50} {
		for _, text := range []string{text, strings.Repeat("\u00e9", 80), strings.Repeat("1. a\n", 40)} {
			if short, cut := MemoryExcerpt(text, room); !cut || len([]rune(short)) > room {
				t.Fatalf("room %d: %d characters: %q", room, len([]rune(short)), short)
			}
		}
	}
}
