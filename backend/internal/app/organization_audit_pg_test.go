//go:build postgres

package app

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

func TestPGOrganizationAuditPages(t *testing.T) {
	_, st, _ := collaborationPG(t)
	runOrganizationAuditPages(t, st)
}
func TestPGRepositoryWriteAndNamespaceTransferRequireAudit(t *testing.T) {
	_, st, _ := collaborationPG(t)
	f := makeTeamFixture(t, st)
	ctx := systemTestContext()
	repo := domain.Repo{ID: hh(f.repository.ID), RepositoryID: f.repository.ID, DefaultBranch: "main"}
	if _, err := st.PutRepo(ctx, repo); err != nil {
		t.Fatal(err)
	}
	broken := failedInvitationAuditStore{st}
	svc := NewService(broken, broken, broken)
	actor := inbound.WithCorrelation(inbound.WithRepositoryActor(context.Background(), f.owner.ID), "req_write")
	next := "next"
	if _, err := svc.PatchRepoProfile(actor, repo.ID, inbound.RepoProfilePatch{Description: &next}); err == nil {
		t.Fatal("audit failure accepted")
	}
	current, err := st.GetRepo(ctx, repo.ID)
	if err != nil || current.Description != "" {
		t.Fatalf("write escaped rollback: %+v %v", current, err)
	}
	dest, err := f.identity.CreateOrganization(ctx, f.owner, "Other", "audit-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	identity := NewIdentityService(nil, broken)
	if _, err = identity.RequestRepositoryTransfer(ctx, f.owner.ID, f.repository.ID, f.repository.OwnerNamespaceID, f.repository.Slug, dest.Slug); err == nil {
		t.Fatal("transfer request accepted audit failure")
	}
	if left, err := st.ListRepositoryTransfers(ctx, f.repository.ID, nil, time.Time{}); err != nil || len(left) != 0 {
		t.Fatalf("transfer request escaped rollback: %+v %v", left, err)
	}
	request, err := f.identity.RequestRepositoryTransfer(ctx, f.owner.ID, f.repository.ID, f.repository.OwnerNamespaceID, f.repository.Slug, dest.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = identity.AcceptRepositoryTransfer(ctx, f.owner.ID, request.ID); err == nil {
		t.Fatal("transfer accepted audit failure")
	}
	currentRepo, err := st.GetRepository(ctx, f.repository.ID)
	if err != nil || currentRepo.OwnerNamespaceID != f.repository.OwnerNamespaceID {
		t.Fatal("transfer escaped rollback")
	}
	if still, err := st.GetRepositoryTransfer(ctx, request.ID); err != nil || still.Status != domain.RepositoryTransferPending {
		t.Fatalf("the answer escaped rollback: %+v %v", still, err)
	}
	if _, err = f.identity.CancelRepositoryTransfer(ctx, f.owner.ID, request.ID); err != nil {
		t.Fatal(err)
	}
	svc = NewService(st, st, st)
	if _, err = svc.PatchRepoProfile(actor, repo.ID, inbound.RepoProfilePatch{Description: &next}); err != nil {
		t.Fatal(err)
	}
	events, err := st.ListOrganizationAudit(ctx, f.organization.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range events {
		if e.Action == "repository.profile.updated" {
			found++
			if e.CorrelationID != "req_write" || e.TargetID != f.repository.ID || e.Reason != "" {
				t.Fatalf("bad event %+v", e)
			}
		}
	}
	if found != 1 {
		t.Fatalf("events=%d", found)
	}
}
