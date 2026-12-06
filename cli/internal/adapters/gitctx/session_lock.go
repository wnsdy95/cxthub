package gitctx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// sessionLockDir holds, for each session, a lock file and a send counter,
// beside the collector's own lock: shared by every worktree of the
// repository and never in a working tree.
const sessionLockDir = "session-locks"

// sessionLockPoll is how often a run waiting for a session's lock tries it
// again.
const sessionLockPoll = 20 * time.Millisecond

var _ outbound.SessionUploadLocks = (*CollectorFiles)(nil)

// OpenSessionLocks finds the repository's place for session locks once, for
// one run.
func (*CollectorFiles) OpenSessionLocks(ctx context.Context, cwd string) (outbound.SessionLockPlace, error) {
	dir, err := collectorDir(ctx, cwd)
	if err != nil {
		return nil, err
	}
	dir = filepath.Join(dir, sessionLockDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return sessionLockPlace(dir), nil
}

// sessionLockPlace is the folder of the session locks.
type sessionLockPlace string

// sessionLockName names a session's files by a hash: a session identifier
// is the tool's, and its characters are not this file system's business.
func sessionLockName(key domain.SessionUploadKey) string {
	sum := sha256.Sum256([]byte(string(key.Provider) + "\x00" + key.SessionID))
	return hex.EncodeToString(sum[:16])
}

// readSends reads a send counter file; a missing or unreadable one is zero.
func readSends(path string) uint64 {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func (p sessionLockPlace) Sends() (func(domain.SessionUploadKey) uint64, error) {
	entries, err := os.ReadDir(string(p))
	if err != nil {
		return nil, err
	}
	sends := map[string]uint64{}
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".sends"); ok && entry.Type().IsRegular() {
			sends[name] = readSends(filepath.Join(string(p), entry.Name()))
		}
	}
	return func(key domain.SessionUploadKey) uint64 { return sends[sessionLockName(key)] }, nil
}

// Lock tries the session's lock once and, when another run holds it, says
// so through busy and waits until it is free or ctx ends. Unlike the locks
// under .cxt/locks it is held over the server's answers, as the collector's
// own lock is: what it keeps apart is a read of the server's report and the
// report sent after it. A run waits only for the session another run is on.
func (p sessionLockPlace) Lock(ctx context.Context, key domain.SessionUploadKey, busy func()) (outbound.SessionLock, error) {
	name := sessionLockName(key)
	lock, err := platform.OpenNoFollow(filepath.Join(string(p), name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	held, err := platform.TryLock(lock, platform.Exclusive)
	for err != nil && platform.Interrupted(err) {
		held, err = platform.TryLock(lock, platform.Exclusive)
	}
	if err == nil && held {
		// Another run holds it.
		if busy != nil {
			busy()
		}
		err = platform.Lock(ctx, lock, platform.Exclusive, sessionLockPoll)
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	return &sessionLock{file: lock, sends: filepath.Join(string(p), name+".sends")}, nil
}

// sessionLock is a held session lock and its counter file.
type sessionLock struct {
	file  *os.File
	sends string
}

func (l *sessionLock) Sends() uint64 { return readSends(l.sends) }

// Sending writes the counter one higher. It is written in a file of its own
// beside the lock (on Windows a locked file cannot be written through
// another handle) and replaced whole, so that a run reading it without the
// lock reads one value or the other.
func (l *sessionLock) Sending() error {
	temp, err := os.CreateTemp(filepath.Dir(l.sends), ".sends-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.WriteString(strconv.FormatUint(l.Sends()+1, 10) + "\n"); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	// On Windows a rename fails while another process has the file open,
	// as a run reading the counters may; platform.Rename tries again.
	return platform.Rename(temp.Name(), l.sends)
}

func (l *sessionLock) Unlock() {
	_ = platform.Unlock(l.file)
	l.file.Close()
}
