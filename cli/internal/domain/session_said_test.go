package domain

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// saidMarks are the marks of a session as "ordinal@second", in seconds of
// segmentDay.
func saidMarks(t *testing.T, marks []AnchoredSaidMark) string {
	t.Helper()
	var out []string
	for _, mark := range marks {
		at, err := time.Parse(time.RFC3339Nano, mark.From)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%d@%d", mark.FirstOrdinal, (at.UnixMilli()-segmentDay)/1000))
	}
	return strings.Join(out, " ")
}

func saidReport(sessions []RecordedSession, commits ...RecordedCommit) SegmentReport {
	return BuildSegmentReport(SegmentInputs{Git: GitRecords{Worktrees: []RecordedWorktree{segmentMain}, Commits: commits}, Sessions: sessions})
}

func TestMarksOfWhatWasSaidWhen(t *testing.T) {
	early := func(item RecordedItem, second int64) RecordedItem {
		item.SetSaid(segmentAt(second))
		return item
	}
	elsewhere := func(item RecordedItem) RecordedItem {
		item.SetSaidElsewhere()
		return item
	}
	before := func(id, turn string, ms int64) RecordedItem {
		return RecordedItem{ID: id, Turn: turn, AtMs: SaidSinceMs - ms, Folder: "/work/app"}
	}
	m := segmentMessage
	for _, tc := range []struct {
		name     string
		items    []RecordedItem
		foreign  []string
		started  string
		provider ProviderKind
		scope    SessionScopeRule
		commits  []RecordedCommit
		want     string
	}{
		{name: "one for each turn", items: []RecordedItem{m("a", "t1", 0, "/work/app"), m("b", "t1", 5, "/work/app"), m("c", "t2", 10, "/work/app/pkg"), m("d", "t3", 20, "/work/app")}, want: "0@0 2@10 3@20"},
		{name: "a turn from before the day the marks begin", items: []RecordedItem{before("a", "t1", 1), m("b", "t1", 5, "/work/app"), m("c", "t2", 10, "/work/app")}, want: "2@10"},
		{name: "only turns from before", items: []RecordedItem{before("a", "t1", 2), before("b", "t2", 1)}},
		{name: "the first moment of that day", items: []RecordedItem{before("a", "t1", 1), before("b", "t2", 0)}, want: "1@-1411200"},
		{name: "a message that waited", items: []RecordedItem{m("a", "t1", 0, "/work/app"), m("b", "t2", 10, "/work/app"), early(m("c", "t3", 30, "/work/app"), 4), m("d", "t4", 40, "/work/app")}, want: "0@0 1@4 3@40"},
		{name: "one that waited since before the day", items: []RecordedItem{m("a", "t1", 0, "/work/app"), early(m("b", "t2", 10, "/work/app"), -90000000), m("c", "t3", 20, "/work/app")}, want: "2@20"},
		{name: "a command that began in another turn", items: []RecordedItem{m("a", "t1", 0, "/work/app"), m("b", "t2", 10, "/work/app"), segmentCommand("c", "t3", 3, 30, "/work/app", ""), m("d", "t4", 40, "/work/app")}, want: "0@0 1@3 3@40"},
		{name: "a copied record", items: []RecordedItem{elsewhere(m("a", "t1", 0, "/work/app")), m("b", "t1", 5, "/work/app"), m("c", "t2", 10, "/work/app")}, want: "2@10"},
		{name: "a copied record that also waited", items: []RecordedItem{early(elsewhere(m("a", "t1", 9, "/work/app")), 3), m("b", "t2", 10, "/work/app")}, want: "1@10"},
		{name: "a record without a time", items: []RecordedItem{m("a", "t1", 0, "/work/app"), {ID: "b", Turn: "t2", Folder: "/work/app"}, m("c", "t3", 10, "/work/app")}, want: "2@10"},
		{name: "records without a turn are one", items: []RecordedItem{m("a", "", 0, "/work/app"), m("b", "", 5, "/work/app"), m("c", "t1", 10, "/work/app")}, want: "0@0 2@10"},
		{name: "a turn that comes back", items: []RecordedItem{m("a", "t1", 0, "/work/app"), m("b", "t2", 10, "/work/app"), m("c", "t1", 20, "/work/app"), m("d", "t3", 30, "/work/app")}, want: "0@0 3@30"},
		{name: "another repository", items: []RecordedItem{m("a", "t1", 0, "/work/app"), m("b", "t2", 10, "/work/other"), m("c", "t3", 20, "/work/app")}, foreign: []string{"/work/other"}, want: "2@20"},
		{name: "a folder of none", items: []RecordedItem{m("a", "t1", 0, "/work"), m("b", "t2", 10, "/work/app"), m("c", "t3", 20, "/work")}, want: "0@0 1@10 2@20"},
		{name: "another repository inside this one", items: []RecordedItem{m("a", "t1", 0, "/work/app"), m("b", "t2", 10, "/work/app/inner"), m("c", "t3", 20, "/work/app")}, foreign: []string{"/work/app/inner"}, want: "2@20"},
		{name: "a folder of none after another repository", items: []RecordedItem{m("a", "t1", 0, "/work/other"), m("b", "t2", 10, "/work"), m("c", "t3", 20, "/work/app")}, foreign: []string{"/work/other"}, want: "2@20"},
		{name: "a folder of none and the one that spawned it unknown", items: []RecordedItem{m("a", "t1", 0, "/work"), m("b", "t2", 10, "/work/app")}, foreign: []string{""}, want: "1@10"},
		{name: "a command began in another repository", items: []RecordedItem{m("a", "t1", 0, "/work/app"), {ID: "b", Turn: "t2", AtMs: segmentAt(12), Folder: "/work/app", Commands: []RecordedCommand{{StartedMs: segmentAt(10), EndedMs: segmentAt(12), Folder: "/work/other"}}}, m("c", "t3", 20, "/work/app")}, foreign: []string{"/work/other"}, want: "2@20"},
		{name: "no folder is where the session began", items: []RecordedItem{m("a", "t1", 0, ""), segmentCommand("b", "t2", 8, 10, "/work/other", ""), m("c", "t3", 20, "")}, started: "/work/app", foreign: []string{"/work/other"}, want: "2@20"},
		{name: "no folder in a session that began in another repository", items: []RecordedItem{m("a", "t1", 0, ""), segmentCommand("b", "t2", 8, 10, "/work/app", ""), m("c", "t3", 20, "")}, started: "/work/other", foreign: []string{"/work/other"}},
		{name: "a worktree that is gone", items: []RecordedItem{segmentCommand("a", "t1", 0, 2, "/work/gone/pkg", ""), segmentCommand("b", "t2", 8, 10, "/work/other", ""), segmentCommand("c", "t3", 20, 22, "/work/gone", "")}, started: "/work/gone", scope: SessionScopeOriginURL, foreign: []string{"/work/other"}, want: "2@20"},
		{name: "a converted thread", provider: ProviderCodex, items: []RecordedItem{m("a", "rollout-2", 0, ""), m("b", "rollout-4", 1, ""), m("c", "t1", 10, "")}, want: "2@10"},
		{name: "what cxt continued in Codex", provider: ProviderCodex, items: []RecordedItem{m("a", "s-1", 0, ""), m("b", "s-2", 1, ""), m("c", "t1", 10, "")}, want: "2@10"},
		{name: "a commit in the middle of a turn", items: []RecordedItem{m("a", "t1", 0, "/work/app"), segmentCommand("b", "t1", 3, 5, "/work/app", "[main aaaaaaa] change a"), m("c", "t1", 7, "/work/app"), m("d", "t2", 10, "/work/app")}, commits: []RecordedCommit{segmentCommit("a", 4)}, want: "0@0 3@10"},
	} {
		session := RecordedSession{Provider: ProviderClaude, ID: "s", Scope: SessionScopeFolder, StartFolder: tc.started, Items: tc.items}
		if tc.provider != "" {
			session.Provider = tc.provider
		}
		if tc.scope != "" {
			session.Scope = tc.scope
		}
		session.SetForeignFolders(tc.foreign)
		report := saidReport([]RecordedSession{session}, tc.commits...)
		if got := saidMarks(t, segmentSession(t, report, "s").Said); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		if tc.commits != nil && len(segmentSession(t, report, "s").Segments) != 1 {
			t.Errorf("%s: no segment", tc.name)
		}
	}
}

// A record that another session said first is not this session's, and what it
// begins with closes the turn it is in.
func TestMarksOfASessionThatBeginsWithACopy(t *testing.T) {
	first := []RecordedItem{segmentMessage("a", "t1", 0, "/work/app"), segmentMessage("b", "t2", 10, "/work/app")}
	fork := append(slices.Clone(first), segmentMessage("c", "t2", 20, "/work/app"), segmentMessage("d", "t3", 30, "/work/app"))
	report := saidReport([]RecordedSession{
		{Provider: ProviderClaude, ID: "first", Scope: SessionScopeFolder, Items: first},
		{Provider: ProviderClaude, ID: "fork", Scope: SessionScopeFolder, Items: fork},
	})
	if got := saidMarks(t, segmentSession(t, report, "first").Said); got != "0@0 1@10" {
		t.Errorf("the first: %q", got)
	}
	// c is in a turn that began in the first session.
	if got := segmentSession(t, report, "fork"); got.Records != 2 || saidMarks(t, got.Said) != "0@10 1@30" {
		t.Errorf("the fork: %d records, %q", got.Records, saidMarks(t, got.Said))
	}
}

func TestMarksCompareFoldersAsWindowsDoes(t *testing.T) {
	session := RecordedSession{Provider: ProviderClaude, ID: "s", Scope: SessionScopeFolder, Items: []RecordedItem{
		segmentMessage("a", "t1", 0, "C:/Work/App"), segmentMessage("b", "t2", 10, "c:/work/other"), segmentMessage("c", "t3", 20, "c:/work/APP/pkg"), segmentMessage("d", "t4", 30, "C:/Work"),
	}}
	session.SetForeignFolders([]string{"c:/work/other"})
	build := func(caseInsensitive bool) string {
		report := BuildSegmentReport(SegmentInputs{Git: GitRecords{Worktrees: []RecordedWorktree{{Root: "C:/Work/App", Main: true}}, CaseInsensitive: caseInsensitive}, Sessions: []RecordedSession{session}})
		return saidMarks(t, segmentSession(t, report, "s").Said)
	}
	if got := build(true); got != "" {
		t.Errorf("the last turn is outside, and the session was in another repository: %q", got)
	}
	session.Items = session.Items[:3]
	if with, without := build(true), build(false); with != "2@20" || without != "" {
		t.Errorf("without regard to case: %q, with it: %q", with, without)
	}
}

func TestMarksKeepTheNewest(t *testing.T) {
	session := RecordedSession{Provider: ProviderClaude, ID: "s", Scope: SessionScopeFolder}
	for index := range AnchoredSaidLimit + 7 {
		session.Items = append(session.Items, segmentMessage(fmt.Sprintf("m%d", index), fmt.Sprintf("t%d", index), int64(index), "/work/app"))
	}
	marks := segmentSession(t, saidReport([]RecordedSession{session}), "s").Said
	if len(marks) != AnchoredSaidLimit || marks[0].FirstOrdinal != 7 || marks[len(marks)-1].FirstOrdinal != AnchoredSaidLimit+6 {
		t.Fatalf("%d marks from %d to %d", len(marks), marks[0].FirstOrdinal, marks[len(marks)-1].FirstOrdinal)
	}
}

// The report of a session from before the marks is what it was: nothing in it
// names them, so its hash is the same and it is not sent again.
func TestAnOldSessionsReportDoesNotNameTheMarks(t *testing.T) {
	// The last second of 2026-12-29 (UTC).
	at := time.Date(2026, 12, 29, 23, 59, 59, 0, time.UTC).UnixMilli()
	old := RecordedSession{Provider: ProviderClaude, ID: "s", Scope: SessionScopeFolder}
	for index := range int64(3) {
		old.Items = append(old.Items, RecordedItem{ID: fmt.Sprintf("m%d", index), Turn: fmt.Sprintf("t%d", index), AtMs: at + index, Folder: "/work/app"})
	}
	report := saidReport([]RecordedSession{old})
	body := BuildAnchoredUploadPlan(report, nil, sameSubject, "laptop", UploadingPlace{}).Uploads[0].Body
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "said") {
		t.Fatalf("the report of an old session: %s", raw)
	}
}

func TestMarksAreGivenTheirEvents(t *testing.T) {
	marks := []AnchoredSaidMark{{FirstOrdinal: 0, From: "a"}, {FirstOrdinal: 2, From: "b"}, {FirstOrdinal: 4, From: "c"}}
	placed := PlaceSaid(marks, []int{3, 0, 2, 0, 1})
	if want := []AnchoredSaidMark{{FirstOrdinal: 0, From: "a"}, {FirstOrdinal: 2, FirstEvent: 3, From: "b"}, {FirstOrdinal: 4, FirstEvent: 5, From: "c"}}; !reflect.DeepEqual(placed, want) || marks[2].FirstEvent != 0 {
		t.Fatalf("placed: %+v, given: %+v", placed, marks)
	}
	content := []AnchoredContentPart{{Doc: HashContent([]byte("synthetic")), Identity: DocumentIdentityLegacy, Events: 6}}
	body := AnchoredSessionBody{Segments: make([]AnchoredSegment, 1), Said: marks[1:]}
	if other := body; other.AttachContent(content, []int{0, 0}, []int{6, 6}, placed[:2]) || other.Content != nil || other.Said[0].FirstEvent != 0 {
		t.Fatalf("a mark without its event was attached: %+v", other)
	}
	other := body
	if !other.AttachContent(content, []int{0}, []int{6}, placed) || !reflect.DeepEqual(other.Said, placed[1:]) || body.Said[0].FirstEvent != 0 {
		t.Fatalf("attached: %+v, before: %+v", other.Said, body.Said)
	}
}
