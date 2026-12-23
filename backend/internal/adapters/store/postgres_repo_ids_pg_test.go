//go:build postgres

package store

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type repoIDsStatementsPG struct{ count atomic.Int32 }

func (trace *repoIDsStatementsPG) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	trace.count.Add(1)
	return ctx
}
func (*repoIDsStatementsPG) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// The content ids of a list of repositories take one statement however long
// the list is, and leave out what ListRepos leaves out.
func TestPGRepoIDsByRepositoryIsOneStatement(t *testing.T) {
	f := newChunkSweepFixture(t)
	repositoryOf := func(repo domain.ContentHash) (id string) {
		t.Helper()
		if err := f.store.pool.QueryRow(f.ctx, `SELECT repository_id FROM repos WHERE id=$1`, repo).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	want := map[string]domain.ContentHash{repositoryOf(f.repo): f.repo}
	for _, name := range []string{"second", "third", "fourth"} {
		repo := f.addRepo(t, name)
		want[repositoryOf(repo)] = repo
	}
	deleted := repositoryOf(f.addRepo(t, "deleted"))
	if err := f.store.WithinIdentity(f.ctx, func(ctx context.Context) error {
		return f.store.DeleteRepositoryRecord(ctx, deleted, "u_ids", time.Now().UTC())
	}); err != nil {
		t.Fatal(err)
	}
	f.addRepo(t, "not-asked-for")

	trace := &repoIDsStatementsPG{}
	config := f.store.pool.Config()
	config.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(f.ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(f.ctx); err != nil {
		t.Fatal(err)
	}
	asked := []string{deleted, "ws_without_content"}
	for id := range want {
		asked = append(asked, id)
	}
	before := trace.count.Load()
	got, err := (&PostgresStore{pool: pool}).RepoIDsByRepository(f.ctx, asked)
	if err != nil {
		t.Fatal(err)
	}
	if statements := trace.count.Load() - before; statements != 1 {
		t.Errorf("%d repositories took %d statements, want 1", len(asked), statements)
	}
	if len(got) != len(want) {
		t.Errorf("content ids = %v, want %v", got, want)
	}
	for id, repo := range want {
		if got[id] != repo {
			t.Errorf("%s has content %q, want %q", id, got[id], repo)
		}
	}
}
