package selfupdate

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// heldSource holds the first look for the newest release until release is
// closed, as a slow GitHub does, so that the check holds update.lock.
type heldSource struct {
	inner            *ReleaseSource
	once             sync.Once
	started, release chan struct{}
}

func (h *heldSource) Newest(ctx context.Context) (domain.ReleaseVersion, bool, error) {
	h.once.Do(func() {
		close(h.started)
		<-h.release
	})
	return h.inner.Newest(ctx)
}
func (h *heldSource) Statement(ctx context.Context, tag string, files domain.ReleaseStatementFiles) ([]byte, [][]byte, error) {
	return h.inner.Statement(ctx, tag, files)
}
func (h *heldSource) Archive(ctx context.Context, tag, asset string, w io.Writer) error {
	return h.inner.Archive(ctx, tag, asset, w)
}
func (h *heldSource) ModuleLatest(ctx context.Context) (string, error) {
	return h.inner.ModuleLatest(ctx)
}

// lockedClock is a clock the test moves while a check runs in another
// goroutine.
type lockedClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *lockedClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *lockedClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// answerWhileACheckRuns is a computer where nobody has answered yet: a
// command an agent ran started the check, which only looks and holds
// update.lock while GitHub is slow; after answerAfter, the person answers
// in a terminal, and the check then ends. It returns the person's cxt.
func answerWhileACheckRuns(t *testing.T, answer domain.UpdateConsent, answerAfter time.Duration) (*fixture, *app.SelfUpdateService, *lockedClock) {
	t.Helper()
	ctx := context.Background()
	f := newFixture(t, nil)
	clock := &lockedClock{now: f.now}
	running, _ := domain.ParseReleaseVersion("1.0.0")
	held := &heldSource{inner: f.server.source(), started: make(chan struct{}), release: make(chan struct{})}
	background := app.NewSelfUpdateService(domain.BuildRelease, running, held, verifierFor(t, f.key), f.installer, f.store, clock.Now, func() time.Duration { return 0 })
	person := app.NewSelfUpdateService(domain.BuildRelease, running, f.server.source(), verifierFor(t, f.key), f.installer, f.store, clock.Now, func() time.Duration { return 0 })
	done := make(chan bool)
	go func() { done <- background.Automatic(ctx) }()
	<-held.started
	clock.Add(answerAfter)
	if err := person.SetConsent(ctx, answer); err != nil {
		t.Fatal(err)
	}
	// AfterCommand's check at the end of the command where the answer was
	// given: started or not, it finds the lock busy.
	_ = person.CheckOverdue()
	close(held.release)
	if <-done {
		t.Fatal("the check that only looks installed")
	}
	if state := f.store.Load(); state.LastOutcome != domain.OutcomeNewerAvailable || state.Newest != "9.9.9" {
		t.Fatalf("the check that held the lock: %+v", state)
	}
	return f, person, clock
}

// A yes given while another cxt's check holds the update lock is kept, and
// so is what it does: the next command after that check starts the check
// that installs, rather than none for one to two days.
func TestAYesWhileACheckHoldsTheLock(t *testing.T) {
	ctx := context.Background()
	for _, after := range []time.Duration{0, time.Minute} {
		f, person, clock := answerWhileACheckRuns(t, domain.ConsentOn, after)
		if consent, _ := person.Consent(); consent != domain.ConsentOn {
			t.Fatalf("the answer was not kept: %v", consent)
		}
		clock.Add(time.Minute)
		if !person.CheckOverdue() {
			t.Fatalf("answered %s into the check: the next command starts no check (state %+v)", after, f.store.Load())
		}
		if !person.Automatic(ctx) {
			t.Fatalf("answered %s into the check: the check it starts does not install: %+v", after, f.store.Load())
		}
		// Done: nothing more is due early.
		clock.Add(time.Minute)
		if person.CheckOverdue() {
			t.Errorf("answered %s into the check: a check is still due after the install", after)
		}
	}
}

// A no given while another cxt's check holds the update lock printed the
// decline warning; the next command does not print it again the same day.
func TestANoWhileACheckHoldsTheLock(t *testing.T) {
	ctx := context.Background()
	f, person, clock := answerWhileACheckRuns(t, domain.ConsentOff, time.Minute)
	clock.Add(time.Minute)
	if got := person.Notice(ctx); got != "" {
		t.Fatalf("the warning again a minute after the answer: %q", got)
	}
	clock.Add(25 * time.Hour)
	if got := person.Notice(ctx); got != domain.DeclineWarning {
		t.Fatalf("not the next day: %q (state %+v)", got, f.store.Load())
	}
	if got := person.Notice(ctx); got != "" {
		t.Fatalf("twice the next day: %q", got)
	}
}

// holdTheLock holds update.lock from another goroutine for hold, as a short
// holder does (another cxt marking a notice shown, or a check started), and
// returns once it holds it; the channel is closed when it let go.
func holdTheLock(t *testing.T, store *Store, hold time.Duration) <-chan struct{} {
	t.Helper()
	held, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_ = store.Update(context.Background(), false, func(*domain.UpdateState) error {
			close(held)
			time.Sleep(hold)
			return errors.New("nothing to save")
		})
	}()
	<-held
	return done
}

// An answer given while another cxt holds update.lock for a moment, in the
// same second as the check that only looked: SetConsent waits for the lock,
// so what the answer does is in update.json. A yes clears the next check, a
// day away, which nothing else would: to the second, the yes is not after
// that check (YesSinceLastCheck). A no keeps when the decline warning was
// said.
func TestAnAnswerWaitsForAShortHolderOfTheLock(t *testing.T) {
	ctx := context.Background()
	for _, answer := range []domain.UpdateConsent{domain.ConsentOn, domain.ConsentOff} {
		t.Run(string(answer), func(t *testing.T) {
			f := newFixture(t, nil)
			f.svc.Automatic(ctx)
			if state := f.store.Load(); state.LastOutcome != domain.OutcomeNewerAvailable || state.NextCheck == "" || state.LastCheck != f.now.Format(time.RFC3339) {
				t.Fatalf("the check that only looked: %+v", state)
			}
			done := holdTheLock(t, f.store, 300*time.Millisecond)
			if err := f.svc.SetConsent(ctx, answer); err != nil {
				t.Fatal(err)
			}
			<-done
			state := f.store.Load()
			switch answer {
			case domain.ConsentOn:
				if state.NextCheck != "" {
					t.Errorf("the yes did not clear the next check: %+v", state)
				}
				if !f.svc.CheckOverdue() {
					t.Fatalf("the command where the yes was given starts no check: %+v", state)
				}
				if !f.svc.Automatic(ctx) {
					t.Fatalf("the check after the yes did not install: %+v", f.store.Load())
				}
			case domain.ConsentOff:
				if state.Noticed["decline"] != f.now.Format(time.RFC3339) {
					t.Errorf("the decline warning the no printed is not kept: %+v", state)
				}
			}
		})
	}
}
