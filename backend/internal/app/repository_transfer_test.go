package app

import (
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func TestRepositoryTransferRules(t *testing.T) {
	runRepositoryTransferRules(t, store.NewFSStore(t.TempDir()))
}

type transferTestStore interface {
	invitationTestStore
	outbound.RepositoryTransferStore
}

func transferTestUser(t *testing.T, st transferTestStore, name string) domain.User {
	t.Helper()
	suffix := domain.NewID("")[:10]
	u := domain.User{ID: domain.NewID("u_"), Username: name + "-" + suffix, Email: name + suffix + "@example.test", Name: "Test"}
	if err := st.UpsertUser(systemTestContext(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func runRepositoryTransferRules(t *testing.T, st transferTestStore) {
	ctx := systemTestContext()
	f := makeTeamFixture(t, st)
	s := f.identity
	recipient := transferTestUser(t, st, "recipient")
	coOwner := transferTestUser(t, st, "co-owner")
	if err := s.UpdateOrganizationMember(ctx, f.owner.ID, f.organization.ID, coOwner.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	// The recipient owns an organization of its own; the organization
	// member of the fixture is only a member there.
	destination, err := s.CreateOrganization(ctx, recipient, "Destination", "dest-"+domain.NewID("")[:10])
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateOrganizationMember(ctx, recipient.ID, destination.ID, f.member.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	repo := f.repository
	ask := func(actor string, r domain.Repository, to string) (RepositoryTransferView, error) {
		return s.RequestRepositoryTransfer(ctx, actor, r.ID, r.OwnerNamespaceID, r.Slug, to)
	}

	// Only the creator side asks: an organization member, an outsider and
	// the recipient may not; neither may the destination's own owner.
	for _, actor := range []string{f.member.ID, f.outsider.ID, recipient.ID} {
		if _, err := ask(actor, repo, destination.Slug); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s asked for a transfer: %v", actor, err)
		}
	}
	if _, err := ask(f.owner.ID, repo, f.organization.Slug); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("transfer to the same space: %v", err)
	}
	if _, err := ask(f.owner.ID, repo, "no-such-space-"+domain.NewID("")[:6]); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("transfer to nowhere: %v", err)
	}
	if _, err := s.RequestRepositoryTransfer(ctx, f.owner.ID, repo.ID, repo.OwnerNamespaceID, "stale-slug", destination.Slug); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("request for a stale address: %v", err)
	}
	if left, err := st.ListRepositoryTransfers(ctx, repo.ID, nil, time.Time{}); err != nil || len(left) != 0 {
		t.Fatalf("refused requests were stored: %+v %v", left, err)
	}

	// An organization owner asks; nothing moves yet.
	request, err := ask(f.owner.ID, repo, destination.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if request.Status != domain.RepositoryTransferPending || !request.ExpiresAt.Equal(request.CreatedAt.Add(7*24*time.Hour)) || request.DestinationKind != "organization" {
		t.Fatalf("request: %+v", request)
	}
	if current, _ := st.GetRepository(ctx, repo.ID); current.OwnerNamespaceID != repo.OwnerNamespaceID {
		t.Fatal("the request moved the repository")
	}
	// One open request per repository, whoever asks.
	if _, err := ask(coOwner.ID, repo, destination.Slug); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second open request: %v", err)
	}

	// The lists: the recipient sees it to answer, the asker to withdraw, an
	// outsider sees nothing.
	incoming, err := s.ListRepositoryTransfers(ctx, recipient.ID)
	if err != nil || len(incoming.Incoming) != 1 || !incoming.Incoming[0].CanAnswer || incoming.Incoming[0].CanCancel || len(incoming.Outgoing) != 0 {
		t.Fatalf("recipient's list: %+v %v", incoming, err)
	}
	outgoing, err := s.ListRepositoryTransfers(ctx, coOwner.ID)
	if err != nil || len(outgoing.Outgoing) != 1 || !outgoing.Outgoing[0].CanCancel || outgoing.Outgoing[0].CanAnswer || len(outgoing.Incoming) != 0 {
		t.Fatalf("source owner's list: %+v %v", outgoing, err)
	}
	if none, err := s.ListRepositoryTransfers(ctx, f.outsider.ID); err != nil || len(none.Incoming)+len(none.Outgoing) != 0 {
		t.Fatalf("outsider's list: %+v %v", none, err)
	}
	if none, err := s.ListRepositoryTransfers(ctx, f.member.ID); err != nil || len(none.Incoming)+len(none.Outgoing) != 0 {
		t.Fatalf("a member of both organizations sees the request: %+v %v", none, err)
	}
	if _, err := s.RepositoryTransferRequest(ctx, f.outsider.ID, repo.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("outsider read the repository's request: %v", err)
	}
	if pending, err := s.RepositoryTransferRequest(ctx, f.owner.ID, repo.ID); err != nil || pending == nil || pending.ID != request.ID || !pending.CanCancel {
		t.Fatalf("repository's request: %+v %v", pending, err)
	}

	// Only the destination answers: not the asker, not a member of the
	// destination organization, not an outsider.
	for _, actor := range []string{f.owner.ID, f.member.ID, f.outsider.ID} {
		if _, err := s.AcceptRepositoryTransfer(ctx, actor, request.ID); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s accepted: %v", actor, err)
		}
		if _, err := s.DeclineRepositoryTransfer(ctx, actor, request.ID); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s declined: %v", actor, err)
		}
	}
	// Only the creator side withdraws.
	for _, actor := range []string{recipient.ID, f.member.ID, f.outsider.ID} {
		if _, err := s.CancelRepositoryTransfer(ctx, actor, request.ID); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s cancelled: %v", actor, err)
		}
	}

	// Decline: nothing moves, the request is answered, and a new one may
	// be made.
	declined, err := s.DeclineRepositoryTransfer(ctx, recipient.ID, request.ID)
	if err != nil || declined.Status != domain.RepositoryTransferDeclined || declined.ResolvedBy != recipient.ID {
		t.Fatalf("decline: %+v %v", declined, err)
	}
	if _, err := s.AcceptRepositoryTransfer(ctx, recipient.ID, request.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accepted a declined request: %v", err)
	}
	if _, err := s.CancelRepositoryTransfer(ctx, f.owner.ID, request.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("cancelled a declined request: %v", err)
	}
	if current, _ := st.GetRepository(ctx, repo.ID); current.OwnerNamespaceID != repo.OwnerNamespaceID {
		t.Fatal("a declined request moved the repository")
	}
	if seen, err := s.ListRepositoryTransfers(ctx, f.owner.ID); err != nil || len(seen.Outgoing) != 1 || seen.Outgoing[0].Status != domain.RepositoryTransferDeclined || seen.Outgoing[0].CanCancel {
		t.Fatalf("the asker does not see the answer: %+v %v", seen, err)
	}

	// Cancel: the creator side withdraws; the destination can no longer
	// accept.
	request, err = ask(coOwner.ID, repo, destination.Slug)
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := s.CancelRepositoryTransfer(ctx, f.owner.ID, request.ID)
	if err != nil || cancelled.Status != domain.RepositoryTransferCancelled || cancelled.ResolvedBy != f.owner.ID {
		t.Fatalf("cancel: %+v %v", cancelled, err)
	}
	if _, err := s.AcceptRepositoryTransfer(ctx, recipient.ID, request.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accepted a cancelled request: %v", err)
	}

	// Expiry: a request seven days old can no longer be answered, and no
	// longer holds the repository.
	old := time.Now().UTC().Add(-8 * 24 * time.Hour)
	expired := domain.RepositoryTransfer{ID: domain.NewID("rt_"), RepositoryID: repo.ID, RepositoryName: repo.Name,
		SourceNamespaceID: repo.OwnerNamespaceID, SourceSlug: f.organization.Slug, RepositorySlug: repo.Slug,
		DestinationNamespaceID: destination.NamespaceID, DestinationSlug: destination.Slug, DestinationKind: "organization",
		Status: domain.RepositoryTransferPending, CreatedBy: f.owner.ID, CreatedAt: old, UpdatedAt: old, ExpiresAt: old.Add(domain.RepositoryTransferLifetime)}
	if err := st.PutRepositoryTransfer(ctx, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcceptRepositoryTransfer(ctx, recipient.ID, expired.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accepted an expired request: %v", err)
	}
	if _, err := s.DeclineRepositoryTransfer(ctx, recipient.ID, expired.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("declined an expired request: %v", err)
	}
	listed, err := s.ListRepositoryTransfers(ctx, recipient.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range listed.Incoming {
		if v.ID == expired.ID {
			found = v.Status == domain.RepositoryTransferExpired && !v.CanAnswer
		}
	}
	if !found {
		t.Fatalf("expired request listed: %+v", listed)
	}

	// Re-validation at acceptance: the person who asked is no longer an
	// owner of the source organization.
	request, err = ask(coOwner.ID, repo, destination.Slug)
	if err != nil {
		t.Fatalf("a new request after an expired one: %v", err)
	}
	if stored, err := st.GetRepositoryTransfer(ctx, expired.ID); err != nil || stored.Status != domain.RepositoryTransferExpired {
		t.Fatalf("the expired request was not marked: %+v %v", stored, err)
	}
	if err := s.UpdateOrganizationMember(ctx, f.owner.ID, f.organization.ID, coOwner.ID, domain.OrganizationMember); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcceptRepositoryTransfer(ctx, recipient.ID, request.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accepted for an asker who lost authority: %v", err)
	}
	if _, err := s.CancelRepositoryTransfer(ctx, f.owner.ID, request.ID); err != nil {
		t.Fatal(err)
	}

	// Any owner of the destination organization accepts. The repository
	// moves; the old address keeps resolving for the web, the API, MCP and
	// cxt setup.
	if err := s.UpdateOrganizationMember(ctx, recipient.ID, destination.ID, coOwner.ID, domain.OrganizationOwner); err != nil {
		t.Fatal(err)
	}
	request, err = ask(f.owner.ID, repo, destination.Slug)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := s.AcceptRepositoryTransfer(ctx, coOwner.ID, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if moved.ID != repo.ID || moved.OwnerNamespaceID != destination.NamespaceID || moved.OwnerUsername != destination.Slug || moved.OwnerID != repo.OwnerID {
		t.Fatalf("moved: %+v", moved)
	}
	if _, err := s.AcceptRepositoryTransfer(ctx, recipient.ID, request.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accepted twice: %v", err)
	}
	if answered, err := st.GetRepositoryTransfer(ctx, request.ID); err != nil || answered.Status != domain.RepositoryTransferAccepted || answered.ResolvedBy != coOwner.ID {
		t.Fatalf("accepted request: %+v %v", answered, err)
	}
	for _, path := range [][2]string{{f.organization.Slug, repo.Slug}, {destination.Slug, repo.Slug}} {
		found, err := s.ReadableRepository(ctx, path[0], path[1], f.owner.ID)
		if err != nil || found.ID != repo.ID || found.OwnerNamespaceID != destination.NamespaceID {
			t.Fatalf("%s/%s after the transfer: %+v %v", path[0], path[1], found, err)
		}
		connection, err := s.ResolveRepositoryConnection(ctx, recipient.ID, "https://cxthub.example/"+path[0]+"/"+path[1])
		if err != nil || connection.RepositoryID != repo.ID || connection.CanonicalPath != "/"+destination.Slug+"/"+repo.Slug {
			t.Fatalf("cxt setup with %s/%s: %+v %v", path[0], path[1], connection, err)
		}
	}
	// Accepting for an organization gives the accepting owner no direct
	// grant: ownership stays inherited.
	if ok, err := st.IsMember(ctx, repo.ID, coOwner.ID); err != nil || ok {
		t.Fatalf("the accepting owner got a direct grant: %v %v", ok, err)
	}

	// A personal repository: its user asks, the destination user accepts and
	// becomes its creator and a direct owner; direct members stay.
	personal, err := s.CreateRepository(ctx, f.owner, "personal-move")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: personal.ID, UserID: f.outsider.ID, Role: domain.RolePuller}); err != nil {
		t.Fatal(err)
	}
	if _, err := ask(f.outsider.ID, personal, recipient.Username); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a collaborator asked: %v", err)
	}
	request, err = ask(f.owner.ID, personal, recipient.Username)
	if err != nil {
		t.Fatal(err)
	}
	if request.DestinationKind != "user" {
		t.Fatalf("personal destination: %+v", request)
	}
	if _, err := s.AcceptRepositoryTransfer(ctx, f.owner.ID, request.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the asker accepted for the recipient: %v", err)
	}
	moved, err = s.AcceptRepositoryTransfer(ctx, recipient.ID, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if moved.OwnerID != recipient.ID || moved.OwnerUsername != recipient.Username {
		t.Fatalf("personal transfer: %+v", moved)
	}
	if role, ok := s.RoleOf(ctx, personal.ID, recipient.ID); !ok || role != domain.RoleOwner {
		t.Fatalf("recipient role: %v %v", role, ok)
	}
	if role, ok := s.RoleOf(ctx, personal.ID, f.outsider.ID); !ok || role != domain.RolePuller {
		t.Fatal("direct access lost")
	}
	if found, err := s.ReadableRepository(ctx, f.owner.Username, personal.Slug, recipient.ID); err != nil || found.ID != personal.ID {
		t.Fatalf("old personal address: %+v %v", found, err)
	}

	// Re-validation at acceptance: the repository left the address the
	// request was made for.
	renamed, err := s.CreateRepository(ctx, f.owner, "renamed-move")
	if err != nil {
		t.Fatal(err)
	}
	request, err = ask(f.owner.ID, renamed, recipient.Username)
	if err != nil {
		t.Fatal(err)
	}
	slug := renamed.Slug + "-next"
	if _, err := s.UpdateRepositorySettings(ctx, f.owner.ID, renamed.ID, RepositoryPatch{Slug: &slug}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcceptRepositoryTransfer(ctx, recipient.ID, request.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accepted a repository that moved: %v", err)
	}
	if _, err := s.CancelRepositoryTransfer(ctx, f.owner.ID, request.ID); err != nil {
		t.Fatal(err)
	}

	// Re-validation at acceptance: the destination now has a repository at
	// that address.
	clash, err := s.CreateRepository(ctx, f.owner, "clash-move")
	if err != nil {
		t.Fatal(err)
	}
	request, err = ask(f.owner.ID, clash, recipient.Username)
	if err != nil {
		t.Fatal(err)
	}
	taken, err := s.CreateRepository(ctx, recipient, "clash-move")
	if err != nil || taken.Slug != clash.Slug {
		t.Fatalf("recipient's own repository: %+v %v", taken, err)
	}
	if _, err := s.AcceptRepositoryTransfer(ctx, recipient.ID, request.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accepted onto a taken address: %v", err)
	}
	if _, err := s.DeclineRepositoryTransfer(ctx, recipient.ID, request.ID); err != nil {
		t.Fatal(err)
	}

	// Re-validation at acceptance: the destination organization stopped
	// allowing public repositories after the request.
	public, err := s.CreateRepository(ctx, f.owner, "public-move")
	if err != nil {
		t.Fatal(err)
	}
	visible := domain.VisibilityPublic
	if _, err := s.UpdateRepositorySettings(ctx, f.owner.ID, public.ID, RepositoryPatch{Visibility: &visible}); err != nil {
		t.Fatal(err)
	}
	request, err = ask(f.owner.ID, public, destination.Slug)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := st.GetOrganizationPolicy(ctx, destination.ID)
	if err != nil {
		t.Fatal(err)
	}
	policy.AllowPublicRepositories, policy.UpdatedAt = false, time.Time{}
	if _, err := s.UpdateOrganizationPolicy(ctx, recipient.ID, policy); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcceptRepositoryTransfer(ctx, recipient.ID, request.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("accepted against the destination's policy: %v", err)
	}
	if _, err := s.CancelRepositoryTransfer(ctx, f.owner.ID, request.ID); err != nil {
		t.Fatal(err)
	}
	// The policy is checked when asking too.
	if _, err := ask(f.owner.ID, public, destination.Slug); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("asked against the destination's policy: %v", err)
	}

	// The organizations involved record who asked and who answered.
	events, err := st.ListOrganizationAudit(ctx, destination.ID, 200)
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]int{}
	for _, e := range events {
		actions[e.Action]++
	}
	if actions["repository.transfer.requested"] == 0 || actions["repository.transfer.declined"] == 0 || actions["repository.transfer.cancelled"] == 0 || actions["repository.transferred"] != 1 {
		t.Fatalf("destination audit: %v", actions)
	}
}
