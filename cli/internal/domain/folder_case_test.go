package domain

import "testing"

// Folders come to the domain in the form platform.FolderKey gives: on
// Windows C:/Users/..., with the drive in upper case and the rest as the tool
// wrote it. NTFS compares names without case, so a scope and the worktree
// roots of a case-insensitive repository do too.
func TestSessionRecordScopeComparesWindowsFoldersWithoutCase(t *testing.T) {
	git := GitRecords{CaseInsensitive: true, Worktrees: []RecordedWorktree{{Root: "C:/Users/Jane Doe/repo"}}}
	scope := git.ScopeOf()
	if !scope.CaseInsensitive {
		t.Fatal("the scope lost CaseInsensitive")
	}
	for folder, want := range map[string]bool{
		"C:/Users/Jane Doe/repo":     true,
		"C:/users/jane doe/REPO/cli": true,
		"C:/Users/Jane Doe/repo-two": false,
		"C:/Users/Jane Doe":          false,
		"D:/Users/Jane Doe/repo":     false,
	} {
		if got := scope.Holds(folder); got != want {
			t.Errorf("Holds(%q) = %v, want %v", folder, got, want)
		}
	}
	// The same folders, where case matters, are other folders.
	git.CaseInsensitive = false
	if git.ScopeOf().Holds("C:/users/jane doe/REPO/cli") {
		t.Error("a case-sensitive scope held a folder of other case")
	}
}

func TestWorktreeRootsCompareWithoutCaseOnlyWhenAsked(t *testing.T) {
	worktrees := []RecordedWorktree{{Root: "C:/Work/App"}, {Root: "C:/Work/App/.claude/worktrees/fix"}}
	insensitive, sensitive := newWorktreeRoots(worktrees, true), newWorktreeRoots(worktrees, false)
	if got := insensitive.of("C:/work/app/.CLAUDE/worktrees/FIX/pkg"); got != 1 {
		t.Errorf("of(nested, other case) = %d, want 1", got)
	}
	if got := insensitive.of("c:/WORK/app"); got != 0 {
		t.Errorf("of(root, other case) = %d, want 0", got)
	}
	if got := sensitive.of("C:/work/app"); got != -1 {
		t.Errorf("case-sensitive of(other case) = %d, want -1", got)
	}
	// A folder under a removed nested worktree is in no worktree, in any
	// case.
	gone := newWorktreeRoots([]RecordedWorktree{{Root: "C:/Work/App"}}, true)
	if got := gone.holding("C:/Work/App/.Claude/Worktrees/old/pkg"); got != -1 {
		t.Errorf("holding(removed nested worktree) = %d, want -1", got)
	}
}

func TestSegmentReportLinksAWindowsSessionToItsCommitWhateverTheCase(t *testing.T) {
	// No session printed the commit's number: it is linked by the folder its
	// command ran in and the time, which needs the folder to be found in the
	// worktree where the HEAD log says the commit was made.
	feature := RecordedWorktree{Root: "C:/Work/App-feature", Current: "feature", Made: []MadeCommit{{AtSec: segmentAt(105) / 1000, SHA: segmentSHA("a")}}}
	inputs := SegmentInputs{
		Git: GitRecords{CaseInsensitive: true, Worktrees: []RecordedWorktree{{Root: "C:/Work/App", Main: true, Current: "main"}, feature}},
		Sessions: []RecordedSession{{Provider: ProviderCodex, ID: "s", Items: []RecordedItem{
			segmentCommand("c1", "t1", 100, 110, "C:/work/app-FEATURE/cli", "ok"),
		}}},
	}
	if got := segmentCommitEntry(t, BuildSegmentReport(inputs), segmentSHA("a")).Sessions; len(got) != 1 || got[0].ID != "s" {
		t.Fatalf("links = %+v", got)
	}
	inputs.Git.CaseInsensitive = false
	if got := segmentCommitEntry(t, BuildSegmentReport(inputs), segmentSHA("a")).Sessions; len(got) != 0 {
		t.Fatalf("a case-sensitive repository linked a folder of other case: %+v", got)
	}
}

func TestSettingsNamesClashWithoutCase(t *testing.T) {
	bundle := SettingsBundle{Kind: "claude", Files: []SettingsFile{{Path: "agents/Review.md"}, {Path: "settings.json"}, {Path: "agents/review.md"}}}
	first, second, clash := SettingsNamesClashWithoutCase(bundle)
	if !clash || first != "agents/Review.md" || second != "agents/review.md" {
		t.Fatalf("clash = %q %q %v", first, second, clash)
	}
	bundle.Files = bundle.Files[:2]
	if _, _, clash := SettingsNamesClashWithoutCase(bundle); clash {
		t.Fatal("distinct names clashed")
	}
}
