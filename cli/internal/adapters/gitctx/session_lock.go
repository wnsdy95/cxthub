package gitctx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// sessionLockDir holds one lock file per session, beside the collector's
// own lock: shared by every worktree of the repository and never in a
// working tree.
const sessionLockDir = "session-locks"

// sessionLockPoll is how often a run waiting for a session's lock tries it
// again.
const sessionLockPoll = 20 * time.Millisecond

// LockSessionUpload waits until no other run of this repository on this
// computer, a person's push or the automatic collector, is comparing,
// sending or keeping the copy of the same session, and holds that until
// unlock is called. Unlike the locks under .cxt/locks it is held over the
// server's answers, as the collector's own lock is: what it keeps apart is
// a read of the server's report and the report sent after it. It is one
// lock per session, so a run waits only for the session another run is on.
func (*CollectorFiles) LockSessionUpload(ctx context.Context, cwd string, key domain.SessionUploadKey) (func(), error) {
	dir, err := collectorDir(ctx, cwd)
	if err != nil {
		return nil, err
	}
	dir = filepath.Join(dir, sessionLockDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// The name is a hash: a session identifier is the tool's, and its
	// characters are not this file system's business.
	sum := sha256.Sum256([]byte(string(key.Provider) + "\x00" + key.SessionID))
	lock, err := platform.OpenNoFollow(filepath.Join(dir, hex.EncodeToString(sum[:16])+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := platform.Lock(ctx, lock, platform.Exclusive, sessionLockPoll); err != nil {
		lock.Close()
		return nil, err
	}
	return func() {
		_ = platform.Unlock(lock)
		lock.Close()
	}, nil
}
