//go:build postgres

package store

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A text match the statement timeout cancelled answers ErrSearchTooBroad;
// other errors pass unchanged.
func TestSearchTimeoutIsTooBroad(t *testing.T) {
	if !errors.Is(searchTimeout(&pgconn.PgError{Code: "57014"}), domain.ErrSearchTooBroad) {
		t.Fatal("a cancelled statement")
	}
	other := &pgconn.PgError{Code: "42P01"}
	if err := searchTimeout(other); err != other {
		t.Fatal("another error", err)
	}
}

// A two-letter query matches no document and runs no text match; a longer one
// runs under the timeout and leaves the caller's transaction usable.
func TestPGMatchingDocHashesIsBounded(t *testing.T) {
	ctx := context.Background()
	storage, _ := chunkReusePG(t)
	repo := domain.HashContent([]byte(t.Name()))
	if got, err := storage.MatchingDocHashes(ctx, repo, "pa"); err != nil || got == nil || len(got) != 0 {
		t.Fatal("a two-letter query", got, err)
	}
	if got, err := storage.MatchingDocHashes(ctx, repo, "parser"); err != nil || got == nil {
		t.Fatal("a longer query", got, err)
	}
	err := storage.WithinReadSnapshot(ctx, func(read context.Context) error {
		if _, err := storage.MatchingDocHashes(read, repo, "parser"); err != nil {
			return err
		}
		var timeout string
		return storage.db(read).QueryRow(read, `SHOW statement_timeout`).Scan(&timeout)
	})
	if err != nil {
		t.Fatal("inside a read snapshot", err)
	}
}
