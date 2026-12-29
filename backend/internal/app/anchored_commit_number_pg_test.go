//go:build postgres

package app

import (
	"fmt"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// Of a repository with more commits than are kept, the store finds those whose
// numbers begin so, among the ones whose subjects quote the digits.
func TestPGACommitIsNamedByTheBeginningOfItsNumber(t *testing.T) {
	fixture := newPGSearchFixture(t)
	commits := make([]domain.RemoteCommit, searchedRemoteCommits)
	for index := range commits {
		at := remoteGitTestTime(index)
		commits[index] = domain.RemoteCommit{SHA: fmt.Sprintf("1%039x", index), Parents: []string{}, AuthoredAt: at, CommittedAt: at, Subject: fmt.Sprintf("Step %d", index)}
	}
	if _, err := fixture.storage.PutRemoteCommits(systemTestContext(), fixture.repo, commits); err != nil {
		t.Fatal(err)
	}
	alice, bob := anchoredActor(fixture.users["member-a"]), anchoredActor(fixture.users["member-b"])
	checkCommitNumbers(t, fixture.service, fixture.storage, fixture.repo, fixture.pushed, fixture.conversation(t, "One.", "Two."), alice, bob)
	if kept := fixture.service.searchRemotes.get(fixture.repo); kept == nil || !kept.many {
		t.Fatalf("the commits were not too many to keep: %+v", kept)
	}
}
