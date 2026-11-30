package app

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A yes given while another cxt holds the update lock, after a check that
// only looked an hour ago: the answer is kept, and the check it calls for
// is due at once all the same, at the end of that command and after it,
// and installs; it is not left for a day or two.
func TestAYesGivenWhileTheLockIsBusyStartsTheCheck(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.sw.Consent = domain.ConsentUnanswered
	looked := h.now.Add(-time.Hour)
	h.store.state = domain.UpdateState{Version: 1, LastCheck: looked.Format(time.RFC3339), NextCheck: looked.Add(25 * time.Hour).Format(time.RFC3339),
		LastOutcome: domain.OutcomeNewerAvailable, Newest: "0.3.3", LastNewest: "0.3.3"}
	h.store.busy = true
	if err := h.svc.SetConsent(ctx, domain.ConsentOn); err != nil {
		t.Fatal(err)
	}
	if consent, _ := h.svc.Consent(); consent != domain.ConsentOn {
		t.Fatalf("the answer was not kept: %v", consent)
	}
	h.store.busy = false
	for _, after := range []time.Duration{0, time.Minute, 2 * time.Hour} {
		h.now = h.now.Add(after)
		if !h.svc.CheckOverdue() {
			t.Fatalf("%s after the yes: no check is due (state %+v)", after, h.store.state)
		}
	}
	if !h.svc.Automatic(ctx) || h.installer.installs != 1 {
		t.Fatalf("the check after the yes did not install: %+v", h.store.state)
	}
	h.now = h.now.Add(time.Minute)
	if h.svc.CheckOverdue() {
		t.Errorf("still due after the check: %+v", h.store.state)
	}
}

// A no given while another cxt holds the update lock printed the decline
// warning; the next command does not print it again that day.
func TestANoGivenWhileTheLockIsBusyCountsAsWarned(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.sw.Consent = domain.ConsentUnanswered
	h.store.state = domain.UpdateState{Version: 1, LastCheck: h.now.Add(-time.Hour).Format(time.RFC3339), NextCheck: h.now.Add(23 * time.Hour).Format(time.RFC3339),
		LastOutcome: domain.OutcomeNewerAvailable, Newest: "0.3.3", LastNewest: "0.3.3"}
	h.store.busy = true
	if err := h.svc.SetConsent(ctx, domain.ConsentOff); err != nil {
		t.Fatal(err)
	}
	h.store.busy = false
	h.now = h.now.Add(time.Minute)
	if got := h.svc.Notice(ctx); got != "" {
		t.Fatalf("the warning again a minute after the answer: %q", got)
	}
	h.now = h.now.Add(25 * time.Hour)
	if got := h.svc.Notice(ctx); got != domain.DeclineWarning {
		t.Fatalf("not the next day: %q", got)
	}
}
