package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// withFlock makes every attempt at a lock fail with what fail returns for
// its mode, as on a file system that does not lock files; a release is not
// an attempt.
func withFlock(t *testing.T, fail func(mode platform.LockMode) error) {
	t.Helper()
	real := tryLock
	tryLock = func(f *os.File, mode platform.LockMode) (bool, error) {
		if err := fail(mode); err != nil {
			return false, err
		}
		return real(f, mode)
	}
	t.Cleanup(func() { tryLock = real })
}

// A home folder on a file system that does not lock files, as an NFS home
// folder without its lock manager (flock fails with ENOLCK there, and with
// ENOTSUP on a macOS NFS mount without locks): nothing can be saved under
// the update lock. cxt does not ask the question whose answer it could not
// act on, commands start no check that would die at the lock, doctor says
// why with what to do, and `cxt update --check` says so at once instead of
// waiting half a minute and blaming another cxt.
func TestAHomeWithoutFileLocks(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.ENOLCK, syscall.ENOTSUP} {
		t.Run(errno.Error(), func(t *testing.T) {
			withFlock(t, func(platform.LockMode) error { return errno })
			ctx := context.Background()
			f := newFixture(t, nil)

			// A fresh home: WriteCheck locks the file it writes.
			err := f.store.WriteCheck()
			if err == nil || !strings.Contains(err.Error(), "cxt cannot lock files in "+f.home) || !strings.Contains(err.Error(), errno.Error()) ||
				!strings.Contains(err.Error(), "(a network file system?)") {
				t.Errorf("WriteCheck on a file system without locks: %v", err)
			}
			if f.svc.ShouldAsk() {
				t.Error("the question is asked, and nothing it allows can be kept")
			}
			// An answer given anyway (cxt update auto on) is kept: it needs no lock.
			if err := f.svc.SetConsent(ctx, domain.ConsentOn); err != nil {
				t.Fatal(err)
			}
			if consent, _ := f.svc.Consent(); consent != domain.ConsentOn {
				t.Fatalf("the answer was not kept: %v", consent)
			}
			// ~/.cxt and ~/.cxt/update exist now; WriteCheck still fails.
			if err := f.store.WriteCheck(); err == nil || !strings.Contains(err.Error(), "cxt cannot lock files in ") {
				t.Errorf("WriteCheck once ~/.cxt/update exists: %v", err)
			}
			for command := 0; command < 3; command++ {
				if f.svc.CheckOverdue() {
					t.Errorf("command %d starts a check that cannot keep anything", command+1)
				}
				f.now = f.now.Add(time.Hour)
			}

			// Update names the lock and the cause; it is not another cxt.
			err = f.store.Update(ctx, false, func(*domain.UpdateState) error { return nil })
			lock := filepath.Join(f.store.Dir(), lockFile)
			if err == nil || errors.Is(err, outbound.ErrUpdateBusy) || !strings.Contains(err.Error(), "cxt cannot lock "+lock+": "+errno.Error()) {
				t.Errorf("Update: %v", err)
			}

			// Doctor, a month later, says why and what to do.
			f.now = f.now.Add(30 * 24 * time.Hour)
			var failing *domain.SegmentFinding
			for _, finding := range domain.UpdateFindings(f.svc.Facts(ctx)) {
				if finding.Code == "cxt-update-failing" && strings.Contains(finding.What, errno.Error()) {
					failing = &finding
				}
			}
			if failing == nil || !failing.Problem || !strings.Contains(failing.Fix, "file locks") {
				t.Errorf("doctor: %+v", domain.UpdateFindings(f.svc.Facts(ctx)))
			}

			// `cxt update --check` and `cxt update` say so at once.
			start := time.Now()
			for _, run := range []func(context.Context) (domain.UpdateReport, error){f.svc.Check, f.svc.Install} {
				_, err := run(ctx)
				if err == nil || strings.Contains(err.Error(), "another cxt") || !strings.Contains(err.Error(), lock) {
					t.Errorf("cxt update: %v", err)
				}
			}
			if waited := time.Since(start); waited > 5*time.Second {
				t.Errorf("cxt update waited %s for a lock that cannot be taken", waited)
			}
			f.server.mu.Lock()
			requests := len(f.server.requests)
			f.server.mu.Unlock()
			if requests != 0 {
				t.Errorf("%d requests to GitHub, and nothing could be kept", requests)
			}
			f.assertUnchanged()
		})
	}
}

// A lock interrupted by a signal is taken again, not taken for one another
// cxt holds.
func TestAnInterruptedLockIsTakenAgain(t *testing.T) {
	interrupted := false
	withFlock(t, func(platform.LockMode) error {
		if !interrupted {
			interrupted = true
			return syscall.EINTR
		}
		return nil
	})
	store, _ := testStore(t, nil)
	if err := store.Update(context.Background(), false, func(s *domain.UpdateState) error { s.Skip = "9.9.9"; return nil }); err != nil {
		t.Fatalf("an interrupted lock: %v", err)
	}
	if !interrupted || store.Load().Skip != "9.9.9" {
		t.Fatalf("interrupted %v, state %+v", interrupted, store.Load())
	}
}

// WriteCheck's lock of the file it writes, interrupted by a signal, is taken
// again: locks work there, and WriteCheck reports nothing, in a fresh home
// and once ~/.cxt/update exists.
func TestAnInterruptedProbeLockIsTakenAgain(t *testing.T) {
	tries, interrupted := 0, 0
	withFlock(t, func(mode platform.LockMode) error {
		if mode != platform.Shared {
			return nil
		}
		// The first try of each probe is interrupted.
		if tries++; tries%2 == 1 {
			interrupted++
			return syscall.EINTR
		}
		return nil
	})
	store, _ := testStore(t, nil)
	if err := store.WriteCheck(); err != nil || interrupted != 1 {
		t.Fatalf("a fresh home, interrupted %d times: %v", interrupted, err)
	}
	if err := store.Update(context.Background(), false, func(*domain.UpdateState) error { return nil }); err != nil {
		t.Fatal(err)
	}
	tries, interrupted = 0, 0
	if err := store.WriteCheck(); err != nil || interrupted != 2 {
		t.Fatalf("once ~/.cxt/update exists, interrupted %d times: %v", interrupted, err)
	}
}
