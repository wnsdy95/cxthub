//go:build postgres

package app

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/auth"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func billingSubjectCount(list []outbound.BillingSubjectInfo, id string) (int, outbound.BillingSubjectInfo) {
	n := 0
	var found outbound.BillingSubjectInfo
	for _, info := range list {
		if info.Subject.ID == id {
			n++
			found = info
		}
	}
	return n, found
}

// Every owner of a repository may pay for it: an account with the owner
// role through its own membership sees a repository of a space it does not
// manage, once, after its own spaces, and may manage its plan. A member
// without the owner role does not. The plan of a repository stays with it
// when it moves to another creator.
func TestPGBillingListsRepositoriesOwnedElsewhere(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	creator, _ := billingStoreUser(t, ids, "creator")
	owner, ownerSpace := billingStoreUser(t, ids, "elsewhere")
	member, _ := billingStoreUser(t, ids, "member")
	org, err := ids.CreateOrganization(ctx, creator, "Elsewhere Org", "elsewhere-org-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	repo, err := ids.CreateOrganizationRepository(ctx, creator, org.ID, "shared-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []domain.Membership{{RepositoryID: repo.ID, UserID: owner.ID, Role: domain.RoleOwner}, {RepositoryID: repo.ID, UserID: member.ID, Role: domain.RoleMaintainer}} {
		m.CreatedAt = time.Now().UTC()
		if err := st.AddMember(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	subject := domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: repo.ID}

	managed, err := st.BillingManagedSubjects(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	n, info := billingSubjectCount(managed, repo.ID)
	if n != 1 || !info.Elsewhere || info.Kind != "repository" || info.Parent == nil || info.Parent.ID != org.NamespaceID || info.Slug != org.Slug+"/"+repo.Slug {
		t.Fatalf("the repository owned elsewhere: %d %+v", n, info)
	}
	if len(managed) < 2 || managed[0].Subject.ID != ownerSpace.ID || managed[len(managed)-1].Subject.ID != repo.ID {
		t.Fatalf("the repository owned elsewhere comes after the account's spaces: %+v", managed)
	}
	if n, _ := billingSubjectCount(managed, org.NamespaceID); n != 0 {
		t.Fatal("a repository owner sees the organization's own plan")
	}
	if ok, err := st.BillingCanManage(ctx, owner.ID, subject); err != nil || !ok {
		t.Fatalf("the repository owner may not manage its plan: %v %v", ok, err)
	}
	if ok, err := st.BillingCanManage(ctx, owner.ID, domain.BillingSubject{Kind: domain.BillingSubjectNamespace, ID: org.NamespaceID}); err != nil || ok {
		t.Fatalf("a repository owner manages the organization's plan: %v %v", ok, err)
	}

	// A member without the owner role sees nothing of it.
	theirs, err := st.BillingManagedSubjects(ctx, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := billingSubjectCount(theirs, repo.ID); n != 0 {
		t.Fatal("a maintainer sees the repository's plan")
	}
	if ok, err := st.BillingCanManage(ctx, member.ID, subject); err != nil || ok {
		t.Fatalf("a maintainer manages the repository's plan: %v %v", ok, err)
	}
	billing := &BillingService{store: st, now: func() time.Time { return time.Now().UTC() }}
	if err := billing.manage(ctx, member.ID, subject); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the billing service lets a maintainer manage: %v", err)
	}
	if err := billing.manage(ctx, owner.ID, subject); err != nil {
		t.Fatalf("the billing service refuses a repository owner: %v", err)
	}

	// The organization's owner, a direct owner too as its creator, sees it
	// once, under the organization.
	mine, err := st.BillingManagedSubjects(ctx, creator.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n, info := billingSubjectCount(mine, repo.ID); n != 1 || info.Elsewhere {
		t.Fatalf("the organization owner's repository: %d %+v", n, info)
	}

	// The plan follows the repository: Basic bought for it stays after it
	// moves to another creator, and the space it left keeps no claim on it.
	now := time.Now().UTC()
	basic := domain.BillingSubscription{Provider: domain.BillingProviderPayPal, SubscriptionID: domain.NewID("I-"), Subject: subject, CreatedBy: owner.ID, PlanID: "P-TEST",
		Tier: domain.BillingTierBasic, Interval: domain.BillingMonthly, Quantity: 1, Status: domain.BillingActive, ActivatedAt: &now}
	if _, err := st.SaveBillingSubscription(ctx, basic); err != nil {
		t.Fatal(err)
	}
	request, err := ids.RequestRepositoryTransfer(ctx, creator.ID, repo.ID, repo.OwnerNamespaceID, repo.Slug, owner.Username)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ids.AcceptRepositoryTransfer(ctx, owner.ID, request.ID); err != nil {
		t.Fatal(err)
	}
	subs, err := st.ListBillingSubscriptions(ctx, subject)
	if err != nil || len(subs) != 1 || subs[0].SubscriptionID != basic.SubscriptionID || domain.BestEntitlement(subs, now).Tier != domain.BillingTierBasic {
		t.Fatalf("the plan after the move: %+v %v", subs, err)
	}
	described, err := st.BillingDescribeSubject(ctx, subject)
	if err != nil || described.Parent == nil || described.Parent.ID != ownerSpace.ID || described.Slug != owner.Username+"/"+repo.Slug {
		t.Fatalf("the repository after the move: %+v %v", described, err)
	}
	if covered, err := st.BillingCoveredBy(ctx, subject, now); err != nil || covered != "" {
		t.Fatalf("covered after the move: %q %v", covered, err)
	}
	if _, err := st.ApplyBillingPolicies(ctx, nil, now); err != nil {
		t.Fatal(err)
	}
	managed, err = st.BillingManagedSubjects(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n, info := billingSubjectCount(managed, repo.ID); n != 1 || info.Elsewhere || info.Parent.ID != ownerSpace.ID {
		t.Fatalf("the moved repository on its new creator's page: %d %+v", n, info)
	}
	// Its former organization owner keeps the owner role it had as a direct
	// member, and now sees the repository as one owned elsewhere.
	mine, err = st.BillingManagedSubjects(ctx, creator.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n, info := billingSubjectCount(mine, repo.ID); n != 1 || !info.Elsewhere {
		t.Fatalf("the former organization owner's view: %d %+v", n, info)
	}
	if overview, err := billing.Overview(ctx, owner.ID); err != nil {
		t.Fatal(err)
	} else {
		found := false
		for _, space := range overview.Spaces {
			if space.Subject == subject {
				found = space.Entitlement.Tier == domain.BillingTierBasic && !space.PayerLeft
			}
		}
		if !found {
			t.Fatalf("the overview after the move: %+v", overview.Spaces)
		}
	}
}

// The table refuses a second open request for a repository and a second
// answer to one request, however they arrive.
func TestPGRepositoryTransferStoreRefusesASecondAnswer(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	f := makeTeamFixture(t, st)
	dest, err := f.identity.CreateOrganization(ctx, f.owner, "Other", "other-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	request, err := f.identity.RequestRepositoryTransfer(ctx, f.owner.ID, f.repository.ID, f.repository.OwnerNamespaceID, f.repository.Slug, dest.Slug)
	if err != nil {
		t.Fatal(err)
	}
	second := request.RepositoryTransfer
	second.ID = domain.NewID("rt_")
	if err := st.PutRepositoryTransfer(ctx, second); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second open request was stored: %v", err)
	}
	declined := request.RepositoryTransfer
	declined.Status, declined.ResolvedBy, declined.UpdatedAt = domain.RepositoryTransferDeclined, f.owner.ID, time.Now().UTC()
	if err := st.PutRepositoryTransfer(ctx, declined); err != nil {
		t.Fatal(err)
	}
	accepted := declined
	accepted.Status = domain.RepositoryTransferAccepted
	if err := st.PutRepositoryTransfer(ctx, accepted); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an answered request was answered again: %v", err)
	}
	if stored, err := st.GetRepositoryTransfer(ctx, request.ID); err != nil || stored.Status != domain.RepositoryTransferDeclined {
		t.Fatalf("stored: %+v %v", stored, err)
	}
	db, err := pgxpool.New(ctx, collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(ctx, `UPDATE repository_transfers SET status='accepted', resolved_by='' WHERE id=$1`, request.ID); err == nil {
		t.Fatal("an accepted request without who accepted it was stored")
	}
}

// A repository's primary owner (owner_id) holds the owner role even without
// a membership row, as domain.RepositoryRole has it. When the repository's
// address is another account's space, as when a personal repository was
// moved to another creator's address with its primary owner kept, that owner
// still sees it once among the repositories of other creators and may manage
// its plan; the creator of the space sees it with their own space.
func TestPGBillingListsARepositoryWhosePrimaryOwnerIsElsewhere(t *testing.T) {
	_, st, _ := collaborationPG(t)
	ctx := systemTestContext()
	ids := NewIdentityService(auth.NewDevVerifier(), st)
	primary, primarySpace := billingStoreUser(t, ids, "primary")
	creator, creatorSpace := billingStoreUser(t, ids, "addressed")
	repo, err := ids.CreateRepository(ctx, primary, "moved-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(ctx, `UPDATE repositories SET owner_namespace_id=$2, owner_username=$3 WHERE id=$1`, repo.ID, creatorSpace.ID, creatorSpace.Slug); err != nil {
		t.Fatal(err)
	}
	// Repositories made before creators got a membership row hold their
	// primary owner in owner_id alone.
	if _, err := db.Exec(ctx, `DELETE FROM memberships WHERE repository_id=$1 AND user_id=$2`, repo.ID, primary.ID); err != nil {
		t.Fatal(err)
	}
	if role, ok := ids.RoleOf(ctx, repo.ID, primary.ID); !ok || role != domain.RoleOwner {
		t.Fatalf("the primary owner without a membership row is not an owner: %q %v", role, ok)
	}
	subject := domain.BillingSubject{Kind: domain.BillingSubjectRepository, ID: repo.ID}

	managed, err := st.BillingManagedSubjects(ctx, primary.ID)
	if err != nil {
		t.Fatal(err)
	}
	n, info := billingSubjectCount(managed, repo.ID)
	if n != 1 || !info.Elsewhere || info.Parent == nil || info.Parent.ID != creatorSpace.ID {
		t.Fatalf("the primary owner does not see the repository at another creator's address: %d %+v", n, info)
	}
	if managed[0].Subject.ID != primarySpace.ID {
		t.Fatalf("the primary owner's own space comes first: %+v", managed)
	}
	if ok, err := st.BillingCanManage(ctx, primary.ID, subject); err != nil || !ok {
		t.Fatalf("the primary owner may not manage the plan: %v %v", ok, err)
	}
	theirs, err := st.BillingManagedSubjects(ctx, creator.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n, info := billingSubjectCount(theirs, repo.ID); n != 1 || info.Elsewhere {
		t.Fatalf("the creator sees the repository once, with their space: %d %+v", n, info)
	}
}
