package domain

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// All records below are synthetic. Times are milliseconds on an arbitrary day.
const segmentDay = int64(1_800_000_000_000)

func segmentSHA(letter string) string { return strings.Repeat(letter, 40) }

func segmentAt(seconds int64) int64 { return segmentDay + seconds*1000 }

// segmentCommit is a commit object created at the given second.
func segmentCommit(letter string, second int64) RecordedCommit {
	return RecordedCommit{SHA: segmentSHA(letter), CreatedSec: segmentAt(second) / 1000, AuthoredSec: segmentAt(second) / 1000, AuthorEmail: "dev@example.test", Subject: "change " + letter}
}

// segmentCommand is an item that completes a shell command running from start
// to end, printing the given text.
func segmentCommand(id, turn string, start, end int64, folder, output string) RecordedItem {
	return RecordedItem{ID: id, Turn: turn, AtMs: segmentAt(end), Folder: folder, Commands: []RecordedCommand{{
		StartedMs: segmentAt(start), EndedMs: segmentAt(end), Folder: folder, Tokens: CommitNumberTokens(output),
	}}}
}

func segmentMessage(id, turn string, second int64, folder string) RecordedItem {
	return RecordedItem{ID: id, Turn: turn, AtMs: segmentAt(second), Folder: folder}
}

func segmentSession(t *testing.T, report SegmentReport, id string) SegmentedSession {
	t.Helper()
	for _, session := range report.Sessions {
		if session.ID == id {
			return session
		}
	}
	t.Fatalf("session %q is not in the report", id)
	return SegmentedSession{}
}

func segmentCommitEntry(t *testing.T, report SegmentReport, sha string) SegmentCommit {
	t.Helper()
	for _, commit := range report.Commits {
		if commit.SHA == sha {
			return commit
		}
	}
	t.Fatalf("commit %s is not in the report", sha[:7])
	return SegmentCommit{}
}

func segmentRanges(session SegmentedSession) [][2]string {
	var out [][2]string
	for _, segment := range session.Segments {
		out = append(out, [2]string{segment.First, segment.Last})
	}
	return out
}

var segmentMain = RecordedWorktree{Root: "/work/app", Main: true, Current: "main"}

// commitNumberTokensPlain reads every character.
func commitNumberTokensPlain(text string) []string {
	var tokens []string
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(word) >= 7 && len(word) <= 40 && strings.Trim(word, "0123456789abcdef") == "" && !slices.Contains(tokens, word) {
			tokens = append(tokens, word)
		}
	}
	return tokens
}

func TestCommitNumberTokensFindsWhatReadingEveryCharacterFinds(t *testing.T) {
	random := rand.New(rand.NewSource(2))
	pieces := []string{"abc", "1234", "0f", "abcdef0", "g", "_", " ", "\n", "é", "…", "٣", "-", "A", "\xff", "0123456789abcdef0123456789abcdef"}
	held := 0
	for range 100000 {
		var b strings.Builder
		for range random.Intn(14) {
			b.WriteString(pieces[random.Intn(len(pieces))])
		}
		got, want := CommitNumberTokens(b.String()), commitNumberTokensPlain(b.String())
		if held += len(want); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: %q, want %q", b.String(), got, want)
		}
	}
	if held == 0 {
		t.Fatal("no text held a token")
	}
}

func TestCommitNumberTokens(t *testing.T) {
	text := "[main abc1234] change\n" +
		"def5678 at line start\tabc1234 again\n" +
		"too short abc123, upper ABCDEF1, mixed abc12g4, glued xabc1234 abc1234_\n" +
		strings.Repeat("a", 40) + " " + strings.Repeat("b", 41) + "\n" +
		"range 1111111..2222222 é3333333 …4444444"
	got := CommitNumberTokens(text)
	want := []string{"abc1234", "def5678", strings.Repeat("a", 40), "1111111", "2222222", "4444444"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens = %q, want %q", got, want)
	}
	if got := CommitNumberTokens(""); got != nil {
		t.Fatalf("empty text gave %q", got)
	}
}

func TestSegmentLinksAPrintedCommitNumberWithinTheCommandTime(t *testing.T) {
	for _, tc := range []struct {
		name    string
		created int64
		linked  bool
	}{
		{"two seconds before the command started", 98, true},
		{"earlier than the slack before", 97, false},
		{"while the command ran", 105, true},
		{"three seconds after the command ended", 113, true},
		{"later than the slack after", 114, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := BuildSegmentReport(SegmentInputs{
				Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", tc.created)}},
				Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "s1", Scope: SessionScopeFolder, Items: []RecordedItem{
					segmentMessage("m1", "t1", 90, "/work/app"),
					segmentCommand("m2", "t1", 100, 110, "/work/app", "[main aaaaaaa] change a"),
				}}},
			})
			session := segmentSession(t, report, "s1")
			if tc.linked != (len(session.Segments) == 1) {
				t.Fatalf("segments = %+v, want linked=%v", session.Segments, tc.linked)
			}
			if !tc.linked {
				if session.Uncommitted == nil || session.Uncommitted.Records != 2 {
					t.Fatalf("an unlinked session keeps every record uncommitted: %+v", session.Uncommitted)
				}
				return
			}
			want := []SegmentCommitLink{{SHA: segmentSHA("a"), Rule: SegmentLinkPrintedNumber}}
			if !reflect.DeepEqual(session.Segments[0].Commits, want) {
				t.Fatalf("commit links = %+v", session.Segments[0].Commits)
			}
		})
	}
}

func TestSegmentPrintedNumberMustBeAPrefixOfTheCommit(t *testing.T) {
	// Same seven leading digits, different commit: the longer printed number
	// decides.
	near := RecordedCommit{SHA: "aaaaaaa" + strings.Repeat("0", 33), CreatedSec: segmentAt(105) / 1000}
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 105), near}},
		Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "s1", Items: []RecordedItem{
			segmentCommand("m1", "t1", 100, 110, "/work/app", "created aaaaaaa0"),
		}}},
	})
	links := segmentSession(t, report, "s1").Segments[0].Commits
	if len(links) != 1 || links[0].SHA != near.SHA {
		t.Fatalf("links = %+v", links)
	}
}

// segmentShell is a command whose own text the tool recorded.
func segmentShell(id, turn string, start, end int64, folder, text, output string) RecordedItem {
	item := segmentCommand(id, turn, start, end, folder, output)
	item.Commands[0].ReadText(text)
	return item
}

func TestSegmentFallbackLinksACommitNobodyPrintedByFolderAndTime(t *testing.T) {
	linked := RecordedWorktree{Root: "/work/app-feature", Current: "feature", Made: []MadeCommit{{AtSec: segmentAt(105) / 1000, SHA: segmentSHA("a")}}}
	sessions := []RecordedSession{
		{Provider: ProviderCodex, ID: "in-folder", Items: []RecordedItem{segmentCommand("i1", "t1", 100, 110, "/work/app-feature/pkg", "ok")}},
		// The tool recorded the main checkout, but the command's text ran
		// it in the worktree where the commit was made.
		{Provider: ProviderClaude, ID: "other-folder", Items: []RecordedItem{segmentShell("o1", "t1", 100, 110, "/work/app", "cd /work/app-feature/pkg && go test ./...", "ok")}},
		{Provider: ProviderClaude, ID: "stayed-elsewhere", Items: []RecordedItem{segmentShell("e1", "t1", 100, 110, "/work/app", "go test ./...", "ok")}},
		// The other way round: recorded in the worktree, run elsewhere.
		{Provider: ProviderClaude, ID: "left-folder", Items: []RecordedItem{segmentShell("l1", "t1", 100, 110, "/work/app-feature", "cd /tmp/scratch && sqlite3 -readonly db 'SELECT 1'", "1")}},
		{Provider: ProviderCodex, ID: "other-time", Items: []RecordedItem{segmentCommand("x1", "t1", 200, 210, "/work/app-feature", "ok")}},
	}
	report := BuildSegmentReport(SegmentInputs{
		Git:      GitRecords{Worktrees: []RecordedWorktree{segmentMain, linked}, Commits: []RecordedCommit{segmentCommit("a", 105)}},
		Sessions: sessions,
	})
	got := segmentCommitEntry(t, report, segmentSHA("a")).Sessions
	want := []SegmentCommitSession{
		{Provider: ProviderClaude, ID: "other-folder", Rule: SegmentLinkFolderAndTime},
		{Provider: ProviderCodex, ID: "in-folder", Rule: SegmentLinkFolderAndTime},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback links = %+v", got)
	}
	if report.Summary.LinkedByFolderAndTime != 1 || report.Summary.LinkedByPrintedNumber != 0 || report.Summary.HeadLogCommits != 1 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestSegmentFallbackReadsTheFolderACommandsTextNames(t *testing.T) {
	worktree := RecordedWorktree{Root: "/work/app-feature", Current: "feature", Made: []MadeCommit{{AtSec: segmentAt(105) / 1000, SHA: segmentSHA("a")}}}
	for _, tc := range []struct {
		name, folder, text string
		linked             bool
	}{
		{"cd into the worktree", "/work/app", "cd /work/app-feature && git add -A && git commit -q -F - <<'EOF'\nchange a\nEOF", true},
		{"a relative cd", "/work/app/pkg", "cd ../../app-feature; git commit -q -F msg", true},
		{"git -C", "/work/app", "git -C ../app-feature commit -q -m 'change a'", true},
		{"a variable set to a literal", "/work/app", "WT=/work/app-feature\ncd \"$WT\" && git commit -q -m 'change a'", true},
		{"a folder the text does not spell out", "/work/app-feature", "cd \"$(mktemp -d)\" && git init -q && git commit -q -m 'change a'", false},
		// A git commit in a folder the text does not name gives the
		// commit's subject: it made the commit, wherever it was.
		{"a variable the text did not set, with the commit's subject", "/work/app", "cd $WT && git commit -q -m 'change a'", true},
		{"a variable the text did not set, with another subject", "/work/app", "cd $WT && git commit -q -m 'change b'", false},
		{"cd - back to the worktree", "/work/app-feature/pkg", "cd /tmp/scratch && python3 gen.py; cd - >/dev/null && git commit -q -F msg", true},
		{"popd back to the worktree", "/work/app-feature", "pushd /tmp/scratch && python3 gen.py && popd && git commit -q -F msg", true},
		{"the top of the worktree", "/work/app-feature/pkg", "cd \"$(git rev-parse --show-toplevel)\" && git commit -q -F msg", true},
		{"a function body does not run", "/work/app", "function wt {\n  cd /work/app-feature\n}\nsleep 8; ls", false},
		{"a command that stayed in the main checkout", "/work/app", "git status --short", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := BuildSegmentReport(SegmentInputs{
				Git:      GitRecords{Worktrees: []RecordedWorktree{segmentMain, worktree}, Commits: []RecordedCommit{segmentCommit("a", 105)}},
				Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "s1", Items: []RecordedItem{segmentShell("m1", "t1", 100, 110, tc.folder, tc.text, "")}}},
			})
			got := segmentCommitEntry(t, report, segmentSHA("a")).Sessions
			if tc.linked != (len(got) == 1) || (tc.linked && got[0].Rule != SegmentLinkFolderAndTime) {
				t.Fatalf("links = %+v, want linked=%v", got, tc.linked)
			}
		})
	}
}

func TestSegmentFallbackPrefersTheCommandThatCommittedInTheWorktree(t *testing.T) {
	worktree := RecordedWorktree{Root: "/work/app-feature", Current: "feature", Made: []MadeCommit{{AtSec: segmentAt(105) / 1000, SHA: segmentSHA("a")}}}
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain, worktree}, Commits: []RecordedCommit{segmentCommit("a", 105)}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "committer", Items: []RecordedItem{segmentShell("c1", "t1", 104, 106, "/work/app", "cd /work/app-feature && git commit -q -m 'change a'", "")}},
			{Provider: ProviderClaude, ID: "reader", Items: []RecordedItem{segmentShell("r1", "t1", 100, 110, "/work/app", "cd /work/app-feature && go test ./...", "ok")}},
			// A commit with another subject is not this one.
			{Provider: ProviderClaude, ID: "other-subject", Items: []RecordedItem{segmentShell("o1", "t1", 100, 110, "/work/app-feature", "git commit -q -m 'something else'", "")}},
		},
	})
	got := segmentCommitEntry(t, report, segmentSHA("a")).Sessions
	if want := []SegmentCommitSession{{Provider: ProviderClaude, ID: "committer", Rule: SegmentLinkFolderAndTime}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("links = %+v", got)
	}
}

func TestSegmentFallbackIsNotUsedForACommitASessionPrinted(t *testing.T) {
	worktree := segmentMain
	worktree.Made = []MadeCommit{{AtSec: segmentAt(105) / 1000, SHA: segmentSHA("a")}}
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{worktree}, Commits: []RecordedCommit{segmentCommit("a", 105)}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "printed", Items: []RecordedItem{segmentCommand("p1", "t1", 100, 110, "/elsewhere", "aaaaaaa")}},
			{Provider: ProviderClaude, ID: "only-running", Items: []RecordedItem{segmentCommand("r1", "t1", 100, 110, "/work/app", "tests passed")}},
		},
	})
	got := segmentCommitEntry(t, report, segmentSHA("a")).Sessions
	want := []SegmentCommitSession{{Provider: ProviderClaude, ID: "printed", Rule: SegmentLinkPrintedNumber}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("links = %+v", got)
	}
	if len(segmentSession(t, report, "only-running").Segments) != 0 {
		t.Fatal("a session that only ran in the folder must not be linked once another session printed the commit")
	}
}

// segmentQuiet is a commit object no HEAD log records, made at the given
// second with the given subject and number of parents.
func segmentQuiet(letter string, second int64, subject string, parents int) RecordedCommit {
	commit := segmentCommit(letter, second)
	commit.Subject, commit.Parents = subject, parents
	return commit
}

func TestSegmentLinksACommitWhoseWorktreeIsGone(t *testing.T) {
	quiet := func(id, folder, text string, start, end int64) RecordedSession {
		return RecordedSession{Provider: ProviderClaude, ID: id, Sub: true, Items: []RecordedItem{segmentShell(id+"-1", "t1", start, end, folder, text, "")}}
	}
	links := func(report SegmentReport) map[string][]string {
		out := map[string][]string{}
		for _, commit := range report.Commits {
			for _, session := range commit.Sessions {
				if session.Rule != SegmentLinkFolderAndTime {
					t.Fatalf("commit %s linked by %s", commit.SHA[:7], session.Rule)
				}
				out[commit.SHA[:1]] = append(out[commit.SHA[:1]], session.ID)
			}
		}
		return out
	}
	for _, tc := range []struct {
		name     string
		commits  []RecordedCommit
		sessions []RecordedSession
		want     map[string][]string
	}{
		{"a worktree inside the checkout, removed since",
			[]RecordedCommit{segmentQuiet("a", 105, "change a", 1)},
			[]RecordedSession{quiet("s1", "/work/app", "cd /work/app/.claude/worktrees/w1 && git commit -q -F - <<'EOF'\nchange a\n\nThe body.\nEOF", 104, 106)},
			map[string][]string{"a": {"s1"}}},
		{"a worktree elsewhere, with the message in a file",
			[]RecordedCommit{segmentQuiet("a", 105, "change a", 1)},
			[]RecordedSession{quiet("s1", "/work/app", "cat > /tmp/scratch/msg <<'EOF'\nchange a\nEOF\nWT=/tmp/scratch/wt; git -C $WT add -A && git -C $WT commit -q -F /tmp/scratch/msg", 104, 106)},
			map[string][]string{"a": {"s1"}}},
		{"a message the text does not give",
			[]RecordedCommit{segmentQuiet("a", 105, "change a", 1)},
			[]RecordedSession{quiet("s1", "/work/app", "cd /tmp/w1 && git commit -q -F ../msg", 104, 106)},
			map[string][]string{}},
		{"a folder the text does not name, with the commit's subject",
			[]RecordedCommit{segmentQuiet("a", 105, "change a", 1)},
			[]RecordedSession{quiet("s1", "/work/app", "cd \"$WT\" && git commit -q -m 'change a'", 104, 106)},
			map[string][]string{"a": {"s1"}}},
		{"a merge with Git's own message",
			[]RecordedCommit{segmentQuiet("m", 105, "Merge branch 'topic' into integration", 2), segmentQuiet("n", 105, "Merge branch 'other'", 2)},
			[]RecordedSession{quiet("s1", "/work/app", "cd /tmp/w1 && git merge -q --no-ff topic", 104, 106)},
			map[string][]string{"m": {"s1"}}},
		{"two sessions at the same time: the subjects decide",
			[]RecordedCommit{segmentQuiet("a", 105, "change a", 1), segmentQuiet("b", 105, "change b", 1)},
			[]RecordedSession{
				quiet("s1", "/work/app", "cd /tmp/w1 && git commit -q -m 'change a'", 104, 106),
				quiet("s2", "/work/app", "cd /tmp/w2 && git commit -q -m 'change b'", 103, 107),
			},
			map[string][]string{"a": {"s1"}, "b": {"s2"}}},
		{"two sessions giving the same subject at the same time",
			[]RecordedCommit{segmentQuiet("a", 105, "change a", 1)},
			[]RecordedSession{
				quiet("s1", "/work/app", "cd /tmp/w1 && git commit -q -m 'change a'", 104, 106),
				quiet("s2", "/work/app", "cd /tmp/w2 && git commit -q -m 'change a'", 103, 107),
			},
			map[string][]string{}},
		{"more commits of the subject than the command makes",
			[]RecordedCommit{segmentQuiet("a", 105, "wip", 1), segmentQuiet("b", 106, "wip", 1)},
			[]RecordedSession{quiet("s1", "/work/app", "cd /tmp/w1 && git commit -q -m wip", 104, 107)},
			map[string][]string{}},
		{"as many commits of the subject as the command makes",
			[]RecordedCommit{segmentQuiet("a", 105, "wip", 1), segmentQuiet("b", 106, "wip", 1)},
			[]RecordedSession{quiet("s1", "/work/app", "cd /tmp/w1 && git commit -q -m wip && cd /tmp/w2 && git commit -q -m wip", 104, 107)},
			map[string][]string{"a": {"s1"}, "b": {"s1"}}},
		{"a merge with a message makes only a merge commit",
			[]RecordedCommit{segmentQuiet("a", 105, "Merge topic", 1), segmentQuiet("m", 105, "Merge topic", 2)},
			[]RecordedSession{quiet("s1", "/work/app", "cd /tmp/w1 && git merge -q -m 'Merge topic' topic", 104, 106)},
			map[string][]string{"m": {"s1"}}},
		{"commands that make no commit of their own",
			[]RecordedCommit{segmentQuiet("a", 105, "change a", 1), segmentQuiet("w", 105, "WIP on topic: 1234567 change", 2)},
			[]RecordedSession{quiet("s1", "/work/app", "cd /tmp/w1 && git stash -q && git rebase -q main && git merge --ff-only main", 104, 106)},
			map[string][]string{}},
		{"a command at another time",
			[]RecordedCommit{segmentQuiet("a", 105, "change a", 1)},
			[]RecordedSession{quiet("s1", "/work/app", "cd /tmp/w1 && git commit -q -m 'change a'", 200, 210)},
			map[string][]string{}},
		{"a repository the text made",
			[]RecordedCommit{segmentQuiet("a", 105, "change a", 1)},
			[]RecordedSession{quiet("s1", "/work/app", "cd \"$(mktemp -d)\" && git init -q && git commit -q -m 'change a'", 104, 106)},
			map[string][]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := BuildSegmentReport(SegmentInputs{Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: tc.commits}, Sessions: tc.sessions})
			if got := links(report); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("links = %v, want %v", got, tc.want)
			}
			if report.Summary.LinkedByFolderAndTime != len(tc.want) || report.Summary.HeadLogCommits != 0 {
				t.Fatalf("summary = %+v", report.Summary)
			}
		})
	}
}

// segmentLinkIDs lists the sessions a commit is linked to, with their rules.
func segmentLinkIDs(report SegmentReport, sha string) []string {
	for _, commit := range report.Commits {
		if commit.SHA == sha {
			var ids []string
			for _, session := range commit.Sessions {
				ids = append(ids, session.ID+"/"+string(session.Rule))
			}
			return ids
		}
	}
	return nil
}

// Each case is a commit no session made, made while a session ran a
// commit-making command: the commit stays without a session.
func TestSegmentGoneWorktreeFallbackLeavesOthersCommitsAlone(t *testing.T) {
	logged := func(worktree RecordedWorktree, commits ...RecordedCommit) RecordedWorktree {
		for _, commit := range commits {
			worktree.Made = append(worktree.Made, MadeCommit{AtSec: commit.CreatedSec, SHA: commit.SHA})
		}
		return worktree
	}
	theirs := segmentQuiet("h", 106, "docs: a teammate's change", 1)
	theirs.AuthorEmail = "human@example.test"
	for _, tc := range []struct {
		name      string
		worktrees []RecordedWorktree
		commits   []RecordedCommit
		command   RecordedItem
	}{
		{"the session committed in a worktree that still exists, without its message in the text",
			[]RecordedWorktree{logged(segmentMain, segmentQuiet("a", 105, "fix: my change", 1))},
			[]RecordedCommit{segmentQuiet("a", 105, "fix: my change", 1), theirs},
			segmentShell("c1", "t1", 104, 108, "/work/app", "git add -A && git commit -q -F /tmp/msg && git push -q", "")},
		{"the session's commit made nothing",
			[]RecordedWorktree{segmentMain},
			[]RecordedCommit{theirs},
			segmentShell("c1", "t1", 104, 108, "/work/app", "cd /tmp/agent-wt && git commit -q -F ../msg", "nothing to commit, working tree clean")},
		{"a cherry-pick, a revert and am give no message",
			[]RecordedWorktree{segmentMain},
			[]RecordedCommit{theirs, segmentQuiet("y", 500, "feat: someone else's second", 1)},
			segmentShell("c1", "t1", 100, 900, "/work/app", "cd /tmp/w1 && git cherry-pick oooooooo && git revert -q pppppppp && git am -q < x.mbox && go test ./...", "ok")},
		{"the session printed its own commit of that subject",
			[]RecordedWorktree{segmentMain},
			[]RecordedCommit{segmentQuiet("a", 105, "wip", 1), segmentQuiet("h", 106, "wip", 1)},
			segmentShell("c1", "t1", 104, 108, "/work/app", "cd /tmp/w1 && git commit -q -m wip && git rev-parse HEAD", segmentSHA("a"))},
		{"a HEAD log recorded the session's own commit of that subject",
			[]RecordedWorktree{logged(segmentMain, segmentQuiet("a", 105, "wip", 1))},
			[]RecordedCommit{segmentQuiet("a", 105, "wip", 1), segmentQuiet("h", 106, "wip", 1)},
			segmentShell("c1", "t1", 104, 108, "/work/app", "cd \"$WT\" && git commit -q -m wip", "")},
		{"the session committed in a repository its text made",
			[]RecordedWorktree{segmentMain},
			[]RecordedCommit{segmentQuiet("h", 106, "snapshot", 1)},
			segmentShell("c1", "t1", 104, 108, "/work/app", "mkdir -p /tmp/verify && cd /tmp/verify && git init -q && git add -A && git commit -q -m snapshot", "")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := BuildSegmentReport(SegmentInputs{Git: GitRecords{Worktrees: tc.worktrees, Commits: tc.commits},
				Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "s1", Items: []RecordedItem{tc.command}}}})
			if got := segmentLinkIDs(report, segmentSHA("h")); got != nil {
				t.Fatalf("a commit the session did not make is linked to %v", got)
			}
			if got := segmentLinkIDs(report, segmentSHA("y")); got != nil {
				t.Fatalf("a commit the session did not make is linked to %v", got)
			}
		})
	}
}

func TestSegmentGoneWorktreeFallbackCountsACommitAndItsCopyOnce(t *testing.T) {
	// The command commits quietly, rebases and prints the copy: the
	// original is its one commit, and the copy is reached through it.
	original := segmentQuiet("a", 105, "fix: the change", 1)
	rebased, twin := original, original
	rebased.SHA, rebased.CreatedSec = segmentSHA("c"), segmentAt(107)/1000
	// A rewrite that keeps both dates leaves a twin at the same second.
	twin.SHA = segmentSHA("d")
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{original, rebased, twin}},
		Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "s1", Items: []RecordedItem{segmentShell("c1", "t1", 104, 108, "/work/app",
			"P=/tmp/s; cat > $P/msg <<'EOF'\nfix: the change\nEOF\ncd /tmp/w1 && git commit -q -F $P/msg && git rebase -q origin/main && git log --oneline -1",
			"ccccccc fix: the change")}}},
	})
	for _, sha := range []string{original.SHA, twin.SHA} {
		if got := segmentLinkIDs(report, sha); !reflect.DeepEqual(got, []string{"s1/same-folder-and-time"}) {
			t.Fatalf("%s: links = %v", sha[:7], got)
		}
	}
	if got := segmentLinkIDs(report, rebased.SHA); !reflect.DeepEqual(got, []string{"s1/printed-number"}) {
		t.Fatalf("the printed copy: links = %v", got)
	}
}

func TestSegmentGoneWorktreeFallbackGivesTheCommitToTheSessionThatNamedIt(t *testing.T) {
	// A builder commits quietly in a worktree removed since, giving its
	// subject, while a verifier commits a snapshot in a scratch repository
	// and another sub-agent commits with a message file.
	quiet := segmentQuiet("a", 105, "fix: the real change", 1)
	// b is the one commit the message-file committer's window still holds.
	// It is left without a session: only the count says it is that
	// command's, and a count alone also fits a commit someone else made
	// while that command made nothing.
	other := segmentQuiet("b", 106, "fix: change b", 1)
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{quiet, other}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "builder", Sub: true, Items: []RecordedItem{segmentShell("b1", "t1", 104, 106, "/work/app",
				"cd /work/app/.claude/worktrees/w1 && git commit -q -F - <<'EOF'\nfix: the real change\nEOF", "")}},
			{Provider: ProviderClaude, ID: "verifier", Sub: true, Items: []RecordedItem{segmentShell("v1", "t1", 100, 110, "/work/app",
				"mkdir -p /tmp/verify && cd /tmp/verify && git init -q && git add -A && git -c user.email=v@v commit -q -F /tmp/snapshot-msg", "")}},
			{Provider: ProviderClaude, ID: "other", Sub: true, Items: []RecordedItem{segmentShell("o1", "t1", 103, 107, "/work/app",
				"cd /tmp/w2 && git commit -q -F /tmp/msg-b", "")}},
		},
	})
	if got := segmentLinkIDs(report, quiet.SHA); !reflect.DeepEqual(got, []string{"builder/same-folder-and-time"}) {
		t.Fatalf("links = %v, want the builder only", got)
	}
	if got := segmentLinkIDs(report, other.SHA); got != nil {
		t.Fatalf("a commit only a count points at is linked to %v", got)
	}
}

func TestSegmentFallbackPrefersOnlyACommandThatGivesTheSubject(t *testing.T) {
	merge := segmentQuiet("m", 105, "Merge branch 'main' of github.com:o/r", 2)
	release := segmentQuiet("r", 105, "release: v1.2.3", 1)
	main := segmentMain
	main.Made = []MadeCommit{{AtSec: merge.CreatedSec, SHA: merge.SHA}}
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{main}, Commits: []RecordedCommit{merge}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "puller", Items: []RecordedItem{segmentShell("p1", "t1", 104, 106, "/work/app", "git pull --no-rebase -q origin main", "")}},
			{Provider: ProviderClaude, ID: "committer", Items: []RecordedItem{segmentShell("c1", "t1", 100, 110, "/work/app", "git commit -q -F /tmp/msg", "nothing to commit")}},
		},
	})
	// A commit command without the subject in its text is not preferred:
	// it may have made nothing.
	if got := segmentLinkIDs(report, merge.SHA); !reflect.DeepEqual(got, []string{"committer/same-folder-and-time", "puller/same-folder-and-time"}) {
		t.Fatalf("merge links = %v", got)
	}
	// A command in a worktree nested in the checkout and removed since did
	// not work in the checkout.
	main.Made = []MadeCommit{{AtSec: release.CreatedSec, SHA: release.SHA}}
	report = BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{main}, Commits: []RecordedCommit{release, segmentQuiet("w", 104, "fix: the sub-agent's change", 1)}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "releaser", Items: []RecordedItem{segmentShell("r1", "t1", 100, 110, "/work/app", "./scripts/release.sh v1.2.3", "")}},
			{Provider: ProviderClaude, ID: "sub", Sub: true, Items: []RecordedItem{segmentShell("s1", "t1", 103, 106, "/work/app",
				"cd /work/app/.claude/worktrees/w1 && git add -A && git commit -q -F ../msg", "")}},
			{Provider: ProviderClaude, ID: "sub-recorded-there", Sub: true, Items: []RecordedItem{segmentShell("s2", "t1", 103, 106, "/work/app/.claude/worktrees/w2",
				"go test ./...", "ok")}},
		},
	})
	if got := segmentLinkIDs(report, release.SHA); !reflect.DeepEqual(got, []string{"releaser/same-folder-and-time"}) {
		t.Fatalf("release links = %v", got)
	}
}

func TestSegmentGoneWorktreeFallbackLeavesCopiesAndPrintedCommitsAlone(t *testing.T) {
	original := segmentQuiet("a", 105, "change a", 1)
	// A rebase writes a copy later; a rewrite that keeps the dates writes
	// one at the same second.
	rebased, rewritten := original, original
	rebased.SHA, rebased.CreatedSec, rebased.OnBranch = segmentSHA("c"), segmentAt(205)/1000, true
	rewritten.SHA = segmentSHA("d")
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{original, rebased, rewritten}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "printer", Items: []RecordedItem{segmentShell("p1", "t1", 104, 106, "/work/app",
				"cd /tmp/w1 && git log --oneline -1", "aaaaaaa change a")}},
			{Provider: ProviderClaude, ID: "quiet", Items: []RecordedItem{
				segmentShell("q1", "t1", 104, 106, "/work/app", "cd /tmp/w2 && git commit -q -m 'change a'", ""),
				segmentShell("q2", "t1", 200, 210, "/work/app", "cd /tmp/w2 && git rebase -q main && git commit -q --amend --no-edit", ""),
			}},
		},
	})
	got := segmentCommitEntry(t, report, original.SHA)
	if want := []SegmentCommitSession{{Provider: ProviderClaude, ID: "printer", Rule: SegmentLinkPrintedNumber}}; !reflect.DeepEqual(got.Sessions, want) {
		t.Fatalf("the printed commit keeps its rule and session: %+v", got.Sessions)
	}
	if got.Local.State != LocalCommitThroughCopy || !reflect.DeepEqual(got.Local.Copies, []string{rebased.SHA}) {
		t.Fatalf("the original is reached through its copy: %+v", got.Local)
	}
	for _, commit := range report.Commits {
		if commit.SHA == rebased.SHA || commit.SHA == rewritten.SHA {
			t.Fatalf("a copy is linked through its original, not on its own: %+v", commit)
		}
	}
	if len(segmentSession(t, report, "quiet").Segments) != 0 {
		t.Fatal("the quiet session made none of these")
	}
}

func TestSegmentGoneWorktreeFallbackLinksARebasedCopyThroughItsOriginal(t *testing.T) {
	original := segmentQuiet("a", 105, "change a", 1)
	rebased := original
	rebased.SHA, rebased.CreatedSec, rebased.OnBranch = segmentSHA("c"), segmentAt(205)/1000, true
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{original, rebased}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "author", Items: []RecordedItem{segmentShell("a1", "t1", 104, 106, "/work/app", "cd /tmp/w1 && git commit -q -m 'change a'", "")}},
			{Provider: ProviderClaude, ID: "rebaser", Items: []RecordedItem{segmentShell("r1", "t1", 200, 210, "/work/app",
				"cd /tmp/w2 && git rebase -q main && git commit -q --amend --no-edit", "")}},
		},
	})
	got := segmentCommitEntry(t, report, original.SHA)
	if want := []SegmentCommitSession{{Provider: ProviderClaude, ID: "author", Rule: SegmentLinkFolderAndTime}}; !reflect.DeepEqual(got.Sessions, want) ||
		got.Local.State != LocalCommitThroughCopy || !reflect.DeepEqual(got.Local.Copies, []string{rebased.SHA}) {
		t.Fatalf("original = %+v", got)
	}
	if len(report.Commits) != 1 || len(segmentSession(t, report, "rebaser").Segments) != 0 {
		t.Fatalf("the copy is reached through its original only: %+v", report.Commits)
	}
}

func TestSegmentFallbackLinksACommitWhoseObjectIsGone(t *testing.T) {
	worktree := segmentMain
	worktree.Made = []MadeCommit{{AtSec: segmentAt(105) / 1000, SHA: segmentSHA("a")}}
	report := BuildSegmentReport(SegmentInputs{
		Git:      GitRecords{Worktrees: []RecordedWorktree{worktree}},
		Sessions: []RecordedSession{{Provider: ProviderCodex, ID: "s1", Items: []RecordedItem{segmentCommand("m1", "t1", 100, 110, "/work/app", "")}}},
	})
	commit := segmentCommitEntry(t, report, segmentSHA("a"))
	if len(commit.Sessions) != 1 || commit.Local.State != LocalCommitNoObject || commit.CreatedAt == "" {
		t.Fatalf("commit = %+v", commit)
	}
}

func TestSegmentSeveralCommitsInOneTurn(t *testing.T) {
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 20), segmentCommit("b", 40), segmentCommit("c", 80)}},
		Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "s1", Items: []RecordedItem{
			segmentMessage("m1", "t1", 10, "/work/app"),
			segmentCommand("m2", "t1", 19, 21, "/work/app", "[main aaaaaaa] first"),
			segmentMessage("m3", "t1", 30, "/work/app"),
			segmentCommand("m4", "t1", 39, 41, "/work/app", "[main bbbbbbb] second"),
			segmentMessage("m5", "t1", 50, "/work/app"),
			segmentMessage("m6", "t1", 60, "/work/app"),
			segmentMessage("m7", "t2", 70, "/work/app"),
			segmentCommand("m8", "t2", 79, 81, "/work/app", "[main ccccccc] third"),
			segmentMessage("m9", "t2", 90, "/work/app"),
			segmentMessage("m10", "t3", 100, "/work/app"),
		}}},
	})
	session := segmentSession(t, report, "s1")
	// The first commit of turn t1 closes right after its command; the last one
	// keeps the rest of the turn. t2 has one commit, so it keeps its closing
	// message too. t3 made no commit.
	if got, want := segmentRanges(session), [][2]string{{"m1", "m2"}, {"m3", "m6"}, {"m7", "m9"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("segments = %v, want %v", got, want)
	}
	if session.Segments[0].ClosesTurn || !session.Segments[1].ClosesTurn || !session.Segments[2].ClosesTurn {
		t.Fatalf("closes-turn flags = %+v", session.Segments)
	}
	if session.Uncommitted == nil || session.Uncommitted.First != "m10" || session.Uncommitted.Last != "m10" {
		t.Fatalf("uncommitted = %+v", session.Uncommitted)
	}
	if report.Summary.Segments.Total != 3 || report.Summary.SegmentsWithOneCommit != 3 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestSegmentWithoutARecordedTurnClosesAtTheCommit(t *testing.T) {
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 20)}},
		Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "s1", Items: []RecordedItem{
			segmentCommand("m1", "", 19, 21, "/work/app", "aaaaaaa"),
			segmentMessage("m2", "", 30, "/work/app"),
		}}},
	})
	session := segmentSession(t, report, "s1")
	if got, want := segmentRanges(session), [][2]string{{"m1", "m1"}}; !reflect.DeepEqual(got, want) || session.Segments[0].ClosesTurn {
		t.Fatalf("segments = %+v", session.Segments)
	}
}

func TestSegmentOneCommandMakingSeveralCommits(t *testing.T) {
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 20), segmentCommit("b", 21), segmentCommit("c", 22)}},
		Sessions: []RecordedSession{{Provider: ProviderCodex, ID: "s1", Items: []RecordedItem{
			segmentMessage("m1", "t1", 10, ""),
			segmentCommand("m2", "t1", 19, 23, "/work/app", "[main bbbbbbb] two\n[main aaaaaaa] one\n[main ccccccc] three"),
			segmentMessage("m3", "t1", 30, ""),
		}}},
	})
	session := segmentSession(t, report, "s1")
	if len(session.Segments) != 1 {
		t.Fatalf("one command gives one segment, got %+v", session.Segments)
	}
	want := []SegmentCommitLink{
		{SHA: segmentSHA("a"), Rule: SegmentLinkPrintedNumber},
		{SHA: segmentSHA("b"), Rule: SegmentLinkPrintedNumber},
		{SHA: segmentSHA("c"), Rule: SegmentLinkPrintedNumber},
	}
	if !reflect.DeepEqual(session.Segments[0].Commits, want) || session.Segments[0].Last != "m3" {
		t.Fatalf("segment = %+v", session.Segments[0])
	}
	if report.Summary.SegmentsWithMoreCommits != 1 || report.Summary.LinkedCommits != 3 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestSegmentItemCompletingTwoCommandsChecksEachCommandTime(t *testing.T) {
	item := RecordedItem{ID: "m1", Turn: "t1", AtMs: segmentAt(300), Folder: "/work/app", Commands: []RecordedCommand{
		{StartedMs: segmentAt(100), EndedMs: segmentAt(110), Folder: "/work/app", Tokens: []string{"aaaaaaa", "bbbbbbb"}},
		{StartedMs: segmentAt(200), EndedMs: segmentAt(210), Folder: "/work/app", Tokens: []string{"ccccccc"}},
	}}
	report := BuildSegmentReport(SegmentInputs{
		// b was created during the second command, which did not print it.
		Git:      GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 105), segmentCommit("b", 205), segmentCommit("c", 205)}},
		Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "s1", Items: []RecordedItem{item}}},
	})
	session := segmentSession(t, report, "s1")
	want := []SegmentCommitLink{{SHA: segmentSHA("a"), Rule: SegmentLinkPrintedNumber}, {SHA: segmentSHA("c"), Rule: SegmentLinkPrintedNumber}}
	if len(session.Segments) != 1 || !reflect.DeepEqual(session.Segments[0].Commits, want) || session.Commands != 2 {
		t.Fatalf("session = %+v", session)
	}
}

func TestSegmentTwoSessionsOnTheSameCommit(t *testing.T) {
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 105)}},
		Sessions: []RecordedSession{
			{Provider: ProviderCodex, ID: "worker", Items: []RecordedItem{segmentCommand("w1", "t1", 100, 106, "/work/app", "[main aaaaaaa] change")}},
			{Provider: ProviderCodex, ID: "lead", Items: []RecordedItem{segmentCommand("l1", "t9", 90, 120, "/work/app", "worker finished aaaaaaa")}},
		},
	})
	for _, id := range []string{"worker", "lead"} {
		if session := segmentSession(t, report, id); len(session.Segments) != 1 || session.Segments[0].Commits[0].SHA != segmentSHA("a") {
			t.Fatalf("%s segments = %+v", id, session.Segments)
		}
	}
	if got := segmentCommitEntry(t, report, segmentSHA("a")).Sessions; len(got) != 2 || got[0].ID != "lead" || got[1].ID != "worker" {
		t.Fatalf("commit sessions = %+v", got)
	}
	if report.Summary.CommitsWithMoreSessions != 1 || report.Summary.CommitsWithOneSession != 0 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestSegmentForkedSessionCountsCopiedRecordsOnce(t *testing.T) {
	shared := []RecordedItem{
		segmentMessage("m1", "t1", 10, "/work/app"),
		segmentCommand("m2", "t1", 19, 21, "/work/app", "[main aaaaaaa] before the fork"),
		segmentMessage("m3", "t1", 30, "/work/app"),
	}
	original := append(append([]RecordedItem{}, shared...), segmentMessage("m4", "t2", 40, "/work/app"))
	fork := append(append([]RecordedItem{}, shared...),
		segmentMessage("f1", "t5", 200, "/work/app"),
		segmentCommand("f2", "t5", 219, 221, "/work/app", "[main bbbbbbb] after the fork"),
	)
	inputs := SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 20), segmentCommit("b", 220)}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "fork", Items: fork},
			{Provider: ProviderClaude, ID: "original", Items: original},
		},
	}
	report := BuildSegmentReport(inputs)
	originalSession, forkSession := segmentSession(t, report, "original"), segmentSession(t, report, "fork")
	if originalSession.Records != 4 || originalSession.CopiedRecords != 0 {
		t.Fatalf("original = %+v", originalSession)
	}
	if forkSession.Records != 2 || forkSession.CopiedRecords != 3 || !reflect.DeepEqual(forkSession.CopiedFrom, []string{"original"}) {
		t.Fatalf("fork = %+v", forkSession)
	}
	// The copied part's commit links only to the session it belongs to, and the
	// fork's first segment starts at its own first record.
	if got := segmentCommitEntry(t, report, segmentSHA("a")).Sessions; len(got) != 1 || got[0].ID != "original" {
		t.Fatalf("copied commit sessions = %+v", got)
	}
	if got, want := segmentRanges(forkSession), [][2]string{{"f1", "f2"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("fork segments = %v", got)
	}
	if report.Summary.CopiedRecords != 3 || report.Summary.CommitsWithMoreSessions != 0 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestSegmentResumedChainGivesEachRecordToItsFirstSession(t *testing.T) {
	// Each later file repeats everything before it and adds its own records.
	first := []RecordedItem{segmentMessage("a1", "t1", 10, ""), segmentMessage("a2", "t1", 20, "")}
	second := append(append([]RecordedItem{}, first...), segmentMessage("b1", "t2", 30, ""))
	third := append(append([]RecordedItem{}, second...), segmentMessage("c1", "t3", 40, ""))
	report := BuildSegmentReport(SegmentInputs{Sessions: []RecordedSession{
		{Provider: ProviderClaude, ID: "third", Items: third},
		{Provider: ProviderClaude, ID: "first", Items: first},
		{Provider: ProviderClaude, ID: "second", Items: second},
	}})
	for id, want := range map[string][2]int{"first": {2, 0}, "second": {1, 2}, "third": {1, 3}} {
		session := segmentSession(t, report, id)
		if session.Records != want[0] || session.CopiedRecords != want[1] {
			t.Fatalf("%s: records=%d copied=%d, want %v", id, session.Records, session.CopiedRecords, want)
		}
	}
	if got := segmentSession(t, report, "third").CopiedFrom; !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Fatalf("third copied from %v", got)
	}
}

// A withheld record, one a removed session held, belongs to no session,
// whoever started first, but to the first that names it as reclaimed; the
// sessions keep their order. A record that is not withheld stays with the
// session that started first, whoever names it.
func TestSegmentWithheldRecordBelongsOnlyToTheSessionThatReclaimsIt(t *testing.T) {
	first := []RecordedItem{segmentMessage("a1", "t1", 10, ""), segmentMessage("a2", "t1", 20, "")}
	second := append(append([]RecordedItem{}, first...), segmentMessage("b1", "t2", 30, ""))
	third := append(append([]RecordedItem{}, second...), segmentMessage("c1", "t3", 40, ""))
	inputs := SegmentInputs{Sessions: []RecordedSession{
		{Provider: ProviderClaude, ID: "third", Items: third},
		{Provider: ProviderClaude, ID: "first", Items: first},
		{Provider: ProviderClaude, ID: "second", Items: second},
	}}
	order := func(report SegmentReport) []string {
		var ids []string
		for _, session := range report.Sessions {
			ids = append(ids, session.ID)
		}
		return ids
	}
	before := BuildSegmentReport(inputs)
	// first was removed: a1 and a2 are withheld. third reclaims a1 and b1,
	// second a1 too: a1 goes to second, which started first of the two; a2
	// stays first's, which started first and is not sent, and b1 stays
	// second's.
	inputs.Withheld = map[ProviderKind]map[string]string{ProviderClaude: {"a1": "first", "a2": "first"}}
	inputs.Reclaimed = map[string]map[string]bool{
		CollectorSessionKey(ProviderClaude, "third"):  {"a1": true, "b1": true},
		CollectorSessionKey(ProviderClaude, "second"): {"a1": true},
	}
	report := BuildSegmentReport(inputs)
	for id, want := range map[string][2]int{"first": {1, 1}, "second": {2, 1}, "third": {1, 3}} {
		session := segmentSession(t, report, id)
		if session.Records != want[0] || session.CopiedRecords != want[1] {
			t.Fatalf("%s: records=%d copied=%d, want %v", id, session.Records, session.CopiedRecords, want)
		}
	}
	// b1 was second's: the removed session that holds it now, third, did
	// not start first, and nobody reclaims it. It belongs to none.
	inputs.Withheld[ProviderClaude]["b1"] = "third"
	delete(inputs.Reclaimed[CollectorSessionKey(ProviderClaude, "third")], "b1")
	report = BuildSegmentReport(inputs)
	for id, want := range map[string][2]int{"first": {1, 1}, "second": {1, 2}, "third": {1, 3}} {
		session := segmentSession(t, report, id)
		if session.Records != want[0] || session.CopiedRecords != want[1] {
			t.Fatalf("b1 withheld: %s: records=%d copied=%d, want %v", id, session.Records, session.CopiedRecords, want)
		}
	}
	if got := segmentSession(t, report, "third").CopiedFrom; !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Fatalf("third copied from %v", got)
	}
	if !reflect.DeepEqual(order(report), order(before)) {
		t.Fatalf("order %v, was %v", order(report), order(before))
	}
	// Named as reclaimed without being withheld, a record stays with the
	// session that started first.
	inputs.Withheld = nil
	report = BuildSegmentReport(inputs)
	for id, want := range map[string][2]int{"first": {2, 0}, "second": {1, 2}, "third": {1, 3}} {
		session := segmentSession(t, report, id)
		if session.Records != want[0] || session.CopiedRecords != want[1] {
			t.Fatalf("not withheld: %s: records=%d copied=%d, want %v", id, session.Records, session.CopiedRecords, want)
		}
	}
}

func TestSegmentSessionWithoutCommitsIsPlacedWhereItWorked(t *testing.T) {
	feature := RecordedWorktree{Root: "/work/app-feature", Current: "feature"}
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain, feature}},
		Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "s1", Items: []RecordedItem{
			{ID: "m1", AtMs: segmentAt(10), Folder: "/work/app", Branch: "main"},
			{ID: "m2", AtMs: segmentAt(20), Folder: "/work/app/pkg", Branch: "main"},
			{ID: "m3", AtMs: segmentAt(30), Folder: "/work/app-feature", Branch: "feature"},
			{ID: "m4", AtMs: segmentAt(40), Folder: "/somewhere/else", Branch: "other"},
		}}},
	})
	session := segmentSession(t, report, "s1")
	if len(session.Segments) != 0 || session.Uncommitted == nil || session.Uncommitted.Records != 4 {
		t.Fatalf("session = %+v", session)
	}
	want := []SessionPlace{
		{Worktree: "/work/app", Branch: "main", Rule: SessionPlaceRecorded},
		{Worktree: "/work/app-feature", Branch: "feature", Rule: SessionPlaceRecorded},
	}
	if !reflect.DeepEqual(session.Uncommitted.Places, want) || session.Uncommitted.Unplaced {
		t.Fatalf("places = %+v", session.Uncommitted.Places)
	}
	if report.Summary.SessionsWithoutCommits.Claude != 1 || report.Summary.SessionsWithCommits.Total != 0 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestSegmentWorkWithoutABranchIsPlacedOnItsWorktree(t *testing.T) {
	detached := RecordedWorktree{Root: "/work/app-detached"}
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain, detached}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "claude", Items: []RecordedItem{{ID: "c1", AtMs: segmentAt(10), Folder: "/work/app-detached", Detached: true}}},
			{Provider: ProviderCodex, ID: "codex", Items: []RecordedItem{segmentCommand("x1", "t1", 10, 11, "/work/app-detached", "")}},
		},
	})
	if got, want := segmentSession(t, report, "claude").Uncommitted.Places, []SessionPlace{{Worktree: "/work/app-detached", Rule: SessionPlaceRecorded}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("claude places = %+v", got)
	}
	if got, want := segmentSession(t, report, "codex").Uncommitted.Places, []SessionPlace{{Worktree: "/work/app-detached", Rule: SessionPlaceCurrentBranch}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("codex places = %+v", got)
	}
}

func TestSegmentPlaceReadsTheBranchFromTheHeadLog(t *testing.T) {
	worktree := RecordedWorktree{Root: "/work/app", Main: true, Current: "later", Before: "main", Moves: []HeadMove{
		{AtSec: segmentAt(100) / 1000, Branch: "feature"},
		{AtSec: segmentAt(200) / 1000, Branch: ""},
		{AtSec: segmentAt(300) / 1000, Branch: "later"},
	}}
	for second, want := range map[int64]string{50: "main", 100: "feature", 150: "feature", 250: "", 400: "later"} {
		if branch, rule := worktree.BranchAt(segmentAt(second) / 1000); branch != want || rule != SessionPlaceHeadLog {
			t.Fatalf("branch at %ds = %q (%s), want %q", second, branch, rule, want)
		}
	}
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{worktree}},
		Sessions: []RecordedSession{{Provider: ProviderCodex, ID: "s1", Items: []RecordedItem{
			segmentCommand("m1", "t1", 50, 51, "/work/app", ""),
			segmentCommand("m2", "t1", 150, 151, "/work/app", ""),
			segmentCommand("m3", "t1", 250, 251, "/work/app", ""),
		}}},
	})
	want := []SessionPlace{
		{Worktree: "/work/app", Branch: "main", Rule: SessionPlaceHeadLog},
		{Worktree: "/work/app", Branch: "feature", Rule: SessionPlaceHeadLog},
		{Worktree: "/work/app", Rule: SessionPlaceHeadLog},
	}
	if got := segmentSession(t, report, "s1").Uncommitted.Places; !reflect.DeepEqual(got, want) {
		t.Fatalf("places = %+v", got)
	}
}

func TestSegmentPlaceIsNeverGuessed(t *testing.T) {
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}},
		Sessions: []RecordedSession{
			{Provider: ProviderCodex, ID: "no-folder", Scope: SessionScopeFolder, Items: []RecordedItem{segmentMessage("n1", "t1", 10, "")}},
			{Provider: ProviderCodex, ID: "start-folder", Scope: SessionScopeFolder, StartFolder: "/work/app/pkg", Items: []RecordedItem{segmentMessage("s1", "t1", 10, "")}},
			{Provider: ProviderCodex, ID: "removed", Scope: SessionScopeOriginURL, StartFolder: "/gone/app-old", Items: []RecordedItem{
				segmentCommand("r1", "t1", 10, 11, "/gone/app-old/pkg", ""),
				segmentCommand("r2", "t1", 20, 21, "/tmp/scratch", ""),
			}},
		},
	})
	if part := segmentSession(t, report, "no-folder").Uncommitted; !part.Unplaced || len(part.Places) != 0 {
		t.Fatalf("no-folder = %+v", part)
	}
	if got, want := segmentSession(t, report, "start-folder").Uncommitted.Places, []SessionPlace{{Worktree: "/work/app", Branch: "main", Rule: SessionPlaceCurrentBranch}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("start-folder places = %+v", got)
	}
	if got, want := segmentSession(t, report, "removed").Uncommitted.Places, []SessionPlace{{Worktree: "/gone/app-old", Removed: true, Rule: SessionPlaceRemovedFolder}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("removed places = %+v", got)
	}
	if report.Summary.UnplacedUncommittedParts != 1 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestSegmentDeepestWorktreeHoldsANestedFolder(t *testing.T) {
	nested := RecordedWorktree{Root: "/work/app/.trees/fix", Current: "fix", Made: []MadeCommit{{AtSec: segmentAt(105) / 1000, SHA: segmentSHA("a")}}}
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain, nested}},
		Sessions: []RecordedSession{
			{Provider: ProviderCodex, ID: "nested", Items: []RecordedItem{segmentCommand("n1", "t1", 100, 110, "/work/app/.trees/fix/pkg", "")}},
			{Provider: ProviderCodex, ID: "outer", Items: []RecordedItem{segmentCommand("o1", "t1", 100, 110, "/work/app/pkg", "")}},
		},
	})
	if got := segmentCommitEntry(t, report, segmentSHA("a")).Sessions; len(got) != 1 || got[0].ID != "nested" {
		t.Fatalf("links = %+v", got)
	}
}

func TestSegmentSpawnPoints(t *testing.T) {
	parent := RecordedSession{Provider: ProviderClaude, ID: "parent", Items: []RecordedItem{
		segmentMessage("p1", "t1", 10, "/work/app"),
		segmentCommand("p2", "t1", 19, 21, "/work/app", "[main aaaaaaa] change"),
		segmentMessage("p3", "t2", 30, "/work/app"),
		segmentMessage("p4", "t2", 40, "/work/app"),
	}}
	byCall := RecordedSession{Provider: ProviderClaude, ID: "by-call", Sub: true, Parent: "parent", SpawnItem: "p1", SpawnCall: "call-1", Items: []RecordedItem{segmentMessage("c1", "", 35, "/work/app")}}
	// A call whose record the parent does not hold names no point: the
	// session is placed by time, and the call is not reported.
	byTime := RecordedSession{Provider: ProviderClaude, ID: "by-time", Sub: true, Parent: "parent", SpawnItem: "gone", SpawnCall: "call-gone", Items: []RecordedItem{segmentMessage("d1", "", 35, "/work/app")}}
	orphan := RecordedSession{Provider: ProviderClaude, ID: "orphan", Sub: true, Parent: "not-read", Items: []RecordedItem{segmentMessage("o1", "", 35, "/work/app")}}
	report := BuildSegmentReport(SegmentInputs{
		Git:      GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 20)}},
		Sessions: []RecordedSession{orphan, byTime, parent, byCall},
	})
	want := []SessionSpawn{
		{Provider: ProviderClaude, Parent: "not-read", Child: "orphan"},
		{Provider: ProviderClaude, Parent: "parent", Child: "by-call", ParentInScope: true, AtRecord: "p1", AtOrdinal: segmentOrdinal(0), ParentSegment: 1, Rule: SpawnPointToolCall, CallID: "call-1"},
		{Provider: ProviderClaude, Parent: "parent", Child: "by-time", ParentInScope: true, AtRecord: "p3", AtOrdinal: segmentOrdinal(2), ParentUncommitted: true, Rule: SpawnPointStartTime},
	}
	if !reflect.DeepEqual(report.Spawns, want) {
		t.Fatalf("spawns = %+v", report.Spawns)
	}
	if report.Summary.Sessions.ClaudeSub != 3 || report.Summary.Sessions.Claude != 1 || report.Summary.Spawns != 3 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestSegmentAgentCallsAreReportedAsRecorded(t *testing.T) {
	report := BuildSegmentReport(SegmentInputs{
		Sessions: []RecordedSession{{Provider: ProviderCodex, ID: "lead"}, {Provider: ProviderCodex, ID: "worker", Sub: true, Parent: "lead"}},
		Calls: []RecordedAgentCall{
			{Provider: ProviderCodex, Tool: "sendInput", From: "lead", To: []string{"worker"}, Status: "completed", AtMs: segmentAt(20), Item: "t1/i2"},
			{Provider: ProviderCodex, Tool: "spawnAgent", From: "lead", To: []string{"worker"}, Status: "completed", AtMs: segmentAt(10), Item: "t1/i1"},
			{Provider: ProviderCodex, Tool: "sendInput", From: "stranger", To: []string{"nobody"}, AtMs: segmentAt(30), Item: "t9/i1"},
		},
	})
	if len(report.AgentCalls) != 2 || report.AgentCalls[0].Tool != "spawnAgent" || report.AgentCalls[1].Tool != "sendInput" {
		t.Fatalf("agent calls = %+v", report.AgentCalls)
	}
}

func TestSegmentLocalCommitPositionIsOnlyALocalView(t *testing.T) {
	onBranch := segmentCommit("a", 20)
	onBranch.OnBranch = true
	rewritten := segmentCommit("b", 40)
	itsCopy := segmentCommit("c", 400)
	itsCopy.AuthoredSec, itsCopy.Subject, itsCopy.OnBranch = rewritten.AuthoredSec, rewritten.Subject, true
	dangling := segmentCommit("d", 60)
	report := BuildSegmentReport(SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{onBranch, rewritten, itsCopy, dangling}},
		Sessions: []RecordedSession{{Provider: ProviderCodex, ID: "s1", Items: []RecordedItem{
			segmentCommand("m1", "t1", 19, 21, "/work/app", "aaaaaaa"),
			segmentCommand("m2", "t2", 39, 41, "/work/app", "bbbbbbb"),
			segmentCommand("m3", "t3", 59, 61, "/work/app", "ddddddd"),
		}}},
	})
	if got := segmentCommitEntry(t, report, segmentSHA("a")).Local; got.State != LocalCommitOnBranch {
		t.Fatalf("on-branch commit = %+v", got)
	}
	if got := segmentCommitEntry(t, report, segmentSHA("b")).Local; got.State != LocalCommitThroughCopy || !reflect.DeepEqual(got.Copies, []string{segmentSHA("c")}) {
		t.Fatalf("rewritten commit = %+v", got)
	}
	if got := segmentCommitEntry(t, report, segmentSHA("d")).Local; got.State != LocalCommitNotOnBranch {
		t.Fatalf("dangling commit = %+v", got)
	}
}

func TestSegmentHeadLogCommitWithoutASessionStaysVisible(t *testing.T) {
	worktree := segmentMain
	worktree.Made = []MadeCommit{{AtSec: segmentAt(500) / 1000, SHA: segmentSHA("a")}}
	report := BuildSegmentReport(SegmentInputs{Git: GitRecords{Worktrees: []RecordedWorktree{worktree}, Commits: []RecordedCommit{segmentCommit("a", 500)}}})
	commit := segmentCommitEntry(t, report, segmentSHA("a"))
	if len(commit.Sessions) != 0 || !reflect.DeepEqual(commit.MadeIn, []string{"/work/app"}) {
		t.Fatalf("commit = %+v", commit)
	}
	if report.Summary.HeadLogCommitsNoSession != 1 || report.Summary.LinkedCommits != 0 {
		t.Fatalf("summary = %+v", report.Summary)
	}
}

func TestSegmentReportDoesNotDependOnInputOrder(t *testing.T) {
	worktree := segmentMain
	worktree.Made = []MadeCommit{{AtSec: segmentAt(305) / 1000, SHA: segmentSHA("c")}}
	sessions := []RecordedSession{
		{Provider: ProviderClaude, ID: "one", Scope: SessionScopeFolder, Items: []RecordedItem{
			segmentMessage("a1", "t1", 10, "/work/app"),
			segmentCommand("a2", "t1", 19, 21, "/work/app", "aaaaaaa"),
		}},
		{Provider: ProviderClaude, ID: "two", Scope: SessionScopeFolder, Items: []RecordedItem{
			segmentMessage("a1", "t1", 10, "/work/app"),
			segmentCommand("a2", "t1", 19, 21, "/work/app", "aaaaaaa"),
			segmentCommand("b1", "t2", 119, 121, "/work/app", "bbbbbbb aaaaaaa"),
		}},
		{Provider: ProviderCodex, ID: "three", Sub: true, Parent: "four", Scope: SessionScopeFolder, Items: []RecordedItem{segmentCommand("c1", "t3", 300, 310, "/work/app", "")}},
		{Provider: ProviderCodex, ID: "four", Scope: SessionScopeOriginURL, StartedMs: segmentAt(5)},
	}
	commits := []RecordedCommit{segmentCommit("a", 20), segmentCommit("b", 120), segmentCommit("c", 305)}
	unread := []UnreadSessionRecord{{Provider: ProviderCodex, Source: "b", Reason: "r"}, {Provider: ProviderClaude, Source: "a", Reason: "r"}}
	encode := func(report SegmentReport) string {
		raw, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	want := encode(BuildSegmentReport(SegmentInputs{Git: GitRecords{Worktrees: []RecordedWorktree{worktree}, Commits: commits}, Sessions: sessions, Unread: unread}))
	reversed := func() SegmentInputs {
		in := SegmentInputs{Git: GitRecords{Worktrees: []RecordedWorktree{worktree}}}
		for index := len(sessions) - 1; index >= 0; index-- {
			in.Sessions = append(in.Sessions, sessions[index])
		}
		for index := len(commits) - 1; index >= 0; index-- {
			in.Git.Commits = append(in.Git.Commits, commits[index])
		}
		in.Unread = []UnreadSessionRecord{unread[1], unread[0]}
		return in
	}
	for run := 0; run < 5; run++ {
		if got := encode(BuildSegmentReport(reversed())); got != want {
			t.Fatalf("report changed with input order:\n got %s\nwant %s", got, want)
		}
	}
	if !strings.Contains(want, `"version":1`) || !strings.Contains(want, `"unread":[{"provider":"claude"`) {
		t.Fatalf("report layout = %s", want)
	}
}

func TestSessionRecordScopeHoldsOnlyFoldersInsideAWorktree(t *testing.T) {
	scope := GitRecords{Origin: "example.test/team/app", Worktrees: []RecordedWorktree{{Root: "/work/app/", Aliases: []string{"/private/work/app"}}}}.ScopeOf()
	for folder, want := range map[string]bool{"/work/app": true, "/work/app/pkg": true, "/private/work/app/x": true, "/work/app-other": false, "/work": false, "": false} {
		if got := scope.Holds(folder); got != want {
			t.Fatalf("Holds(%q) = %v, want %v", folder, got, want)
		}
	}
	if scope.Origin != "example.test/team/app" {
		t.Fatalf("origin = %q", scope.Origin)
	}
}

func TestSegmentReportNamesTheRecordsBehindEveryRange(t *testing.T) {
	shared := []RecordedItem{
		segmentMessage("m1", "t1", 10, "/work/app"),
		segmentCommand("m2", "t1", 19, 21, "/work/app", "[main aaaaaaa] before the fork"),
		segmentMessage("m3", "t1", 30, "/work/app"),
	}
	original := append(append([]RecordedItem{}, shared...), segmentMessage("m4", "t2", 40, "/work/app"))
	fork := append(append([]RecordedItem{}, shared...),
		segmentMessage("f1", "t5", 200, "/work/app"),
		segmentCommand("f2", "t5", 219, 221, "/work/app", "[main bbbbbbb] after the fork"),
	)
	inputs := SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 20), segmentCommit("b", 220)}},
		Sessions: []RecordedSession{
			{Provider: ProviderClaude, ID: "fork", Source: "/home/dev/fork.jsonl", Items: fork},
			{Provider: ProviderClaude, ID: "original", Source: "/home/dev/original.jsonl", Continued: []string{"/home/dev/elsewhere/original.jsonl"}, Items: original},
			{Provider: ProviderCodex, ID: "empty"},
		},
	}
	report, records := BuildSegmentReportWithRecords(inputs)
	if !reflect.DeepEqual(report, BuildSegmentReport(inputs)) {
		t.Fatal("the report differs from the one built without records")
	}
	if len(records) != len(report.Sessions) {
		t.Fatalf("%d entries for %d sessions", len(records), len(report.Sessions))
	}
	want := map[string]SessionRecordRanges{
		// The segment that ends at the commit keeps the rest of its turn; the
		// record after it is the uncommitted part.
		// The files of a session written in two are both named.
		"original": {Provider: ProviderClaude, ID: "original", Source: "/home/dev/original.jsonl", Continued: []string{"/home/dev/elsewhere/original.jsonl"}, Ranges: [][]string{{"m1", "m2", "m3"}, {"m4"}},
			Read: []SessionRecordRead{{ID: "m1"}, {ID: "m2"}, {ID: "m3"}, {ID: "m4"}}},
		// The copied records belong to the original and are in no range of
		// the fork; they are read in its file all the same.
		"fork": {Provider: ProviderClaude, ID: "fork", Source: "/home/dev/fork.jsonl", Ranges: [][]string{{"f1", "f2"}},
			Read: []SessionRecordRead{{ID: "m1", Copy: true}, {ID: "m2", Copy: true}, {ID: "m3", Copy: true}, {ID: "f1"}, {ID: "f2"}}},
		"empty": {Provider: ProviderCodex, ID: "empty", Ranges: [][]string{}, Read: []SessionRecordRead{}},
	}
	for index, session := range report.Sessions {
		if records[index].ID != session.ID || !reflect.DeepEqual(records[index], want[session.ID]) {
			t.Fatalf("entry %d for %s = %+v", index, session.ID, records[index])
		}
		// Every range holds exactly the records the report counts for it.
		ranges := records[index].Ranges
		for position, segment := range session.Segments {
			if len(ranges[position]) != segment.Records || ranges[position][0] != segment.First || ranges[position][segment.Records-1] != segment.Last {
				t.Fatalf("%s segment %d: %v against %+v", session.ID, position+1, ranges[position], segment.SegmentRange)
			}
		}
		if part := session.Uncommitted; part != nil {
			last := ranges[len(ranges)-1]
			if len(ranges) != len(session.Segments)+1 || len(last) != part.Records || last[0] != part.First {
				t.Fatalf("%s uncommitted part: %v against %+v", session.ID, last, part.SegmentRange)
			}
		} else if len(ranges) != len(session.Segments) {
			t.Fatalf("%s has %d ranges for %d segments", session.ID, len(ranges), len(session.Segments))
		}
	}
}

func segmentOrdinal(position int) *int { return &position }

func TestUncommittedPartMarksWhereEachTurnBegins(t *testing.T) {
	inputs := SegmentInputs{
		Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: []RecordedCommit{segmentCommit("a", 20)}},
		Sessions: []RecordedSession{{Provider: ProviderClaude, ID: "turns", Items: []RecordedItem{
			segmentMessage("m1", "t1", 10, "/work/app"),
			segmentCommand("m2", "t1", 19, 21, "/work/app", "[main aaaaaaa] change a"),
			// The commit's turn goes on; these stay with the segment.
			segmentMessage("m3", "t1", 22, "/work/app"),
			segmentMessage("m4", "t2", 30, "/work/app"),
			segmentMessage("m5", "t2", 31, "/work/app"),
			// A record the tool gave no turn is a turn of its own, each time.
			segmentMessage("m6", "", 40, "/work/app"),
			segmentMessage("m7", "", 41, "/work/app"),
			segmentMessage("m8", "t3", 50, "/work/app"),
		}}},
	}
	report, records := BuildSegmentReportWithRecords(inputs)
	part := segmentSession(t, report, "turns").Uncommitted
	if part == nil || part.First != "m4" || part.Records != 5 {
		t.Fatalf("uncommitted part = %+v", part)
	}
	want := []TurnMark{
		{First: "m4", Ordinal: 3, StartedAt: segmentTime(segmentAt(30))},
		{First: "m6", Ordinal: 5, StartedAt: segmentTime(segmentAt(40))},
		{First: "m7", Ordinal: 6, StartedAt: segmentTime(segmentAt(41))},
		{First: "m8", Ordinal: 7, StartedAt: segmentTime(segmentAt(50))},
	}
	if !reflect.DeepEqual(part.Turns, want) {
		t.Fatalf("turns = %+v", part.Turns)
	}
	// The records behind the part are listed turn by turn, after the segments.
	if got := records[0].Ranges; !reflect.DeepEqual(got, [][]string{{"m1", "m2", "m3"}, {"m4", "m5"}, {"m6"}, {"m7"}, {"m8"}}) {
		t.Fatalf("record ranges = %v", got)
	}
	// A session that is all uncommitted begins its first turn at its first record.
	alone := BuildSegmentReport(SegmentInputs{Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}},
		Sessions: []RecordedSession{{Provider: ProviderCodex, ID: "alone", Items: []RecordedItem{segmentMessage("a1", "t1", 10, "/work/app")}}}})
	if turns := segmentSession(t, alone, "alone").Uncommitted.Turns; len(turns) != 1 || turns[0].Ordinal != 0 || turns[0].First != "a1" {
		t.Fatalf("a single turn = %+v", turns)
	}
}
