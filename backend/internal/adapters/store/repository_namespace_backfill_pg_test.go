//go:build postgres

package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// 0177 gives every repository without a space the personal space of the user
// its address names, keeps the address resolving, and counts its storage in
// that space at once (the trigger of 0044 reconciles the space). A repository whose address names a
// user without a personal space stops it before anything changes.
func TestPGRepositoryNamespaceBackfillGivesEveryRepositoryASpace(test *testing.T) {
	fixture, storage := settingsCodexCurrentPG(test)
	ctx := fixture.ctx
	body, err := os.ReadFile(filepath.Join(migrationVerificationBundlePG, "0177_repository_namespace_backfill.sql"))
	if err != nil {
		test.Fatal(err)
	}
	apply := func() error {
		tx, err := storage.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

	owner := domain.User{ID: domain.NewID("user_"), Username: domain.NewID("spaceless"), Name: "Spaceless owner", Email: "spaceless@example.test"}
	if err := storage.UpsertUser(ctx, owner); err != nil {
		test.Fatal(err)
	}
	namespace := domain.Namespace{ID: domain.NewID("ns_"), Slug: owner.Username, Kind: domain.NamespaceUser, UserID: owner.ID, CreatedAt: time.Now().UTC()}
	if err := storage.CreateNamespace(ctx, namespace); err != nil {
		test.Fatal(err)
	}
	// A repository made before spaces: its address only.
	record := domain.Repository{ID: domain.NewID("ws_"), OwnerID: owner.ID, OwnerUsername: owner.Username, Name: "Old", Slug: "old", Visibility: domain.VisibilityPrivate}
	if err := storage.CreateRepository(ctx, record); err != nil {
		test.Fatal(err)
	}
	var stored *string
	if err := storage.pool.QueryRow(ctx, `SELECT owner_namespace_id FROM repositories WHERE id=$1`, record.ID).Scan(&stored); err != nil || stored != nil {
		test.Fatal("the fixture repository must have no space", stored, err)
	}
	if _, err := storage.pool.Exec(ctx, `DELETE FROM storage_accounts WHERE namespace_id=$1`, namespace.ID); err != nil {
		test.Fatal(err)
	}

	if err := apply(); err != nil {
		test.Fatal("0177 on a repository whose user has a personal space", err)
	}
	var got string
	if err := storage.pool.QueryRow(ctx, `SELECT owner_namespace_id FROM repositories WHERE id=$1`, record.ID).Scan(&got); err != nil || got != namespace.ID {
		test.Fatal("the repository was not given its user's personal space", got, err)
	}
	if moved, err := storage.GetRepositoryByNamespacePath(ctx, namespace.ID, "old"); err != nil || moved.ID != record.ID {
		test.Fatal("the repository is not found in its space", moved.ID, err)
	}
	if byAddress, err := storage.GetRepositoryByPath(ctx, owner.Username, "old"); err != nil || byAddress.ID != record.ID {
		test.Fatal("the address no longer resolves", byAddress.ID, err)
	}
	var reconciled bool
	if err := storage.pool.QueryRow(ctx, `SELECT reconciled_at IS NOT NULL FROM storage_accounts WHERE namespace_id=$1`, namespace.ID).Scan(&reconciled); err != nil || !reconciled {
		test.Fatal("the space the repository joined was not reconciled", reconciled, err)
	}
	if err := apply(); err != nil {
		test.Fatal("0177 again on a database where every repository has a space", err)
	}

	// An address that names no user with a personal space stops it, and
	// nothing changes.
	stray := domain.Repository{ID: domain.NewID("ws_"), OwnerID: owner.ID, OwnerUsername: domain.NewID("nobody"), Name: "Stray", Slug: "stray", Visibility: domain.VisibilityPrivate}
	if err := storage.CreateRepository(ctx, stray); err != nil {
		test.Fatal(err)
	}
	other := domain.Repository{ID: domain.NewID("ws_"), OwnerID: owner.ID, OwnerUsername: owner.Username, Name: "Other", Slug: "other", Visibility: domain.VisibilityPrivate}
	if err := storage.CreateRepository(ctx, other); err != nil {
		test.Fatal(err)
	}
	if err := apply(); err == nil || !strings.Contains(err.Error(), stray.OwnerUsername+"/stray") {
		test.Fatal("0177 must stop on a repository whose user has no personal space", err)
	}
	if err := storage.pool.QueryRow(ctx, `SELECT owner_namespace_id FROM repositories WHERE id=$1`, other.ID).Scan(&stored); err != nil || stored != nil {
		test.Fatal("a stopped 0177 changed a repository", stored, err)
	}
}
