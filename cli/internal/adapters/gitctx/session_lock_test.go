package gitctx

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// One run at a time is on a session, from every worktree of the
// repository; another session is not kept waiting, and a run that waits
// stops when it is cancelled.
func TestSessionUploadLockKeepsRunsOfOneSessionApart(t *testing.T) {
	repo := branchIDTestRepo(t)
	linked := filepath.Join(filepath.Dir(repo), "linked")
	branchIDTestGit(t, repo, "worktree", "add", "-q", "-b", "linked", linked)
	files := NewCollectorFiles()
	ctx := context.Background()
	s1 := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "s1"}
	unlock, err := files.LockSessionUpload(ctx, repo, s1)
	if err != nil {
		t.Fatal(err)
	}
	other, err := files.LockSessionUpload(ctx, linked, domain.SessionUploadKey{Provider: domain.ProviderCodex, SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	other()
	waiting, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := files.LockSessionUpload(waiting, linked, s1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a second run of the session from a linked worktree: %v", err)
	}
	got := make(chan error, 1)
	go func() {
		again, err := files.LockSessionUpload(ctx, linked, s1)
		if err == nil {
			again()
		}
		got <- err
	}()
	unlock()
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting run did not take the lock once it was let go")
	}
	if status := branchIDTestGit(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("the lock shows in the working tree: %s", status)
	}
}
