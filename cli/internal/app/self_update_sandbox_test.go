package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/outbound"
)

// refusal is how the store says that the system refused a write of this
// process, as in a coding agent's sandbox.
type refusal struct{ err error }

func (r refusal) Error() string   { return r.err.Error() }
func (r refusal) Unwrap() []error { return []error{r.err, outbound.ErrUpdateWriteRefused} }

func refused(errno syscall.Errno) error {
	path := &os.PathError{Op: "open", Path: "/home/u/.cxt/.cxt-write-check-1", Err: errno}
	return refusal{fmt.Errorf("cxt cannot write /home/u/.cxt: %w", path)}
}

// Doctor run by a coding agent in its sandbox, where the system refuses
// this process's writes outside the workspace, while the state shows that
// cxt checked an hour ago from where it can write: no problem, and no fix
// the agent cannot apply; something to know instead. This process still
// asks nothing and starts no check. A full disk, and a refusal with no
// state saved in the last two days, stay problems.
func TestDoctorInASandboxIsNoProblem(t *testing.T) {
	ctx := context.Background()
	for _, errno := range []syscall.Errno{syscall.EROFS, syscall.EPERM, syscall.EACCES} {
		h := newUpdateHarness(domain.BuildRelease, "0.3.2")
		h.store.sw.Consent = domain.ConsentUnanswered
		h.store.state = domain.UpdateState{Version: 1, LastCheck: h.now.Add(-time.Hour).Format(time.RFC3339), LastOutcome: domain.OutcomeUpToDate}
		h.store.full = refused(errno)
		facts := h.svc.Facts(ctx)
		if facts.WriteProblem != "" {
			t.Errorf("%v: a problem: %q", errno, facts.WriteProblem)
		}
		note := false
		for _, finding := range domain.UpdateFindings(facts) {
			if finding.Problem {
				t.Errorf("%v: doctor reports a problem: %+v", errno, finding)
			}
			note = note || strings.Contains(finding.What, "this process cannot write ~/.cxt") && strings.Contains(finding.What, h.now.Add(-time.Hour).Format(time.RFC3339))
		}
		if !note {
			t.Errorf("%v: doctor does not say that this process cannot write: %+v", errno, domain.UpdateFindings(facts))
		}
		if h.svc.ShouldAsk() || h.svc.CheckOverdue() {
			t.Errorf("%v: asks, or starts a check that cannot keep anything", errno)
		}
		// The state is older than two days.
		h.now = h.now.Add(3 * 24 * time.Hour)
		if facts := h.svc.Facts(ctx); facts.WriteProblem == "" {
			t.Errorf("%v: no problem with an old state", errno)
		}
	}
	full := newUpdateHarness(domain.BuildRelease, "0.3.2")
	full.store.state = domain.UpdateState{Version: 1, LastCheck: full.now.Add(-time.Hour).Format(time.RFC3339), LastOutcome: domain.OutcomeUpToDate}
	full.store.full = errors.New("cxt cannot write /home/u/.cxt: write /home/u/.cxt/.cxt-write-check-1: no space left on device")
	if facts := full.svc.Facts(ctx); !strings.Contains(facts.WriteProblem, "no space left") {
		t.Errorf("a full disk with a recent state is no problem: %+v", facts)
	}
}
