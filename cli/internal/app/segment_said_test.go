package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// saidSent are the marks a session's report was last sent with, each as
// "ordinal/event".
func saidSent(t *testing.T, uploads []domain.AnchoredSessionUpload, session string) string {
	t.Helper()
	out := "not sent"
	for _, upload := range uploads {
		if upload.SessionID != session {
			continue
		}
		raw, err := json.Marshal(upload.Body)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Said []struct {
				Ordinal int       `json:"first_ordinal"`
				Event   int       `json:"first_event"`
				From    time.Time `json:"from"`
			} `json:"said"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		if out = ""; body.Said == nil && strings.Contains(string(raw), "said") {
			t.Fatalf("a report without marks names them: %s", raw)
		}
		for _, mark := range body.Said {
			out += fmt.Sprintf("%d/%d ", mark.Ordinal, mark.Event)
		}
	}
	return strings.TrimSpace(out)
}

func saidItem(id, turn string, second int) domain.RecordedItem {
	return domain.RecordedItem{ID: id, Turn: turn, AtMs: collectorDay(second), Folder: "/work/app", Branch: "main"}
}

// A report says what was said when, by record and by event. The conversation is
// not read again for it, and what is taken back goes up at once.
func TestCollectorSendsWhatWasSaidWhen(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	f.source.sealedAt = 2
	sessions := f.claude.batch.Sessions
	sessions[0].Items = append(sessions[0].Items, saidItem("m4", "t2", 5), saidItem("m5", "t3", 6))
	old := saidItem("o1", "t1", 0)
	old.AtMs = domain.SaidSinceMs - 1
	f.claude.batch.Sessions = append(sessions, domain.RecordedSession{Provider: domain.ProviderClaude, ID: "old", Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{old}})
	f.state.state.EnabledAt = "2026-01-01T00:00:00Z"
	if f.run(t); len(f.remote.uploads) != 3 || saidSent(t, f.remote.uploads, "with-commit") != "0/0 3/6 4/8" || saidSent(t, f.remote.uploads, "without-commit") != "0/0" || saidSent(t, f.remote.uploads, "old") != "" {
		t.Fatalf("first run: %d uploads, %q", len(f.remote.uploads), saidSent(t, f.remote.uploads, "with-commit"))
	}
	if f.run(t); len(f.remote.uploads) != 0 || len(f.source.read) != 0 {
		t.Fatalf("nothing changed: %d uploads, %d read", len(f.remote.uploads), len(f.source.read))
	}
	f.claude.batch.Sessions[0].Items = append(f.claude.batch.Sessions[0].Items, saidItem("m6", "t4", 7))
	if f.run(t); saidSent(t, f.remote.uploads, "with-commit") != "0/0 3/6 4/8 5/10" || len(f.source.asked) != 1 || len(f.source.asked[0]) != 2 {
		t.Fatalf("it went on: %q, asked for %v", saidSent(t, f.remote.uploads, "with-commit"), f.source.asked)
	}
	// A folder of the fourth turn turns out to be another repository's.
	f.claude.batch.Sessions[0].Items[3].Folder = "/work/other"
	f.claude.batch.Sessions[0].SetForeignFolders([]string{"/work/other"})
	if f.run(t); saidSent(t, f.remote.uploads, "with-commit") != "4/8 5/10" || len(f.source.read) != 0 {
		t.Fatalf("taken back: %q, %d read", saidSent(t, f.remote.uploads, "with-commit"), len(f.source.read))
	}
}

// A server from before the marks takes reports only without them. The run and
// those of the next day send and compare them so, and offer them again then,
// where they stand without the conversation being read again.
func TestCollectorSendsAServerThatRefusesTheMarksReportsWithoutThem(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	knows, offered := false, 0
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		receipt := domain.AnchoredSessionReceipt{Revision: 1, Changed: true}
		if len(upload.Body.Said) > 0 {
			offered++
			receipt.WithoutSaid = !knows
		}
		return receipt, nil
	}
	if result := f.run(t); result.Stored != 2 || len(f.remote.uploads) != 2 || offered != 1 || f.state.state.SaidRefusedAt == "" {
		t.Fatalf("first run: %+v, %d uploads, %d offered", result, len(f.remote.uploads), offered)
	}
	f.now = f.now.Add(time.Hour)
	if result := f.run(t); len(f.remote.uploads) != 0 || result.Unchanged != 2 {
		t.Fatalf("an hour later: %+v, %d uploads", result, len(f.remote.uploads))
	}
	knows, offered = true, 0
	f.now = f.now.Add(domain.OriginProbeAfter)
	if f.run(t); len(f.remote.uploads) != 2 || offered != 2 || len(f.source.read) != 0 || f.state.state.SaidRefusedAt != "" || saidSent(t, f.remote.uploads, "with-commit") != "0/0" {
		t.Fatalf("a server that learned them: %d uploads, %d offered, %d read, refused at %q", len(f.remote.uploads), offered, len(f.source.read), f.state.state.SaidRefusedAt)
	}
	if result := f.run(t); len(f.remote.uploads) != 0 || result.Unchanged != 2 {
		t.Fatalf("after: %+v, %d uploads", result, len(f.remote.uploads))
	}
}

// What an earlier cxt sent is remembered without where the marks stand: the
// conversation is read once more, and its report sent with them.
func TestCollectorPlacesTheMarksOfAReportAnEarlierVersionSent(t *testing.T) {
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	f.run(t)
	key := domain.CollectorSessionKey(domain.ProviderClaude, "with-commit")
	kept := f.state.state.Sessions[key]
	body := f.remote.uploads[0].Body
	kept.Said, kept.Sent = nil, domain.Fingerprint(body.WithoutSaid())
	f.state.state.Sessions[key] = kept
	if f.run(t); len(f.remote.uploads) != 1 || len(f.source.read) != 1 || saidSent(t, f.remote.uploads, "with-commit") != "0/0" {
		t.Fatalf("after an earlier version: %d uploads, %d read, %q", len(f.remote.uploads), len(f.source.read), saidSent(t, f.remote.uploads, "with-commit"))
	}
	if f.run(t); len(f.remote.uploads) != 0 || len(f.source.read) != 0 {
		t.Fatalf("after that: %d uploads, %d read", len(f.remote.uploads), len(f.source.read))
	}
}

// The first runs of a cxt that makes the marks read again and send at most so
// many of the sessions they stand in, the newest first.
func TestCollectorSendsTheMarksOfSessionsSentBeforeInParts(t *testing.T) {
	const sessions = lateReportsPerRun + 5
	f := newCollectorFixture(t)
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	f.claude.batch.Sessions = nil
	for index := range sessions {
		f.claude.batch.Sessions = append(f.claude.batch.Sessions, domain.RecordedSession{Provider: domain.ProviderClaude, ID: fmt.Sprintf("session-%02d", index), Scope: domain.SessionScopeFolder,
			Items: []domain.RecordedItem{saidItem(fmt.Sprintf("m-%02d", index), "t1", index)}})
	}
	f.run(t)
	for _, upload := range f.remote.uploads {
		key := domain.CollectorSessionKey(upload.Provider, upload.SessionID)
		kept := f.state.state.Sessions[key]
		kept.Said, kept.Sent = nil, domain.Fingerprint(upload.Body.WithoutSaid())
		f.state.state.Sessions[key] = kept
	}
	for run, want := range []int{lateReportsPerRun, 5, 0} {
		result := f.run(t)
		if len(f.remote.uploads) != want || len(f.source.read) != want || result.Unchanged != sessions-want {
			t.Fatalf("run %d: %d uploads, %d read, %d unchanged", run+1, len(f.remote.uploads), len(f.source.read), result.Unchanged)
		}
		for _, upload := range f.remote.uploads {
			if marked := len(upload.Body.Said) == 1; !marked || run == 0 && upload.SessionID < "session-05" {
				t.Fatalf("run %d sent %s, with its mark: %v", run+1, upload.SessionID, marked)
			}
		}
	}
}

// The person who shows teammates what is not pushed yet is not told that only
// they can read it, except of a session nothing of which can be shown.
func TestAPushSaysWhatTeammatesAreShown(t *testing.T) {
	f := newCollectorFixture(t)
	f.now = time.Date(2031, 1, 2, 6, 0, 0, 0, time.UTC)
	copied := domain.RecordedSession{Provider: domain.ProviderClaude, ID: "copied", Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{saidItem("c1", "t1", 20), saidItem("c2", "t2", 21)}}
	for index := range copied.Items {
		copied.Items[index].SetSaidElsewhere()
	}
	f.claude.batch.Sessions = []domain.RecordedSession{copied, {Provider: domain.ProviderClaude, ID: "new", Scope: domain.SessionScopeFolder, Items: []domain.RecordedItem{saidItem("n1", "t1", 30), saidItem("n2", "t2", 31)}}}
	for shown, want := range map[bool]int{false: 2, true: 1} {
		f.remote.answer = func(domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
			return domain.AnchoredSessionReceipt{Revision: 1, Changed: true, RestShown: shown}, nil
		}
		result, err := f.service.PushSegments(context.Background(), "/work/app")
		if err != nil || result.RestShown != shown || result.AfterLastCommit != want {
			t.Errorf("shown %v: %+v %v", shown, result, err)
		}
	}
}
