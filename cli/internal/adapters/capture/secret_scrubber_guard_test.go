package capture

import (
	"strings"
	"testing"
)

// maskStringPlain is maskString's standard tier without the checks that keep
// an expression off text it cannot match.
func maskStringPlain(s string) string {
	for _, p := range scrubStandardPatterns {
		s = p.re.ReplaceAllString(s, p.repl)
	}
	return s
}

// The bearer and URL password patterns are checked for their text before
// they run, and the checks change nothing the patterns write.
func TestMaskStringChecksWriteWhatThePlainPatternsWrite(t *testing.T) {
	checked := 0
	for _, need := range scrubStandardNeeds {
		if need != nil {
			checked++
		}
	}
	if checked != 2 {
		t.Fatalf("%d standard patterns have a check, want 2", checked)
	}
	pieces := []string{"Bearer ", "bearer\t", "BEARER ", "BeArEr", "beare", "https://", "postgres://app:", "://", "app:", "@host", "@",
		"Authorization: ", suspectedTestValue("p", 20), suspectedTestValue("q", 8), " ", "\n", ":", "/", "x", "é"}
	var seed uint32 = 7
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>8) % n
	}
	for round := 0; round < 20000; round++ {
		var b strings.Builder
		for range 1 + next(10) {
			b.WriteString(pieces[next(len(pieces))])
		}
		text := b.String()
		if got, want := maskString(text, ScrubStandard), maskStringPlain(text); got != want {
			t.Fatalf("%q: %q, the plain patterns %q", text, got, want)
		}
	}
}
