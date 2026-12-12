package app

import (
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A clone's Git origin finds the CXTHub repository it belongs to, for whoever
// can write to it, under any spelling of the same origin. A person who can
// only read it, an origin of another repository and a repository no clone
// connected yet find nothing.
func TestRepositoryConnectionsForGitOrigin(t *testing.T) {
	ctx := systemTestContext()
	st := store.NewFSStore(t.TempDir())
	f := makeTeamFixture(t, st)
	identity := f.identity
	address := "https://cxthub.example/" + f.organization.Slug + "/" + f.repository.Slug
	bound := domain.Repo{ID: domain.HashContent([]byte(normalizeGitURL(address))), RemoteURL: address, RepositoryID: f.repository.ID, GitRemoteURL: "https://github.com/Acme/API.git"}
	if _, err := st.PutRepo(ctx, bound); err != nil {
		t.Fatal(err)
	}
	if _, err := identity.CreateOrganizationRepository(ctx, f.owner, f.organization.ID, "Unconnected"); err != nil {
		t.Fatal(err)
	}

	for _, origin := range []string{"https://github.com/acme/api", "git@github.com:acme/api.git", "https://github.com/acme/api/"} {
		found, err := identity.RepositoryConnectionsForGitOrigin(ctx, f.owner.ID, origin)
		if err != nil || len(found) != 1 || found[0].RepositoryID != f.repository.ID || found[0].RepoID != bound.ID || found[0].CanonicalPath != "/"+f.organization.Slug+"/"+f.repository.Slug {
			t.Fatalf("%s: %+v %v", origin, found, err)
		}
	}
	if found, err := identity.RepositoryConnectionsForGitOrigin(ctx, f.owner.ID, "https://github.com/acme/other.git"); err != nil || len(found) != 0 {
		t.Fatalf("another origin: %+v %v", found, err)
	}
	if found, err := identity.RepositoryConnectionsForGitOrigin(ctx, f.outsider.ID, "https://github.com/acme/api.git"); err != nil || len(found) != 0 {
		t.Fatalf("a stranger: %+v %v", found, err)
	}
	if err := st.AddMember(ctx, domain.Membership{RepositoryID: f.repository.ID, UserID: f.outsider.ID, Role: domain.RolePuller, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if found, err := identity.RepositoryConnectionsForGitOrigin(ctx, f.outsider.ID, "https://github.com/acme/api.git"); err != nil || len(found) != 0 {
		t.Fatalf("someone who can only read: %+v %v", found, err)
	}
	if _, err := identity.RepositoryConnectionsForGitOrigin(ctx, f.owner.ID, "  "); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("an empty origin: %v", err)
	}
	if _, err := identity.RepositoryConnectionsForGitOrigin(ctx, "", "https://github.com/acme/api.git"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("nobody: %v", err)
	}
}
