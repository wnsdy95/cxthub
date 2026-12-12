package selfupdate

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// The swap replaces a program that may be running, where the system does
// not let a file be renamed over a running program: on Windows a running
// program's file can be renamed but not replaced or deleted. It moves the
// program aside and the new one in, so the path is empty for the moment
// between those two moves. replaceProgram uses it on Windows; on Unix a
// rename replaces the file in one step.

// swapOutcome is how a swap ended.
type swapOutcome int

const (
	// swapReplaced: the new program is at the path.
	swapReplaced swapOutcome = iota
	// swapNothingDone: the program at the path was not touched, or was put
	// back where it was.
	swapNothingDone
	// swapChangedMeanwhile: another file was put at the path, or moved
	// aside from it, while the swap ran; that file is left as it is.
	swapChangedMeanwhile
	// swapRestoredFromCopy: the program moved aside could not be moved
	// back, and the backup was copied to the path instead.
	swapRestoredFromCopy
	// swapMissing: no program is at the path. The error names where the
	// program moved aside, and the copy, are.
	swapMissing
)

// Retry budgets of the swap. Moves before the path is emptied may wait for
// a scanner or an indexer that holds a file for a moment; the move that
// fills the path again waits only briefly, since every program started
// meanwhile fails; putting the old program back waits longest, since
// nothing else can fill the path.
const (
	swapPrepareRetry = 2 * time.Second
	swapFillRetry    = 50 * time.Millisecond
	swapPutBackRetry = 10 * time.Second
)

// swapFS is what the swap does to files: Windows' calls in swap_windows.go,
// and a fake file system in the tests, which run on every system.
type swapFS interface {
	// Move renames from to to, and fails when to exists; on Windows it is
	// MoveFileExW with MOVEFILE_WRITE_THROUGH and no
	// MOVEFILE_REPLACE_EXISTING.
	Move(from, to string) error
	// Identity is the identity of the file at name.
	Identity(name string) (Identity, error)
	// CopyNew writes a copy of from at to, which must not exist.
	CopyNew(from, to string) error
	// Hide marks the file at name hidden.
	Hide(name string) error
	// Remove deletes the file at name.
	Remove(name string) error
	// Held reports an error of a file another process holds for a moment
	// (a scanner, an indexer), which a later try may not meet.
	Held(err error) bool
	// Taken reports an error of a move to a path that exists.
	Taken(err error) bool
	Sleep(time.Duration)
	Now() time.Time
}

// swapError is a swap that did not replace the program. When it left no
// program at real (swapMissing), old is where the program moved aside is,
// and backup a copy that may be put there instead; Error says so, and a
// caller that moves backup says where it is with Missing.
//
// foreign is a file at old that is not known to be the program: only moving
// it back is said, never copying a backup in its place.
type swapError struct {
	outcome           swapOutcome
	why               error
	real, old, backup string
	foreign           bool
}

func (e *swapError) Error() string {
	if e.outcome == swapMissing {
		return e.Missing(e.old, e.backup)
	}
	return e.why.Error()
}

func (e *swapError) Unwrap() error { return e.why }

// Missing says that nothing is at real, and that the program can be put
// back from old or backup, either of which may be empty.
func (e *swapError) Missing(old, backup string) string {
	if e.foreign {
		backup = ""
	}
	switch {
	case old != "" && backup != "":
		return fmt.Sprintf("%v, and nothing is at %s now: move %s back there, or copy %s there", e.why, e.real, old, backup)
	case old != "":
		return fmt.Sprintf("%v, and nothing is at %s now: move %s back there", e.why, e.real, old)
	case backup != "":
		return fmt.Sprintf("%v, and nothing is at %s now: copy %s there", e.why, e.real, backup)
	}
	return fmt.Sprintf("%v, and nothing is at %s now", e.why, e.real)
}

// swapNames are the names the swap gives the new program, once it is
// ready to move in, and the old one, once it is moved aside, next to the
// program: from a candidate .cxt-next-<r>.exe, .cxt-next-<r>.ready.exe and
// .cxt-old-<r>.exe. install.ps1 names the programs it moves aside the same
// way, and puts the newest .cxt-old-*.exe back when it finds no cxt.exe.
func swapNames(real, next string) (ready, old string) {
	dir, base := filepath.Dir(real), filepath.Base(next)
	r := strings.TrimSuffix(strings.TrimPrefix(base, ".cxt-next-"), ".exe")
	if r == "" || r == base {
		r = strings.TrimPrefix(base, ".")
	}
	return filepath.Join(dir, ".cxt-next-"+r+".ready.exe"), filepath.Join(dir, ".cxt-old-"+r+".exe")
}

// retryHeld runs op until it succeeds, fails otherwise than on a held file,
// or budget has passed.
func retryHeld(fsys swapFS, budget time.Duration, op func() error) error {
	deadline := fsys.Now().Add(budget)
	pause := time.Millisecond
	for {
		err := op()
		if err == nil || !fsys.Held(err) || fsys.Now().Add(pause).After(deadline) {
			return err
		}
		fsys.Sleep(pause)
		pause = min(2*pause, 100*time.Millisecond)
	}
}

// swapReplace puts next at real, in the place of the program there, whose
// identity must be expect. backup is a program that is copied to real when
// the program moved aside cannot be moved back after a failure: a copy of
// that program when an update is installed, the program being put back when
// one is undone; empty when there is none. It runs under update.lock, so that no other cxt swaps at once:
//
//  1. next is renamed to its ready name, while the program is still at real;
//  2. the program is moved aside, to its old name;
//  3. the file moved aside must be the program: one put there meanwhile is
//     moved back, and nothing is done; one that cannot be read is moved back
//     too, as a temporary failure. Neither is replaced by backup when it
//     cannot be moved back;
//  4. the ready file is moved to real. A file put at real meanwhile is left
//     alone. When the move fails otherwise, the program is moved back, or
//     else backup is copied to real;
//  5. the program moved aside is hidden, and deleted when it is not running.
//
// A failure before step 2 changes nothing; the ready file is then removed.
func swapReplace(fsys swapFS, real, next string, expect Identity, backup string) error {
	ready, old := swapNames(real, next)
	fail := func(outcome swapOutcome, why error) error {
		return &swapError{outcome: outcome, why: why, real: real}
	}

	// 1.
	if err := retryHeld(fsys, swapPrepareRetry, func() error { return fsys.Move(next, ready) }); err != nil {
		return fail(swapNothingDone, fmt.Errorf("the new program cannot be made ready: %w", err))
	}
	// 2.
	if err := retryHeld(fsys, swapPrepareRetry, func() error { return fsys.Move(real, old) }); err != nil {
		_ = fsys.Remove(ready)
		return fail(swapNothingDone, fmt.Errorf("%s cannot be moved aside: %w", real, err))
	}
	// From here until a program is at real again, real is empty. restore
	// moves the file at old back; when that fails, and the file is the
	// program (ours), backup is copied to real. A file that is not known
	// to be the program is never replaced by the backup: it stays at old,
	// and the error names it.
	restore := func(outcome swapOutcome, why error, ours bool) error {
		err := retryHeld(fsys, swapPutBackRetry, func() error { return fsys.Move(old, real) })
		switch {
		case err == nil:
			_ = fsys.Remove(ready)
			if !ours {
				why = fmt.Errorf("%v; nothing was done", why)
			}
			return fail(outcome, why)
		case fsys.Taken(err):
			_ = fsys.Remove(ready)
			return fail(swapChangedMeanwhile, fmt.Errorf("%v; another file was put at %s meanwhile, and the file cxt moved aside is %s", why, real, old))
		case ours && backup != "":
			if err := fsys.CopyNew(backup, real); err == nil {
				_ = fsys.Remove(ready)
				return fail(swapRestoredFromCopy, fmt.Errorf("%v; the program could not be moved back from %s, so %s was copied there instead", why, old, backup))
			}
			return &swapError{outcome: swapMissing, why: why, real: real, old: old, backup: backup}
		case ours:
			return &swapError{outcome: swapMissing, why: why, real: real, old: old}
		}
		return &swapError{outcome: swapMissing, why: fmt.Errorf("%v, and the file cxt moved aside could not be moved back", why), real: real, old: old, foreign: true}
	}
	// 3. A file that cannot be read now (held by a scanner) may be the
	// program: a temporary failure, not a changed file.
	id, err := fsys.Identity(old)
	switch {
	case err != nil:
		return restore(swapNothingDone, fmt.Errorf("the program moved aside to %s cannot be read (%w)", old, err), false)
	case !expect.Known || id != expect:
		return restore(swapChangedMeanwhile, fmt.Errorf("%s changed meanwhile", real), false)
	}
	// 4.
	if err := retryHeld(fsys, swapFillRetry, func() error { return fsys.Move(ready, real) }); err != nil {
		if fsys.Taken(err) {
			_ = fsys.Remove(ready)
			return fail(swapChangedMeanwhile, fmt.Errorf("another file was put at %s while cxt replaced it; it is left as it is, and the previous program is %s", real, old))
		}
		return restore(swapNothingDone, fmt.Errorf("the new program cannot be moved to %s: %w", real, err), true)
	}
	// 5. A program still running cannot be deleted; removeLeftovers deletes
	// it once it has ended.
	_ = fsys.Hide(old)
	_ = fsys.Remove(old)
	return nil
}

// swapOutcomeOf is the outcome of err, a swap's error.
func swapOutcomeOf(err error) swapOutcome {
	if err == nil {
		return swapReplaced
	}
	var swap *swapError
	if errors.As(err, &swap) {
		return swap.outcome
	}
	return swapNothingDone
}
