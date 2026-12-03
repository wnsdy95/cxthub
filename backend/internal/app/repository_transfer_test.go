package app

import (
	"errors"
	"fmt"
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
	// The source organization's GitHub installation reads the repository,
	// and so does the destination's; the source's also reads another one.
	bindings := transferTestGitHub(t, st, repo, f.organization.NamespaceID, destination.NamespaceID)
	moved, err := s.AcceptRepositoryTransfer(ctx, coOwner.ID, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The primary owner, whom nobody can remove, is the owner who accepted:
	// one of the destination's own people.
	if moved.ID != repo.ID || moved.OwnerNamespaceID != destination.NamespaceID || moved.OwnerUsername != destination.Slug || moved.OwnerID != coOwner.ID {
		t.Fatalf("moved: %+v", moved)
	}
	bindings.check(t, st)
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
	// The accepting owner is listed with the repository's people as its
	// primary owner, as the creator of an organization repository is.
	if ok, err := st.IsMember(ctx, repo.ID, coOwner.ID); err != nil || !ok {
		t.Fatalf("the primary owner is not listed: %v %v", ok, err)
	}
	// The previous primary owner, who is no one in the destination, keeps
	// the owner role as a direct membership the destination may change or
	// remove; they can no longer hand the repository on.
	if s.CanTransferOwnership(ctx, repo.ID, f.owner.ID) || !s.CanTransferOwnership(ctx, repo.ID, recipient.ID) {
		t.Fatal("the previous primary owner still changes the primary owner")
	}
	transferTestDemoteAndRemove(t, s, recipient.ID, repo.ID, f.owner.ID)
	if err := s.RemoveMember(ctx, recipient.ID, repo.ID, coOwner.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the new primary owner was removed: %v", err)
	}

	// A personal repository of somebody who is no one in the destination
	// organization: once an owner there accepts, that owner is its primary
	// owner, and the person who asked is an ordinary owner the organization
	// may demote and remove.
	sent, err := s.CreateRepository(ctx, f.outsider, "sent-in")
	if err != nil {
		t.Fatal(err)
	}
	request, err = ask(f.outsider.ID, sent, destination.Slug)
	if err != nil {
		t.Fatal(err)
	}
	moved, err = s.AcceptRepositoryTransfer(ctx, recipient.ID, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if moved.OwnerID != recipient.ID || moved.OwnerNamespaceID != destination.NamespaceID {
		t.Fatalf("personal repository into an organization: %+v", moved)
	}
	if role, ok := s.RoleOf(ctx, sent.ID, f.outsider.ID); !ok || role != domain.RoleOwner {
		t.Fatalf("the person who asked lost the owner role they had: %v %v", role, ok)
	}
	if s.CanTransferOwnership(ctx, sent.ID, f.outsider.ID) {
		t.Fatal("the person who asked still changes the primary owner")
	}
	transferTestDemoteAndRemove(t, s, coOwner.ID, sent.ID, f.outsider.ID)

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
	// Asking does not tell what the destination's policy is: the request
	// waits, and only the destination's answer meets the policy.
	request, err = ask(f.owner.ID, public, destination.Slug)
	if err != nil || request.Status != domain.RepositoryTransferPending {
		t.Fatalf("asking told the destination's policy: %+v %v", request, err)
	}
	if _, err := s.CancelRepositoryTransfer(ctx, f.owner.ID, request.ID); err != nil {
		t.Fatal(err)
	}

	// Asking tells nothing about the destination's private repositories: a
	// name the destination holds privately, in a personal space or an
	// organization, is asked for like a free name. Only the destination's
	// answer meets the clash.
	recipientSpace, err := s.ensurePersonalNamespace(ctx, recipient)
	if err != nil {
		t.Fatal(err)
	}
	hiddenName := "hidden-" + domain.NewID("")[:8]
	hidden, err := s.CreateRepository(ctx, recipient, hiddenName)
	if err != nil {
		t.Fatal(err)
	}
	orgSecret, err := s.CreateOrganizationRepository(ctx, recipient, destination.ID, hiddenName)
	if err != nil {
		t.Fatal(err)
	}
	if hidden.IsPublic() || orgSecret.IsPublic() || hidden.Slug != orgSecret.Slug {
		t.Fatalf("the destination's private repositories: %+v %+v", hidden, orgSecret)
	}
	probe, err := s.CreateRepository(ctx, f.owner, hiddenName)
	if err != nil || probe.Slug != hidden.Slug {
		t.Fatalf("the probing repository: %+v %v", probe, err)
	}
	free, err := s.CreateRepository(ctx, f.owner, "free-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{recipient.Username, destination.Slug} {
		var answers []string
		for _, r := range []domain.Repository{probe, free} {
			v, err := ask(f.owner.ID, r, to)
			answers = append(answers, fmt.Sprintf("%s %v", v.Status, err))
			if err == nil {
				if _, err := s.CancelRepositoryTransfer(ctx, f.owner.ID, v.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		if answers[0] != answers[1] || answers[0] != domain.RepositoryTransferPending+" <nil>" {
			t.Fatalf("asking %s tells a private name from a free one: %q", to, answers)
		}
	}

	// A request that expired more than 30 days ago has left the lists, also
	// while nobody has marked it expired; a new request marks it, as having
	// changed when it expired.
	stale, err := s.CreateRepository(ctx, f.owner, "stale-move")
	if err != nil {
		t.Fatal(err)
	}
	long := time.Now().UTC().Add(-40 * 24 * time.Hour)
	forgotten := domain.RepositoryTransfer{ID: domain.NewID("rt_"), RepositoryID: stale.ID, RepositoryName: stale.Name,
		SourceNamespaceID: stale.OwnerNamespaceID, SourceSlug: f.owner.Username, RepositorySlug: stale.Slug,
		DestinationNamespaceID: recipientSpace.ID, DestinationSlug: recipient.Username, DestinationKind: "user",
		Status: domain.RepositoryTransferPending, CreatedBy: f.owner.ID, CreatedAt: long, UpdatedAt: long, ExpiresAt: long.Add(domain.RepositoryTransferLifetime)}
	if err := st.PutRepositoryTransfer(ctx, forgotten); err != nil {
		t.Fatal(err)
	}
	listedFor := func(actor string) bool {
		t.Helper()
		lists, err := s.ListRepositoryTransfers(ctx, actor)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range append(lists.Incoming, lists.Outgoing...) {
			if v.ID == forgotten.ID {
				return true
			}
		}
		return false
	}
	if listedFor(recipient.ID) || listedFor(f.owner.ID) {
		t.Fatal("a request that expired 33 days ago is still listed")
	}
	if latest, err := s.RepositoryTransferRequest(ctx, f.owner.ID, stale.ID); err != nil || latest != nil {
		t.Fatalf("the repository still shows a request that expired 33 days ago: %+v %v", latest, err)
	}
	request, err = ask(f.owner.ID, stale, recipient.Username)
	if err != nil {
		t.Fatalf("a new request after a long expired one: %v", err)
	}
	if stored, err := st.GetRepositoryTransfer(ctx, forgotten.ID); err != nil || stored.Status != domain.RepositoryTransferExpired || !stored.UpdatedAt.Equal(forgotten.ExpiresAt) {
		t.Fatalf("the long expired request as marked: %+v %v", stored, err)
	}
	if listedFor(recipient.ID) {
		t.Fatal("marking the long expired request listed it again")
	}
	if _, err := s.CancelRepositoryTransfer(ctx, f.owner.ID, request.ID); err != nil {
		t.Fatal(err)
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
	if actions["repository.transfer.requested"] == 0 || actions["repository.transfer.declined"] == 0 || actions["repository.transfer.cancelled"] == 0 || actions["repository.transferred"] != 2 {
		t.Fatalf("destination audit: %v", actions)
	}
}

// transferTestDemoteAndRemove checks that an owner of the destination
// changes and then removes the role of a previous owner of the repository.
func transferTestDemoteAndRemove(t *testing.T, s *IdentityService, destinationOwner, repositoryID, previous string) {
	t.Helper()
	ctx := systemTestContext()
	if err := s.UpdateMemberRole(ctx, destinationOwner, repositoryID, previous, domain.RoleViewer); err != nil {
		t.Fatalf("the destination could not demote the previous owner: %v", err)
	}
	if role, ok := s.RoleOf(ctx, repositoryID, previous); !ok || role != domain.RoleViewer {
		t.Fatalf("the previous owner after the demotion: %v %v", role, ok)
	}
	if _, err := s.UpdateRepositorySettings(ctx, previous, repositoryID, RepositoryPatch{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the demoted previous owner changed settings: %v", err)
	}
	if err := s.RemoveMember(ctx, destinationOwner, repositoryID, previous); err != nil {
		t.Fatalf("the destination could not remove the previous owner: %v", err)
	}
	if role, ok := s.RoleOf(ctx, repositoryID, previous); ok {
		t.Fatalf("the removed previous owner keeps %v", role)
	}
}

type transferGitHub struct {
	source, destination string
	moved, other        domain.ContentHash
	kept                domain.ContentHash
}

// transferTestGitHub connects the source and destination spaces to GitHub:
// the source's installation reads repo and another repository, the
// destination's reads repo too.
func transferTestGitHub(t *testing.T, st transferTestStore, repo domain.Repository, source, destination string) transferGitHub {
	t.Helper()
	ctx := systemTestContext()
	github, ok := any(st).(outbound.GitHubStore)
	if !ok {
		t.Fatal("the store keeps no GitHub connections")
	}
	other := domain.NewID("ws_")
	g := transferGitHub{source: source, destination: destination,
		moved: hh("transfer-source-" + repo.ID), other: hh("transfer-other-" + other), kept: hh("transfer-destination-" + repo.ID)}
	installation := time.Now().UnixNano()%1_000_000_000_000 + 1
	for i, c := range []domain.GitHubConnection{
		{NamespaceID: source, Installation: domain.GitHubInstallation{ID: installation, AccountID: 1, Kind: "Organization", Login: "source"}, Enabled: true, Status: "connected",
			Bindings: []domain.GitHubBinding{{RepositoryID: repo.ID, ContextRepoID: g.moved, ExternalID: 1}, {RepositoryID: other, ContextRepoID: g.other, ExternalID: 2}}},
		{NamespaceID: destination, Installation: domain.GitHubInstallation{ID: installation + 1, AccountID: 2, Kind: "Organization", Login: "destination"}, Enabled: true, Status: "connected",
			Bindings: []domain.GitHubBinding{{RepositoryID: repo.ID, ContextRepoID: g.kept, ExternalID: 3}}},
	} {
		c.Generation = int64(i + 1)
		if err := github.PutGitHubConnection(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

// check: after the move the source's installation no longer reads the
// repository (and still reads its other one); the destination's still does.
func (g transferGitHub) check(t *testing.T, st transferTestStore) {
	t.Helper()
	ctx := systemTestContext()
	github := any(st).(outbound.GitHubStore)
	source, err := github.GetGitHubConnection(ctx, g.source)
	if err != nil {
		t.Fatal(err)
	}
	if len(source.Bindings) != 1 || source.Bindings[0].ContextRepoID != g.other || source.Generation != 2 {
		t.Fatalf("the source's installation after the move: %+v", source)
	}
	if _, err := github.FindGitHubBinding(ctx, g.moved); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the source's installation still reads the moved repository: %v", err)
	}
	if found, err := github.FindGitHubBinding(ctx, g.kept); err != nil || found.NamespaceID != g.destination || found.Generation != 2 {
		t.Fatalf("the destination's installation after the move: %+v %v", found, err)
	}
}

// Changing the primary owner never moves a personal repository: its primary
// owner is its creator, and a new creator takes it only by accepting a
// transfer request. An organization repository's primary owner changes in
// place (TestOrganizationOwnerTransferKeepsNamespace).
func TestTransferOwnershipDoesNotMoveAPersonalRepository(t *testing.T) {
	st := store.NewFSStore(t.TempDir())
	f := makeTeamFixture(t, st)
	ctx := systemTestContext()
	s := f.identity
	personal, err := s.CreateRepository(ctx, f.owner, "stays-here")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: personal.ID, UserID: f.outsider.ID, Role: domain.RoleOwner}); err != nil {
		t.Fatal(err)
	}
	if s.CanTransferOwnership(ctx, personal.ID, f.owner.ID) {
		t.Fatal("the settings offer to change the creator of a personal repository at once")
	}
	if _, err := s.TransferOwnership(ctx, f.owner.ID, personal.ID, f.outsider.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a personal repository changed creator without a request: %v", err)
	}
	if _, err := s.TransferOwnership(ctx, f.member.ID, personal.ID, f.outsider.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("somebody without authority: %v", err)
	}
	current, err := st.GetRepository(ctx, personal.ID)
	if err != nil || current.OwnerID != f.owner.ID || current.OwnerNamespaceID != personal.OwnerNamespaceID || current.OwnerUsername != f.owner.Username || current.Slug != personal.Slug {
		t.Fatalf("the personal repository after the refusal: %+v %v", current, err)
	}
	if found, err := s.ReadableRepository(ctx, f.owner.Username, personal.Slug, f.outsider.ID); err != nil || found.ID != personal.ID {
		t.Fatalf("the address changed: %+v %v", found, err)
	}
	if left, err := st.ListRepositoryTransfers(ctx, personal.ID, nil, time.Time{}); err != nil || len(left) != 0 {
		t.Fatalf("transfer requests: %+v %v", left, err)
	}
	// The member the creator wanted is asked instead, and takes it by
	// accepting.
	request, err := s.RequestRepositoryTransfer(ctx, f.owner.ID, personal.ID, personal.OwnerNamespaceID, personal.Slug, f.outsider.Username)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := s.AcceptRepositoryTransfer(ctx, f.outsider.ID, request.ID)
	if err != nil || moved.OwnerID != f.outsider.ID || moved.OwnerUsername != f.outsider.Username {
		t.Fatalf("the accepted transfer: %+v %v", moved, err)
	}
}
