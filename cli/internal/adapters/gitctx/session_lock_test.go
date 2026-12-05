package gitctx

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// One run at a time is on a session, from every worktree of the repository;
// a run that finds it taken is told before it waits; another session is not
// kept waiting; a run that waits stops when it is cancelled; and the send
// counter one worktree moves is the one another reads.
func TestSessionUploadLockKeepsRunsOfOneSessionApart(t *testing.T) {
	repo := branchIDTestRepo(t)
	linked := filepath.Join(filepath.Dir(repo), "linked")
	branchIDTestGit(t, repo, "worktree", "add", "-q", "-b", "linked", linked)
	files := NewCollectorFiles()
	ctx := context.Background()
	here, err := files.OpenSessionLocks(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	there, err := files.OpenSessionLocks(ctx, linked)
	if err != nil {
		t.Fatal(err)
	}
	s1 := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "s1"}
	before, err := there.Sends()
	if err != nil {
		t.Fatal(err)
	}
	held, err := here.Lock(ctx, s1, func() { t.Error("a free lock was said to be busy") })
	if err != nil {
		t.Fatal(err)
	}
	if err := held.Sending(); err != nil {
		t.Fatal(err)
	}
	other, err := there.Lock(ctx, domain.SessionUploadKey{Provider: domain.ProviderCodex, SessionID: "s1"}, func() { t.Error("another session waited") })
	if err != nil {
		t.Fatal(err)
	}
	other.Unlock()
	busy := 0
	waiting, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := there.Lock(waiting, s1, func() { busy++ }); !errors.Is(err, context.DeadlineExceeded) || busy != 1 {
		t.Fatalf("a second run of the session from a linked worktree: %v, told %d times", err, busy)
	}
	got := make(chan uint64, 1)
	go func() {
		again, err := there.Lock(ctx, s1, func() {})
		if err != nil {
			got <- 0
			return
		}
		defer again.Unlock()
		got <- again.Sends()
	}()
	held.Unlock()
	select {
	case sends := <-got:
		if sends != 1 || before(s1) != 0 {
			t.Fatalf("send counter: %d after one send, %d before", sends, before(s1))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting run did not take the lock once it was let go")
	}
	after, err := there.Sends()
	if err != nil || after(s1) != 1 {
		t.Fatalf("send counter read without the lock: %d %v", after(s1), err)
	}
	if status := branchIDTestGit(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("the lock shows in the working tree: %s", status)
	}
}
