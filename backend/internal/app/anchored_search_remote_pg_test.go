//go:build postgres

package app

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// countedPGRemoteLists is the store that notes which lists of the provider
// are read from it.
type countedPGRemoteLists struct {
	*store.PostgresStore
	counted countedRemoteLists
}

func newCountedPGRemoteLists(storage *store.PostgresStore) *countedPGRemoteLists {
	return &countedPGRemoteLists{PostgresStore: storage, counted: countedRemoteLists{RemoteGitStore: storage, titles: storage, reads: new([]string)}}
}

func (s *countedPGRemoteLists) ListRemotePullTitles(ctx context.Context, repo domain.ContentHash) ([]domain.RemotePull, error) {
	*s.counted.reads = append(*s.counted.reads, "pulls")
	return s.PostgresStore.ListRemotePullTitles(ctx, repo)
}

func (s *countedPGRemoteLists) ListRemoteBranches(ctx context.Context, repo domain.ContentHash) ([]domain.RemoteBranch, error) {
	return s.counted.ListRemoteBranches(ctx, repo)
}

func (s *countedPGRemoteLists) SearchRemoteCommits(ctx context.Context, repo domain.ContentHash, query string, limit int) ([]domain.RemoteCommit, error) {
	return s.counted.SearchRemoteCommits(ctx, repo, query, limit)
}

func (s *countedPGRemoteLists) ListRemoteCommitTitles(ctx context.Context, repo domain.ContentHash, most int) ([]domain.RemoteCommitTitle, bool, error) {
	return s.counted.ListRemoteCommitTitles(ctx, repo, most)
}

// The passes are written by one process, and two others are searched: each
// has its own connections to the database, as the API and the MCP server do.
func TestPGSearchFollowsTheRemote(t *testing.T) {
	fixture := newPGSearchFixture(t)
	provider := fixture.provider
	db, err := pgxpool.New(context.Background(), collaborationDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	exec := func(statement string) {
		t.Helper()
		if _, err := db.Exec(context.Background(), statement, fixture.repo); err != nil {
			t.Fatal(err)
		}
	}
	// The fixture has read a commit already. The check begins with an empty
	// provider that was never read.
	*provider = *newRemoteGitTestProvider(100)
	for _, table := range []string{"remote_git_state", "remote_git_commits", "remote_git_branches", "remote_git_pulls"} {
		exec(`DELETE FROM ` + table + ` WHERE repo_id=$1`)
	}
	lists := remoteListsFixture{repo: fixture.repo, reader: anchoredActor(fixture.users["member-a"]), provider: provider, storage: fixture.storage, pass: func() {
		t.Helper()
		fixture.clock = fixture.clock.Add(5 * time.Minute)
		if err := fixture.storage.RequestRemoteGitSync(systemTestContext(), fixture.repo, fixture.clock); err != nil {
			t.Fatal(err)
		}
		if err := fixture.worker.SyncRemoteGit(context.Background(), fixture.repo); err != nil {
			t.Fatal(err)
		}
	}}
	var asked *countedPGRemoteLists
	for _, name := range []string{"the API", "the MCP server"} {
		process, err := store.NewPostgresStore(systemTestContext(), collaborationDSN(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(process.Close)
		asked = newCountedPGRemoteLists(process)
		lists.servers = append(lists.servers, remoteListsServer{name: name, service: NewService(asked, asked, asked), reads: asked.counted.reads})
	}
	checkSearchFollowsTheRemote(t, lists)

	// Without marks, as a server from before them leaves the state, nothing
	// is kept, the store finds the commits, and the answers are the same.
	queries := []string{"lexer", "parser", "token", "token 1", "#7", "#8", "more", "topic-7", "0000", "nothing says this", "\u00fcber"}
	answers := map[string]domain.AnchoredSearchResult{}
	service := lists.servers[1].service
	for _, query := range queries {
		found, err := service.SearchAnchored(lists.reader, lists.repo, query)
		if err != nil {
			t.Fatal(err)
		}
		answers[query] = found
	}
	exec(`UPDATE remote_git_state SET body = body - 'marks' WHERE repo_id=$1`)
	for _, query := range queries {
		*asked.counted.reads = nil
		found, err := service.SearchAnchored(lists.reader, lists.repo, query)
		if err != nil || !reflect.DeepEqual(phraseAnswer(found), phraseAnswer(answers[query])) {
			t.Fatalf("without marks, %q finds %+v %v, want %+v", query, found, err, answers[query])
		}
		if want := []string{"pulls", "branches", "commit search"}; !reflect.DeepEqual(*asked.counted.reads, want) {
			t.Fatalf("without marks a search read %q, want %q", *asked.counted.reads, want)
		}
	}
}
