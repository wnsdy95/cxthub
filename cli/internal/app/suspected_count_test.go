package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// suspectedContentFake gives each session one event whose text is set per
// session, or fails for the sessions in fail.
type suspectedContentFake struct {
	text  map[string]string
	fail  map[string]bool
	asked []string
}

func (f *suspectedContentFake) ReadSessionParts(_ context.Context, root string, records domain.SessionRecordRanges, ids []string, from domain.SessionPartResume) (domain.SessionPartsRead, error) {
	f.asked = append(f.asked, string(records.Provider)+" "+records.ID+" "+strings.Join(ids, ","))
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
		"x1": "r:left a:beta",
	}}
	var trackedAsked []string
	service := NewSuspectedCountService(NewSegmentReportService(git, claude, codex), map[domain.ProviderKind]outbound.SessionContentSource{
		domain.ProviderClaude: content, domain.ProviderCodex: content,
	}, SuspectedFilters{
		Find: func(doc domain.CIRDocument, root string) map[string]string {
			if root != "/work/app" {
				t.Fatalf("read at %q", root)
			}
			found := map[string]string{}
			for _, word := range strings.Fields(doc.Events[0].Blocks[0].Text) {
				kind := map[string]string{"e": "env", "a": "assignment", "r": "run"}[word[:1]]
				found[word[2:]] = kind
			}
			return found
		},
		Kinds:       []string{"env", "assignment", "run"},
		PathLike:    func(value string) bool { return strings.Count(value, "/") >= 2 },
		Placeholder: func(value string) bool { return value == "stand-in" },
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
		{Kind: "env", Found: 1, Sessions: 2, AfterPathLike: 1, AfterPlaceholder: 1, AfterTracked: 1, AfterRegistered: 1, RemainingSessions: 2},
		{Kind: "assignment", Found: 2, Sessions: 3, AfterPathLike: 2, AfterPlaceholder: 2, AfterTracked: 2, AfterRegistered: 1, RemainingSessions: 2},
		{Kind: "run", Found: 4, Sessions: 3, AfterPathLike: 3, AfterPlaceholder: 2, AfterTracked: 1, AfterRegistered: 1, RemainingSessions: 1},
	}
	if !reflect.DeepEqual(count.Kinds, want) {
		t.Fatalf("kinds:\n%+v\nwant\n%+v", count.Kinds, want)
	}
	total := domain.SuspectedKindCount{Kind: "total", Found: 7, Sessions: 3, AfterPathLike: 6, AfterPlaceholder: 5, AfterTracked: 4, AfterRegistered: 3, RemainingSessions: 3}
	if count.Total != total {
		t.Fatalf("total %+v", count.Total)
	}
	if want := []string{"alpha", "beta", "left", "listed", "path/to/x", "stand-in", "tracked"}; !reflect.DeepEqual(trackedAsked, want) {
		t.Fatalf("tracked asked about %v", trackedAsked)
	}
}
