package selfupdate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The newest release on GitHub is signed by a key this cxt does not trust,
// as someone who can publish releases but holds no release key would sign
// it, or as a release key this cxt is too old to know signs it; or it is
// not signed at all (no cxt-release.txt.sig, or no cxt-release.txt), which
// takes such a publisher even less; or its signature by a release key does
// not verify. No newer release ever verified. The check refuses it, and cxt
// says so: after a command, at most once a day, and in doctor, whether
// automatic updates are on, off, not answered yet, or turned off entirely
// (then `cxt update --check` found it). Nothing it says points at an
// install command.
func TestARefusedNewestReleaseIsSaid(t *testing.T) {
	ctx := context.Background()
	attacker := newTestKey(t)
	for _, c := range []struct {
		name    string
		outcome domain.UpdateOutcome
		want    []string
		publish func(f *fixture)
	}{
		{"unknown signer", domain.OutcomeUnknownSigner, []string{"is not signed by a cxt release key", fingerprint(attacker.blob())}, func(f *fixture) {
			f.server.assets[domain.ReleaseSignatureName] = attacker.sign(t, f.statementText, defaultSig())
		}},
		{"no signature", domain.OutcomeUnsigned, []string{"is not signed by a cxt release key (it has no signed release statement)"}, func(f *fixture) {
			delete(f.server.assets, domain.ReleaseSignatureName)
		}},
		{"no statement", domain.OutcomeUnsigned, []string{"is not signed by a cxt release key (it has no signed release statement)"}, func(f *fixture) {
			delete(f.server.assets, domain.ReleaseStatementName)
			delete(f.server.assets, domain.ReleaseSignatureName)
		}},
		{"bad signature", domain.OutcomeVerification, []string{"did not pass cxt's checks"}, func(f *fixture) {
			// A release key's signature of another text.
			f.server.assets[domain.ReleaseSignatureName] = f.key.sign(t, []byte("cxt-release 9.9.8\n"), defaultSig())
		}},
	} {
		for _, setting := range []string{"on", "off", "not answered", "CXT_AUTO_UPDATE=off"} {
			t.Run(c.name+", "+setting, func(t *testing.T) {
				f := newFixture(t, nil)
				f.server.mu.Lock()
				c.publish(f)
				f.server.mu.Unlock()
				switch setting {
				case "on":
					if err := f.svc.SetConsent(ctx, domain.ConsentOn); err != nil {
						t.Fatal(err)
					}
				case "off":
					if err := f.svc.SetConsent(ctx, domain.ConsentOff); err != nil {
						t.Fatal(err)
					}
				case "CXT_AUTO_UPDATE=off":
					f.env["CXT_AUTO_UPDATE"] = "off"
				}
				if setting == "CXT_AUTO_UPDATE=off" {
					if f.svc.Automatic(ctx) {
						t.Fatal("checked with automatic updates off")
					}
					if _, err := f.svc.Check(ctx); err == nil {
						t.Fatal("cxt update --check verified the release")
					}
				} else if f.svc.Automatic(ctx) {
					t.Fatal("installed a refused release")
				}
				state := f.store.Load()
				if state.LastOutcome != c.outcome || state.LastNewest != "9.9.9" || state.Newest != "" {
					t.Fatalf("the check: %+v", state)
				}
				f.assertUnchanged()

				f.now = f.now.Add(time.Minute)
				notice := f.svc.Notice(ctx)
				for _, want := range append([]string{"cxt did not install 9.9.9", "Nothing was changed", "SECURITY.md", "report it privately to the cxthub owner"}, c.want...) {
					if !strings.Contains(notice, want) {
						t.Errorf("the notice lacks %q: %q", want, notice)
					}
				}
				for _, bad := range []string{"curl", "distrib/install", "CXT_SHA256", "cxt update`"} {
					if strings.Contains(notice, bad) {
						t.Errorf("the notice says %q: %q", bad, notice)
					}
				}
				f.now = f.now.Add(time.Minute)
				if again := f.svc.Notice(ctx); again != "" {
					t.Errorf("twice in a day: %q", again)
				}
				f.now = f.now.Add(25 * time.Hour)
				if next := f.svc.Notice(ctx); next != notice {
					t.Errorf("not the next day: %q", next)
				}

				var refused *domain.SegmentFinding
				for _, finding := range domain.UpdateFindings(f.svc.Facts(ctx)) {
					if strings.Contains(finding.What, "did not install 9.9.9") {
						refused = &finding
					}
				}
				if refused == nil || refused.Code != "cxt-update-failing" || !refused.Problem || !strings.Contains(refused.What, c.want[0]) ||
					refused.Fix != "cxt update --check" || strings.Contains(refused.Why+refused.Fix, "curl") {
					t.Fatalf("doctor: %+v", domain.UpdateFindings(f.svc.Facts(ctx)))
				}
			})
		}
	}
}
