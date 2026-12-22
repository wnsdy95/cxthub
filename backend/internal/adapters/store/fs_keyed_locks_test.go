package store

import (
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Two stores of one data folder must share a lock, or they overwrite each
// other's files. Other folders, repositories and kinds have locks of their own.
func TestFSLocksAreSharedByDataFolderAndKey(t *testing.T) {
	first, same, other := &FSStore{dataDir: "one"}, &FSStore{dataDir: "one"}, &FSStore{dataDir: "two"}
	repo, repo2 := domain.HashContent([]byte("a")), domain.HashContent([]byte("b"))
	seen := map[any]string{}
	check := func(name string, lock, again, elsewhere any) {
		t.Helper()
		if lock != again {
			t.Errorf("%s: two stores of one data folder have two locks", name)
		}
		if lock == elsewhere {
			t.Errorf("%s: two data folders share a lock", name)
		}
		if prior, ok := seen[lock]; ok {
			t.Errorf("%s shares its lock with %s", name, prior)
		}
		seen[lock] = name
	}
	check("repository", first.repoLock(repo), same.repoLock(repo), other.repoLock(repo))
	check("other repository", first.repoLock(repo2), same.repoLock(repo2), other.repoLock(repo2))
	check("note", first.anchoredNoteLock(repo), same.anchoredNoteLock(repo), other.anchoredNoteLock(repo))
	check("session", first.anchoredSessionLock(repo), same.anchoredSessionLock(repo), other.anchoredSessionLock(repo))
	check("branch ledger", first.branchLedgerLock(repo), same.branchLedgerLock(repo), other.branchLedgerLock(repo))
	check("remote git", first.remoteGitLock(repo), same.remoteGitLock(repo), other.remoteGitLock(repo))
	check("binding", first.repositoryBindingLock("ws_a"), same.repositoryBindingLock("ws_a"), other.repositoryBindingLock("ws_a"))
	check("oauth", first.oauthLock(), same.oauthLock(), other.oauthLock())
	check("organization", first.organizationMutationLock(), same.organizationMutationLock(), other.organizationMutationLock())
	check("upload token", first.uploadTokenLock(), same.uploadTokenLock(), other.uploadTokenLock())
}
