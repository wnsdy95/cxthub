package app

import (
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A report is not taken under "." or "..", as the CLI sends none. One that was
// stored under such a name before is still read, listed, archived and removed.
func TestAReportIsNotTakenUnderAPathName(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, repo, alice := fixture.service, fixture.repo, anchoredActor("member-a")
	store, err := service.anchoredSessionStore()
	if err != nil {
		t.Fatal(err)
	}
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder}
	hash, err := body.Canonical().Hash()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{".", ".."} {
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("a report under %q: %v", id, err)
		}
		if _, err := service.GetAnchoredSession(alice, repo, domain.ProviderClaude, id); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%q after the refusal: %v", id, err)
		}
		now := time.Now().UTC()
		if err := store.PutAnchoredSession(systemTestContext(), domain.AnchoredSession{RepoID: repo, Provider: domain.ProviderClaude, SessionID: id, Uploader: "member-a",
			Revision: 1, BodyHash: hash, CreatedAt: now, UpdatedAt: now, Body: body.Canonical()}); err != nil {
			t.Fatal(err)
		}
		if _, err := service.GetAnchoredSession(alice, repo, domain.ProviderClaude, id); err != nil {
			t.Errorf("reading %q: %v", id, err)
		}
		if listed, err := service.ListAnchoredSessions(alice, repo); err != nil || len(listed) != 1 || listed[0].SessionID != id {
			t.Errorf("listing %q: %+v %v", id, listed, err)
		}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, id, body); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("a newer report under %q: %v", id, err)
		}
		if _, err := service.SetAnchoredSessionArchived(alice, repo, domain.ProviderClaude, id, true); err != nil {
			t.Errorf("archiving %q: %v", id, err)
		}
		if _, err := service.RemoveAnchoredSession(alice, repo, domain.ProviderClaude, id); err != nil {
			t.Errorf("removing %q: %v", id, err)
		}
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "...", body); err != nil {
		t.Errorf("a name of three dots: %v", err)
	}
}
