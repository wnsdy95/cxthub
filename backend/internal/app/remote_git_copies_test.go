package app

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// copyOf adds to the provider a copy of a commit, as a rebase or a
// cherry-pick makes it: the same author, author time and subject on another
// parent, committed later.
func (provider *remoteGitTestProvider) copyOf(sha string, parents ...string) string {
	provider.next++
	original := provider.commits[sha]
	copied := original
	copied.SHA = remoteGitTestSHA(provider.next)
	copied.Parents = append([]string{}, parents...)
	copied.CommittedAt = remoteGitTestTime(provider.next)
	provider.commits[copied.SHA] = copied
	return copied.SHA
}

// remoteGitCopiesOf reads the page from the top as actor and returns the
// copies it names, each list in order.
func remoteGitCopiesOf(t *testing.T, fixture *remoteGitTestFixture, actor context.Context) (map[string][]string, map[string]bool) {
	t.Helper()
	page, err := fixture.service.ReadRemoteGit(actor, fixture.repo, domain.RemoteCommitCursor{}, domain.RemoteGitPageLimit)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, commit := range page.Commits {
		listed[commit.SHA] = true
	}
	for sha, copies := range page.Copies {
		if !listed[sha] {
			t.Fatalf("copies named for %s, which the page does not hold", sha)
		}
		sort.Strings(copies)
	}
	return page.Copies, listed
}

// The page of the commit list names, for each commit, the other stored
// commits a rebase, a force-push or a cherry-pick made of it. It names only
// commits the same list holds: never a commit only a session report names,
// one of another repository, or one read from an earlier origin.
func TestRemoteGitPageNamesTheCopiesOfEachCommit(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	provider, service, repo := fixture.provider, fixture.service, fixture.repo
	base := provider.chain(2, "")
	topic := provider.commit(base)
	picked := provider.commit(base)
	provider.heads["main"], provider.heads["topic"], provider.heads["fix"] = base, topic, picked
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}

	// topic is force-pushed: its commit is rebased onto a newer main, and
	// the earlier version stays stored. fix is cherry-picked onto main and
	// stays where it was.
	newer := provider.commit(base)
	pickedOnMain := provider.copyOf(picked, newer)
	rebased := provider.copyOf(topic, pickedOnMain)
	provider.heads["main"], provider.heads["topic"] = pickedOnMain, rebased
	fixture.nextPass(t)

	// A commit with nothing a copy is told by names none, though another
	// commit shares its author time and subject.
	provider.next++
	anonymous := domain.RemoteCommit{SHA: remoteGitTestSHA(provider.next), Parents: []string{rebased}, AuthorName: "Bot",
		AuthoredAt: provider.commits[topic].AuthoredAt, CommittedAt: remoteGitTestTime(provider.next), Subject: provider.commits[topic].Subject}
	provider.commits[anonymous.SHA] = anonymous
	provider.heads["topic"] = anonymous.SHA

	// Another repository holds a commit with the same key.
	other := hh(t.Name() + "-other")
	if _, err := fixture.storage.PutRemoteCommits(systemTestContext(), other, []domain.RemoteCommit{func() domain.RemoteCommit {
		copied := provider.commits[topic]
		copied.SHA, copied.Parents = remoteGitTestSHA(0x777), nil
		return copied
	}()}); err != nil {
		t.Fatal(err)
	}
	fixture.nextPass(t)

	// A member's session made a commit the remote does not hold, with the
	// same key once more. Its segment is not open to anyone else.
	alice, bob, viewer := anchoredActor("member-a"), anchoredActor("member-b"), anchoredActor("viewer")
	local := anchoredTestSHA("c")
	key := provider.commits[topic]
	authored := key.AuthoredAt
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2,
		Content: &domain.AnchoredContent{Events: 2, Parts: []domain.AnchoredContentPart{{Doc: anchoredPublicationDoc(t, fixture, 2), Events: 2}}},
		Segments: []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1, FirstEvent: 0, Events: 2},
			Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber, AuthoredAt: &authored, AuthorEmail: key.AuthorEmail, Subject: key.Subject}}}},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}

	want := map[string][]string{
		topic: {rebased}, rebased: {topic},
		picked: {pickedOnMain}, pickedOnMain: {picked},
	}
	for name, actor := range map[string]context.Context{"uploader": alice, "member": bob, "viewer": viewer} {
		copies, listed := remoteGitCopiesOf(t, fixture, actor)
		if !reflect.DeepEqual(copies, want) {
			t.Fatalf("copies the %s is told: %v, want %v", name, copies, want)
		}
		if !listed[topic] || !listed[anonymous.SHA] || listed[local] || listed[remoteGitTestSHA(0x777)] {
			t.Fatalf("commits the %s is listed: %v", name, listed)
		}
	}

	// Once the repository has another origin, nothing read from the first is
	// named.
	fixture.setOrigin("https://github.com/example/moved")
	if copies, listed := remoteGitCopiesOf(t, fixture, bob); len(copies) != 0 || len(listed) != 0 {
		t.Fatalf("after the origin changed: %v %v", copies, listed)
	}
}

// One commit names at most domain.RemoteCommitCopyLimit copies, and the copies
// on later pages of the list are named from the first.
func TestRemoteGitPageCopiesAreBounded(t *testing.T) {
	fixture := newRemoteGitTestFixture(t, 100)
	provider := fixture.provider
	base := provider.chain(1, "")
	original := provider.commit(base)
	head := original
	for index := 0; index < domain.RemoteCommitCopyLimit+3; index++ {
		head = provider.copyOf(original, head)
	}
	provider.heads["main"] = head
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	page, err := fixture.service.ReadRemoteGit(anchoredActor("viewer"), fixture.repo, domain.RemoteCommitCursor{}, 1)
	if err != nil || len(page.Commits) != 1 || page.Commits[0].SHA != head {
		t.Fatalf("the first page: %+v %v", page.Commits, err)
	}
	if copies := page.Copies[head]; len(copies) != domain.RemoteCommitCopyLimit {
		t.Fatalf("copies of the newest: %d", len(copies))
	} else {
		for _, sha := range copies {
			if sha == head {
				t.Fatalf("a commit is named its own copy")
			}
		}
	}
	if len(page.Copies) != 1 {
		t.Fatalf("copies of commits the page does not hold: %v", page.Copies)
	}
}
