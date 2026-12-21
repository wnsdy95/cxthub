package cli

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The timings name each step once, in the order it first ran, with its
// seconds and counts, and nothing else.
func TestSuspectedTimingsPrintStepsAndNumbersOnly(t *testing.T) {
	timings := NewSuspectedTimings()
	timings.Add("read Git", 12*time.Millisecond, 1)
	timings.Add("read a commit's files", time.Millisecond, 1)
	timings.Add("read a commit's files", 2*time.Millisecond, 1)
	var out bytes.Buffer
	timings.Write(&out)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	line := regexp.MustCompile(`^timing: [a-zA-Z' ]+ +\d+\.\d{3} s(  \(\d+(, \d+ runs)?\))?$`)
	if len(lines) != 3 || !strings.Contains(lines[1], "(2, 2 runs)") || !strings.Contains(lines[2], "whole run") {
		t.Fatalf("timings:\n%s", out.String())
	}
	for _, each := range lines {
		if !line.MatchString(each) {
			t.Fatalf("line %q", each)
		}
	}
}
