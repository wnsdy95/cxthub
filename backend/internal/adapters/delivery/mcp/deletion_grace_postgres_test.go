//go:build postgres

package mcp

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// brokenRepository answers for one repository what a record that cannot be
// read answers.
type brokenRepository struct {
	*app.IdentityService
	id string
}

func (b brokenRepository) GetRepository(ctx context.Context, id string) (domain.Repository, error) {
	if id == b.id {
		return domain.Repository{}, domain.ErrIntegrity
	}
	return b.IdentityService.GetRepository(ctx, id)
}

// A deleted repository's content stays for three months, but no MCP tool
// lists it or opens it by its ID, for its owner as for anyone, even when it
// was public; and it does not stand in the way of anybody's other
// repositories.
func TestPGDeletedRepositoryIsOutOfReachOfMCP(t *testing.T) {
	dsn := os.Getenv("CXT_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable CXT_TEST_DSN")
	}
	ctx := systemTestContext()
	storage, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	if _, err = storage.ApplyMigrations(ctx, "../../../../../schemas/db/migrations"); err != nil {
		t.Fatal(err)
	}
	suffix := domain.NewID("")[:12]
	identity := app.NewIdentityService(fixedVerifier{}, storage)
	public := domain.VisibilityPublic
	create := func(name string) (domain.User, domain.Repository, domain.Repo) {
		t.Helper()
		user := domain.User{ID: domain.NewID("u_"), Email: name + suffix + "@example.test", Name: name, Username: name + "-" + suffix}
		if err := storage.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
		repository, err := identity.CreateRepository(ctx, user, "sessions")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = identity.UpdateRepositorySettings(ctx, user.ID, repository.ID, app.RepositoryPatch{Visibility: &public}); err != nil {
			t.Fatal(err)
		}
		repo := domain.Repo{ID: domain.HashContent([]byte(repository.ID)), RepositoryID: repository.ID, DefaultBranch: "main"}
		if _, err := storage.PutRepo(ctx, repo); err != nil {
			t.Fatal(err)
		}
		return user, repository, repo
	}
	owner, deleted, deletedRepo := create("mcp-grace")
	other, _, otherRepo := create("mcp-bystander")
	var reader IdentityBackend = identity
	read := func(backend RepositoryLister, user domain.User, repo domain.Repo) error {
		t.Helper()
		server, err := NewServer(backend, reader, storage, "https://cxthub.test")
		if err != nil {
			t.Fatal(err)
		}
		server.SetAnchoredQueries(&sessionQueries{})
		raw, _ := json.Marshal(map[string]any{"repository": string(repo.ID)})
		_, err = server.runTool(ctx, user, "session_list", raw)
		return err
	}
	// The server's own list, and one read just before the deletion.
	lists := map[string]RepositoryLister{"the server's list": app.NewService(storage, storage, storage), "an earlier list": fakeContextBackend{repos: []domain.Repo{deletedRepo, otherRepo}}}
	for name, list := range lists {
		if err := read(list, owner, deletedRepo); err != nil {
			t.Fatalf("%s, before the deletion: %v", name, err)
		}
	}
	reader = brokenRepository{identity, deleted.ID}
	for name, list := range lists {
		if err := read(list, other, otherRepo); err != nil {
			t.Errorf("%s, with a repository whose record cannot be read: %v", name, err)
		}
	}
	reader = identity
	if err := identity.DeleteRepository(ctx, owner.ID, deleted.ID, owner.Username+"/"+deleted.Slug); err != nil {
		t.Fatal(err)
	}
	for name, list := range lists {
		for _, user := range []domain.User{owner, other} {
			if err := read(list, user, deletedRepo); err == nil || err.Error() != "repository not found or not authorized" {
				t.Errorf("%s: the deleted repository as %s: %v", name, user.Name, err)
			}
			if err := read(list, user, otherRepo); err != nil {
				t.Errorf("%s: another repository as %s: %v", name, user.Name, err)
			}
		}
	}
}
