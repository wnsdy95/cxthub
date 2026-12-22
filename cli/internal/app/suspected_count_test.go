package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// suspectedContentFake gives each session one event whose text is set per
// session, or fails for the sessions in fail.
type suspectedContentFake struct {
	text  map[string]string
	fail  map[string]bool
	mu    sync.Mutex
	asked []string
}

func (f *suspectedContentFake) ReadSessionParts(_ context.Context, root string, records domain.SessionRecordRanges, ids []string, from domain.SessionPartResume) (domain.SessionPartsRead, error) {
	f.mu.Lock()
	f.asked = append(f.asked, string(records.Provider)+" "+records.ID+" "+strings.Join(ids, ","))
	f.mu.Unlock()
	if f.fail[records.ID] {
		return domain.SessionPartsRead{}, errors.New("unreadable")
	}
	return domain.SessionPartsRead{Parts: []domain.SessionPartRead{{Events: []domain.Event{{Kind: "message", Blocks: []domain.ContentBlock{{Type: "text", Text: f.text[records.ID]}}}}}}}, nil
}

// The count reads each tool's sessions, counts each distinct string once
// under one kind, and applies the filters in turn.
func TestSuspectedCountCountsEveryToolsSessions(t *testing.T) {
	item := func(id string, second int) domain.RecordedItem {
		return domain.RecordedItem{ID: id, Turn: "t1", AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
	}
	session := func(provider domain.ProviderKind, id string, second int) domain.RecordedSession {
		return domain.RecordedSession{Provider: provider, ID: id, Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{item(id+"-1", second)}}
	}
	git := &segmentGitFake{records: domain.GitRecords{Root: "/work/app", Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main"}}}}
	claude := &segmentSourceFake{batch: domain.SessionRecordBatch{Sessions: []domain.RecordedSession{
		session(domain.ProviderClaude, "c1", 1), session(domain.ProviderClaude, "c2", 2), session(domain.ProviderClaude, "broken", 3)}}}
	codex := &segmentSourceFake{batch: domain.SessionRecordBatch{Sessions: []domain.RecordedSession{session(domain.ProviderCodex, "x1", 4)}}}
	content := &suspectedContentFake{fail: map[string]bool{"broken": true}, text: map[string]string{
		// "e:" is an env value, "a:" a settings value, "r:" a run.
		"c1": "e:alpha a:beta r:path/to/x r:stand-in",
		"c2": "e:alpha r:tracked a:listed",
		"x1": "r:left a:beta r:wordy",
	}}
	var trackedAsked []string
	service := NewSuspectedCountService(NewSegmentReportService(git, claude, codex), map[domain.ProviderKind]outbound.SessionContentSource{
		domain.ProviderClaude: content, domain.ProviderCodex: content,
	}, SuspectedFilters{
		Find: func(doc domain.CIRDocument, root string) map[string]SuspectedHit {
			if root != "/work/app" {
				t.Errorf("read at %q", root)
			}
			text := doc.Events[0].Blocks[0].Text
			// Each session's text is seen in one place.
			from := map[string]string{
				"e:alpha a:beta r:path/to/x r:stand-in": "agent",
				"e:alpha r:tracked a:listed":            "user",
				"r:left a:beta r:wordy":                 "command",
			}[text]
			found := map[string]SuspectedHit{}
			for _, word := range strings.Fields(text) {
				kind := map[string]string{"e": "env", "a": "assignment", "r": "run"}[word[:1]]
				found[word[2:]] = SuspectedHit{Kind: kind, From: from}
			}
			return found
		},
		Kinds:   []string{"env", "assignment", "run"},
		Sources: []string{"user", "agent", "command"},
		Shape: func(kind, value string) string {
			if kind != "run" {
				return ""
			}
			if strings.Contains(value, "-") {
				return "dashed"
			}
			return "plain"
		},
		Shapes:      []string{"plain", "dashed"},
		PathLike:    func(_, value string) bool { return strings.Count(value, "/") >= 2 },
		Placeholder: func(value string) bool { return value == "stand-in" },
		Wordy:       func(kind, value string) bool { return kind == "run" && value == "wordy" },
		Tracked: func(_ context.Context, root string, values []string) (map[string]bool, error) {
			trackedAsked = values
			return map[string]bool{"tracked": true}, nil
		},
		Registered: func(root string, values []string) (map[string]bool, error) {
			return map[string]bool{"listed": true}, nil
		},
		Tier: func(string) string { return "standard" },
	})
	count, err := service.CountSuspected(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if count.Sessions != 3 || count.Unread != 1 || count.Tier != "standard" || len(content.asked) != 4 {
		t.Fatalf("sessions %d unread %d tier %q asked %v", count.Sessions, count.Unread, count.Tier, content.asked)
	}
	want := []domain.SuspectedKindCount{
		{Kind: "env", Found: 1, Sessions: 2, AfterPathLike: 1, AfterPlaceholder: 1, AfterWords: 1, AfterTracked: 1, AfterRegistered: 1, RemainingSessions: 2},
		{Kind: "assignment", Found: 2, Sessions: 3, AfterPathLike: 2, AfterPlaceholder: 2, AfterWords: 2, AfterTracked: 2, AfterRegistered: 1, RemainingSessions: 2},
		{Kind: "run", Found: 5, Sessions: 3, AfterPathLike: 4, AfterPlaceholder: 3, AfterWords: 2, AfterTracked: 1, AfterRegistered: 1, RemainingSessions: 1},
	}
	if !reflect.DeepEqual(count.Kinds, want) {
		t.Fatalf("kinds:\n%+v\nwant\n%+v", count.Kinds, want)
	}
	total := domain.SuspectedKindCount{Kind: "total", Found: 8, Sessions: 3, AfterPathLike: 7, AfterPlaceholder: 6, AfterWords: 5, AfterTracked: 4, AfterRegistered: 3, RemainingSessions: 3}
	if count.Total != total {
		t.Fatalf("total %+v", count.Total)
	}
	// What is left, by the first place each string was seen in and, for a
	// kind with shapes, by shape.
	left := []domain.SuspectedLeft{
		{Kind: "env", BySource: []domain.SuspectedBucket{{Name: "user", Count: 1, Sessions: 2}}},
		{Kind: "assignment", BySource: []domain.SuspectedBucket{{Name: "agent", Count: 1, Sessions: 2}}},
		{Kind: "run", ByShape: []domain.SuspectedBucket{{Name: "plain", Count: 1, Sessions: 1}}, BySource: []domain.SuspectedBucket{{Name: "command", Count: 1, Sessions: 1}}},
	}
	if count.Version != domain.SuspectedCountVersion || !reflect.DeepEqual(count.Left, left) {
		t.Fatalf("version %d left:\n%+v\nwant\n%+v", count.Version, count.Left, left)
	}
	// What the filters before it leave out is not looked for.
	if want := []string{"alpha", "beta", "left", "listed", "tracked"}; !reflect.DeepEqual(trackedAsked, want) {
		t.Fatalf("tracked asked about %v", trackedAsked)
	}
}

// What was found while the records were read is taken as it is; a session it
// does not tell of is read for Find, and one it fails for is unread.
func TestSuspectedCountTakesWhatWasFoundWhileReading(t *testing.T) {
	session := func(id string, second int) domain.RecordedSession {
		return domain.RecordedSession{Provider: domain.ProviderClaude, ID: id, Scope: domain.SessionScopeFolder,
			Items: []domain.RecordedItem{{ID: id + "-1", Turn: "t1", AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}}}
	}
	git := &segmentGitFake{records: domain.GitRecords{Root: "/work/app", Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main"}}}}
	claude := &segmentSourceFake{batch: domain.SessionRecordBatch{Sessions: []domain.RecordedSession{session("known", 1), session("other", 2), session("broken", 3)}}}
	content := &suspectedContentFake{text: map[string]string{"other": "beta"}}
	service := NewSuspectedCountService(NewSegmentReportService(git, claude), map[domain.ProviderKind]outbound.SessionContentSource{domain.ProviderClaude: content}, SuspectedFilters{
		Find: func(doc domain.CIRDocument, _ string) map[string]SuspectedHit {
			return map[string]SuspectedHit{doc.Events[0].Blocks[0].Text: {Kind: "run", From: "user"}}
		},
		Read: func(_ context.Context, root string, session domain.SessionRecordRanges, ids []string) (map[string]SuspectedHit, bool, error) {
			if root != "/work/app" || !reflect.DeepEqual(ids, []string{session.ID + "-1"}) {
				t.Errorf("asked at %q for %q", root, ids)
			}
			switch session.ID {
			case "known":
				return map[string]SuspectedHit{"alpha": {Kind: "run", From: "agent"}}, true, nil
			case "broken":
				return nil, false, errors.New("unreadable")
			}
			return nil, false, nil
		},
		Kinds: []string{"run"}, Sources: []string{"user", "agent"},
	})
	count, err := service.CountSuspected(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if count.Sessions != 2 || count.Unread != 1 || count.Total.Found != 2 || count.Total.Sessions != 2 {
		t.Fatalf("%+v", count)
	}
	if len(content.asked) != 1 || !strings.Contains(content.asked[0], "other") {
		t.Fatalf("read again: %q", content.asked)
	}
}
