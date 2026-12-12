package selfupdate

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeSwapFS is a folder of files in memory, with a clock and the failures a
// test asks for, so that the swap's steps can be tested on every system.
type fakeSwapFS struct {
	files  map[string]fakeFile
	nextID uint64
	now    time.Time
	// fail is asked before every call, with the call and its paths; an
	// error it returns is the call's.
	fail   func(op, from, to string) error
	hidden map[string]bool
	moves  []string
}

type fakeFile struct {
	id      uint64
	content string
}

var (
	errFakeHeld  = errors.New("held by another process")
	errFakeTaken = errors.New("the path exists")
	errFakeOther = errors.New("the disk failed")
)

func newFakeSwapFS() *fakeSwapFS {
	return &fakeSwapFS{files: map[string]fakeFile{}, now: time.Unix(1_700_000_000, 0), hidden: map[string]bool{}}
}

func (f *fakeSwapFS) put(name, content string) Identity {
	f.nextID++
	f.files[name] = fakeFile{id: f.nextID, content: content}
	return Identity{Ino: f.nextID, Known: true}
}

func (f *fakeSwapFS) check(op, from, to string) error {
	if f.fail == nil {
		return nil
	}
	return f.fail(op, from, to)
}

func (f *fakeSwapFS) Move(from, to string) error {
	if err := f.check("move", from, to); err != nil {
		return err
	}
	file, ok := f.files[from]
	if !ok {
		return fs.ErrNotExist
	}
	if _, ok := f.files[to]; ok {
		return errFakeTaken
	}
	delete(f.files, from)
	f.files[to] = file
	f.moves = append(f.moves, filepath.Base(from)+">"+filepath.Base(to))
	return nil
}

func (f *fakeSwapFS) Identity(name string) (Identity, error) {
	if err := f.check("identity", name, ""); err != nil {
		return Identity{}, err
	}
	file, ok := f.files[name]
	if !ok {
		return Identity{}, fs.ErrNotExist
	}
	return Identity{Ino: file.id, Known: true}, nil
}

func (f *fakeSwapFS) CopyNew(from, to string) error {
	if err := f.check("copy", from, to); err != nil {
		return err
	}
	file, ok := f.files[from]
	if !ok {
		return fs.ErrNotExist
	}
	if _, ok := f.files[to]; ok {
		return errFakeTaken
	}
	f.put(to, file.content)
	return nil
}

func (f *fakeSwapFS) Hide(name string) error {
	if err := f.check("hide", name, ""); err != nil {
		return err
	}
	f.hidden[name] = true
	return nil
}

func (f *fakeSwapFS) Remove(name string) error {
	if err := f.check("remove", name, ""); err != nil {
		return err
	}
	if _, ok := f.files[name]; !ok {
		return fs.ErrNotExist
	}
	delete(f.files, name)
	return nil
}

func (f *fakeSwapFS) Held(err error) bool     { return errors.Is(err, errFakeHeld) }
func (f *fakeSwapFS) Taken(err error) bool    { return errors.Is(err, errFakeTaken) }
func (f *fakeSwapFS) Sleep(d time.Duration)   { f.now = f.now.Add(d) }
func (f *fakeSwapFS) Now() time.Time          { return f.now }
func (f *fakeSwapFS) content(name string) any { return f.files[name].content }

// names lists the files of the folder, as base names.
func (f *fakeSwapFS) names() string {
	var names []string
	for name := range f.files {
		names = append(names, filepath.Base(name))
	}
	slices.Sort(names)
	return strings.Join(names, " ")
}

// swapSetup is a program at real, a candidate next to it and a backup.
type swapSetup struct {
	fs                      *fakeSwapFS
	dir, real, next, backup string
	ready, old              string
	expect                  Identity
}

func newSwapSetup() swapSetup {
	fsys := newFakeSwapFS()
	dir := filepath.Join("C", "tools")
	s := swapSetup{fs: fsys, dir: dir, real: filepath.Join(dir, "cxt.exe"), next: filepath.Join(dir, ".cxt-next-r1.exe"),
		backup: filepath.Join("C", "home", ".cxt", "update", "previous", "cxt.new")}
	s.ready, s.old = swapNames(s.real, s.next)
	s.expect = fsys.put(s.real, "old")
	fsys.put(s.next, "new")
	fsys.put(s.backup, "old copy")
	return s
}

// failing makes the call op of from fail with err, times times (-1:
// always).
func failing(op, from string, err error, times int) func(string, string, string) error {
	return func(o, f, _ string) error {
		if o == op && f == from && times != 0 {
			times--
			return err
		}
		return nil
	}
}

func outcomeName(o swapOutcome) string {
	return [...]string{"replaced", "nothing done", "changed meanwhile", "restored from copy", "missing"}[o]
}

func expectOutcome(t *testing.T, err error, want swapOutcome) {
	t.Helper()
	if got := swapOutcomeOf(err); got != want {
		t.Fatalf("outcome %s, want %s (%v)", outcomeName(got), outcomeName(want), err)
	}
}

func TestSwapNames(t *testing.T) {
	real := filepath.Join("C", "tools", "cxt.exe")
	ready, old := swapNames(real, filepath.Join("C", "tools", ".cxt-next-123abc.exe"))
	if ready != filepath.Join("C", "tools", ".cxt-next-123abc.ready.exe") || old != filepath.Join("C", "tools", ".cxt-old-123abc.exe") {
		t.Errorf("ready %s, old %s", ready, old)
	}
}

func TestSwapReplacesTheProgram(t *testing.T) {
	s := newSwapSetup()
	err := swapReplace(s.fs, s.real, s.next, s.expect, s.backup)
	expectOutcome(t, err, swapReplaced)
	if s.fs.content(s.real) != "new" || s.fs.names() != "cxt.exe cxt.new" {
		t.Errorf("files %s, cxt.exe %q", s.fs.names(), s.fs.content(s.real))
	}
	if got := strings.Join(s.fs.moves, " "); got != ".cxt-next-r1.exe>.cxt-next-r1.ready.exe cxt.exe>.cxt-old-r1.exe .cxt-next-r1.ready.exe>cxt.exe" {
		t.Errorf("moves %s", got)
	}
}

// A running program cannot be deleted: the program moved aside stays,
// hidden, for removeLeftovers.
func TestSwapLeavesARunningOldProgramHidden(t *testing.T) {
	s := newSwapSetup()
	s.fs.fail = failing("remove", s.old, errFakeHeld, -1)
	expectOutcome(t, swapReplace(s.fs, s.real, s.next, s.expect, s.backup), swapReplaced)
	if s.fs.content(s.real) != "new" || s.fs.content(s.old) != "old" || !s.fs.hidden[s.old] {
		t.Errorf("files %s, hidden %v", s.fs.names(), s.fs.hidden)
	}
}

// A scanner holding a file for a moment before the path is emptied is waited
// for, up to two seconds.
func TestSwapWaitsForAHolderBeforeTheGap(t *testing.T) {
	for _, from := range []string{"next", "real"} {
		s := newSwapSetup()
		name := map[string]string{"next": s.next, "real": s.real}[from]
		s.fs.fail = failing("move", name, errFakeHeld, 20)
		expectOutcome(t, swapReplace(s.fs, s.real, s.next, s.expect, s.backup), swapReplaced)
		if s.fs.content(s.real) != "new" {
			t.Errorf("%s: cxt.exe %q", from, s.fs.content(s.real))
		}
	}
}

// One that holds longer leaves the program as it is, and the candidate where
// the caller removes it, or removed.
func TestSwapGivesUpBeforeTheGapAndChangesNothing(t *testing.T) {
	for _, c := range []struct {
		from, files string
	}{{"next", ".cxt-next-r1.exe cxt.exe cxt.new"}, {"real", "cxt.exe cxt.new"}} {
		s := newSwapSetup()
		name := map[string]string{"next": s.next, "real": s.real}[c.from]
		s.fs.fail = failing("move", name, errFakeHeld, -1)
		start := s.fs.now
		expectOutcome(t, swapReplace(s.fs, s.real, s.next, s.expect, s.backup), swapNothingDone)
		if s.fs.content(s.real) != "old" || s.fs.names() != c.files {
			t.Errorf("%s: files %s, cxt.exe %q", c.from, s.fs.names(), s.fs.content(s.real))
		}
		if waited := s.fs.now.Sub(start); waited > swapPrepareRetry || waited < swapPrepareRetry/2 {
			t.Errorf("%s: waited %s", c.from, waited)
		}
	}
}

// A file moved aside that is not the program, as when another install put a
// file at the path after Install looked, is moved back.
func TestSwapPutsBackAFileThatChangedMeanwhile(t *testing.T) {
	s := newSwapSetup()
	other := s.fs.put(s.real, "another program")
	if other == s.expect {
		t.Fatal("same identity")
	}
	expectOutcome(t, swapReplace(s.fs, s.real, s.next, s.expect, s.backup), swapChangedMeanwhile)
	if s.fs.content(s.real) != "another program" || s.fs.names() != "cxt.exe cxt.new" {
		t.Errorf("files %s, cxt.exe %q", s.fs.names(), s.fs.content(s.real))
	}
}

// A file put at the path inside the gap is left alone, and the program moved
// aside stays where the error says.
func TestSwapLeavesAFilePutInTheGapAlone(t *testing.T) {
	s := newSwapSetup()
	s.fs.fail = func(op, from, _ string) error {
		if op == "move" && from == s.ready {
			if _, ok := s.fs.files[s.real]; !ok {
				s.fs.put(s.real, "intruder")
			}
		}
		return nil
	}
	err := swapReplace(s.fs, s.real, s.next, s.expect, s.backup)
	expectOutcome(t, err, swapChangedMeanwhile)
	if s.fs.content(s.real) != "intruder" || s.fs.content(s.old) != "old" || !strings.Contains(err.Error(), s.old) {
		t.Errorf("files %s, cxt.exe %q: %v", s.fs.names(), s.fs.content(s.real), err)
	}
	if _, ok := s.fs.files[s.ready]; ok {
		t.Error("the ready file was left")
	}
}

// Filling the gap waits 50 ms at most for a holder.
func TestSwapFillsTheGapAfterAShortHold(t *testing.T) {
	s := newSwapSetup()
	s.fs.fail = failing("move", s.ready, errFakeHeld, 3)
	expectOutcome(t, swapReplace(s.fs, s.real, s.next, s.expect, s.backup), swapReplaced)
	if s.fs.content(s.real) != "new" {
		t.Errorf("cxt.exe %q", s.fs.content(s.real))
	}
}

// When the new program cannot fill the gap, the old one is moved back.
func TestSwapMovesTheProgramBackWhenTheNewOneCannotMoveIn(t *testing.T) {
	for name, err := range map[string]error{"held": errFakeHeld, "another error": errFakeOther} {
		s := newSwapSetup()
		s.fs.fail = failing("move", s.ready, err, -1)
		start := s.fs.now
		got := swapReplace(s.fs, s.real, s.next, s.expect, s.backup)
		expectOutcome(t, got, swapNothingDone)
		if s.fs.content(s.real) != "old" || s.fs.names() != "cxt.exe cxt.new" {
			t.Errorf("%s: files %s, cxt.exe %q", name, s.fs.names(), s.fs.content(s.real))
		}
		if waited := s.fs.now.Sub(start); waited > swapFillRetry {
			t.Errorf("%s: the path was empty for %s", name, waited)
		}
	}
}

// When the old program cannot be moved back either, after ten seconds, the
// backup is copied to the path.
func TestSwapRestoresFromTheCopy(t *testing.T) {
	s := newSwapSetup()
	s.fs.fail = func(op, from, _ string) error {
		if op == "move" && (from == s.ready || from == s.old) {
			return errFakeHeld
		}
		return nil
	}
	start := s.fs.now
	err := swapReplace(s.fs, s.real, s.next, s.expect, s.backup)
	expectOutcome(t, err, swapRestoredFromCopy)
	if s.fs.content(s.real) != "old copy" || s.fs.content(s.old) != "old" || s.fs.content(s.backup) != "old copy" {
		t.Errorf("files %s, cxt.exe %q", s.fs.names(), s.fs.content(s.real))
	}
	if waited := s.fs.now.Sub(start); waited < swapPutBackRetry/2 || waited > swapPutBackRetry+swapFillRetry {
		t.Errorf("waited %s", waited)
	}
}

// When nothing can be put at the path, the error names both copies.
func TestSwapSaysWhereBothCopiesAreWhenThePathStaysEmpty(t *testing.T) {
	for _, backup := range []bool{true, false} {
		s := newSwapSetup()
		s.fs.fail = func(op, from, _ string) error {
			switch {
			case op == "move" && from == s.ready:
				return errFakeOther
			case op == "move" && from == s.old:
				return errFakeOther
			case op == "copy":
				return errFakeOther
			}
			return nil
		}
		name := s.backup
		if !backup {
			name = ""
		}
		err := swapReplace(s.fs, s.real, s.next, s.expect, name)
		expectOutcome(t, err, swapMissing)
		if _, ok := s.fs.files[s.real]; ok || !strings.Contains(err.Error(), s.old) || (backup && !strings.Contains(err.Error(), s.backup)) {
			t.Errorf("backup %v: files %s: %v", backup, s.fs.names(), err)
		}
	}
}

// An unknown identity is never taken for the program's.
func TestSwapRefusesAnUnknownIdentity(t *testing.T) {
	s := newSwapSetup()
	expectOutcome(t, swapReplace(s.fs, s.real, s.next, Identity{}, s.backup), swapChangedMeanwhile)
	if s.fs.content(s.real) != "old" {
		t.Errorf("cxt.exe %q", s.fs.content(s.real))
	}
}

// A program moved aside that cannot be read now, as while a scanner holds
// it, is moved back: a temporary failure, not a changed file.
func TestSwapMovesBackAProgramThatCannotBeRead(t *testing.T) {
	s := newSwapSetup()
	s.fs.fail = failing("identity", s.old, fmt.Errorf("cannot open"), -1)
	expectOutcome(t, swapReplace(s.fs, s.real, s.next, s.expect, s.backup), swapNothingDone)
	if s.fs.content(s.real) != "old" || s.fs.names() != "cxt.exe cxt.new" {
		t.Errorf("files %s, cxt.exe %q", s.fs.names(), s.fs.content(s.real))
	}
}

// A file moved aside that is not known to be the program is never replaced
// by the backup: when it cannot be moved back, it stays where the error says,
// and the path stays empty.
func TestSwapNeverPutsTheBackupInPlaceOfAnotherFile(t *testing.T) {
	for name, fail := range map[string]func(*swapSetup) func(string, string, string) error{
		"another file": func(s *swapSetup) func(string, string, string) error {
			s.fs.put(s.real, "another program")
			return failing("move", s.old, errFakeOther, -1)
		},
		"a file that cannot be read": func(s *swapSetup) func(string, string, string) error {
			return func(op, from, _ string) error {
				if (op == "identity" || op == "move") && from == s.old {
					return errFakeOther
				}
				return nil
			}
		},
	} {
		s := newSwapSetup()
		s.fs.fail = fail(&s)
		err := swapReplace(s.fs, s.real, s.next, s.expect, s.backup)
		expectOutcome(t, err, swapMissing)
		if _, ok := s.fs.files[s.real]; ok || !strings.Contains(err.Error(), s.old) || strings.Contains(err.Error(), s.backup) {
			t.Errorf("%s: files %s: %v", name, s.fs.names(), err)
		}
	}
}

// What a swap that left the path empty says, and what a caller that moved
// the backup says instead.
func TestSwapErrorSaysWhereTheProgramIs(t *testing.T) {
	e := &swapError{outcome: swapMissing, why: errors.New("the new program cannot be moved"), real: `C:\tools\cxt.exe`, old: `C:\tools\.cxt-old-r.exe`, backup: "cxt.new"}
	if got := e.Error(); !strings.Contains(got, "move "+e.old+" back there, or copy cxt.new there") {
		t.Errorf("%s", got)
	}
	if got := e.Missing("", "previous\\cxt"); strings.Contains(got, e.old) || !strings.Contains(got, "copy previous\\cxt there") {
		t.Errorf("%s", got)
	}
}
