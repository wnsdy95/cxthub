package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// raceSource is a tool's records that can run something once the records
// are read: what another run does while this one goes on.
type raceSource struct {
	sessions  []domain.RecordedSession
	afterRead func()
}

func (f *raceSource) ReadSessionRecords(context.Context, domain.SessionRecordScope) (domain.SessionRecordBatch, error) {
	batch := domain.SessionRecordBatch{Sessions: f.sessions}
	if hook := f.afterRead; hook != nil {
		f.afterRead = nil
		hook()
	}
	return batch, nil
}

// raceStored is the server's report as the record guard reads it, which can
// run something once the report is read.
type raceStored struct {
	*storedRemoteFake
	afterGet func()
}

func (f *raceStored) GetStoredAnchoredSession(ctx context.Context, repo string, provider domain.ProviderKind, id string) (domain.AnchoredSessionStored, error) {
	stored, err := f.storedRemoteFake.GetStoredAnchoredSession(ctx, repo, provider, id)
	if hook := f.afterGet; hook != nil {
		f.afterGet = nil
		hook()
	}
	return stored, err
}

// raceLocks are the sessions' locks of one computer. waiting hears of a
// run that found a lock taken and waits for it.
type raceLocks struct {
	mu      sync.Mutex
	held    map[domain.SessionUploadKey]chan struct{}
	waiting chan struct{}
}

func (l *raceLocks) lock(ctx context.Context, _ string, key domain.SessionUploadKey) (func(), error) {
	l.mu.Lock()
	if l.held == nil {
		l.held = map[domain.SessionUploadKey]chan struct{}{}
	}
	slot := l.held[key]
	if slot == nil {
		slot = make(chan struct{}, 1)
		l.held[key] = slot
	}
	l.mu.Unlock()
	select {
	case slot <- struct{}{}:
	default:
		l.waiting <- struct{}{}
		select {
		case slot <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return func() { <-slot }, nil
}

// raceComputer is one computer with one repository and one session: the
// server keeps what it is sent, the copies and the log are kept under
// .cxt/sessions, and every run takes the session's lock. Each run is built
// with the records it reads.
type raceComputer struct {
	remote  *segmentRemoteFake
	stored  *raceStored
	held    map[string]domain.AnchoredSessionStored
	records *guardRecordsFake
	locks   *raceLocks
	state   *collectorStateFake
	clockMu sync.Mutex
	now     time.Time
}

func newRaceComputer() *raceComputer {
	c := &raceComputer{remote: &segmentRemoteFake{}, held: map[string]domain.AnchoredSessionStored{}, records: &guardRecordsFake{},
		locks: &raceLocks{waiting: make(chan struct{}, 1)}, state: &collectorStateFake{}, now: time.Date(2031, 1, 3, 9, 0, 0, 0, time.UTC)}
	c.stored = &raceStored{storedRemoteFake: &storedRemoteFake{held: c.held}}
	c.remote.answer = func(upload domain.AnchoredSessionUpload) (domain.AnchoredSessionReceipt, error) {
		revision := c.held[upload.SessionID].Revision + 1
		c.held[upload.SessionID] = domain.AnchoredSessionStored{Revision: revision, BodyHash: guardBodyHash(upload.Body), Body: upload.Body}
		return domain.AnchoredSessionReceipt{Revision: revision, BodyHash: guardBodyHash(upload.Body), Changed: true}, nil
	}
	// Automatic reading began before every record of the session.
	c.state.state = domain.CollectorState{Version: domain.CollectorStateVersion, EnabledAt: time.Unix(0, 0).UTC().Format(time.RFC3339Nano)}
	return c
}

// clock moves on each time it is read, as a computer's clock does between
// two runs.
func (c *raceComputer) clock() time.Time {
	c.clockMu.Lock()
	defer c.clockMu.Unlock()
	c.now = c.now.Add(time.Millisecond)
	return c.now
}

// run builds a run that reads the session's records as items.
func (c *raceComputer) run(items ...string) (*SegmentUploadService, *raceSource) {
	source := &raceSource{sessions: []domain.RecordedSession{guardSession("s1", items...)}}
	git := &segmentGitFake{records: domain.GitRecords{Root: "/work/app", Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main"}}}}
	repo := func(context.Context, string) (domain.Repo, error) {
		return domain.Repo{ID: domain.HashContent([]byte("synthetic repository")), RemoteURL: "https://example.test/team/app"}, nil
	}
	service := NewSegmentUploadService(NewSegmentReportService(git, source), c.remote, repo, "laptop").
		WithRecordGuard(c.stored).WithUploadRecords(c.records, c.clock).WithSessionLocks(c.locks.lock).
		WithCollectorState(c.state, c.clock, func(context.Context, string) string { return "epoch-1" })
	return service, source
}

func (c *raceComputer) copyRecords() int {
	record := c.records.records[domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "s1"}]
	if record == nil || record.Report == nil {
		return 0
	}
	return record.Report.Records
}

// The collector compared the session with the server and is about to send
// the report of the records it read, when a person's cxt push sends a report
// of more records. The push waits until the collector is done with the
// session, and then sends its report: the server ends with the newer one,
// never with the collector's older one over it.
func TestCollectorAndPushNeverReplaceANewerReportWithAnOlderOne(t *testing.T) {
	c := newRaceComputer()
	collector, _ := c.run("m1", "m2")
	push, _ := c.run("m1", "m2", "m3")
	pushed := make(chan error, 1)
	c.stored.afterGet = func() {
		go func() {
			_, err := push.PushSegments(context.Background(), "/work/app")
			pushed <- err
		}()
		// The push waits for the session's lock the collector holds, or,
		// without the lock, is done before the collector sends.
		select {
		case <-c.locks.waiting:
		case err := <-pushed:
			pushed <- err
		case <-time.After(5 * time.Second):
			t.Error("the push neither waited nor ended")
		}
	}
	if _, err := collector.CollectSegments(context.Background(), "/work/app"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-pushed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the push did not end")
	}
	if got := guardHeld(c.held, "s1"); got != "3 m1..m3" {
		t.Fatalf("the server holds %q, want the push's report of 3 records", got)
	}
	if c.copyRecords() != 3 {
		t.Fatalf("the copy under .cxt/sessions holds %d records, want 3", c.copyRecords())
	}
}

// The collector sent the session before. It reads the same records again
// and, from its own memory, would take the session as unchanged, when a
// person's cxt push sends a report of more records. The collector neither
// sends its older report nor keeps it as the copy under .cxt/sessions: it
// asks the server, finds the newer report and keeps it.
func TestCollectorDoesNotTakeASessionAsUnchangedAfterAPushSentIt(t *testing.T) {
	c := newRaceComputer()
	first, _ := c.run("m1", "m2")
	if _, err := first.CollectSegments(context.Background(), "/work/app"); err != nil {
		t.Fatal(err)
	}
	if got := guardHeld(c.held, "s1"); got != "2 m1..m2" {
		t.Fatalf("after the first run the server holds %q", got)
	}
	collector, source := c.run("m1", "m2")
	push, _ := c.run("m1", "m2", "m3")
	source.afterRead = func() {
		if _, err := push.PushSegments(context.Background(), "/work/app"); err != nil {
			t.Error(err)
		}
	}
	uploads := len(c.remote.uploads)
	result, err := collector.CollectSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(c.remote.uploads) - uploads; got != 1 {
		t.Fatalf("%d reports were sent, want the push's alone", got)
	}
	if got := guardHeld(c.held, "s1"); got != "3 m1..m3" {
		t.Fatalf("the server holds %q, want the push's report of 3 records", got)
	}
	if c.copyRecords() != 3 {
		t.Fatalf("the copy under .cxt/sessions holds %d records, want the push's 3", c.copyRecords())
	}
	if result.Protected != 1 || len(result.Sessions) != 1 || !strings.Contains(result.Sessions[0].Reason, "newer report of this session") {
		t.Fatalf("result: %+v", result)
	}
	// The next run reads the records the push read, and the server keeps them.
	again, _ := c.run("m1", "m2", "m3")
	if _, err := again.CollectSegments(context.Background(), "/work/app"); err != nil {
		t.Fatal(err)
	}
	if got := guardHeld(c.held, "s1"); got != "3 m1..m3" {
		t.Fatalf("after the next run the server holds %q", got)
	}
}
