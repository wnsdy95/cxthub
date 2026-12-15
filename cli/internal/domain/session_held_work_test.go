package domain

import (
	"reflect"
	"testing"
)

// heldWrite is an item whose file-writing calls name files.
func heldWrite(id, turn string, second int64, folder string, files ...string) RecordedItem {
	item := segmentMessage(id, turn, second, folder)
	item.SetWrote(files)
	return item
}

// heldInputs is one root session in the main worktree and one commit made
// there at second 200 that no session made, changing changed.
func heldInputs(items []RecordedItem, changed ...string) SegmentInputs {
	commit := segmentCommit("a", 200)
	commit.Parents = 1
	main := segmentMain
	main.Made = []MadeCommit{{AtSec: segmentAt(200) / 1000, SHA: commit.SHA}}
	return SegmentInputs{
		Git:      GitRecords{Worktrees: []RecordedWorktree{main}, Commits: []RecordedCommit{commit}},
		Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "root", Items: items}},
		CommitFiles: func(sha string) ([]string, bool) {
			if sha != commit.SHA {
				return nil, false
			}
			return changed, true
		},
	}
}

func TestHeldWorkLinksALaterCommitThatChangedEveryFileTheSessionWrote(t *testing.T) {
	items := []RecordedItem{
		segmentMessage("p1", "t1", 100, "/work/app"),
		heldWrite("w1", "t1", 101, "/work/app", "/work/app/a.go"),
		heldWrite("w2", "t1", 102, "/work/app", "/work/app/pkg/b.go", "/tmp/notes.md"),
		segmentMessage("r1", "t1", 103, "/work/app"),
		// A later turn that wrote nothing stays after the commit.
		segmentMessage("p2", "t2", 110, "/work/app"),
		segmentMessage("r2", "t2", 111, "/work/app"),
	}
	report := BuildSegmentReport(heldInputs(items, "a.go", "pkg/b.go", "README.md"))
	session := segmentSession(t, report, "root")
	if got := segmentRanges(session); !reflect.DeepEqual(got, [][2]string{{"p1", "r1"}}) {
		t.Fatalf("segments = %v", got)
	}
	if got := session.Segments[0].Commits; !reflect.DeepEqual(got, []SegmentCommitLink{{SHA: segmentSHA("a"), Rule: SegmentLinkHeldWork}}) || !session.Segments[0].ClosesTurn {
		t.Fatalf("segment = %+v", session.Segments[0])
	}
	if session.Uncommitted == nil || session.Uncommitted.First != "p2" || session.Uncommitted.Last != "r2" {
		t.Fatalf("uncommitted = %+v", session.Uncommitted)
	}
	if report.Summary.LinkedByHeldWork != 1 || report.Summary.LinkedCommits != 1 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestHeldWorkStopsAtTheFirstTurnTheCommitDoesNotHold(t *testing.T) {
	items := []RecordedItem{
		heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go"),
		segmentMessage("p2", "t2", 110, "/work/app"),
		heldWrite("w2", "t2", 111, "/work/app", "/work/app/kept-local.go"),
		heldWrite("w3", "t3", 120, "/work/app", "/work/app/a.go"),
	}
	report := BuildSegmentReport(heldInputs(items, "a.go"))
	session := segmentSession(t, report, "root")
	if got := segmentRanges(session); !reflect.DeepEqual(got, [][2]string{{"w1", "w1"}}) {
		t.Fatalf("segments = %v", got)
	}
	if session.Uncommitted == nil || session.Uncommitted.First != "p2" || session.Uncommitted.Last != "w3" {
		t.Fatalf("uncommitted = %+v", session.Uncommitted)
	}
}

func TestHeldWorkLinksNothingItDoesNotHold(t *testing.T) {
	other := RecordedWorktree{Root: "/work/app-feature", Current: "feature"}
	cases := []struct {
		name   string
		items  []RecordedItem
		change func(*SegmentInputs)
	}{
		{name: "a file the commit did not change", items: []RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go", "/work/app/b.go")}},
		{name: "only files outside the repository", items: []RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/tmp/a.go")}},
		{name: "nothing written", items: []RecordedItem{segmentMessage("m1", "t1", 100, "/work/app")}},
		{name: "a turn that ended after the commit", items: []RecordedItem{
			heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go"), segmentMessage("m1", "t1", 200, "/work/app")}},
		{name: "a file of another worktree", items: []RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go", "/work/app-feature/a.go")},
			change: func(in *SegmentInputs) { in.Git.Worktrees = append(in.Git.Worktrees, other) }},
		{name: "a folder where worktrees are kept that holds none now", items: []RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go", "/work/app/.claude/worktrees/gone/a.go")}},
		{name: "a sub-session", items: []RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go")},
			change: func(in *SegmentInputs) { in.Sessions[0].Sub, in.Sessions[0].Parent = true, "parent" }},
		{name: "a merge", items: []RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go")},
			change: func(in *SegmentInputs) { in.Git.Commits[0].Parents = 2 }},
		{name: "files that cannot be read", items: []RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go")},
			change: func(in *SegmentInputs) { in.CommitFiles = func(string) ([]string, bool) { return nil, false } }},
		{name: "a server that does not take the rule", items: []RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go")},
			change: func(in *SegmentInputs) { in.CommitFiles = nil }},
		{name: "a commit another session made", items: []RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/work/app/a.go")},
			change: func(in *SegmentInputs) {
				in.Sessions = append(in.Sessions, RecordedSession{Provider: ProviderCodex, ID: "committer",
					Items: []RecordedItem{segmentCommand("c1", "t1", 195, 205, "/work/app", "ok")}})
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := heldInputs(tc.items, "a.go")
			if tc.change != nil {
				tc.change(&in)
			}
			report := BuildSegmentReport(in)
			session := segmentSession(t, report, "root")
			if len(session.Segments) != 0 || session.Uncommitted == nil || report.Summary.LinkedByHeldWork != 0 {
				t.Fatalf("segments = %+v, uncommitted = %+v, summary = %+v", session.Segments, session.Uncommitted, report.Summary)
			}
		})
	}
}

func TestHeldWorkStartsAfterTheSessionsLastLinkAndCanHoldSeveralSessions(t *testing.T) {
	in := heldInputs([]RecordedItem{
		segmentCommand("c1", "t1", 50, 60, "/work/app", "[main "+segmentSHA("b")[:7]+"] change b"),
		heldWrite("w1", "t2", 100, "/work/app", "/work/app/a.go"),
	}, "a.go", "b.go")
	in.Git.Commits = append(in.Git.Commits, segmentCommit("b", 55))
	in.Sessions = append(in.Sessions, RecordedSession{Provider: ProviderClaude, ID: "second",
		Items: []RecordedItem{heldWrite("s1", "u1", 150, "/work/app", "/work/app/b.go")}})
	report := BuildSegmentReport(in)
	root := segmentSession(t, report, "root")
	if got := segmentRanges(root); !reflect.DeepEqual(got, [][2]string{{"c1", "c1"}, {"w1", "w1"}}) || root.Segments[1].Commits[0].Rule != SegmentLinkHeldWork {
		t.Fatalf("root segments = %+v", root.Segments)
	}
	second := segmentSession(t, report, "second")
	if got := segmentRanges(second); !reflect.DeepEqual(got, [][2]string{{"s1", "s1"}}) {
		t.Fatalf("second segments = %v", got)
	}
	if got := segmentCommitEntry(t, report, segmentSHA("a")).Sessions; len(got) != 2 {
		t.Fatalf("sessions of the commit = %+v", got)
	}
}

func TestHeldWorkComparesFilesWithoutCaseWhereTheFileSystemDoes(t *testing.T) {
	in := heldInputs([]RecordedItem{heldWrite("w1", "t1", 100, "/work/app", "/work/app/Pkg/A.go")}, "pkg/a.go")
	if report := BuildSegmentReport(in); report.Summary.LinkedByHeldWork != 0 {
		t.Fatalf("a case-sensitive file system took Pkg/A.go for pkg/a.go")
	}
	in.Git.CaseInsensitive = true
	if report := BuildSegmentReport(in); report.Summary.LinkedByHeldWork != 1 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}
