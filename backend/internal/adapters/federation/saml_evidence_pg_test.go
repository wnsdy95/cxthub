//go:build postgres

package federation

import (
	"context"
	"errors"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// evidenceOf says whether this browser's verification and the approval of a
// CLI credential made from it still count.
func evidenceOf(t *testing.T, f *samlFlow) (browser, cli bool) {
	t.Helper()
	view, err := f.ids.GetSAMLView(context.Background(), f.user.ID, f.ep.ID, f.session.Token)
	if err != nil {
		t.Fatal(err)
	}
	v, err := f.ids.GetCredentialAssurances(context.Background(), f.user.ID, f.ep.ID, f.session.Token)
	if err != nil || len(v.Credentials) != 1 {
		t.Fatal(v, err)
	}
	return view.VerifiedUntil != nil, v.Credentials[0].State == "approved"
}

// verifyAll verifies this browser and approves the CLI credential with it.
func verifyAll(t *testing.T, f *samlFlow) {
	t.Helper()
	ctx := context.Background()
	signingRoundtrip(t, f)
	v, err := f.ids.GetCredentialAssurances(ctx, f.user.ID, f.ep.ID, f.session.Token)
	if err != nil || v.BrowserProof == nil || len(v.Credentials) != 1 {
		t.Fatal(v, err)
	}
	if err = f.ids.ApproveCredential(ctx, f.user.ID, f.ep.ID, f.session.Token, v.Credentials[0].ID, *v.BrowserProof); err != nil {
		t.Fatal(err)
	}
	if browser, cli := evidenceOf(t, f); !browser || !cli {
		t.Fatal("not verified", browser, cli)
	}
}

// Every change of a connection either keeps what people verified and the
// sign-ins under way, or ends both, and always has a new editor revision. An
// action added later fails here until somebody has decided which it is.
func TestPGSAMLEvidenceThroughEveryChange(t *testing.T) {
	configure := func(metadata func(*samlFlow) string) func(*testing.T, *samlFlow) {
		return func(t *testing.T, f *samlFlow) {
			t.Helper()
			view, err := f.ids.ConfigureSAML(context.Background(), f.user.ID, f.ep.ID, app.SAMLConnectionInput{Domain: f.domain.Domain, Metadata: metadata(f), Revision: f.view.Connection.Revision})
			if err != nil {
				t.Fatal(err)
			}
			f.view = view
		}
	}
	same := configure(func(f *samlFlow) string { return f.f.settings.Metadata })
	step := func(action string) func(*testing.T, *samlFlow) {
		return func(t *testing.T, f *samlFlow) { t.Helper(); signingChange(t, f, action) }
	}
	cases := map[string]struct {
		before []string // the steps that lead to this one
		do     func(*testing.T, *samlFlow)
		keeps  bool
	}{
		"prepare":                   {nil, step("prepare"), true},
		"cancel":                    {[]string{"prepare"}, step("cancel"), true},
		"activate":                  {[]string{"prepare"}, step("activate"), false},
		"rollback":                  {[]string{"prepare", "activate"}, step("rollback"), false},
		"retire":                    {[]string{"prepare", "activate"}, step("retire"), false},
		"configure":                 {nil, same, false},
		"configure, while prepared": {[]string{"prepare"}, same, false},
	}
	for action, keeps := range app.SAMLSigningActions {
		if c, ok := cases[action]; !ok || c.keeps != keeps {
			t.Errorf("%s: decide here whether it keeps evidence (the server says %v)", action, keeps)
		}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSAMLFlow(t)
			ctx := context.Background()
			if _, err := f.ids.CreateCLIToken(ctx, f.user.ID, "terminal"); err != nil {
				t.Fatal(err)
			}
			for _, action := range c.before {
				signingChange(t, f, action)
			}
			verifyAll(t, f)
			// One sign-in waits for the provider's answer, one for the browser.
			waiting, answer := f.start(t, domain.NewID("assert_"))
			received, raw := f.start(t, domain.NewID("assert_"))
			finish, err := f.ids.ReceiveSAML(ctx, f.ep.ID, received, raw)
			if err != nil {
				t.Fatal(err)
			}
			before := f.view.Connection.Revision
			c.do(t, f)
			if f.view.Connection.Revision == before {
				t.Fatal("the editor revision stayed")
			}
			if f.view.Connection.TrustRevision != "" {
				t.Fatal("the answer shows the revision of the evidence")
			}
			if browser, cli := evidenceOf(t, f); browser != c.keeps || cli != c.keeps {
				t.Fatalf("browser verified %v, CLI approved %v", browser, cli)
			}
			_, completed := f.ids.CompleteSAML(ctx, f.session.Token, finish)
			_, answered := f.ids.ReceiveSAML(ctx, f.ep.ID, waiting, answer)
			if c.keeps && (completed != nil || answered != nil) {
				t.Fatalf("a sign-in under way ended: %v, %v", completed, answered)
			}
			if !c.keeps && (!errors.Is(completed, domain.ErrConflict) || !errors.Is(answered, domain.ErrConflict)) {
				t.Fatalf("a sign-in under way went on: %v, %v", completed, answered)
			}
		})
	}
}

// Preparing and cancelling, however often, keeps the evidence of the state
// before; what ends it does so for good; and a page that shows a cancelled
// rotation cannot activate the one that took its place.
func TestPGSAMLEvidenceThroughRepeatedPreparation(t *testing.T) {
	f := newSAMLFlow(t)
	ctx := context.Background()
	if _, err := f.ids.CreateCLIToken(ctx, f.user.ID, "terminal"); err != nil {
		t.Fatal(err)
	}
	verifyAll(t, f)
	signingChange(t, f, "prepare")
	stale := f.view.Connection.Revision
	signingChange(t, f, "cancel")
	signingChange(t, f, "prepare")
	if _, err := f.ids.ChangeSAMLSigning(ctx, f.user.ID, f.ep.ID, app.SAMLSigningInput{Revision: stale, Action: "activate", TrustConfirmed: true}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("a stale page activated another rotation", err)
	}
	if browser, cli := evidenceOf(t, f); !browser || !cli {
		t.Fatal("evidence ended", browser, cli)
	}
	signingChange(t, f, "activate")
	if f.view.Connection.Rotation.VerifiedAt != nil {
		t.Fatal("evidence from before counts as proof of the new key")
	}
	signingChange(t, f, "rollback")
	signingChange(t, f, "prepare")
	signingChange(t, f, "cancel")
	if browser, cli := evidenceOf(t, f); browser || cli {
		t.Fatal("ended evidence came back", browser, cli)
	}
	verifyAll(t, f)
}
