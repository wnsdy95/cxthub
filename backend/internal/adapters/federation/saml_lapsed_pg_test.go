//go:build postgres

package federation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// lapsedPlan refuses every settings change of one enterprise, as billing
// does once its Enterprise plan has lapsed.
type lapsedPlan string

func (l lapsedPlan) RequireEnterpriseSettings(_ context.Context, id string) error {
	if id == string(l) {
		return domain.ErrEnterpriseSubscriptionRequired
	}
	return nil
}

// While its plan has lapsed, an enterprise may still replace the certificate
// of the identity provider it has (new metadata, same issuer and domain) and
// roll over its own signing key, so that sign-in keeps working; another
// identity provider is refused.
func TestPGSAMLLapsedEnterpriseRefreshesItsIdentityProvider(t *testing.T) {
	f := newSAMLFlow(t)
	ctx := context.Background()
	f.ids.SetEnterpriseSettingsPolicy(lapsedPlan(f.ep.ID))
	current := func() string {
		t.Helper()
		view, err := f.ids.GetSAMLView(ctx, f.user.ID, f.ep.ID, "")
		if err != nil || view.Connection == nil {
			t.Fatalf("view %+v %v", view, err)
		}
		return view.Connection.Revision
	}
	other := strings.ReplaceAll(newSAMLFixture(t).settings.Metadata, "https://idp.example.test", "https://other-idp.example.test")
	if _, err := f.ids.ConfigureSAML(ctx, f.user.ID, f.ep.ID, app.SAMLConnectionInput{Domain: f.domain.Domain, Metadata: other, Revision: current()}); !errors.Is(err, domain.ErrEnterpriseSubscriptionRequired) {
		t.Fatalf("another identity provider while lapsed: %v", err)
	}
	rotated := newSAMLFixture(t)
	before := current()
	view, err := f.ids.ConfigureSAML(ctx, f.user.ID, f.ep.ID, app.SAMLConnectionInput{Domain: f.domain.Domain, Metadata: rotated.settings.Metadata, Revision: before})
	if err != nil || view.Connection == nil || view.Connection.Revision == before || view.Connection.Issuer != "https://idp.example.test" {
		t.Fatalf("a new certificate of the same identity provider while lapsed: %+v %v", view.Connection, err)
	}
	if _, err := f.ids.ChangeSAMLSigning(ctx, f.user.ID, f.ep.ID, app.SAMLSigningInput{Revision: current(), Action: "prepare"}); err != nil {
		t.Fatalf("a new signing key while lapsed: %v", err)
	}
}
