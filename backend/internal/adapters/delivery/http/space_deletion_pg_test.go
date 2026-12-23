//go:build postgres

package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/paypal/paypaltest"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// deletionHook runs after each plan a deletion stops at PayPal,
// between the deletion's billing preflight and its transaction.
type deletionHook struct {
	app.SpaceDeletionBilling
	after func()
}

func (h deletionHook) PauseForDeletion(ctx context.Context, id string, pause domain.BillingPause) (bool, error) {
	paused, err := h.SpaceDeletionBilling.PauseForDeletion(ctx, id, pause)
	if h.after != nil {
		h.after()
	}
	return paused, err
}

func (f *billingPG) deleteSpace(path, token, confirm string) (int, map[string]any) {
	f.t.Helper()
	return f.call("DELETE", path, token, map[string]any{"confirm": confirm}, nil)
}

// listedRepositories answers what GET /api/v1/repositories lists for a
// token, by ID.
func (f *billingPG) listedRepositories(token string) map[string]map[string]any {
	f.t.Helper()
	req := httptest.NewRequest("GET", "/api/v1/repositories", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	f.handler.ServeHTTP(res, req)
	var list []map[string]any
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &list) != nil {
		f.t.Fatalf("repositories: %d %s", res.Code, res.Body.String())
	}
	out := map[string]map[string]any{}
	for _, r := range list {
		out[r["id"].(string)] = r
	}
	return out
}

func errorMessage(out map[string]any) string {
	if e, ok := out["error"].(map[string]any); ok {
		message, _ := e["message"].(string)
		return message
	}
	return ""
}

func (f *billingPG) stored(id string) domain.BillingSubscription {
	f.t.Helper()
	sub, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
	if err != nil {
		f.t.Fatal(err)
	}
	return sub
}

// A repository on Basic: deleting it suspends the subscription at PayPal at
// once, with no refund, and ends it on CXTHub, where its row stays. The
// typed name must match; PayPal failing or not applying the suspension
// refuses the deletion with nothing deleted; a deleted repository answers
// 404 and its name can be used again at once.
func TestPGSpaceDeletionPausesTheRepositorysPlan(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(-time.Hour))
	alice, aliceToken := f.login("deleting")
	_, bobToken := f.login("bystander")
	repo, err := f.ids.CreateRepository(f.ctx, alice, "doomed-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	sub := f.subscribe(aliceToken, repositoryOf(repo.ID), "basic", "monthly", 0)
	path, name := "/api/v1/repositories/"+repo.ID, alice.Username+"/"+repo.Slug
	if listed := f.listedRepositories(aliceToken)[repo.ID]; listed == nil || listed["can_delete"] != true {
		t.Fatalf("the owner's can_delete: %v", listed)
	}
	if status, out := f.deleteSpace(path, aliceToken, alice.Username+"/other"); status != http.StatusBadRequest || errorCode(out) != "confirmation_mismatch" {
		t.Fatalf("a mismatched name: %d %v", status, out)
	}
	if status, out := f.deleteSpace(path, bobToken, name); status != http.StatusForbidden {
		t.Fatalf("deleted by another: %d %v", status, out)
	}
	if status, out := f.call("DELETE", path, aliceToken, nil, nil); status != http.StatusUnsupportedMediaType && status != http.StatusBadRequest {
		t.Fatalf("a deletion without a body: %d %v", status, out)
	}
	// PayPal down: 502, nothing deleted, nothing ended.
	f.fake.Down = true
	status, out := f.deleteSpace(path, aliceToken, name)
	f.fake.Down = false
	if status != http.StatusBadGateway || errorCode(out) != "billing_provider_unavailable" {
		t.Fatalf("PayPal down: %d %v", status, out)
	}
	// PayPal answering but keeping it active: 502 as well.
	f.fake.IgnoreSuspend = true
	status, out = f.deleteSpace(path, aliceToken, name)
	f.fake.IgnoreSuspend = false
	if status != http.StatusBadGateway {
		t.Fatalf("PayPal keeping it active: %d %v", status, out)
	}
	if _, err := f.st.GetRepository(f.ctx, repo.ID); err != nil || f.stored(sub).EndedAt != nil {
		t.Fatalf("a refused deletion deleted or ended: %v %+v", err, f.stored(sub))
	}
	// Deleted.
	if status, out := f.deleteSpace(path, aliceToken, name); status != http.StatusNoContent {
		t.Fatalf("deletion: %d %v", status, out)
	}
	if got := f.fake.Subscription(sub).Status; got != domain.BillingSuspended {
		t.Fatalf("at PayPal: %s", got)
	}
	if stored := f.stored(sub); stored.Status != domain.BillingSuspended || stored.EndedAt == nil || stored.Entitles(time.Now()) {
		t.Fatalf("the subscription's row: %+v", stored)
	}
	if _, err := f.st.GetRepository(f.ctx, repo.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the deleted repository: %v", err)
	}
	if f.listedRepositories(aliceToken)[repo.ID] != nil {
		t.Fatal("the deleted repository is listed")
	}
	if status, _ := f.deleteSpace(path, aliceToken, name); status != http.StatusNotFound {
		t.Fatalf("deleted twice: %d", status)
	}
	if status, out := f.call("GET", "/api/v1/repositories/"+repo.ID+"/members", aliceToken, nil, nil); status != http.StatusNotFound && status != http.StatusForbidden {
		t.Fatalf("the deleted repository's members: %d %v", status, out)
	}
	// Billing no longer offers it.
	if _, ok := space(f.overview(aliceToken), repositoryOf(repo.ID)); ok {
		t.Fatal("billing lists the deleted repository")
	}
	// The name again, at once.
	if again, err := f.ids.CreateRepository(f.ctx, alice, repo.Slug); err != nil || again.Slug != repo.Slug || again.ID == repo.ID {
		t.Fatalf("the name again: %+v %v", again, err)
	}
}

// A subscription PayPal can no longer cancel (ErrConflict: cancelled
// already, or never approved) is done; a checkout left open before the
// deletion and approved after is refused when it activates, and cancelled at
// PayPal.
func TestPGSpaceDeletionTakesACancelledSubscriptionAsDone(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(-time.Hour))
	alice, token := f.login("already-cancelled")
	repo, err := f.ids.CreateRepository(f.ctx, alice, "cancelled-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	sub := f.subscribe(token, repositoryOf(repo.ID), "basic", "monthly", 0)
	f.fake.SetStatus(sub, domain.BillingCancelled)
	other, err := f.ids.CreateRepository(f.ctx, alice, "stale-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	status, out := f.checkout(token, repositoryOf(other.ID), "basic", "monthly", 0)
	if status != 200 {
		t.Fatalf("checkout %d %v", status, out)
	}
	stale := out["subscription_id"].(string)
	if status, out := f.deleteSpace("/api/v1/repositories/"+repo.ID, token, alice.Username+"/"+repo.Slug); status != http.StatusNoContent {
		t.Fatalf("deletion over a subscription PayPal cancelled already: %d %v", status, out)
	}
	if stored := f.stored(sub); stored.EndedAt == nil || stored.Status != domain.BillingCancelled {
		t.Fatalf("the subscription's row: %+v", stored)
	}
	if status, out := f.deleteSpace("/api/v1/repositories/"+other.ID, token, alice.Username+"/"+other.Slug); status != http.StatusNoContent {
		t.Fatalf("deletion with a checkout open: %d %v", status, out)
	}
	f.fake.Approve(stale, time.Now())
	if status, out := f.webhook(paypaltest.Event(domain.NewID("WH-"), "BILLING.SUBSCRIPTION.ACTIVATED", stale, true)); status != 200 {
		t.Fatalf("activation webhook %d %v", status, out)
	}
	if got := f.fake.Subscription(stale).Status; got != domain.BillingCancelled {
		t.Fatalf("a checkout for a deleted repository activated: %s", got)
	}
	if stored := f.stored(stale); stored.Entitles(time.Now()) || stored.ActivatedAt != nil {
		t.Fatalf("the stale checkout's row: %+v", stored)
	}
}

// A subscription bought between the suspensions at PayPal and the deletion
// refuses it with 409, and the authority is decided again in the deletion's
// transaction: an admin demoted in between is refused, and the payments go on. Tried again, the
// deletion suspends everything and deletes the organization with its
// repositories.
func TestPGSpaceDeletionDecidesAgainInItsTransaction(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(-time.Hour))
	alice, aliceToken := f.login("org-owner")
	bob, bobToken := f.login("org-admin")
	org, _ := f.organization(alice, "Doomed Org")
	if err := f.ids.UpdateOrganizationMember(f.ctx, alice.ID, org.ID, bob.ID, domain.OrganizationAdmin); err != nil {
		t.Fatal(err)
	}
	first, err := f.ids.CreateOrganizationRepository(f.ctx, alice, org.ID, "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.ids.CreateOrganizationRepository(f.ctx, alice, org.ID, "second")
	if err != nil {
		t.Fatal(err)
	}
	firstSub := f.subscribe(aliceToken, repositoryOf(first.ID), "basic", "monthly", 0)
	// The admin is demoted while PayPal suspends.
	f.ids.SetSpaceDeletionBilling(deletionHook{SpaceDeletionBilling: f.billing, after: func() {
		if err := f.ids.UpdateOrganizationMember(f.ctx, alice.ID, org.ID, bob.ID, domain.OrganizationMember); err != nil {
			t.Error(err)
		}
	}})
	if status, out := f.deleteSpace("/api/v1/repositories/"+first.ID, bobToken, org.Slug+"/first"); status != http.StatusForbidden {
		t.Fatalf("deletion by an admin demoted meanwhile: %d %v", status, out)
	}
	goesOn := func(id string) {
		t.Helper()
		if stored := f.stored(id); f.fake.Subscription(id).Status != domain.BillingActive || stored.Status != domain.BillingActive || !stored.Entitles(time.Now()) {
			t.Fatalf("the payments after a refused deletion: %s %+v", f.fake.Subscription(id).Status, stored)
		}
	}
	goesOn(firstSub)
	if _, err := f.st.GetRepository(f.ctx, first.ID); err != nil {
		t.Fatalf("the refused deletion deleted: %v", err)
	}
	// A Basic is bought for the other repository while PayPal suspends.
	var secondSub string
	f.ids.SetSpaceDeletionBilling(deletionHook{SpaceDeletionBilling: f.billing, after: func() {
		if secondSub == "" {
			secondSub = f.subscribe(aliceToken, repositoryOf(second.ID), "basic", "monthly", 0)
		}
	}})
	status, out := f.deleteSpace("/api/v1/organizations/"+org.ID, aliceToken, org.Slug)
	if status != http.StatusConflict || !strings.Contains(errorMessage(out), "subscription was bought") {
		t.Fatalf("deletion with a subscription bought meanwhile: %d %v", status, out)
	}
	goesOn(firstSub)
	goesOn(secondSub)
	if _, err := f.st.GetOrganization(f.ctx, org.ID); err != nil {
		t.Fatalf("the refused deletion deleted: %v", err)
	}
	f.ids.SetSpaceDeletionBilling(f.billing)
	if status, out := f.call("GET", "/api/v1/organizations/"+org.ID, aliceToken, nil, nil); status != 200 || out["can_delete"] != true {
		t.Fatalf("the owner's can_delete: %d %v", status, out)
	}
	if status, out := f.call("GET", "/api/v1/organizations/"+org.ID, bobToken, nil, nil); status != 200 || out["can_delete"] != false {
		t.Fatalf("a member's can_delete: %d %v", status, out)
	}
	if status, out := f.deleteSpace("/api/v1/organizations/"+org.ID, aliceToken, org.Slug); status != http.StatusNoContent {
		t.Fatalf("deletion: %d %v", status, out)
	}
	for _, id := range []string{firstSub, secondSub} {
		if f.fake.Subscription(id).Status != domain.BillingSuspended || f.stored(id).EndedAt == nil {
			t.Fatalf("subscription %s: %s %+v", id, f.fake.Subscription(id).Status, f.stored(id))
		}
	}
	for _, id := range []string{first.ID, second.ID} {
		if _, err := f.st.GetRepository(f.ctx, id); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("the organization's repository %s: %v", id, err)
		}
	}
	if status, _ := f.call("GET", "/api/v1/organizations/"+org.ID, aliceToken, nil, nil); status != http.StatusNotFound {
		t.Fatalf("the deleted organization: %d", status)
	}
	// The slug again, at once.
	if _, err := f.ids.CreateOrganization(f.ctx, bob, "Doomed Org", org.Slug); err != nil {
		t.Fatalf("the slug again: %v", err)
	}
}

// A live operator contract refuses the deletion of its enterprise (the
// operator ends it first); a plain operator grant just ends. Without PayPal
// configured, a live PayPal subscription refuses with 503.
func TestPGSpaceDeletionOperatorPlansAndNoPayPal(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(-time.Hour))
	owner, token := f.login("contracted")
	now := time.Now().UTC()
	enterprise, err := f.ids.CreateEnterprise(f.ctx, owner, "Contract Group", "contract-del-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.RecordBillingContract(f.ctx, f.st, app.BillingContractInput{Subject: enterpriseOf(enterprise.ID), Reference: "C-" + domain.NewID("")[:6], Until: now.AddDate(1, 0, 0), Actor: "operator-a"}, now); err != nil {
		t.Fatal(err)
	}
	if status, out := f.call("GET", "/api/v1/enterprises/"+enterprise.ID, token, nil, nil); status != 200 || out["can_delete"] != true {
		t.Fatalf("the owner's can_delete: %d %v", status, out)
	}
	status, out := f.deleteSpace("/api/v1/enterprises/"+enterprise.ID, token, enterprise.Slug)
	if status != http.StatusConflict || !strings.Contains(errorMessage(out), "contact the operator") {
		t.Fatalf("deletion under a contract: %d %v", status, out)
	}
	if _, err := f.st.GetEnterprise(f.ctx, enterprise.ID); err != nil {
		t.Fatalf("the refused deletion deleted: %v", err)
	}
	// A plain grant ends.
	org, subject := f.organization(owner, "Granted Org")
	grant, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: subject, Actor: "test-operator"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if status, out := f.deleteSpace("/api/v1/organizations/"+org.ID, token, org.Slug); status != http.StatusNoContent {
		t.Fatalf("deletion over a grant: %d %v", status, out)
	}
	if ended, err := f.st.GetBillingSubscription(f.ctx, domain.BillingProviderOperator, grant.SubscriptionID); err != nil || ended.EndedAt == nil || ended.Entitles(time.Now()) {
		t.Fatalf("the grant: %+v %v", ended, err)
	}
	// No PayPal: a live PayPal subscription is suspended nowhere, so nothing
	// is deleted.
	repo, err := f.ids.CreateRepository(f.ctx, owner, "paid-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	f.subscribe(token, repositoryOf(repo.ID), "basic", "monthly", 0)
	unconfigured := app.NewIdentityService(auth.NewDevVerifier(), f.st)
	if err := unconfigured.DeleteRepository(f.ctx, owner.ID, repo.ID, owner.Username+"/"+repo.Slug); !errors.Is(err, domain.ErrBillingUnavailable) {
		t.Fatalf("deletion without PayPal: %v", err)
	}
	if code, status := mapError(domain.ErrBillingUnavailable); code != "billing_unavailable" || status != http.StatusServiceUnavailable {
		t.Fatalf("answered %s %d", code, status)
	}
	if _, err := f.st.GetRepository(f.ctx, repo.ID); err != nil {
		t.Fatalf("the refused deletion deleted: %v", err)
	}
}

// A checkout opened before its organization was deleted, and approved after,
// pays for nothing: the deletion does not wait for it, and its activation is
// refused and cancelled at PayPal.
func TestPGSpaceDeletionRefusesACheckoutApprovedAfter(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(-time.Hour))
	owner, token := f.login("late-checkout")
	org, subject := f.organization(owner, "Late Checkout")
	status, out := f.checkout(token, subject, "pro", "monthly", 0)
	if status != 200 {
		t.Fatalf("checkout %d %v", status, out)
	}
	id := out["subscription_id"].(string)
	if status, out := f.deleteSpace("/api/v1/organizations/"+org.ID, token, org.Slug); status != http.StatusNoContent {
		t.Fatalf("deleting with a checkout not approved yet: %d %v", status, out)
	}
	f.fake.Approve(id, time.Now())
	if status, out := f.webhook(paypaltest.Event(domain.NewID("WH-"), "BILLING.SUBSCRIPTION.ACTIVATED", id, true)); status != 200 {
		t.Fatalf("activation webhook %d %v", status, out)
	}
	if got := f.fake.Subscription(id).Status; got != domain.BillingCancelled {
		t.Fatalf("PayPal still holds the checkout of a deleted organization: %s", got)
	}
	if stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id); err == nil && (stored.Status == domain.BillingActive || stored.Entitles(time.Now())) {
		t.Fatalf("the checkout of a deleted organization activated: %+v", stored)
	} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
}
