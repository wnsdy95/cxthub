package domain

import (
	"slices"
	"strings"
	"testing"
)

// What the CLI sends stays within the limits, and uses the names, that the
// vectors shared with the server hold: the server refuses anything else.
func TestSharedRuleVectorsOnTheCLI(t *testing.T) {
	vectors := readSharedRuleVectors(t)
	for _, c := range vectors.SessionIDs {
		if got := ValidAnchoredSessionID(c.Value); got != c.Valid {
			t.Errorf("session identifier %q: %t, want %t", c.Value, got, c.Valid)
		}
	}
	if got := len(AnchoredCommitSubject(strings.Repeat("s", vectors.CommitSubjectBytes+1))); got != vectors.CommitSubjectBytes {
		t.Errorf("a subject is cut to %d bytes", got)
	}
	title := SessionTitle{Text: strings.Repeat("\uac00", vectors.TitleLetters+1), By: SessionTitleByTool}
	if got := len([]rune(title.masked(func(text string) string { return text }).Text)); got != vectors.TitleLetters {
		t.Errorf("a title is cut to %d letters", got)
	}
	limits := vectors.SummaryLimits
	long := slices.Repeat([]string{strings.Repeat("i", limits.ItemBytes+1)}, limits.Items+1)
	body, _ := AnchoredSummaryOf(MemoryDigest{Summary: strings.Repeat("t", limits.TextBytes+1), KeyFacts: long, OpenTasks: long})
	if len(body.Summary) != limits.TextBytes || len(body.KeyFacts) != limits.Items || len(body.OpenTasks) != limits.Items || len(body.KeyFacts[0]) != limits.ItemBytes {
		t.Errorf("a summary is cut to %d bytes, %d facts of %d bytes and %d tasks", len(body.Summary), len(body.KeyFacts), len(body.KeyFacts[0]), len(body.OpenTasks))
	}
	if AnchoredMemoryLocalCommits != vectors.MemoryLocalCommits {
		t.Errorf("a read names up to %d commits, the vectors say %d", AnchoredMemoryLocalCommits, vectors.MemoryLocalCommits)
	}
	var sent strings.Builder
	for _, report := range vectors.SessionReports {
		sent.Write(report)
	}
	for _, name := range []string{
		string(SegmentLinkPrintedNumber), string(SegmentLinkFolderAndTime), string(SegmentLinkHeldWork),
		string(SessionScopeFolder), string(SessionScopeOriginURL), string(SpawnPointToolCall), string(SpawnPointStartTime),
		string(SessionPlaceRecorded), string(SessionPlaceHeadLog), string(SessionPlaceCurrentBranch), string(SessionPlaceRemovedFolder),
		string(SessionTitleByPerson), string(SessionTitleByTool),
	} {
		if !strings.Contains(sent.String(), `"`+name+`"`) {
			t.Errorf("no vector holds the rule %q", name)
		}
	}
}
