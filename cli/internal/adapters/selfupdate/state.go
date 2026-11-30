package selfupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// Files of the state, under the user's ~/.cxt.
const (
	consentFile  = "update-auto"
	stateDirName = "update"
	stateFile    = "update.json"
	lockFile     = "update.lock"
	crashFile    = "crashes"
	// SystemSwitchFile turns automatic updates off for every user of a
	// computer, when root owns it.
	SystemSwitchFile = domain.SystemSwitchPath
)

// Limits on what the state files may hold.
const (
	stateLimit = 1 << 20
	crashLimit = 64 << 10
	lockWait   = 30 * time.Second
)

// StoreOptions configure a Store; tests set every field.
type StoreOptions struct {
	// Home is the user's home folder.
	Home string
	// SystemFile is /etc/cxt/update.json by default.
	SystemFile string
	// Getenv reads the environment; os.Getenv by default.
	Getenv func(string) string
	// EUID defaults to os.Geteuid(); Root, to whether it is 0.
	EUID *int
	Root *bool
}

// Store keeps the update state in ~/.cxt/update and the person's answer in
// ~/.cxt/update-auto.
type Store struct {
	home, cxtDir, dir, systemFile string
	getenv                        func(string) string
	euid                          int
	root                          bool
}

// NewStore creates the store.
func NewStore(opt StoreOptions) *Store {
	if opt.SystemFile == "" {
		opt.SystemFile = SystemSwitchFile
	}
	if opt.Getenv == nil {
		opt.Getenv = os.Getenv
	}
	s := &Store{home: opt.Home, cxtDir: filepath.Join(opt.Home, ".cxt"), systemFile: opt.SystemFile, getenv: opt.Getenv, euid: os.Geteuid()}
	s.dir = filepath.Join(s.cxtDir, stateDirName)
	if opt.EUID != nil {
		s.euid = *opt.EUID
	}
	s.root = s.euid == 0
	if opt.Root != nil {
		s.root = *opt.Root
	}
	return s
}

// Dir is ~/.cxt/update.
func (s *Store) Dir() string { return s.dir }

// systemSwitch reads /etc/cxt/update.json. The file can only turn automatic
// updates off, so following a symbolic link to it adds no risk: it is read
// through links, as configuration tools (NixOS, Ansible, stow) install /etc
// files. A file that root owns counts as off unless it says {"auto":"on"},
// whatever its mode: one that does not read exactly, or that cannot be read
// at all, is the administrator's and counts as off. A file root does not own
// is ignored. note says why, when the file is ignored or counts as off
// without saying {"auto":"off"}.
func (s *Store) systemSwitch() (off bool, note string) {
	cannotRead := func(err error) (bool, string) {
		return true, fmt.Sprintf("cannot be read (%v), so it counts as off", err)
	}
	// O_NONBLOCK: a FIFO put there must not stop cxt.
	f, err := os.OpenFile(s.systemFile, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		info, serr := os.Stat(s.systemFile)
		switch {
		case os.IsNotExist(serr), errors.Is(serr, syscall.ENOTDIR):
			if _, lerr := os.Lstat(s.systemFile); lerr == nil {
				return false, "is a symbolic link to a file that does not exist, so it is ignored"
			}
			return false, ""
		case serr != nil:
			return cannotRead(serr)
		case !info.Mode().IsRegular():
			return false, "is not a regular file, so it is ignored"
		}
		if uid, ok := ownerOf(info); !ok || uid != 0 {
			return false, "does not belong to root, so it is ignored"
		}
		return cannotRead(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return cannotRead(err)
	}
	if !info.Mode().IsRegular() {
		return false, "is not a regular file, so it is ignored"
	}
	if uid, ok := ownerOf(info); !ok || uid != 0 {
		return false, "does not belong to root, so it is ignored"
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil {
		return cannotRead(err)
	}
	var setting struct {
		Auto string `json:"auto"`
	}
	if json.Unmarshal(raw, &setting) == nil {
		switch strings.ToLower(strings.TrimSpace(setting.Auto)) {
		case "on":
			return false, ""
		case "off":
			return true, ""
		}
	}
	return true, `does not say {"auto":"off"} or {"auto":"on"}, so it counts as off`
}

// stateProblem says why ~/.cxt or ~/.cxt/update cannot be used.
func (s *Store) stateProblem() string {
	if s.home == "" || !filepath.IsAbs(s.home) {
		return "the home folder is unknown"
	}
	for _, dir := range []string{s.cxtDir, s.dir} {
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return dir + " cannot be read: " + err.Error()
		}
		if !info.IsDir() {
			return dir + " is not a folder"
		}
		if uid, ok := ownerOf(info); !ok || uid != s.euid {
			return dir + " belongs to another user (fix: sudo chown -R \"$(id -un)\" " + dir + ")"
		}
	}
	return ""
}

// Switches reads every switch but the build kind.
func (s *Store) Switches() domain.UpdateSwitches {
	sw := domain.UpdateSwitches{Env: s.getenv("CXT_AUTO_UPDATE"), CI: s.getenv("CI"), Root: s.root, StateProblem: s.stateProblem()}
	sw.SystemOff, sw.SystemNote = s.systemSwitch()
	name := filepath.Join(s.cxtDir, consentFile)
	raw, err := providerfs.ReadRegularFile(name)
	switch {
	case os.IsNotExist(err):
		sw.Consent = domain.ConsentUnanswered
	case err != nil:
		sw.Consent, sw.ConsentDamaged = domain.ConsentOff, true
	default:
		sw.Consent, sw.ConsentDamaged = domain.ParseUpdateConsent(raw)
		if info, err := os.Lstat(name); err == nil && info.Mode().IsRegular() && !sw.ConsentDamaged {
			sw.ConsentAt = info.ModTime()
		}
	}
	return sw
}

// HomeProblem refuses a HOME of another user under sudo: what cxt wrote there
// would belong to root.
func (s *Store) HomeProblem() string {
	if s.root {
		owner, known := -1, false
		if info, err := os.Stat(s.home); err == nil {
			owner, known = ownerOf(info)
		}
		if !known || owner != 0 {
			return "cxt update does not run as root with the HOME of another user, since the files it keeps there would belong to root. " +
				"To update a cxt that root owns, run the install script with sudo (" + domain.InstallScriptSudoLine + "), or use sudo -H"
		}
	}
	return s.stateProblem()
}

// WriteCheck fails where SetConsent or Update would, and leaves nothing
// behind. It writes the size of an answer to a new file in ~/.cxt, where
// SetConsent keeps the answer and Update makes ~/.cxt/update (in the home
// folder while there is no ~/.cxt), locks that file as Update locks
// update.lock, and removes it again; once ~/.cxt/update exists, it does the
// same there, opens its update.lock as Update does, and finds update.json
// missing or a regular file, the only kind Update replaces. An empty file
// needs no free space, so something is written: a full disk fails here as it
// fails them, and so does a file system that does not lock files. A write
// that the permissions of the folder or file allow but the system refused
// (a read-only file system, or a sandbox that keeps this process from
// writing there) wraps outbound.ErrUpdateWriteRefused.
func (s *Store) WriteCheck() error {
	if problem := s.HomeProblem(); problem != "" {
		return errors.New(problem)
	}
	dir := s.cxtDir
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		dir = s.home
	}
	if err := writeAndRemove(dir); err != nil {
		return s.writeCheckFailure(s.cxtDir, dir, err)
	}
	if _, err := os.Lstat(s.dir); os.IsNotExist(err) {
		// Update makes it in the folder just written.
		return nil
	}
	if err := writeAndRemove(s.dir); err != nil {
		return s.writeCheckFailure(s.dir, s.dir, err)
	}
	// A missing lock is made by Update in the folder just written.
	lock, err := s.openLock(false)
	if err != nil && !os.IsNotExist(err) {
		return s.writeCheckFailure(filepath.Join(s.dir, lockFile), filepath.Join(s.dir, lockFile), err)
	}
	if lock != nil {
		_ = lock.Close()
	}
	name := filepath.Join(s.dir, stateFile)
	if info, err := os.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("cxt cannot write %s: it is not a regular file (a folder or a symbolic link), and cxt replaces only a regular file; remove it", name)
	} else if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("cxt cannot write %s: %w", name, err)
	}
	return nil
}

// writeCheckFailure is the error of WriteCheck for what failed at name,
// written in or as at: a lock that does not work as it is, any other error
// as one of writing.
func (s *Store) writeCheckFailure(name, at string, err error) error {
	var failure *lockFailure
	if errors.As(err, &failure) {
		return failure
	}
	err = fmt.Errorf("cxt cannot write %s: %w", name, err)
	if refusedWrite(err) && permitsWrite(at, s.euid) {
		return &writeRefused{err}
	}
	return err
}

// refusedWrite reports whether err is a write the system refused, not a
// full disk or a broken disk.
func refusedWrite(err error) bool {
	return errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)
}

// permitsWrite reports whether the permissions of name, a folder or file of
// the user euid, let that user write it: a write refused all the same was
// refused by the system, as a sandbox or a read-only mount refuses it, and
// not by permissions that only the person can change.
func permitsWrite(name string, euid int) bool {
	info, err := os.Stat(name)
	if err != nil {
		return false
	}
	uid, ok := ownerOf(info)
	return ok && uid == euid && info.Mode().Perm()&0o200 != 0
}

// writeRefused is a write that the permissions allow and the system
// refused.
type writeRefused struct{ err error }

func (e *writeRefused) Error() string   { return e.err.Error() }
func (e *writeRefused) Unwrap() []error { return []error{e.err, outbound.ErrUpdateWriteRefused} }

// writeAndRemove writes a few bytes to a new file in dir, takes a lock of it
// as Update takes one of update.lock, and removes it.
func writeAndRemove(dir string) error {
	f, err := createTemp(dir, ".cxt-write-check-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write([]byte("off\n"))
	if err == nil {
		err = probeLock(f, dir)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// probeLock takes and releases a shared lock of f, a file of its own in dir,
// without waiting.
func probeLock(f *os.File, dir string) error {
	for {
		err := flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		switch {
		case err == nil:
			_ = flock(int(f.Fd()), syscall.LOCK_UN)
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		case lockBusy(err):
			// Held by another process: locks work.
			return nil
		}
		return &lockFailure{what: "files in " + dir, err: err}
	}
}

// flock is syscall.Flock; a test makes it fail as a file system that does
// not lock files does. createTemp is os.CreateTemp; a test makes it fail as
// a sandbox refuses a write.
var (
	flock      = syscall.Flock
	createTemp = os.CreateTemp
)

// lockBusy reports whether an error of flock means that another process
// holds the lock.
func lockBusy(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}

// lockFailure is a lock that failed for another reason than a holder: the
// file system does not lock files, as an NFS home folder without its lock
// manager, where every lock fails the same way.
type lockFailure struct {
	what string
	err  error
}

func (e *lockFailure) Error() string {
	text := "cxt cannot lock " + e.what + ": " + e.err.Error()
	if errors.Is(e.err, syscall.ENOLCK) || errors.Is(e.err, syscall.ENOTSUP) || errors.Is(e.err, syscall.EOPNOTSUPP) {
		text += " (a network file system?)"
	}
	return text
}

func (e *lockFailure) Unwrap() []error { return []error{e.err, outbound.ErrUpdateNoLocks} }

// SetConsent writes the person's answer, and dates the file at, which
// Switches reads back as when the answer was given.
func (s *Store) SetConsent(consent domain.UpdateConsent, at time.Time) error {
	if problem := s.HomeProblem(); problem != "" {
		return errors.New(problem)
	}
	if err := os.MkdirAll(s.cxtDir, 0o700); err != nil {
		return err
	}
	name := filepath.Join(s.cxtDir, consentFile)
	if err := providerfs.WriteRegularFileAtomic(name, []byte(string(consent)+"\n"), 0o600); err != nil {
		return err
	}
	if !at.IsZero() {
		// Without it, the file keeps the time of the write.
		_ = os.Chtimes(name, at, at)
	}
	return nil
}

// Load reads the state; a missing, damaged or foreign file is an empty state.
func (s *Store) Load() domain.UpdateState {
	f, err := openRegular(filepath.Join(s.dir, stateFile))
	if err != nil {
		return domain.UpdateState{}
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, stateLimit))
	var state domain.UpdateState
	if err != nil || json.Unmarshal(raw, &state) != nil || state.Version != domain.UpdateStateVersion {
		return domain.UpdateState{}
	}
	return state
}

// SavedAt is the modification time of update.json; zero when there is none.
func (s *Store) SavedAt() time.Time {
	info, err := os.Lstat(filepath.Join(s.dir, stateFile))
	if err != nil || !info.Mode().IsRegular() {
		return time.Time{}
	}
	return info.ModTime()
}

// ensureDir makes ~/.cxt/update, owned by this user and closed to others.
// It is the one way into writing anything under ~/.cxt/update, so it refuses
// what HomeProblem refuses: as root with the HOME of another user, every file
// it made would belong to root and lock that user out of ~/.cxt.
func (s *Store) ensureDir() error {
	if problem := s.HomeProblem(); problem != "" {
		return errors.New(problem)
	}
	return os.MkdirAll(s.dir, 0o700)
}

// lock takes ~/.cxt/update/update.lock. The lock is never deleted; a holder
// that dies releases it. Only a lock another process holds is busy: a lock
// that fails for another reason, as on a file system that does not lock
// files, is an error that names update.lock.
func (s *Store) lock(ctx context.Context, wait bool) (unlock func(), err error) {
	if err := s.ensureDir(); err != nil {
		return nil, err
	}
	lock, err := s.openLock(true)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	for {
		err := flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !lockBusy(err) {
			_ = lock.Close()
			return nil, &lockFailure{what: filepath.Join(s.dir, lockFile), err: err}
		}
		if !wait || time.Now().After(deadline) {
			_ = lock.Close()
			return nil, outbound.ErrUpdateBusy
		}
		select {
		case <-ctx.Done():
			_ = lock.Close()
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return func() {
		_ = flock(int(lock.Fd()), syscall.LOCK_UN)
		_ = lock.Close()
	}, nil
}

// openLock opens ~/.cxt/update/update.lock for writing, and only as a
// regular file of this user; create makes it when it is missing.
func (s *Store) openLock(create bool) (*os.File, error) {
	flags := os.O_RDWR | syscall.O_NOFOLLOW
	if create {
		flags |= os.O_CREATE
	}
	lock, err := os.OpenFile(filepath.Join(s.dir, lockFile), flags, 0o600)
	if err != nil {
		return nil, err
	}
	if info, err := lock.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = lock.Close()
		return nil, os.ErrPermission
	} else if uid, ok := ownerOf(info); !ok || uid != s.euid {
		_ = lock.Close()
		return nil, os.ErrPermission
	}
	return lock, nil
}

// Update runs change under ~/.cxt/update/update.lock and saves the state
// when change returns nil.
func (s *Store) Update(ctx context.Context, wait bool, change func(*domain.UpdateState) error) error {
	unlock, err := s.lock(ctx, wait)
	if err != nil {
		return err
	}
	defer unlock()
	state := s.Load()
	if err := change(&state); err != nil {
		return err
	}
	state.Version = domain.UpdateStateVersion
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return providerfs.WriteRegularFileAtomic(filepath.Join(s.dir, stateFile), append(raw, '\n'), 0o600)
}

// NoteCrash appends one line to the crash log. When the log would grow past
// its limit, it is first pruned to what the rollback can still use, under
// the update lock if that is free at once. It is skipped on any error, and
// it never waits.
func (s *Store) NoteCrash(where, version string, at time.Time) {
	if s.ensureDir() != nil {
		return
	}
	name := filepath.Join(s.dir, crashFile)
	line := domain.UpdateCrashLine(where, version, at)
	full := func() bool {
		info, err := os.Lstat(name)
		return err == nil && info.Size()+int64(len(line)) > crashLimit
	}
	if full() {
		s.pruneCrashes(name, at)
		if full() {
			return
		}
	}
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

// pruneCrashes rewrites the crash log with the crashes of the last seven
// days, at most the newest 64 of each place.
func (s *Store) pruneCrashes(name string, now time.Time) {
	unlock, err := s.lock(context.Background(), false)
	if err != nil {
		return
	}
	defer unlock()
	crashes := domain.PruneUpdateCrashes(s.Crashes(), now)
	var b strings.Builder
	for _, c := range crashes {
		b.WriteString(domain.UpdateCrashLine(c.Where, c.Version, c.At))
	}
	_ = providerfs.WriteRegularFileAtomic(name, []byte(b.String()), 0o600)
}

// Crashes reads the crash log: its newest 64 KiB when it is larger.
func (s *Store) Crashes() []domain.UpdateCrash {
	f, err := openRegular(filepath.Join(s.dir, crashFile))
	if err != nil {
		return nil
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > crashLimit {
		if _, err := f.Seek(info.Size()-crashLimit, io.SeekStart); err != nil {
			return nil
		}
		raw, _ := io.ReadAll(io.LimitReader(f, crashLimit))
		// The first line is likely cut.
		if i := bytes.IndexByte(raw, '\n'); i >= 0 {
			raw = raw[i+1:]
		}
		return domain.ParseUpdateCrashes(raw)
	}
	raw, _ := io.ReadAll(io.LimitReader(f, crashLimit))
	return domain.ParseUpdateCrashes(raw)
}
