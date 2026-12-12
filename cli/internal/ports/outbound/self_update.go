package outbound

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// ReleaseSource reads cxt releases where they are published. It sends no
// credential and never asks the cxthub server.
type ReleaseSource interface {
	// Newest is the newest stable release; found is false when there is
	// none. A failure is a *domain.UpdateFailure of OutcomeTemporary.
	Newest(ctx context.Context) (version domain.ReleaseVersion, found bool, err error)
	// Statement reads the release statement files names of tag, and those
	// of its signatures that are published. statement is nil when the
	// release has none.
	Statement(ctx context.Context, tag string, files domain.ReleaseStatementFiles) (statement []byte, signatures [][]byte, err error)
	// Archive copies one asset of tag to w.
	Archive(ctx context.Context, tag, asset string, w io.Writer) error
	// ModuleLatest is the newest version of the CLI's Go module on the
	// module proxy, as vX.Y.Z; empty when no proxy is used.
	ModuleLatest(ctx context.Context) (string, error)
}

// ReleaseVerifier checks the owner's signatures of a release statement.
type ReleaseVerifier interface {
	// Verify returns the fingerprint of the key whose signature verified.
	// A failure is a *domain.UpdateFailure: unsigned, unknown signer or
	// verification failed.
	Verify(statement []byte, signatures [][]byte) (fingerprint string, err error)
}

// ProgramInstaller replaces the running cxt's file with a verified release.
type ProgramInstaller interface {
	// Inspect says which file the running cxt is, whether this process may
	// replace it, and which platform's build to install.
	Inspect(ctx context.Context, automatic bool) domain.ProgramTarget
	// Install fetches the archive, checks both checksums, tries the new
	// program, and only then puts it in place of target, keeping the
	// previous file. A failure is a *domain.UpdateFailure, and the file at
	// target is then unchanged.
	Install(ctx context.Context, target domain.ProgramTarget, plan domain.InstallPlan) (domain.InstallReceipt, error)
	// Restore puts the kept previous program back, while the file at the
	// installed path is still the one cxt installed.
	Restore(ctx context.Context, target domain.ProgramTarget, installed domain.UpdateInstalled, previous domain.UpdatePrevious) error
}

// ErrUpdateBusy is returned by UpdateStateStore.Update when another cxt
// holds the update lock.
var ErrUpdateBusy = errors.New("another cxt is updating")

// ErrUpdateNoLocks is wrapped by an error of UpdateStateStore when the file
// system of ~/.cxt does not lock files, as an NFS home folder without its
// lock manager: nothing can be kept under the update lock, and no other cxt
// is the cause.
var ErrUpdateNoLocks = errors.New("file locks do not work there")

// ErrUpdateWriteRefused is wrapped by an error of WriteCheck when the system
// refused a write that the permissions allow (a read-only file system, or
// the sandbox of a coding agent), and not for a full disk or permissions
// that do not allow it.
var ErrUpdateWriteRefused = errors.New("the system refused the write")

// UpdateStateStore keeps what cxt remembers about updating, under ~/.cxt.
type UpdateStateStore interface {
	// Switches reads every switch but the build kind.
	Switches() domain.UpdateSwitches
	// HomeProblem says why cxt must not write under this HOME, such as a
	// HOME of another user under sudo; empty when it may.
	HomeProblem() string
	// WriteCheck writes, locks and removes a small file where SetConsent
	// and Update write (~/.cxt, or the home folder while it does not exist
	// yet, and ~/.cxt/update once it exists), and says why that failed, such
	// as a full disk, a read-only folder or a file system that does not lock
	// files, so that it fails where either of them would. Callers check
	// HomeProblem first.
	WriteCheck() error
	// SetConsent stores the person's answer, given at at; Switches reads
	// that time back as ConsentAt.
	SetConsent(consent domain.UpdateConsent, at time.Time) error
	// Load reads the state without the lock; a damaged or missing file is
	// an empty state.
	Load() domain.UpdateState
	// SavedAt is when the state was last saved; zero when there is none.
	SavedAt() time.Time
	// Update runs change under the update lock with the state as it is
	// then, and saves it when change returns nil. With wait it waits up to
	// half a minute for the lock; without it, it returns ErrUpdateBusy.
	Update(ctx context.Context, wait bool, change func(*domain.UpdateState) error) error
	// NoteCrash appends a crash to the crash log; it never fails or blocks.
	NoteCrash(where, version string, at time.Time)
	// Crashes reads the crash log.
	Crashes() []domain.UpdateCrash
}
