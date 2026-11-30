package inbound

import (
	"context"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// SelfUpdater updates the cxt program itself: `cxt update`, the collector's
// daily step, and what interactive commands and doctor say about it.
type SelfUpdater interface {
	// Kind and Running are how this cxt was built and its version.
	Kind() domain.BuildKind
	Running() string
	// Facts reads what doctor and `cxt update --check` show, without the network.
	Facts(ctx context.Context) domain.UpdateFacts
	// Check looks for the newest release and verifies its statement, and
	// installs nothing.
	Check(ctx context.Context) (domain.UpdateReport, error)
	// Install installs the newest signed release now, whatever its
	// auto-after says, and forgets a skipped version.
	Install(ctx context.Context) (domain.UpdateReport, error)
	// Undo puts the program the last install replaced back, and skips the
	// version it replaced.
	Undo(ctx context.Context) (domain.UpdateReport, error)
	// Consent is the person's answer; damaged when the file cannot be read.
	Consent() (consent domain.UpdateConsent, damaged bool)
	SetConsent(ctx context.Context, consent domain.UpdateConsent) error
	// ShouldAsk reports whether the question is worth asking: nobody
	// answered, and the answer would decide whether this cxt installs
	// updates by itself (a release build, not as root, not in CI, not turned
	// off for the computer or by CXT_AUTO_UPDATE).
	ShouldAsk() bool
	// Automatic is the collector's update step. It reports whether the
	// program at the path changed.
	Automatic(ctx context.Context) bool
	// CheckOverdue reports whether a command a person ran should start
	// Automatic in the background: a check is due early (a yes, the server
	// asked for a newer cxt, the retry of a check that could not be
	// completed), the rollback after crashes is due, or no check has run for
	// two days.
	CheckOverdue() bool
	// Notice is the line an interactive command prints after itself, at most
	// one, and marks it shown; empty when there is none.
	Notice(ctx context.Context) string
	// NoteCrash records a recovered panic of where ("collector" or "hook").
	NoteCrash(where string)
	// NoteServerCode records an error code the server answered with.
	NoteServerCode(code string)
}
