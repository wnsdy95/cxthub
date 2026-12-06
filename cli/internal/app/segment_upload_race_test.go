package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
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

// raceLocks are the sessions' locks and send counters of one computer.
// waiting hears of a run that found a lock taken and waits for it; openErr
// makes the locks unusable.
type raceLocks struct {
	mu      sync.Mutex
	held    map[domain.SessionUploadKey]chan struct{}
	sends   map[domain.SessionUploadKey]uint64
	waiting chan struct{}
	openErr error
	// lockErr is what taking any lock answers, when set.
	lockErr error
	// tries counts the locks asked for.
	tries int
}

func (l *raceLocks) OpenSessionLocks(context.Context, string) (outbound.SessionLockPlace, error) {
	if l.openErr != nil {
		return nil, l.openErr
	}
	return l, nil
}

func (l *raceLocks) Sends() (func(domain.SessionUploadKey) uint64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := make(map[domain.SessionUploadKey]uint64, len(l.sends))
	for key, n := range l.sends {
		now[key] = n
	}
	return func(key domain.SessionUploadKey) uint64 { return now[key] }, nil
}

func (l *raceLocks) Lock(ctx context.Context, key domain.SessionUploadKey, busy func()) (outbound.SessionLock, error) {
	l.mu.Lock()
	l.tries++
	if l.lockErr != nil {
		l.mu.Unlock()
		return nil, l.lockErr
	}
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
		busy()
		if l.waiting != nil {
			l.waiting <- struct{}{}
		}
		select {
		case slot <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &raceLock{locks: l, key: key, slot: slot}, nil
}

type raceLock struct {
	locks *raceLocks
	key   domain.SessionUploadKey
	slot  chan struct{}
}

func (l *raceLock) Sends() uint64 {
	l.locks.mu.Lock()
	defer l.locks.mu.Unlock()
	return l.locks.sends[l.key]
}

func (l *raceLock) Sending() error {
	l.locks.mu.Lock()
	defer l.locks.mu.Unlock()
	if l.locks.sends == nil {
		l.locks.sends = map[domain.SessionUploadKey]uint64{}
	}
	l.locks.sends[l.key]++
	return nil
}

func (l *raceLock) Unlock() { <-l.slot }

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
	// notices are what the runs told the person.
	noticeMu sync.Mutex
	notices  []string
	state    *collectorStateFake
	clockMu  sync.Mutex
	now      time.Time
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

// run builds a run that reads the session's records as items, in a
// worktree whose .cxt is the computer's first one.
func (c *raceComputer) run(items ...string) (*SegmentUploadService, *raceSource) {
	return c.runIn(c.records, items...)
}

// runIn builds a run in a worktree whose .cxt keeps records.
func (c *raceComputer) runIn(records *guardRecordsFake, items ...string) (*SegmentUploadService, *raceSource) {
	source := &raceSource{sessions: []domain.RecordedSession{guardSession("s1", items...)}}
	git := &segmentGitFake{records: domain.GitRecords{Root: "/work/app", Worktrees: []domain.RecordedWorktree{{Root: "/work/app", Main: true, Current: "main"}}}}
	repo := func(context.Context, string) (domain.Repo, error) {
		return domain.Repo{ID: domain.HashContent([]byte("synthetic repository")), RemoteURL: "https://example.test/team/app"}, nil
	}
	service := NewSegmentUploadService(NewSegmentReportService(git, source), c.remote, repo, "laptop").
		WithRecordGuard(c.stored).WithUploadRecords(records, c.clock).WithSessionLocks(c.locks, c.notice).
		WithCollectorState(c.state, c.clock, func(context.Context, string) string { return "epoch-1" })
	return service, source
}

func (c *raceComputer) notice(message string) {
	c.noticeMu.Lock()
	defer c.noticeMu.Unlock()
	c.notices = append(c.notices, message)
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

// The push and the collector run in two worktrees of one repository, each
// with its own .cxt, so the collector does not see the push's log line. The
// send counter they share says the push sent the session: the collector does
// not take it as unchanged and keeps the push's report on the server.
func TestCollectorSeesAPushFromAnotherWorktree(t *testing.T) {
	c := newRaceComputer()
	first, _ := c.run("m1", "m2")
	if _, err := first.CollectSegments(context.Background(), "/work/app"); err != nil {
		t.Fatal(err)
	}
	collector, source := c.run("m1", "m2")
	push, _ := c.runIn(&guardRecordsFake{}, "m1", "m2", "m3")
	source.afterRead = func() {
		if _, err := push.PushSegments(context.Background(), "/work/other"); err != nil {
			t.Error(err)
		}
	}
	result, err := collector.CollectSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if got := guardHeld(c.held, "s1"); got != "3 m1..m3" || result.Protected != 1 {
		t.Fatalf("the server holds %q; result %+v", got, result)
	}
}

// A push that finds a session another cxt is uploading says so, waits a
// while, and then leaves that session alone: the rest of the run goes on.
func TestPushSaysItWaitsAndGivesUpOnASessionAnotherRunHolds(t *testing.T) {
	c := newRaceComputer()
	held, err := c.locks.Lock(context.Background(), domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "s1"}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer held.Unlock()
	previous := sessionLockWait
	sessionLockWait = 50 * time.Millisecond
	defer func() { sessionLockWait = previous }()
	push, _ := c.run("m1", "m2")
	result, err := push.PushSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.remote.uploads) != 0 || result.Kept != 1 || result.Busy != 1 || len(result.Sessions) != 1 || result.Sessions[0].State != domain.SegmentPushKept ||
		!strings.Contains(result.Sessions[0].Reason, "another cxt on this computer was uploading this session") {
		t.Fatalf("uploads %d, result %+v", len(c.remote.uploads), result)
	}
	if len(c.notices) != 1 || !strings.Contains(c.notices[0], "another cxt on this computer is uploading claude s1; waiting") {
		t.Fatalf("notices: %q", c.notices)
	}
}

// Where the locks cannot be made, a push says so and uploads as it did
// before there were locks.
func TestPushGoesOnWithoutLocksItCannotMake(t *testing.T) {
	c := newRaceComputer()
	c.locks.openErr = errors.New("permission denied")
	push, _ := c.run("m1", "m2")
	result, err := push.PushSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if got := guardHeld(c.held, "s1"); got != "2 m1..m2" || result.Stored != 1 {
		t.Fatalf("the server holds %q; result %+v", got, result)
	}
	if len(c.notices) != 1 || !strings.Contains(c.notices[0], "the session locks cannot be used here (permission denied)") {
		t.Fatalf("notices: %q", c.notices)
	}
}

// When a lock cannot be taken, what keeps it keeps the others: the run says
// so once, asks for no more locks, and uploads every session without them.
func TestPushSaysOnceItGoesOnWithoutLocksThatCannotBeTaken(t *testing.T) {
	c := newRaceComputer()
	c.locks.lockErr = errors.New("no locks on this file system")
	push, source := c.run("m1", "m2")
	source.sessions = append(source.sessions, guardSession("s2", "n1"))
	result, err := push.PushSegments(context.Background(), "/work/app")
	if err != nil {
		t.Fatal(err)
	}
	if result.Stored != 2 || guardHeld(c.held, "s1") != "2 m1..m2" || guardHeld(c.held, "s2") != "1 n1..n1" {
		t.Fatalf("result %+v; server s1 %q s2 %q", result, guardHeld(c.held, "s1"), guardHeld(c.held, "s2"))
	}
	if len(c.notices) != 1 || !strings.Contains(c.notices[0], "uploading without the session locks for the rest of this run") || c.locks.tries != 1 {
		t.Fatalf("notices %q after %d locks asked for", c.notices, c.locks.tries)
	}
}
