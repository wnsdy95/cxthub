//go:build postgres

package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A transfer request carries what the repository holds to both sides, and
// what the destination holds against its limit to the side that answers
// only: the side that asks learns nothing of the destination.
func TestPGTransferRequestsShowWhatTheyMove(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	owner, _ := billingStoreUser(t, f.ids, "mover")
	receiver, _ := billingStoreUser(t, f.ids, "receiver")
	repo, err := f.ids.CreateRepository(ctx, owner, "moving-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	f.must(`SELECT cxt_storage_repository_apply($1,'blob:size',$2,'test',true)`, repo.ID, 3*domain.GiB)
	org, err := f.ids.CreateOrganization(ctx, receiver, "Receiving", "receiving-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	// Ten seats of Pro: 100 GiB.
	if _, err := GrantBilling(ctx, f.st, BillingGrant{Subject: namespaceSubject(org.NamespaceID), Quantity: 10, Actor: "test-operator"}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	f.must(`SELECT cxt_storage_apply($1,'blob:held',$2,'test',true)`, org.NamespaceID, 98*domain.GiB)
	if size, err := f.ids.RepositoryStorageBytes(ctx, owner.ID, repo.ID); err != nil || size == nil || *size != 3*domain.GiB {
		t.Fatalf("the repository's size to its owner: %v %v", size, err)
	}
	if _, err := f.ids.RepositoryStorageBytes(ctx, receiver.ID, repo.ID); err == nil {
		t.Fatal("someone else read the repository's size")
	}
	asked, err := f.ids.RequestRepositoryTransfer(ctx, owner.ID, repo.ID, repo.OwnerNamespaceID, repo.Slug, org.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if asked.RepositoryBytes == nil || *asked.RepositoryBytes != 3*domain.GiB || asked.DestinationBytes != nil || asked.DestinationLimitBytes != nil {
		t.Fatalf("the side that asks %+v", asked)
	}
	lists, err := f.ids.ListRepositoryTransfers(ctx, receiver.ID)
	if err != nil || len(lists.Incoming) != 1 {
		t.Fatalf("the destination's list %+v %v", lists, err)
	}
	in := lists.Incoming[0]
	if in.RepositoryBytes == nil || *in.RepositoryBytes != 3*domain.GiB || in.DestinationBytes == nil || *in.DestinationBytes != 98*domain.GiB ||
		in.DestinationLimitBytes == nil || *in.DestinationLimitBytes != 100*domain.GiB {
		t.Fatalf("the side that answers %+v", in)
	}
}

// A move that takes the destination past its limit is refused when it
// commits, with the storage limit's 402, and nothing moves.
func TestPGTransferPastTheDestinationsLimitIsRefused(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	owner, _ := billingStoreUser(t, f.ids, "too-big")
	receiver, _ := billingStoreUser(t, f.ids, "too-small")
	repo, err := f.ids.CreateRepository(ctx, owner, "too-big-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	f.blob(strings.Repeat("a document that will not fit ", 100), f.bind(repo.ID))
	org, err := f.ids.CreateOrganization(ctx, receiver, "Small Team", "small-team-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.ConfigureStoragePolicy(ctx, org.NamespaceID, domain.NewID("op-"), 0, domain.StoragePolicy{Plan: "team", IncludedBytes: 1024}, "test-operator", "a tiny contract"); err != nil {
		t.Fatal(err)
	}
	asked, err := f.ids.RequestRepositoryTransfer(ctx, owner.ID, repo.ID, repo.OwnerNamespaceID, repo.Slug, org.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ids.AcceptRepositoryTransfer(ctx, receiver.ID, asked.ID); !errors.Is(err, domain.ErrStorageLimit) {
		t.Fatalf("accepting a repository past the destination's limit: %v", err)
	}
	if again, err := f.st.GetRepository(ctx, repo.ID); err != nil || again.OwnerNamespaceID != repo.OwnerNamespaceID {
		t.Fatalf("the repository moved: %+v %v", again, err)
	}
}
