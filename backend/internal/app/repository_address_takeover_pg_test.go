//go:build postgres

package app

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestPGRepositoryAddressTakeover(t *testing.T) {
	_, st, _ := collaborationPG(t)
	runAddressTakeoverContract(t, st)
}

// The server's runtime account releases an old address only through
// cxt_release_repository_path, once runtime_rights/0181.sql gave it the right;
// it may not delete a reserved address itself, nor release the address a
// repository has now.
func TestPGRepositoryAddressReleaseAsTheRuntimeAccount(t *testing.T) {
	f := newRepositoryStorage(t)
	ctx := systemTestContext()
	dsn := collaborationDSN(t)
	role := domain.NewID("cxt_runtime_path_")
	quoted := `"` + role + `"`
	f.must("CREATE ROLE " + quoted + " NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE")
	t.Cleanup(func() {
		_ = f.exec("DROP OWNED BY " + quoted)
		_ = f.exec("DROP ROLE " + quoted)
	})
	for _, grant := range []string{"GRANT USAGE ON SCHEMA public TO %s", "GRANT SELECT ON ALL TABLES IN SCHEMA public TO %s",
		"GRANT INSERT, UPDATE ON repos, repositories TO %s", "GRANT INSERT, UPDATE ON repository_path_aliases TO %s"} {
		f.must(strings.ReplaceAll(grant, "%s", quoted))
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	runtime, err := store.NewPostgresStore(ctx, dsn+separator+"role="+role)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	owner, _ := billingStoreUser(t, f.ids, "runtime-path")
	repository, err := f.ids.CreateRepository(ctx, owner, "first-"+domain.NewID("")[:8])
	if err != nil {
		t.Fatal(err)
	}
	old := repository.Slug
	next := "moved-" + domain.NewID("")[:8]
	if _, err := f.ids.UpdateRepositorySettings(ctx, owner.ID, repository.ID, RepositoryPatch{Slug: &next}); err != nil {
		t.Fatal(err)
	}
	keys := []string{repository.OwnerNamespaceID, "handle:" + owner.Username}
	if _, err := runtime.ReleaseRepositoryPath(ctx, keys, old); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("a release before the rights script: %v", err)
	}
	script, err := os.ReadFile("../../../schemas/db/runtime_rights/0181.sql")
	if err != nil {
		t.Fatal(err)
	}
	f.must(string(script))
	if _, err := runtime.ReleaseRepositoryPath(ctx, keys, next); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the runtime account released a repository's address now: %v", err)
	}
	if released, err := runtime.ReleaseRepositoryPath(ctx, keys, old); err != nil || released != 2 {
		t.Fatalf("the runtime account released the old address: %d %v", released, err)
	}
	conn, err := pgxpool.New(ctx, dsn+separator+"role="+role)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(ctx, `DELETE FROM repository_path_aliases WHERE path = $1`, next); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("the runtime account deleted a reservation itself: %v", err)
	}
	if found, err := f.ids.ReadableRepository(ctx, owner.Username, next, owner.ID); err != nil || found.ID != repository.ID {
		t.Fatalf("the repository after the release: %+v %v", found, err)
	}
	if _, err := f.ids.ReadableRepository(ctx, owner.Username, old, owner.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the released address still leads somewhere: %v", err)
	}
}
