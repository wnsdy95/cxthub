//go:build postgres

package store

import (
	"context"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The triggers of migration 0217 end what the development store ends.
func TestPGRestSharesEndWithWhatGaveThem(t *testing.T) {
	_, storage := authorityScopePG(t)
	restSharesEndWithWhatGaveThem(t, storage)
}

// A repository that moves to another space or is deleted ends the shares in
// it, a deleted one that is restored too, and the row goes with the content
// store at the end of the grace.
func TestPGRestSharesEndWhenARepositoryMovesOrIsDeleted(t *testing.T) {
	fixture, storage := authorityScopePG(t)
	ctx := fixture.ctx
	for name, change := range map[string]func(*testing.T, domain.Repository) error{
		"moved": func(t *testing.T, record domain.Repository) error {
			// Its new owner's space; neither has a namespace of its own here.
			other, _ := authorityScopeRepositoryPG(t, ctx, storage)
			record.OwnerID, record.OwnerUsername = other.OwnerID, other.OwnerUsername
			record.Slug = "moved"
			return storage.CreateRepository(ctx, record)
		},
		"deleted": func(t *testing.T, record domain.Repository) error {
			return storage.WithinIdentity(ctx, func(ctx context.Context) error {
				return storage.DeleteRepositoryRecord(ctx, record.ID, record.OwnerID, time.Now().UTC())
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			record, repo := authorityScopeRepositoryPG(t, ctx, storage)
			since := time.Now().UTC().Truncate(time.Microsecond)
			if err := storage.PutRestShare(ctx, domain.RestShare{RepoID: repo, Account: record.OwnerID, Since: since}); err != nil {
				t.Fatal(err)
			}
			if err := change(t, record); err != nil {
				t.Fatal(err)
			}
			shares, err := storage.ListRestShares(ctx, repo)
			if err != nil || len(shares) != 1 || shares[0].On() || !shares[0].Since.Equal(since) {
				t.Fatalf("after the repository was %s: %+v %v", name, shares, err)
			}
			if _, err := storage.pool.Exec(ctx, `UPDATE repositories SET deleted_at=NULL, deleted_by='' WHERE id=$1`, record.ID); err != nil {
				t.Fatal(err)
			}
			if shares, err = storage.ListRestShares(ctx, repo); err != nil || len(shares) != 1 || shares[0].On() {
				t.Fatalf("after it was restored: %+v %v", shares, err)
			}
		})
	}
}
