package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/storage"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func (f *collectorFixture) entitle(index int, title domain.RecordedTitle) {
	f.claude.batch.Sessions[index].SetTitle(title)
}

func sentTitle(uploads []domain.AnchoredSessionUpload, session string) string {
	for _, upload := range uploads {
		if upload.SessionID == session && upload.Body.Title != nil {
			return upload.Body.Title.Text
		}
	}
	return ""
}

// A report goes up with the title of its session, masked, and once more when
// the title changes. A run that cannot mask it sends none.
func TestCollectorSendsTheTitleOfASession(t *testing.T) {
	f := newCollectorFixture(t)
	f.entitle(0, domain.RecordedTitle{Text: "Orders synthetic", By: domain.SessionTitleByPerson, Item: "m2"})
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	f.service.WithTitleMask(maskSynthetic)
	f.run(t)
	if got := sentTitle(f.remote.uploads, "with-commit"); len(f.remote.uploads) != 2 || got != "Orders ***" || sentTitle(f.remote.uploads, "without-commit") != "" {
		t.Fatalf("first run: %q of %d uploads", got, len(f.remote.uploads))
	}
	for _, upload := range f.remote.uploads {
		if title := upload.Body.Title; title != nil && (title.By != domain.SessionTitleByPerson || title.AtOrdinal == nil || *title.AtOrdinal != 1) {
			t.Fatalf("the title: %+v", title)
		}
	}
	if f.run(t); len(f.remote.uploads) != 0 {
		t.Fatalf("nothing changed, and %d reports were sent", len(f.remote.uploads))
	}
	f.entitle(0, domain.RecordedTitle{Text: "Main work session", By: domain.SessionTitleByPerson, Item: "m3"})
	if f.run(t); len(f.remote.uploads) != 1 || sentTitle(f.remote.uploads, "with-commit") != "Main work session" || len(f.source.read) != 0 {
		t.Fatalf("a new title: %+v, %d conversations read", f.remote.uploads, len(f.source.read))
	}
	f.service.WithTitleMask(func(context.Context, string) (func(string) string, error) {
		return nil, errors.New("held by another program")
	})
	if f.run(t); len(f.remote.uploads) != 1 || f.remote.uploads[0].Body.Title != nil {
		t.Fatalf("without the mask: %+v", f.remote.uploads)
	}
}

// The first runs of a cxt that reads titles would send every session it knows
// once more. They send the newest ones first and only so many at a time, and a
// session that went on with the others. A person's push sends them all.
func TestCollectorSendsTheTitlesOfSessionsSentBeforeInParts(t *testing.T) {
	const sessions = 2*lateReportsPerRun + 5
	begin := func(t *testing.T) *collectorFixture {
		f := newCollectorFixture(t)
		f.claude.batch.Sessions = nil
		for index := range sessions {
			f.claude.batch.Sessions = append(f.claude.batch.Sessions, domain.RecordedSession{Provider: domain.ProviderClaude, ID: fmt.Sprintf("session-%02d", index), Scope: domain.SessionScopeFolder,
				Items: []domain.RecordedItem{{ID: fmt.Sprintf("m-%02d", index), Turn: "t1", AtMs: collectorDay(index), Folder: "/work/app", Branch: "main"}}})
		}
		f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
		f.service.WithTitleMask(maskSynthetic)
		if f.run(t); len(f.remote.uploads) != sessions {
			t.Fatalf("%d reports sent at first", len(f.remote.uploads))
		}
		for index := range sessions {
			f.entitle(index, domain.RecordedTitle{Text: "Orders page", By: domain.SessionTitleByTool, Item: fmt.Sprintf("m-%02d", index)})
		}
		return f
	}
	sent := func(f *collectorFixture) string {
		out := ""
		for _, upload := range f.remote.uploads {
			if upload.Body.Title == nil {
				t.Errorf("%s went up without its title", upload.SessionID)
			}
			out += " " + strings.TrimPrefix(upload.SessionID, "session-")
		}
		return out
	}
	from := func(first, last int, more ...int) string {
		out := ""
		for index := range sessions {
			if index >= first && index <= last || slices.Contains(more, index) {
				out += fmt.Sprintf(" %02d", index)
			}
		}
		return out
	}

	f := begin(t)
	// The oldest one went on: it goes up for that, with its title.
	f.claude.batch.Sessions[0].Items = append(f.claude.batch.Sessions[0].Items, domain.RecordedItem{ID: "more", Turn: "t2", AtMs: collectorDay(100), Folder: "/work/app", Branch: "main"})
	// One the last run held back is not counted.
	held := f.state.state.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "session-40")]
	held.HeldBack = "the records it read"
	f.state.state.Sessions[domain.CollectorSessionKey(domain.ProviderClaude, "session-40")] = held
	for run, want := range []string{from(24, 44, 0), from(4, 23), from(1, 3), ""} {
		result := f.run(t)
		if got := sent(f); got != want || result.Stored != len(f.remote.uploads) || result.Unchanged != sessions-len(f.remote.uploads) {
			t.Fatalf("run %d sent%s, want%s: %d stored, %d unchanged", run+1, got, want, result.Stored, result.Unchanged)
		}
	}

	f = begin(t)
	f.remote.uploads = nil
	if _, err := f.service.PushSegments(context.Background(), "/work/app"); err != nil || sent(f) != from(0, sessions) {
		t.Fatalf("a person's push sent%s, %v", sent(f), err)
	}
}

// A server from before the titles takes reports only without them. The run and
// those of the next day send and compare them so, and offer them again then.
func TestCollectorSendsAServerThatRefusesTitlesReportsWithoutThem(t *testing.T) {
	f := newCollectorFixture(t)
	f.service.WithTitleMask(maskSynthetic)
	for index := range f.claude.batch.Sessions {
		f.entitle(index, domain.RecordedTitle{Text: "Main work session", By: domain.SessionTitleByTool})
	}
	f.began(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC))
	knows, offered := false, 0
	f.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		receipt := domain.AnchoredSessionReceipt{Revision: 1, Changed: true}
		if upload.Body.Title != nil {
			offered++
			receipt.WithoutTitle = !knows
		}
		return receipt, nil
	}
	if result := f.run(t); result.Stored != 2 || len(f.remote.uploads) != 2 || offered != 1 || f.state.state.TitleRefusedAt == "" {
		t.Fatalf("first run: %+v, %d uploads, %d offered", result, len(f.remote.uploads), offered)
	}
	f.now = f.now.Add(time.Hour)
	if result := f.run(t); len(f.remote.uploads) != 0 || result.Unchanged != 2 {
		t.Fatalf("an hour later: %+v, %d uploads", result, len(f.remote.uploads))
	}
	knows, offered = true, 0
	f.now = f.now.Add(domain.OriginProbeAfter)
	if f.run(t); len(f.remote.uploads) != 2 || offered != 2 || f.state.state.TitleRefusedAt != "" {
		t.Fatalf("a server that learned them: %d uploads, %d offered, refused at %q", len(f.remote.uploads), offered, f.state.state.TitleRefusedAt)
	}
	if result := f.run(t); len(f.remote.uploads) != 0 || result.Unchanged != 2 {
		t.Fatalf("after: %+v, %d uploads", result, len(f.remote.uploads))
	}
}

// A copy is sent again with its title masked by what is listed now, and not at
// all when that cannot be read.
func TestResendMasksTheTitleOfACopy(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	f := newCollectorFixture(t)
	f.entitle(0, domain.RecordedTitle{Text: "Orders synthetic", By: domain.SessionTitleByPerson})
	files := storage.NewSessionUploadFiles(func(context.Context, string) (string, bool) { return dir, true })
	f.service.WithTitleMask(noSubjectMask).WithUploadRecords(files, func() time.Time { return f.now })
	if _, err := f.service.PushSegments(ctx, "/work/app"); err != nil {
		t.Fatal(err)
	}
	if got := sentTitle(f.remote.uploads, "with-commit"); got != "Orders synthetic" {
		t.Fatalf("first upload: %q", got)
	}
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "with-commit"}
	f.service.WithTitleMask(func(context.Context, string) (func(string) string, error) {
		return nil, errors.New("held by another program")
	})
	f.remote.uploads = nil
	if _, err := f.service.ResendSession(ctx, "/work/app", key); err == nil || len(f.remote.uploads) != 0 {
		t.Fatalf("a copy was sent although its title could not be masked: %v", err)
	}
	f.service.WithTitleMask(maskSynthetic)
	if _, err := f.service.ResendSession(ctx, "/work/app", key); err != nil || sentTitle(f.remote.uploads, "with-commit") != "Orders ***" {
		t.Fatalf("sent again: %q %v", sentTitle(f.remote.uploads, "with-commit"), err)
	}
	record, err := files.ReadSessionUpload(ctx, "/work/app", key, true)
	if err != nil || record.Report == nil || record.Report.Title == nil || record.Report.Title.Text != "Orders ***" {
		t.Fatalf("the copy after that: %+v %v", record.Report, err)
	}
}
