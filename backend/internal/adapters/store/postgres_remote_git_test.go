//go:build postgres

package store

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestPGRemoteGitPersistence(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	checkRemoteGitPersistence(t, ctx, st, repo)

	// The tables keep the promises for a writer that skips the application.
	a, b := remoteGitStoreSHA("a"), remoteGitStoreSHA("b")
	if _, err := st.PutRemoteCommits(ctx, repo, []domain.RemoteCommit{remoteGitStoreCommit("a", 10)}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceRemoteBranches(ctx, repo, []domain.RemoteBranch{{Name: "main", SHA: a}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutRemotePull(ctx, repo, domain.RemotePull{Number: 1, State: domain.RemotePullOpen, HeadRef: "topic", HeadSHA: a, BaseRef: "main",
		Commits: []string{a}, UpdatedAt: remoteGitStoreTime(10)}); err != nil {
		t.Fatal(err)
	}
	for name, statement := range map[string]string{
		"a commit without a full number":   `UPDATE remote_git_commits SET sha='main' WHERE repo_id=$1`,
		"a parent without a full number":   `UPDATE remote_git_commits SET parents=ARRAY['main'] WHERE repo_id=$1`,
		"a parent that is nothing":         `UPDATE remote_git_commits SET parents=ARRAY['` + b + `',NULL] WHERE repo_id=$1`,
		"a subject over the limit":         `UPDATE remote_git_commits SET subject=repeat('s',1025) WHERE repo_id=$1`,
		"a commit without an author time":  `UPDATE remote_git_commits SET authored_at=NULL WHERE repo_id=$1`,
		"a branch without a name":          `UPDATE remote_git_branches SET name='' WHERE repo_id=$1`,
		"a branch without a commit number": `UPDATE remote_git_branches SET sha='' WHERE repo_id=$1`,
		"a pull request numbered zero":     `INSERT INTO remote_git_pulls(repo_id,number,body) VALUES($1,0,'{}')`,
		"a commit list without its pull":   `INSERT INTO remote_git_pull_commits(repo_id,number,position,sha) VALUES($1,2,0,'` + a + `')`,
		"a listed commit without a number": `UPDATE remote_git_pull_commits SET sha='first' WHERE repo_id=$1`,
		"a place beyond the list":          `UPDATE remote_git_pull_commits SET position=250 WHERE repo_id=$1`,
		"a second commit at one place":     `INSERT INTO remote_git_pull_commits(repo_id,number,position,sha) VALUES($1,1,0,'` + b + `')`,
		"a state without a next pass":      `UPDATE remote_git_state SET next_at=NULL WHERE repo_id=$1`,
		"a cache without its repository":   `INSERT INTO remote_git_branches(repo_id,name,sha) VALUES('sha256:` + remoteGitStoreSHA("0") + remoteGitStoreSHA("0")[:24] + `','main','` + a + `')`,
	} {
		arguments := []any{repo}
		if name == "a cache without its repository" {
			arguments = nil
		}
		if _, err := st.pool.Exec(ctx, statement, arguments...); err == nil {
			t.Errorf("%s was accepted by the tables", name)
		}
	}
	// Removing a pull request removes its commit list.
	if _, err := st.pool.Exec(ctx, `DELETE FROM remote_git_pulls WHERE repo_id=$1`, repo); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM remote_git_pull_commits WHERE repo_id=$1`, repo).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("a commit list outlived its pull request: %d %v", remaining, err)
	}
	// Removing the repository removes everything read for it.
	if err := st.PutRemotePull(ctx, repo, domain.RemotePull{Number: 2, State: domain.RemotePullOpen, HeadRef: "topic", HeadSHA: a, BaseRef: "main",
		Commits: []string{a}, UpdatedAt: remoteGitStoreTime(10)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `DELETE FROM repos WHERE id=$1`, repo); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"remote_git_state", "remote_git_commits", "remote_git_branches", "remote_git_pulls", "remote_git_pull_commits"} {
		if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE repo_id=$1`, repo).Scan(&remaining); err != nil || remaining != 0 {
			t.Fatalf("%s outlived its repository: %d %v", table, remaining, err)
		}
	}
}

// Of the workers that ask for a pass at once, one gets it.
func TestPGRemoteGitClaimIsGivenOnce(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	const workers = 8
	claim := func(now time.Time, origin string) int {
		t.Helper()
		var wait sync.WaitGroup
		results := make(chan error, workers)
		for worker := 0; worker < workers; worker++ {
			wait.Add(1)
			go func() {
				defer wait.Done()
				_, err := st.ClaimRemoteGitSync(ctx, repo, origin, now, time.Minute)
				results <- err
			}()
		}
		wait.Wait()
		close(results)
		won := 0
		for err := range results {
			switch {
			case err == nil:
				won++
			case !errors.Is(err, domain.ErrNotFound):
				t.Fatalf("a claim failed instead of being refused: %v", err)
			}
		}
		return won
	}
	// The state does not exist yet, exists and is due, and belongs to another origin.
	if won := claim(remoteGitStoreTime(0), remoteGitStoreOrigin); won != 1 {
		t.Fatalf("%d workers claimed a repository never read", won)
	}
	if won := claim(remoteGitStoreTime(60), remoteGitStoreOrigin); won != 1 {
		t.Fatalf("%d workers claimed the pass after the lease ended", won)
	}
	if won := claim(remoteGitStoreTime(120), remoteGitStoreOrigin+"-moved"); won != 1 {
		t.Fatalf("%d workers started the other origin over", won)
	}
	if won := claim(remoteGitStoreTime(121), remoteGitStoreOrigin+"-moved"); won != 0 {
		t.Fatalf("%d workers claimed a pass that is held", won)
	}
}

// A claim inside a repository transaction that fails leaves nothing behind:
// neither the claim nor the removal of what another origin left.
func TestPGRemoteGitClaimFollowsItsTransaction(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	first, err := st.ClaimRemoteGitSync(ctx, repo, remoteGitStoreOrigin, remoteGitStoreTime(0), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutRemoteCommits(ctx, repo, []domain.RemoteCommit{remoteGitStoreCommit("a", 10)}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRemoteGitSync(ctx, first.Ended(remoteGitStoreTime(0), false, false)); err != nil {
		t.Fatal(err)
	}
	abort := errors.New("abort the transaction")
	if err := st.WithinRepository(ctx, repo, func(tx context.Context) error {
		if _, err := st.ClaimRemoteGitSync(tx, repo, remoteGitStoreOrigin+"-moved", remoteGitStoreTime(10), time.Minute); err != nil {
			return err
		}
		return abort
	}); !errors.Is(err, abort) {
		t.Fatalf("the transaction: %v", err)
	}
	state, err := st.GetRemoteGitState(ctx, repo)
	if err != nil || state.GitOrigin != remoteGitStoreOrigin || state.SyncedAt == nil {
		t.Fatalf("the state after the failed transaction: %+v %v", state, err)
	}
	if commits, err := st.ListRemoteCommits(ctx, repo, domain.RemoteCommitCursor{}, 10); err != nil || len(commits) != 1 {
		t.Fatalf("commits after the failed transaction: %d %v", len(commits), err)
	}
	// The claim is free again, so the other origin can still start over.
	if _, err := st.ClaimRemoteGitSync(ctx, repo, remoteGitStoreOrigin+"-moved", remoteGitStoreTime(11), time.Minute); err != nil {
		t.Fatalf("the claim after the failed transaction: %v", err)
	}
}

func TestPGRemoteGitLists(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	checkRemoteGitLists(t, ctx, st, repo)

	marks := func() domain.RemoteGitMarks {
		t.Helper()
		_, marks, err := st.GetMarkedRemoteGitState(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		return marks
	}
	// A change that is given up leaves the mark as it is, and one made in the
	// same transaction as others is seen with them.
	before, abort := marks(), errors.New("abort the transaction")
	change := func(end error) error {
		return st.WithinRepository(ctx, repo, func(tx context.Context) error {
			if _, err := st.PutRemoteCommits(tx, repo, []domain.RemoteCommit{remoteGitStoreCommit("9", 90)}); err != nil {
				return err
			}
			if got := marks(); got != before {
				t.Fatalf("a mark moved before its transaction ended: %+v, before %+v", got, before)
			}
			return end
		})
	}
	if err := change(abort); !errors.Is(err, abort) || marks() != before {
		t.Fatalf("after the failed transaction: %v %+v, before %+v", err, marks(), before)
	}
	if err := change(nil); err != nil || marks().Commits == before.Commits {
		t.Fatalf("after the transaction: %v %+v, before %+v", err, marks(), before)
	}

	// Of changes made at once, each leaves another mark: a reader who knows
	// one of them does not take it for the last.
	var wait sync.WaitGroup
	for number := 1; number <= 8; number++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if err := st.PutRemotePull(ctx, repo, domain.RemotePull{Number: number, State: domain.RemotePullOpen, HeadRef: "topic", HeadSHA: remoteGitStoreSHA("a"), BaseRef: "main", UpdatedAt: remoteGitStoreTime(10)}); err != nil {
				t.Error(err)
			}
		}()
	}
	known := map[string]int{}
	for done := false; !done; {
		if err := st.WithinReadSnapshot(ctx, func(tx context.Context) error {
			_, marks, err := st.GetMarkedRemoteGitState(tx, repo)
			if err != nil {
				return err
			}
			pulls, err := st.ListRemotePullTitles(tx, repo)
			if held, again := known[marks.Pulls]; again && held != len(pulls) {
				t.Fatalf("one mark for %d and for %d pull requests", held, len(pulls))
			}
			known[marks.Pulls], done = len(pulls), len(pulls) == 8
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if t.Failed() {
			break
		}
	}
	wait.Wait()

	// A server from before the marks writes the state without them when its
	// pass begins, and then changes the lists. What it wrote has no mark
	// until a pass of a server that knows them begins.
	before = marks()
	if _, err := st.pool.Exec(ctx, `UPDATE remote_git_state SET body = body - 'marks', claimed_until = NULL, next_at = $2 WHERE repo_id=$1`, repo, remoteGitStoreTime(0)); err != nil {
		t.Fatal(err)
	}
	if got := marks(); got != (domain.RemoteGitMarks{}) {
		t.Fatalf("the marks after an older server: %+v", got)
	}
	state, err := st.ClaimRemoteGitSync(ctx, repo, remoteGitStoreOrigin+"-moved", remoteGitStoreTime(500), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got := marks(); got != got.Complete() || got.Pulls == before.Pulls || got.Branches == before.Branches || got.Commits == before.Commits {
		t.Fatalf("the marks of the next pass: %+v, before %+v", got, before)
	}
	// It may also write the state while that pass runs.
	if _, err := st.pool.Exec(ctx, `UPDATE remote_git_state SET body = body - 'marks' WHERE repo_id=$1`, repo); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRemoteGitSync(ctx, state.Ended(remoteGitStoreTime(500), false, false)); err != nil {
		t.Fatal(err)
	}
	if got := marks(); got != (domain.RemoteGitMarks{}) {
		t.Fatalf("the end of a pass made marks: %+v", got)
	}
}

func TestPGRemoteGitRequestsAreHeard(t *testing.T) {
	st, ctx, repo := sessionArchivePG(t)
	checkRemoteGitRequestsAreHeard(t, ctx, st, repo)

	heard := make(chan domain.ContentHash, 16)
	stop, err := st.ListenRemoteGitRequests(func(asked domain.ContentHash) {
		if asked == repo {
			heard <- asked
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	silence := func(what string) {
		t.Helper()
		select {
		case <-heard:
			t.Fatalf("%s was heard", what)
		case <-time.After(300 * time.Millisecond):
		}
	}
	// The database announces a request when its transaction is committed:
	// not while the transaction is open, and never when it is given up.
	abort := errors.New("abort the transaction")
	if err := st.WithinRepository(ctx, repo, func(tx context.Context) error {
		if err := st.RequestRemoteGitSync(tx, repo, remoteGitStoreTime(600)); err != nil {
			return err
		}
		silence("a request in an open transaction")
		return abort
	}); !errors.Is(err, abort) {
		t.Fatalf("the transaction: %v", err)
	}
	silence("a request whose transaction was given up")
	if err := st.WithinRepository(ctx, repo, func(tx context.Context) error {
		if err := st.RequestRemoteGitSync(tx, repo, remoteGitStoreTime(700)); err != nil {
			return err
		}
		silence("a request in an open transaction")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-heard:
	case <-time.After(10 * time.Second):
		t.Fatal("a request whose transaction was committed was not heard")
	}
	// What is announced on the channel and names no repository is not passed on.
	var unnamed []domain.ContentHash
	stopUnnamed, err := st.ListenRemoteGitRequests(func(asked domain.ContentHash) {
		if domain.ValidateContentHash(asked) != nil {
			unnamed = append(unnamed, asked)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{"", "not a repository", "sha256:short"} {
		if _, err := st.pool.Exec(ctx, `SELECT pg_notify($1, $2)`, remoteGitRequestChannel, payload); err != nil {
			t.Fatal(err)
		}
	}
	// The request after them is heard, so they were delivered before it.
	if err := st.RequestRemoteGitSync(ctx, repo, remoteGitStoreTime(750)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-heard:
	case <-time.After(10 * time.Second):
		t.Fatal("the request after the unnamed announcements was not heard")
	}
	stopUnnamed()
	if len(unnamed) != 0 {
		t.Fatalf("announcements that name no repository were passed on: %q", unnamed)
	}
	// A store on another connection pool, another process in effect, hears
	// what this one stores.
	other, err := NewPostgresStore(ctx, os.Getenv("CXT_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.RequestRemoteGitSync(ctx, repo, remoteGitStoreTime(800)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-heard:
	case <-time.After(10 * time.Second):
		t.Fatal("a request another process stored was not heard")
	}

	// The connection that listens is lost: the store opens another after its
	// pause and hears again. What was asked in between is not told later.
	pause := remoteGitListenRetry
	remoteGitListenRetry = 50 * time.Millisecond
	defer func() { remoteGitListenRetry = pause }()
	var ended int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM (SELECT pg_terminate_backend(pid) FROM pg_stat_activity
 WHERE datname=current_database() AND pid<>pg_backend_pid() AND query='LISTEN `+remoteGitRequestChannel+`') ended`).Scan(&ended); err != nil || ended == 0 {
		t.Fatalf("the listening connections were not ended: %d %v", ended, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for again := false; !again; {
		if time.Now().After(deadline) {
			t.Fatal("after its connection was lost the store did not hear again")
		}
		if err := st.RequestRemoteGitSync(ctx, repo, remoteGitStoreTime(900)); err != nil {
			t.Fatal(err)
		}
		select {
		case <-heard:
			again = true
		case <-time.After(200 * time.Millisecond):
		}
	}
	// Stopping ends the connection that listens, and stop returns.
	stop()
	var listening int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND query='LISTEN `+remoteGitRequestChannel+`'`).Scan(&listening); err != nil || listening != 0 {
		t.Fatalf("%d connections still listen after stop (%v)", listening, err)
	}
}
