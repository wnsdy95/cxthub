//go:build postgres

package http

import (
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A plan that a plan above it comes to cover stops renewing at PayPal and
// stays until the period paid for ends: Pro of an organization that joins an
// enterprise on Enterprise, and Basic of a repository moved into a Pro
// organization. A plan nothing covers keeps renewing.
func TestPGCoveredSubscriptionsStopRenewing(t *testing.T) {
	f := newBillingPG(t, time.Now().Add(30*24*time.Hour))
	alice, aliceToken := f.login("covered")
	now := time.Now().UTC()

	// Pro of an organization, then the organization joins an enterprise on
	// Enterprise.
	org, orgSubject := f.organization(alice, "Covered Org")
	pro := f.subscribe(aliceToken, orgSubject, "pro", "monthly", 0)
	enterprise, err := f.ids.CreateEnterprise(f.ctx, alice, "Covering Group", "covering-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: domain.BillingSubject{Kind: domain.BillingSubjectEnterprise, ID: enterprise.ID}, Bundles: 1, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.RequestOrganizationJoin(f.ctx, alice.ID, enterprise.ID, org.Slug); err != nil {
		t.Fatal(err)
	}

	// Basic of a personal repository, then the repository moves into a Pro
	// organization.
	repo, err := f.ids.CreateRepository(f.ctx, alice, "covered-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	basic := f.subscribe(aliceToken, repositoryOf(repo.ID), "basic", "monthly", 0)
	proOrg, proSubject := f.organization(alice, "Pro Home")
	if _, err := app.GrantBilling(f.ctx, f.st, app.BillingGrant{Subject: proSubject, Actor: "test-operator"}, now); err != nil {
		t.Fatal(err)
	}
	request, err := f.ids.RequestRepositoryTransfer(f.ctx, alice.ID, repo.ID, repo.OwnerNamespaceID, repo.Slug, proOrg.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.AcceptRepositoryTransfer(f.ctx, alice.ID, request.ID); err != nil {
		t.Fatal(err)
	}

	// A plan nothing covers.
	_, freeSubject := f.organization(alice, "Uncovered Org")
	alone := f.subscribe(aliceToken, freeSubject, "pro", "monthly", 0)

	if err := f.billing.StopCoveredRenewals(f.ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]domain.BillingStatus{pro: domain.BillingCancelled, basic: domain.BillingCancelled, alone: domain.BillingActive} {
		if got := f.fake.Subscription(id).Status; got != want {
			t.Fatalf("subscription %s at PayPal: %s, want %s", id, got, want)
		}
		stored, err := f.st.GetBillingSubscription(f.ctx, "paypal", id)
		if err != nil || stored.Status != want {
			t.Fatalf("subscription %s stored %+v %v", id, stored, err)
		}
	}
	// A cancelled plan still entitles its unit until its period ends.
	space := f.mustSpace(aliceToken, orgSubject)
	if space.Entitlement.Tier != domain.BillingTierPro || space.EndsAt == nil {
		t.Fatalf("the covered organization's plan %+v", space)
	}
	// Running again changes nothing.
	if err := f.billing.StopCoveredRenewals(f.ctx); err != nil {
		t.Fatal(err)
	}
}
