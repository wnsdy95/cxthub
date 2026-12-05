package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type addressTakeoverStore interface {
	teamTestStore
	outbound.MetadataStore
	outbound.BlobStore
	outbound.RepositoryPathReleaser
}

func TestRepositoryAddressTakeover(t *testing.T) {
	runAddressTakeoverContract(t, store.NewFSStore(t.TempDir()))
}

// A repository's content ID never changes. A cxt that derives it from the
// address gets the address it was first connected at; a cxt that keeps the ID
// it is given gets the address the repository has now. A namespace's owner may
// give the old address of a repository that moved away to another repository
// of the namespace: the old address then leads there, the moved repository's
// clones connected through it are stopped, and the new repository gets an ID
// of its own, which only a cxt that keeps it can use.
func runAddressTakeoverContract(t *testing.T, st addressTakeoverStore) {
	t.Helper()
	ctx := systemTestContext()
	f := makeTeamFixture(t, st)
	identity, service := f.identity, NewService(st, st, st)
	host := "https://cxthub.example/"
	oldSlug := f.repository.Slug
	first := host + f.organization.Slug + "/" + oldSlug
	git := "https://github.com/acme/api.git"
	moved := domain.Repo{ID: domain.HashContent([]byte(normalizeGitURL(first))), RemoteURL: first, RepositoryID: f.repository.ID, GitRemoteURL: git}
	if _, err := st.PutRepo(ctx, moved); err != nil {
		t.Fatal(err)
	}
	renamed := "platform"
	if _, err := identity.UpdateRepositorySettings(ctx, f.owner.ID, f.repository.ID, RepositoryPatch{Slug: &renamed}); err != nil {
		t.Fatal(err)
	}
	current := host + f.organization.Slug + "/platform"

	derived, err := identity.ResolveRepositoryConnection(ctx, f.owner.ID, current)
	if err != nil || derived.RepoID != moved.ID || derived.RemoteURL != first {
		t.Fatalf("a cxt that derives the ID: %+v %v", derived, err)
	}
	kept, err := identity.ResolveKeptRepositoryConnection(ctx, f.owner.ID, first)
	if err != nil || kept.RepoID != moved.ID || kept.RemoteURL != current || kept.CanonicalPath != "/"+f.organization.Slug+"/platform" {
		t.Fatalf("a cxt that keeps the ID: %+v %v", kept, err)
	}
	for _, address := range []string{first, current} {
		if _, err := service.EnsureRepo(ctx, f.owner.ID, domain.Repo{ID: moved.ID, RemoteURL: address, GitRemoteURL: git}); err != nil {
			t.Fatalf("registering at %s: %v", address, err)
		}
	}
	if stored, err := st.GetRepo(ctx, moved.ID); err != nil || stored.RemoteURL != first {
		t.Fatalf("the first address was replaced: %+v %v", stored, err)
	}

	// The old address is given only when taken over.
	if _, err := identity.CreateOrganizationRepository(ctx, f.owner, f.organization.ID, f.repository.Name); !errors.Is(err, domain.ErrRepositoryAddressInUse) || !strings.Contains(err.Error(), "/platform") {
		t.Fatalf("a repository at the old address: %v", err)
	}
	taker, err := identity.CreateOrganizationRepositoryTakingAddress(ctx, f.owner, f.organization.ID, f.repository.Name)
	if err != nil || taker.Slug != oldSlug {
		t.Fatalf("taking the address over: %+v %v", taker, err)
	}
	if found, err := identity.ReadableRepository(ctx, f.organization.Slug, oldSlug, f.owner.ID); err != nil || found.ID != taker.ID {
		t.Fatalf("the old address leads to %+v %v", found, err)
	}
	if found, err := identity.ReadableRepository(ctx, f.organization.Slug, "platform", f.owner.ID); err != nil || found.ID != f.repository.ID {
		t.Fatalf("the moved repository's address: %+v %v", found, err)
	}

	// The moved repository's clones connected through the old address stop.
	if _, err := service.EnsureRepo(ctx, f.owner.ID, domain.Repo{ID: moved.ID, RemoteURL: first, GitRemoteURL: git}); !errors.Is(err, domain.ErrRepoAddressTaken) {
		t.Fatalf("an old clone registered: %v", err)
	}
	if _, err := identity.ResolveRepositoryConnection(ctx, f.owner.ID, current); !errors.Is(err, domain.ErrClientUpdateRequired) {
		t.Fatalf("a cxt that derives the ID was given the taken address: %v", err)
	}
	if again, err := identity.ResolveKeptRepositoryConnection(ctx, f.owner.ID, current); err != nil || again.RepoID != moved.ID || again.RemoteURL != current {
		t.Fatalf("the moved repository for a cxt that keeps the ID: %+v %v", again, err)
	}
	if _, err := service.EnsureRepo(ctx, f.owner.ID, domain.Repo{ID: moved.ID, RemoteURL: current, GitRemoteURL: git}); err != nil {
		t.Fatalf("a clone that keeps the ID: %v", err)
	}

	// The new repository's address hashes to the moved repository's ID.
	if _, err := identity.ResolveRepositoryConnection(ctx, f.owner.ID, first); !errors.Is(err, domain.ErrClientUpdateRequired) {
		t.Fatalf("a cxt that derives the ID connects the new repository: %v", err)
	}
	connection, err := identity.ResolveKeptRepositoryConnection(ctx, f.owner.ID, first)
	assigned := domain.AssignedRepoID(taker.ID, normalizeGitURL(first))
	if err != nil || connection.RepoID != assigned || connection.RepoID == moved.ID || connection.RemoteURL != first || connection.RepositoryID != taker.ID {
		t.Fatalf("the new repository's connection: %+v %v", connection, err)
	}
	if _, err := service.EnsureRepo(ctx, f.owner.ID, domain.Repo{ID: domain.HashContent([]byte("another")), RemoteURL: first}); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("an ID nobody gave: %v", err)
	}
	// Someone with no role on the moved repository learns nothing of its ID.
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: taker.ID, UserID: f.outsider.ID, Role: domain.RoleMember, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.EnsureRepo(ctx, f.outsider.ID, domain.Repo{ID: moved.ID, RemoteURL: first}); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("a stranger to the moved repository was told about it: %v", err)
	}
	stored, err := service.EnsureRepo(ctx, f.owner.ID, domain.Repo{ID: assigned, RemoteURL: first, GitRemoteURL: "https://github.com/acme/api-v2.git"})
	if err != nil || stored.RepositoryID != taker.ID {
		t.Fatalf("the new repository's first connection: %+v %v", stored, err)
	}
	if again, err := identity.ResolveKeptRepositoryConnection(ctx, f.owner.ID, first); err != nil || again.RepoID != assigned {
		t.Fatalf("the new repository once connected: %+v %v", again, err)
	}
	// A repository has one content ID: it is not given a second.
	second := "https://another-host.example/" + f.organization.Slug + "/" + oldSlug
	if _, err := service.EnsureRepo(ctx, f.owner.ID, domain.Repo{ID: domain.HashContent([]byte(normalizeGitURL(second))), RemoteURL: second}); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("a connected repository was given a second content ID: %v", err)
	}

	// Renaming to an old address is the same question.
	docs, err := identity.CreateOrganizationRepository(ctx, f.owner, f.organization.ID, "Docs")
	if err != nil {
		t.Fatal(err)
	}
	manual := "manual"
	if _, err := identity.UpdateRepositorySettings(ctx, f.owner.ID, docs.ID, RepositoryPatch{Slug: &manual}); err != nil {
		t.Fatal(err)
	}
	web, err := identity.CreateOrganizationRepository(ctx, f.owner, f.organization.ID, "Web")
	if err != nil {
		t.Fatal(err)
	}
	target := docs.Slug
	if _, err := identity.UpdateRepositorySettings(ctx, f.owner.ID, web.ID, RepositoryPatch{Slug: &target}); !errors.Is(err, domain.ErrRepositoryAddressInUse) {
		t.Fatalf("renamed to an old address: %v", err)
	}
	// An owner of the repository who is no owner of the organization does
	// not take the address over: it may lead to a repository they have no
	// role on.
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: web.ID, UserID: f.member.ID, Role: domain.RoleOwner, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := identity.UpdateRepositorySettings(ctx, f.member.ID, web.ID, RepositoryPatch{Slug: &target, TakeOverAddress: true}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a repository owner took the organization's old address over: %v", err)
	}
	if found, err := identity.ReadableRepository(ctx, f.organization.Slug, target, f.owner.ID); err != nil || found.ID != docs.ID {
		t.Fatalf("after a refused takeover: %+v %v", found, err)
	}
	if _, err := identity.UpdateRepositorySettings(ctx, f.owner.ID, web.ID, RepositoryPatch{Slug: &target, TakeOverAddress: true}); err != nil {
		t.Fatalf("renamed taking the address over: %v", err)
	}
	if found, err := identity.ReadableRepository(ctx, f.organization.Slug, target, f.owner.ID); err != nil || found.ID != web.ID {
		t.Fatalf("the renamed repository's address: %+v %v", found, err)
	}
	// The address a repository has now is never released.
	if _, err := st.ReleaseRepositoryPath(ctx, []string{f.organization.NamespaceID, "handle:" + f.organization.Slug}, manual); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a repository's address now was released: %v", err)
	}
	if found, err := identity.ReadableRepository(ctx, f.organization.Slug, manual, f.owner.ID); err != nil || found.ID != docs.ID {
		t.Fatalf("after a refused release: %+v %v", found, err)
	}
}
