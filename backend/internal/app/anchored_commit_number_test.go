package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// checkCommitNumbers names commits by the beginning of their numbers, as their
// uploader and as another member. The report is the uploader's, and pushed a
// commit on the remote.
func checkCommitNumbers(t *testing.T, service *Service, storage outbound.RemoteGitStore, repo domain.ContentHash, pushed string, content *domain.AnchoredContent, alice, bob context.Context) {
	t.Helper()
	full := func(beginning string) string { return beginning + strings.Repeat("0", 40-len(beginning)) }
	remote, twin, local, alone := full("abcdef12"), full("abcdef13"), full("abcdef14"), full("c0ffee1")
	commits := []domain.RemoteCommit{
		{SHA: remote, Subject: "Only on the remote", CommittedAt: remoteGitTestTime(200000)},
		// Its subject quotes a number.
		{SHA: full("d00d1e5"), Subject: "Revert " + remote, CommittedAt: remoteGitTestTime(200001)},
		{SHA: full("facade1"), Subject: "One", CommittedAt: remoteGitTestTime(200002)},
		{SHA: full("facade12"), Subject: "Two", CommittedAt: remoteGitTestTime(200003)},
	}
	for number := range anchoredCommitCandidates + 2 {
		commits = append(commits, domain.RemoteCommit{SHA: full(fmt.Sprintf("7777777%02d", number)), Subject: fmt.Sprintf("Step %d", number), CommittedAt: remoteGitTestTime(200010 + number)})
	}
	for index := range commits {
		commits[index].Parents, commits[index].AuthoredAt = []string{}, commits[index].CommittedAt
	}
	if _, err := storage.PutRemoteCommits(systemTestContext(), repo, commits); err != nil {
		t.Fatal(err)
	}
	at := remoteGitTestTime(300000)
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2, Content: content,
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m1", FirstOrdinal: 0, LastOrdinal: 0, FirstEvent: 0, Events: 1},
				Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Pushed"}}},
			// Not pushed: another member is not told of these.
			{AnchoredRange: domain.AnchoredRange{First: "m2", Last: "m2", FirstOrdinal: 1, LastOrdinal: 1, FirstEvent: 1, Events: 1},
				Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Not pushed", CreatedAt: &at}, {SHA: alone, Rule: domain.AnchoredLinkPrintedNumber, Subject: "Alone"}}},
		},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "numbers", body); err != nil {
		t.Fatal(err)
	}
	resolve := func(reader context.Context, given string) domain.AnchoredCommitMatch {
		t.Helper()
		match, err := service.ResolveAnchoredCommit(reader, repo, given)
		if err != nil {
			t.Fatalf("%q: %v", given, err)
		}
		return match
	}
	// As many digits as agents gave in practice, and all but one.
	for _, digits := range []int{7, 8, 10, 12, 39} {
		if given := full("badcafe")[:digits]; resolve(alice, given).Commit != "" {
			t.Fatalf("%q is known", given)
		}
		if match := resolve(bob, full("d00d1e5")[:digits]); match.Commit != full("d00d1e5") || match.Candidates != nil {
			t.Fatalf("%d digits name %+v", digits, match)
		}
	}
	for given, want := range map[string]string{
		"abcdef12": remote, " ABCDEF12\n": remote, remote[:39]: remote, "d00d1e5": full("d00d1e5"), pushed[:39]: pushed, "c0ffee1": alone, "abcdef14": local,
		// A full number is the commit itself, whether or not anything is known of it.
		remote: remote, strings.ToUpper(twin): twin, strings.Repeat("e", 64): strings.Repeat("e", 64),
	} {
		if match := resolve(alice, given); !reflect.DeepEqual(match, domain.AnchoredCommitMatch{Commit: want}) {
			t.Fatalf("%q names %+v, want %s", given, match, want)
		}
	}
	// The newest first, those of the remote and of the reports together.
	if match := resolve(alice, "abcdef1"); match.Commit != "" || match.More || len(match.Candidates) != 2 || match.Candidates[0].SHA != local || match.Candidates[0].Subject != "Not pushed" ||
		match.Candidates[0].At == nil || match.Candidates[1].SHA != remote || match.Candidates[1].Subject != "Only on the remote" {
		t.Fatalf("two that begin alike: %+v", match)
	}
	if match := resolve(bob, "facade1"); match.Commit != "" || match.More || len(match.Candidates) != 2 || match.Candidates[0].Subject != "Two" || match.Candidates[1].Subject != "One" {
		t.Fatalf("two of the remote: %+v", match)
	}
	if match := resolve(bob, "7777777"); match.Commit != "" || !match.More || len(match.Candidates) != anchoredCommitCandidates || match.Candidates[0].Subject != fmt.Sprintf("Step %d", anchoredCommitCandidates+1) {
		t.Fatalf("more than are listed: %+v", match)
	}
	// To another member a commit that is not pushed is as one that does not
	// exist, and it makes no other one ambiguous.
	none := domain.AnchoredCommitMatch{}
	for _, given := range []string{"c0ffee1", "abcdef14", "badc0de"} {
		if match := resolve(bob, given); !reflect.DeepEqual(match, none) {
			t.Fatalf("another member is told of %q: %+v", given, match)
		}
	}
	if match := resolve(bob, "abcdef1"); match.Commit != remote || match.Candidates != nil {
		t.Fatalf("another member's %q: %+v", "abcdef1", match)
	}
	if match := resolve(alice, "badc0de"); !reflect.DeepEqual(match, none) {
		t.Fatalf("a number nothing has: %+v", match)
	}
	for _, given := range []string{"", "abcdef", "abcdefg1", strings.Repeat("a", 65), "abcdef1 2"} {
		if match, err := service.ResolveAnchoredCommit(alice, repo, given); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("%q: %+v %v", given, match, err)
		}
	}
	if _, err := service.ResolveAnchoredCommit(systemTestContext(), repo, "abcdef1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the server itself: %v", err)
	}
}

func TestACommitIsNamedByTheBeginningOfItsNumber(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	pushed := fixture.provider.chain(1, "")
	fixture.provider.heads["main"] = pushed
	fixture.nextPass(t)
	content := anchoredConversationParts(t, fixture, []string{"One.", "Two."}, 2)
	checkCommitNumbers(t, fixture.service, fixture.storage, fixture.repo, pushed, content, anchoredActor("member-a"), anchoredActor("member-b"))
}

// The commits of a repository nothing was read of are those of its sessions.
func TestACommitOfASessionIsNamedWithoutARemote(t *testing.T) {
	service, _, repo := anchoredSessionFixture(t)
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", anchoredTestBody("m3")); err != nil {
		t.Fatal(err)
	}
	if match, err := service.ResolveAnchoredCommit(alice, repo, "aaaaaaaa"); err != nil || match.Commit != anchoredTestSHA("a") {
		t.Fatalf("the uploader's: %+v %v", match, err)
	}
	if match, err := service.ResolveAnchoredCommit(bob, repo, "aaaaaaaa"); err != nil || match.Commit != "" || match.Candidates != nil {
		t.Fatalf("another member's: %+v %v", match, err)
	}
}
