package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

// The server takes what the vectors shared with the CLI hold, up to the
// limits they name and not past them.
func TestSharedRuleVectorsOnTheServer(t *testing.T) {
	vectors := readSharedRuleVectors(t)
	for _, c := range vectors.SessionIDs {
		if got := AcceptsAnchoredSessionID(c.Value); got != c.Valid {
			t.Errorf("session identifier %q: %t, want %t", c.Value, got, c.Valid)
		}
	}
	report := func(index int) AnchoredSessionBody {
		var body AnchoredSessionBody
		if err := json.Unmarshal(vectors.SessionReports[index], &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	for index := range vectors.SessionReports {
		if err := report(index).Validate(); err != nil {
			t.Errorf("report %d: %v", index+1, err)
		}
	}
	for more, valid := range map[int]bool{0: true, 1: false} {
		body := report(0)
		body.Segments[0].Commits[0].Subject = strings.Repeat("s", vectors.CommitSubjectBytes+more)
		if err := body.Validate(); (err == nil) != valid {
			t.Errorf("a subject of the limit and %d: %v", more, err)
		}

		body = report(0)
		body.Title.Text = strings.Repeat("\uac00", vectors.TitleLetters+more)
		if err := body.Validate(); (err == nil) != valid {
			t.Errorf("a title of the limit and %d: %v", more, err)
		}

		limits := vectors.SummaryLimits
		items := func(n, bytes int) []string {
			out := make([]string, n)
			for i := range out {
				out[i] = strings.Repeat("i", bytes)
			}
			return out
		}
		for name, summary := range map[string]AnchoredSummaryBody{
			"text":  {Summary: strings.Repeat("t", limits.TextBytes+more)},
			"facts": {KeyFacts: items(limits.Items+more, 1)},
			"tasks": {OpenTasks: items(limits.Items+more, 1)},
			"item":  {KeyFacts: items(1, limits.ItemBytes+more)},
		} {
			if err := summary.Validate(); (err == nil) != valid {
				t.Errorf("summary %s of the limit and %d: %v", name, more, err)
			}
		}
	}
	if AnchoredMemoryLocalCommits != vectors.MemoryLocalCommits {
		t.Errorf("a read takes %d commits, the vectors say %d", AnchoredMemoryLocalCommits, vectors.MemoryLocalCommits)
	}
	var usage AnchoredSessionUsage
	if err := json.Unmarshal(vectors.SessionUsage, &usage); err != nil {
		t.Fatal(err)
	}
	if err := usage.Validate(); err != nil {
		t.Error(err)
	}
}
