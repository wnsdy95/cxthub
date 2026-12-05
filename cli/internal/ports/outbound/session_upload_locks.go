package outbound

import (
	"context"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// SessionUploadLocks opens, once for a run, the place where the runs of one
// repository on this computer (a person's push, a resend, the automatic
// collector) keep each session's lock and send counter.
type SessionUploadLocks interface {
	OpenSessionLocks(ctx context.Context, cwd string) (SessionLockPlace, error)
}

// SessionLockPlace holds the locks and send counters of a repository's
// sessions.
type SessionLockPlace interface {
	// Sends reads every session's send counter now, without a lock, and
	// answers a session's value as it was then; zero for a session nothing
	// was sent of yet.
	Sends() (func(domain.SessionUploadKey) uint64, error)
	// Lock takes the session's lock. busy is called once, before waiting,
	// when another run holds it. Lock waits until ctx ends.
	Lock(ctx context.Context, key domain.SessionUploadKey, busy func()) (SessionLock, error)
}

// SessionLock is a session's lock, held.
type SessionLock interface {
	// Sends is the session's send counter.
	Sends() uint64
	// Sending adds one to the counter. A run calls it just before it sends
	// the session's report, so that every other run that read the session's
	// records before then finds the counter moved, whether or not this run
	// lives to log what the server answered.
	Sending() error
	// Unlock lets the lock go.
	Unlock()
}
