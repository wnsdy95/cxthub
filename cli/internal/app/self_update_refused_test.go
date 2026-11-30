package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// refusingVerifier refuses every statement as the real verifier refuses one
// signed by a key it does not trust, or one whose signature does not verify.
type refusingVerifier struct{ outcome domain.UpdateOutcome }

func (v refusingVerifier) Verify([]byte, [][]byte) (string, error) {
	if v.outcome == domain.OutcomeUnknownSigner {
		return "", domain.UpdateFailed(domain.OutcomeUnknownSigner, "statement signature", "signed by SHA256:attackerkey, a key this cxt does not trust")
	}
	return "", domain.UpdateFailed(domain.OutcomeVerification, "statement signature", "the signature does not verify")
}

// The automatic check, as the collector or a command's background check
// makes it, refuses the newest release, and no newer release ever verified.
// With every answer (yes, no, none yet), the notice after a command says
// so once a day, and doctor reports it; nothing is installed and nothing
// names an install command.
func TestARefusedReleaseIsSaidWhateverTheAnswer(t *testing.T) {
	ctx := context.Background()
	for _, outcome := range []domain.UpdateOutcome{domain.OutcomeUnknownSigner, domain.OutcomeVerification} {
		for _, consent := range []domain.UpdateConsent{domain.ConsentOn, domain.ConsentOff, domain.ConsentUnanswered} {
			h := newUpdateHarness(domain.BuildRelease, "0.3.2")
			h.store.sw.Consent = consent
			v, _ := domain.ParseReleaseVersion("0.3.2")
			h.svc = NewSelfUpdateService(domain.BuildRelease, v, h.releases, refusingVerifier{outcome}, h.installer, h.store,
				func() time.Time { return h.now }, func() time.Duration { return 0 })
			if h.svc.Automatic(ctx) || h.installer.installs != 0 {
				t.Fatalf("%s, %q: installed", outcome, consent)
			}
			if st := h.store.state; st.LastOutcome != outcome || st.LastNewest != "0.3.3" || st.Newest != "" {
				t.Fatalf("%s, %q: the check: %+v", outcome, consent, st)
			}
			for day := 0; day < 3; day++ {
				notice := h.svc.Notice(ctx)
				if !strings.Contains(notice, "did not install 0.3.3") || !strings.Contains(notice, "SECURITY.md") || strings.Contains(notice, "curl") {
					t.Errorf("%s, %q, day %d: %q", outcome, consent, day, notice)
				}
				h.now = h.now.Add(time.Minute)
				if again := h.svc.Notice(ctx); again != "" {
					t.Errorf("%s, %q, day %d: twice: %q", outcome, consent, day, again)
				}
				h.now = h.now.Add(25 * time.Hour)
			}
			found := false
			for _, finding := range domain.UpdateFindings(h.svc.Facts(ctx)) {
				found = found || finding.Code == "cxt-update-failing" && finding.Problem && strings.Contains(finding.What, "did not install 0.3.3")
			}
			if !found {
				t.Errorf("%s, %q: doctor: %+v", outcome, consent, domain.UpdateFindings(h.svc.Facts(ctx)))
			}
		}
	}
}

// The state the automatic check left in the reviewer's run: the newest
// release, 0.3.3, is signed by a key this cxt does not trust, and none was
// ever verified. Once the running cxt is 0.3.3 or newer, nothing is said.
func TestAnUnknownSignerOfANewerReleaseIsNotSilent(t *testing.T) {
	ctx := context.Background()
	h := newUpdateHarness(domain.BuildRelease, "0.3.2")
	h.store.state = domain.UpdateState{Version: 1, LastCheck: "2026-12-05T08:00:00Z", NextCheck: "2026-12-06T08:00:00Z",
		LastNewest: "0.3.3", LastOutcome: domain.OutcomeUnknownSigner,
		LastReason: "statement signature: signed by SHA256:oNLOK2pVTn5qagihHLQ8HX2AKjyWajmniJfA0AkfzaM, a key this cxt does not trust"}
	notice := h.svc.Notice(ctx)
	if !strings.Contains(notice, "did not install 0.3.3") || !strings.Contains(notice, "SHA256:oNLOK2pVTn5qagihHLQ8HX2AKjyWajmniJfA0AkfzaM") {
		t.Errorf("notice: %q", notice)
	}
	if findings := domain.UpdateFindings(h.svc.Facts(ctx)); len(findings) != 1 || findings[0].Code != "cxt-update-failing" {
		t.Errorf("doctor: %+v", findings)
	}
	newer := newUpdateHarness(domain.BuildRelease, "0.3.3")
	newer.store.state = h.store.state
	newer.store.state.Noticed = nil
	if notice := newer.svc.Notice(ctx); notice != "" {
		t.Errorf("a refused release that is not newer: %q", notice)
	}
	if findings := domain.UpdateFindings(newer.svc.Facts(ctx)); len(findings) != 0 {
		t.Errorf("a refused release that is not newer: %+v", findings)
	}
}
