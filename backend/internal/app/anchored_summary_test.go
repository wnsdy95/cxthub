package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A summary is written by the session's uploader at a commit a segment of the
// session ends at, and read under the rule of that segment.
func TestSummaryIsReadWithTheSegmentItBelongsTo(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob, visitor := anchoredActor("member-a"), anchoredActor("member-b"), context.Background()
	pushed, local, other := provider.chain(1, ""), anchoredTestSHA("b"), anchoredTestSHA("c")
	provider.heads["main"] = pushed
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	if err := fixture.storage.UpsertUser(systemTestContext(), domain.User{ID: "member-a", Username: "alice", Email: "alice@example.test", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 4,
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1}, Commits: []domain.AnchoredCommit{{SHA: pushed, Rule: domain.AnchoredLinkPrintedNumber}}},
			{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m4", FirstOrdinal: 2, LastOrdinal: 3}, Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber}}},
		},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	first := domain.AnchoredSummaryBody{Summary: "Added the parser.", KeyFacts: []string{"It reads TOML."}}
	second := domain.AnchoredSummaryBody{Summary: "Reworked the parser.", OpenTasks: []string{"Document it."}}

	// Only the uploader writes, and only at a commit the session made.
	if _, err := service.PutAnchoredSummary(bob, repo, domain.ProviderClaude, "session-1", pushed, first); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another member wrote a summary: %v", err)
	}
	if _, err := service.PutAnchoredSummary(visitor, repo, domain.ProviderClaude, "session-1", pushed, first); err == nil {
		t.Fatal("a reader without an account wrote a summary")
	}
	if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-1", other, first); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a summary at a commit the session did not make: %v", err)
	}
	if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-0", pushed, first); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a summary of a session that is not stored: %v", err)
	}
	if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-1", pushed, domain.AnchoredSummaryBody{}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a summary that says nothing: %v", err)
	}
	receipt, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-1", pushed, first)
	if err != nil || !receipt.Changed || receipt.BodyHash == "" {
		t.Fatalf("stored: %+v %v", receipt, err)
	}
	if again, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-1", pushed, first); err != nil || again.Changed || again.BodyHash != receipt.BodyHash {
		t.Fatalf("the same text again: %+v %v", again, err)
	}
	if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-1", local, second); err != nil {
		t.Fatal(err)
	}

	// The uploader reads both; anyone else the one whose commit is pushed.
	own, err := service.ListAnchoredSummaries(alice, repo, []string{pushed, local})
	if err != nil || len(own) != 2 {
		t.Fatalf("what the uploader reads: %+v %v", own, err)
	}
	for _, summary := range own {
		want := 1
		if summary.Commit == local {
			want = 2
		}
		if summary.SegmentNo != want || summary.Uploader != "member-a" || summary.Provider != domain.ProviderClaude || summary.SessionID != "session-1" {
			t.Fatalf("a summary does not say where it belongs: %+v", summary)
		}
	}
	for name, reader := range map[string]context.Context{"another member": bob, "a reader without an account": visitor} {
		shared, err := service.ListAnchoredSummaries(reader, repo, []string{pushed, local})
		if err != nil || len(shared) != 1 || shared[0].Commit != pushed || shared[0].Body.Summary != "Added the parser." || shared[0].SegmentNo != 1 || shared[0].UploaderName != "alice" {
			t.Fatalf("what %s reads: %+v %v", name, shared, err)
		}
	}

	// Once the local commit is pushed, its summary opens with its segment.
	provider.commits[local] = domain.RemoteCommit{SHA: local, Parents: []string{pushed}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(70), CommittedAt: remoteGitTestTime(70), Subject: "Pushed work"}
	provider.heads["main"] = local
	fixture.nextPass(t)
	if shared, err := service.ListAnchoredSummaries(bob, repo, []string{local}); err != nil || len(shared) != 1 || shared[0].Body.Summary != "Reworked the parser." {
		t.Fatalf("after the push: %+v %v", shared, err)
	}

	if _, err := service.ListAnchoredSummaries(alice, repo, nil); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a read that names no commit: %v", err)
	}
	if _, err := service.ListAnchoredSummaries(alice, repo, []string{"abc1234"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("a read by a short commit number: %v", err)
	}
}

// The summaries along a branch are found by walking the branch's commits on
// the remote: the branch's own first, then those of the branch it was made
// from. A rebased commit is found at its copy, and a commit a pull request
// was squashed into stands for the commits of that pull request.
func TestSummariesAreReadAlongABranch(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob, visitor := anchoredActor("member-a"), anchoredActor("member-b"), context.Background()

	// Nothing was read from the remote yet: no branch, no summary.
	if empty, err := service.ReadAnchoredMemory(bob, repo, "main", nil, 5); err != nil || empty.Branch != "" || empty.Head != "" || empty.Summaries == nil || len(empty.Summaries) != 0 {
		t.Fatalf("before the remote was read: %+v %v", empty, err)
	}

	base := provider.chain(2, "")
	first := provider.commit(base)
	second := provider.commit(first)
	provider.heads["main"], provider.heads["topic"] = base, second
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	local, written := anchoredTestSHA("b"), remoteGitTestTime(40)
	body := domain.AnchoredSessionBody{
		RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 6,
		Segments: []domain.AnchoredSegment{
			{AnchoredRange: domain.AnchoredRange{First: "m1", Last: "m2", FirstOrdinal: 0, LastOrdinal: 1}, Commits: []domain.AnchoredCommit{{SHA: base, Rule: domain.AnchoredLinkPrintedNumber}}},
			{AnchoredRange: domain.AnchoredRange{First: "m3", Last: "m4", FirstOrdinal: 2, LastOrdinal: 3}, Commits: []domain.AnchoredCommit{{SHA: first, Rule: domain.AnchoredLinkPrintedNumber}}},
			{AnchoredRange: domain.AnchoredRange{First: "m5", Last: "m6", FirstOrdinal: 4, LastOrdinal: 5},
				Commits: []domain.AnchoredCommit{{SHA: local, Rule: domain.AnchoredLinkPrintedNumber, AuthoredAt: &written, AuthorEmail: "member-a@example.com", Subject: "Local work"}}},
		},
	}
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", body); err != nil {
		t.Fatal(err)
	}
	for commit, text := range map[string]string{base: "Base work.", first: "Topic work.", local: "Local work."} {
		if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-1", commit, domain.AnchoredSummaryBody{Summary: text}); err != nil {
			t.Fatal(err)
		}
	}
	texts := func(memory domain.AnchoredMemory) []string {
		listed := []string{}
		for _, summary := range memory.Summaries {
			listed = append(listed, summary.Body.Summary)
		}
		return listed
	}
	read := func(reader context.Context, branch string, limit int) domain.AnchoredMemory {
		t.Helper()
		memory, err := service.ReadAnchoredMemory(reader, repo, branch, nil, limit)
		if err != nil {
			t.Fatal(err)
		}
		return memory
	}
	same := func(got []string, want ...string) bool {
		if len(got) != len(want) {
			return false
		}
		for index := range got {
			if got[index] != want[index] {
				return false
			}
		}
		return true
	}

	// The branch's own summary comes first, then that of the branch it was
	// made from. A commit that is on no remote branch is not on the walk,
	// also for the member who made it.
	for name, reader := range map[string]context.Context{"the uploader": alice, "another member": bob, "a reader without an account": visitor} {
		topic := read(reader, "topic", 5)
		if topic.Branch != "topic" || topic.Head != second || topic.Walked != 4 || !same(texts(topic), "Topic work.", "Base work.") {
			t.Fatalf("what %s reads along the branch: %+v", name, topic)
		}
		if topic.Summaries[0].Commit != first || topic.Summaries[0].SegmentNo != 2 || topic.Summaries[0].Uploader != "member-a" {
			t.Fatalf("a summary does not say where it belongs: %+v", topic.Summaries[0])
		}
	}
	// A commit of the caller's folder is looked at when the caller names it,
	// before the branch's commits. One that is not pushed is read by its
	// uploader alone.
	named := func(reader context.Context) []string {
		t.Helper()
		memory, err := service.ReadAnchoredMemory(reader, repo, "topic", []string{local, anchoredTestSHA("d")}, 5)
		if err != nil || memory.Walked != 4 {
			t.Fatalf("with a commit of the folder: %+v %v", memory, err)
		}
		return texts(memory)
	}
	if own := named(alice); !same(own, "Local work.", "Topic work.", "Base work.") {
		t.Fatalf("what the uploader reads with its commit that is not pushed: %v", own)
	}
	for name, reader := range map[string]context.Context{"another member": bob, "a reader without an account": visitor} {
		if other := named(reader); !same(other, "Topic work.", "Base work.") {
			t.Fatalf("what %s reads with a commit that is not pushed: %v", name, other)
		}
	}
	if main := read(bob, "main", 5); main.Branch != "main" || main.Head != base || main.Walked != 2 || !same(texts(main), "Base work.") {
		t.Fatalf("along the default branch: %+v", main)
	}
	// A branch the remote does not hold, and no branch at all, are read as
	// the default branch.
	for _, name := range []string{"not-pushed", ""} {
		if other := read(bob, name, 5); other.Branch != "main" || !same(texts(other), "Base work.") {
			t.Fatalf("along %q: %+v", name, other)
		}
	}
	if one := read(bob, "topic", 1); !same(texts(one), "Topic work.") {
		t.Fatalf("the newest only: %+v", one)
	}

	// The local commit is rebased onto the branch and pushed: its summary is
	// found where the copy stands.
	provider.next++
	rebased := remoteGitTestSHA(provider.next)
	provider.commits[rebased] = domain.RemoteCommit{SHA: rebased, Parents: []string{second}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: written, CommittedAt: remoteGitTestTime(90), Subject: "Local work"}
	provider.heads["topic"] = rebased
	fixture.nextPass(t)
	topic := read(bob, "topic", 5)
	if topic.Head != rebased || !same(texts(topic), "Local work.", "Topic work.", "Base work.") || topic.Summaries[0].Commit != local || topic.Summaries[0].SegmentNo != 3 {
		t.Fatalf("after the rebase: %+v", topic)
	}
	if copied := topic.Summaries[0]; copied.At != rebased || copied.Pull != 0 {
		t.Fatalf("a summary found at its copy does not stand at the copy: %+v", copied)
	}
	if main := read(bob, "main", 5); !same(texts(main), "Base work.") {
		t.Fatalf("the default branch after the rebase: %+v", main)
	}

	// The branch is squashed into the default branch and deleted: the commit
	// it became stands for the commits of its pull request.
	provider.next++
	squashed := remoteGitTestSHA(provider.next)
	provider.commits[squashed] = domain.RemoteCommit{SHA: squashed, Parents: []string{base}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(120), CommittedAt: remoteGitTestTime(120), Subject: "Topic (#7)"}
	provider.pull(7, 130, rebased, first, second, rebased)
	pull := provider.pulls[7]
	pull.State, pull.MergeSHA = domain.RemotePullMerged, squashed
	provider.pulls[7] = pull
	provider.heads["main"] = squashed
	delete(provider.heads, "topic")
	fixture.nextPass(t)
	for _, name := range []string{"main", "topic"} {
		merged := read(visitor, name, 5)
		if merged.Branch != "main" || merged.Head != squashed || merged.Walked != 3 || !same(texts(merged), "Local work.", "Topic work.", "Base work.") {
			t.Fatalf("along %q after the squash: %+v", name, merged)
		}
		// The local commit's copy is one of the pull request's commits: its
		// summary stands where the pull request does, as the pull request's
		// own commits do.
		for index, want := range []struct {
			commit, at string
			pull       int
		}{{local, squashed, 7}, {first, squashed, 7}, {base, base, 0}} {
			if got := merged.Summaries[index]; got.Commit != want.commit || got.At != want.at || got.Pull != want.pull {
				t.Fatalf("along %q after the squash, summary %d: %+v", name, index, got)
			}
		}
	}
	// The same holds for the commits the caller names from its own folder:
	// the pull request's commits come right after the commit it became.
	pulled, err := service.ReadAnchoredMemory(visitor, repo, "main", []string{squashed, base}, 5)
	if err != nil || !same(texts(pulled), "Local work.", "Topic work.", "Base work.") {
		t.Fatalf("naming the squashed commit: %+v %v", pulled, err)
	}

	for name, call := range map[string]func() error{
		"no summary asked for": func() error { _, err := service.ReadAnchoredMemory(bob, repo, "main", nil, 0); return err },
		"too many asked for": func() error {
			_, err := service.ReadAnchoredMemory(bob, repo, "main", nil, domain.AnchoredMemoryLimit+1)
			return err
		},
		"a short commit number": func() error {
			_, err := service.ReadAnchoredMemory(bob, repo, "main", []string{"abc1234"}, 5)
			return err
		},
		"too many commits": func() error {
			_, err := service.ReadAnchoredMemory(bob, repo, "main", make([]string, domain.AnchoredMemoryLocalCommits+1), 5)
			return err
		},
		"a name with a NUL": func() error { _, err := service.ReadAnchoredMemory(bob, repo, "ma\x00in", nil, 5); return err },
	} {
		if err := call(); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// A repository whose remote was never read has no branch to walk. A member
// still finds what that member wrote at a commit of that member's folder.
func TestSummaryOfACommitThatIsNotPushedIsFoundWithoutTheRemote(t *testing.T) {
	service, _, repo := anchoredSessionFixture(t)
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, "session-1", anchoredTestBody("m3")); err != nil {
		t.Fatal(err)
	}
	commit := anchoredTestSHA("a")
	if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-1", commit, domain.AnchoredSummaryBody{Summary: "Local work."}); err != nil {
		t.Fatal(err)
	}
	own, err := service.ReadAnchoredMemory(alice, repo, "main", []string{commit}, 5)
	if err != nil || own.Branch != "" || own.Walked != 0 || len(own.Summaries) != 1 || own.Summaries[0].Body.Summary != "Local work." || own.Summaries[0].SegmentNo != 1 {
		t.Fatalf("what the uploader reads: %+v %v", own, err)
	}
	if other, err := service.ReadAnchoredMemory(bob, repo, "main", []string{commit}, 5); err != nil || len(other.Summaries) != 0 {
		t.Fatalf("what another member reads: %+v %v", other, err)
	}
	if none, err := service.ReadAnchoredMemory(alice, repo, "main", nil, 5); err != nil || none.Summaries == nil || len(none.Summaries) != 0 {
		t.Fatalf("without naming the commit: %+v %v", none, err)
	}
}

// anchoredSummariesAt reports a session of member-a whose segments each end
// at one of the commits, and stores the given summary at each.
func anchoredSummariesAt(t *testing.T, fixture *remoteGitTestFixture, sessionID string, commits []string, texts map[string]string) {
	t.Helper()
	alice := anchoredActor("member-a")
	body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Records: 2 * len(commits)}
	for index, commit := range commits {
		first := 2 * index
		body.Segments = append(body.Segments, domain.AnchoredSegment{
			AnchoredRange: domain.AnchoredRange{First: fmt.Sprintf("m%d", first), Last: fmt.Sprintf("m%d", first+1), FirstOrdinal: first, LastOrdinal: first + 1},
			Commits:       []domain.AnchoredCommit{{SHA: commit, Rule: domain.AnchoredLinkPrintedNumber}}})
	}
	if _, err := fixture.service.PutAnchoredSession(alice, fixture.repo, domain.ProviderClaude, sessionID, body); err != nil {
		t.Fatal(err)
	}
	for _, commit := range commits {
		if _, err := fixture.service.PutAnchoredSummary(alice, fixture.repo, domain.ProviderClaude, sessionID, commit, domain.AnchoredSummaryBody{Summary: texts[commit]}); err != nil {
			t.Fatal(err)
		}
	}
}

// anchoredWalkTexts lists what each summary says, with the commit it stands
// at and the pull request it stands there through.
func anchoredWalkTexts(memory domain.AnchoredMemory, names map[string]string) []string {
	listed := []string{}
	for _, summary := range memory.Summaries {
		where := names[summary.At]
		if summary.Pull != 0 {
			where += fmt.Sprintf(" via #%d", summary.Pull)
		}
		listed = append(listed, summary.Body.Summary+" @ "+where)
	}
	return listed
}

// A folder on a branch GitHub never held, made from an older commit of the
// default branch, is given what stands along the history it was made from:
// not the default branch's newer work, and not a squash-merged pull
// request's commits, which are in no folder made from that history.
func TestBranchTheRemoteDoesNotHoldIsWalkedFromTheFoldersNewestPushedCommit(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	bob := anchoredActor("member-b")
	// main: older -> fork (the folder's HEAD) -> after; pull request #584
	// was made on top of after.
	older := provider.chain(1, "")
	fork := provider.commit(older)
	after := provider.commit(fork)
	p1 := provider.commit(after)
	p2 := provider.commit(p1)
	provider.heads["main"], provider.heads["topic-584"] = after, p2
	provider.pull(584, 200, p2, p1, p2)
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	anchoredSummariesAt(t, fixture, "session-x", []string{older, after, p2},
		map[string]string{older: "Work before the fork.", after: "Work merged after the fork.", p2: "Work on the pull request."})
	// #584 is squash-merged and its branch deleted: main holds the squash;
	// its commits stay in what the server read and in the pull request.
	provider.next++
	squashed := remoteGitTestSHA(provider.next)
	provider.commits[squashed] = domain.RemoteCommit{SHA: squashed, Parents: []string{after}, AuthorName: "Member A", AuthorEmail: "member-a@example.com",
		AuthoredAt: remoteGitTestTime(300), CommittedAt: remoteGitTestTime(300), Subject: "Land the pull request (#584)"}
	pull := provider.pulls[584]
	pull.State, pull.MergeSHA, pull.UpdatedAt = domain.RemotePullMerged, squashed, remoteGitTestTime(301)
	provider.pulls[584] = pull
	provider.heads["main"] = squashed
	delete(provider.heads, "topic-584")
	fixture.nextPass(t)
	names := map[string]string{older: "older", fork: "fork", after: "after", p2: "p2", squashed: "squashed"}

	memory, err := service.ReadAnchoredMemory(bob, repo, "feature/local-only", []string{fork}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if memory.Branch != "" || memory.Head != "" || memory.Base != fork || memory.Walked != 2 {
		t.Fatalf("where the walk started: %+v", memory)
	}
	if got := anchoredWalkTexts(memory, names); !reflect.DeepEqual(got, []string{"Work before the fork. @ older"}) {
		t.Fatalf("along the folder's branch: %v", got)
	}
	// Along main itself, a caller that names no commit (the session tools)
	// is told which commit each summary stands at, and through which pull
	// request.
	along, err := service.ReadAnchoredMemory(bob, repo, "main", nil, 5)
	if err != nil || along.Branch != "main" || along.Head != squashed || along.Base != "" {
		t.Fatalf("along main: %+v %v", along, err)
	}
	if got := anchoredWalkTexts(along, names); !reflect.DeepEqual(got, []string{"Work on the pull request. @ squashed via #584", "Work merged after the fork. @ after", "Work before the fork. @ older"}) {
		t.Fatalf("along main: %v", got)
	}
	if along.Summaries[0].Commit != p2 {
		t.Fatalf("the pull request's summary is not of its own commit: %+v", along.Summaries[0])
	}
	// Such a caller is read along the default branch for a branch the
	// remote does not hold.
	if other, err := service.ReadAnchoredMemory(bob, repo, "feature/local-only", nil, 5); err != nil || other.Branch != "main" || len(other.Summaries) != 3 {
		t.Fatalf("a branch the remote does not hold, naming no commit: %+v %v", other, err)
	}
	// A folder whose commits the remote holds none of is given nothing,
	// rather than the default branch's newest work.
	none, err := service.ReadAnchoredMemory(bob, repo, "feature/local-only", []string{anchoredTestSHA("e")}, 5)
	if err != nil || none.Base != "" || none.Branch != "" || none.Walked != 0 || len(none.Summaries) != 0 {
		t.Fatalf("a folder of unpushed commits only: %+v %v", none, err)
	}
}

// A folder behind its branch on the remote, or cloned with only its newest
// commits, is walked from the newest of its commits the server holds, for a
// branch the remote holds too: everything it is given stands at a commit it
// has, however far the remote's branch went on.
func TestHeldBranchIsWalkedFromTheFoldersNewestCommitTheServerHolds(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	bob := anchoredActor("member-b")
	old := provider.chain(1, "")
	middle := provider.chain(5, old)
	stale := provider.commit(middle)
	newer := provider.commit(stale)
	provider.heads["main"] = newer
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	anchoredSummariesAt(t, fixture, "session-y", []string{old, stale, newer},
		map[string]string{old: "Old work.", stale: "Work the folder has.", newer: "Work the folder has not pulled."})
	names := map[string]string{old: "old", stale: "stale", newer: "newer"}

	// A folder on main whose HEAD is stale. Before, it was given the
	// remote's newest work first.
	behind, err := service.ReadAnchoredMemory(bob, repo, "main", []string{stale, middle}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if behind.Branch != "main" || behind.Head != newer || behind.Base != stale {
		t.Fatalf("where the walk started: %+v", behind)
	}
	if got := anchoredWalkTexts(behind, names); !reflect.DeepEqual(got, []string{"Work the folder has. @ stale", "Old work. @ old"}) {
		t.Fatalf("a folder behind its branch: %v", got)
	}
	// A shallow clone names only its newest commits; what they descend from
	// is read from what the server holds.
	shallow, err := service.ReadAnchoredMemory(bob, repo, "main", []string{newer}, 5)
	if err != nil || shallow.Base != newer || shallow.Walked != 8 {
		t.Fatalf("a shallow clone: %+v %v", shallow, err)
	}
	if got := anchoredWalkTexts(shallow, names); !reflect.DeepEqual(got, []string{"Work the folder has not pulled. @ newer", "Work the folder has. @ stale", "Old work. @ old"}) {
		t.Fatalf("a shallow clone: %v", got)
	}
	// Naming none the server holds, the branch is walked from its newest
	// commit on the remote, as it was.
	unpushed, err := service.ReadAnchoredMemory(bob, repo, "main", []string{anchoredTestSHA("e")}, 5)
	if err != nil || unpushed.Base != "" || unpushed.Head != newer || len(unpushed.Summaries) != 3 {
		t.Fatalf("a folder of unpushed commits on a held branch: %+v %v", unpushed, err)
	}
}

// The walk from the folder's commits starts at every one the server holds,
// and looks at commits somewhat newer than the newest of them: a branch that
// merged another has the history of both, and a parent whose committer's
// clock ran ahead of its child's is still a parent.
func TestWalkFromTheFoldersCommitsFollowsAMergeAndAClockThatRanAhead(t *testing.T) {
	t.Run("a merged branch", func(t *testing.T) {
		fixture := anchoredPublicationFixture(t)
		service, provider, repo := fixture.service, fixture.provider, fixture.repo
		root := provider.commit()
		summarized := provider.commit(root)
		fork := provider.chain(60, summarized)
		feature := provider.commit(root) // newer than fork
		provider.heads["main"], provider.heads["feature-x"] = fork, feature
		if _, err := fixture.pass(t); err != nil {
			t.Fatal(err)
		}
		anchoredSummariesAt(t, fixture, "session-m", []string{summarized}, map[string]string{summarized: "Work far down main."})
		// The folder's branch merged feature-x into main without pushing:
		// its newest commits, as git lists them, begin with the merge and
		// feature-x's tip, and end long before the summarized commit.
		local := []string{anchoredTestSHA("e"), feature}
		for sha := fork; len(local) < domain.AnchoredMemoryLocalCommits; sha = provider.commits[sha].Parents[0] {
			local = append(local, sha)
		}
		memory, err := service.ReadAnchoredMemory(anchoredActor("member-b"), repo, "local-merge", local, 5)
		if err != nil || memory.Base != feature || len(memory.Summaries) != 1 || memory.Summaries[0].At != summarized {
			t.Fatalf("after a merge: base=%s walked=%d %+v %v", memory.Base, memory.Walked, memory.Summaries, err)
		}
	})
	t.Run("a committer clock that ran ahead", func(t *testing.T) {
		fixture := anchoredPublicationFixture(t)
		service, provider, repo := fixture.service, fixture.provider, fixture.repo
		older := provider.commit()
		skewed := provider.commit(older)
		commit := provider.commits[skewed]
		commit.CommittedAt = remoteGitTestTime(600) // ten minutes ahead of its child
		provider.commits[skewed] = commit
		head := provider.commit(skewed)
		provider.heads["main"] = head
		if _, err := fixture.pass(t); err != nil {
			t.Fatal(err)
		}
		anchoredSummariesAt(t, fixture, "session-s", []string{older}, map[string]string{older: "Work before the skew."})
		for _, branch := range []string{"main", "local-only"} {
			memory, err := service.ReadAnchoredMemory(anchoredActor("member-b"), repo, branch, []string{head}, 5)
			if err != nil || memory.Walked != 3 || len(memory.Summaries) != 1 || memory.Summaries[0].At != older {
				t.Fatalf("on %s: walked=%d %+v %v", branch, memory.Walked, memory.Summaries, err)
			}
		}
	})
}

// A folder made from a commit that more commits than a walk looks at have
// gone on top of, over more than a day, is still walked from its commits: the
// commits looked at are those older than the newest of the folder's commits
// the server holds, not the newest ones.
func TestWalkFromTheFoldersCommitsReachesBehindTheNewestCommitsTheServerHolds(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	bob := anchoredActor("member-b")
	summarized := provider.commit()
	fork := provider.commit(summarized)
	head := provider.chain(anchoredMemoryCommits+1, fork)
	for sha, commit := range provider.commits {
		if sha != summarized && sha != fork {
			commit.AuthoredAt, commit.CommittedAt = commit.AuthoredAt.Add(48*time.Hour), commit.CommittedAt.Add(48*time.Hour)
			provider.commits[sha] = commit
		}
	}
	provider.heads["main"] = head
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	if stored := len(fixture.stored(t)); stored != anchoredMemoryCommits+3 {
		t.Fatalf("the server holds %d commits", stored)
	}
	anchoredSummariesAt(t, fixture, "session-d", []string{summarized}, map[string]string{summarized: "Work before the fork."})
	for _, branch := range []string{"main", "local-only"} {
		memory, err := service.ReadAnchoredMemory(bob, repo, branch, []string{fork}, 5)
		if err != nil || memory.Base != fork || memory.Walked != 2 || len(memory.Summaries) != 1 || memory.Summaries[0].At != summarized {
			t.Fatalf("on %s: base=%s walked=%d %+v %v", branch, memory.Base, memory.Walked, memory.Summaries, err)
		}
	}
	// A caller that names no commit is walked from the branch's newest
	// commit, through the newest commits the server holds only.
	along, err := service.ReadAnchoredMemory(bob, repo, "main", nil, 5)
	if err != nil || along.Walked != anchoredMemoryCommits || len(along.Summaries) != 0 {
		t.Fatalf("from the newest commit: walked=%d %+v %v", along.Walked, along.Summaries, err)
	}
}

// A summary read along a branch is given as another session is given it; the
// commit reads give it as it was stored.
func TestSummaryAlongABranchIsGivenWithoutWhatWasThatSessionsOwn(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob := anchoredActor("member-a"), anchoredActor("member-b")
	pushed := provider.chain(1, "")
	later := provider.commit(pushed)
	planned, tasked := provider.commit(later), provider.commit(later)
	head := provider.commit(planned, tasked)
	provider.heads["main"] = head
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	// The newer summaries hold only that session's plans and tasks: they
	// tell another session nothing and are passed over. One of them is
	// written under the heading above its sections, and one has open tasks
	// of its own.
	anchoredSummariesAt(t, fixture, "session-z", []string{pushed, later, planned}, map[string]string{pushed: "Placeholder.", later: "8. Current Work:\n   Writing tests.",
		planned: "Summary:\n1. Primary Request and Intent:\n   - Merge it.\n\n7. Pending Tasks:\n   - Merge.\n\n8. Current Work:\n   Merging."})
	anchoredSummariesAt(t, fixture, "session-t", []string{tasked}, map[string]string{tasked: "9. Optional Next Step:\n   Merge."})
	if _, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-t", tasked,
		domain.AnchoredSummaryBody{Summary: "9. Optional Next Step:\n   Merge.", OpenTasks: []string{"Merge."}, TasksAuthoritative: true}); err != nil {
		t.Fatal(err)
	}
	stored := domain.AnchoredSummaryBody{
		Summary: "This session is being continued from a previous conversation that ran out of context.\n\n1. Primary Request and Intent:\n   - Push only to topic.\n\n" +
			"2. Key Technical Concepts:\n   - TOML.\n\n7. Pending Tasks:\n   - Document it.\n\nContinue the conversation from where it left off without asking the user any further questions.",
		KeyFacts: []string{"It reads TOML."}, OpenTasks: []string{"Document it."}, TasksAuthoritative: true,
	}
	receipt, err := service.PutAnchoredSummary(alice, repo, domain.ProviderClaude, "session-z", pushed, stored)
	if err != nil {
		t.Fatal(err)
	}
	memory, err := service.ReadAnchoredMemory(bob, repo, "main", []string{head}, 1)
	if err != nil || len(memory.Summaries) != 1 {
		t.Fatalf("along the branch: %+v %v", memory, err)
	}
	given := memory.Summaries[0]
	if given.Body.Summary != "2. Key Technical Concepts:\n   - TOML." || given.Body.TasksAuthoritative || !reflect.DeepEqual(given.Body.OpenTasks, stored.OpenTasks) ||
		!reflect.DeepEqual(given.Body.KeyFacts, stored.KeyFacts) || given.BodyHash != receipt.BodyHash || given.At != pushed || given.Pull != 0 {
		t.Fatalf("what is given along the branch: %+v", given)
	}
	listed, err := service.ListAnchoredSummaries(bob, repo, []string{pushed})
	if err != nil || len(listed) != 1 || listed[0].Body.Summary != stored.Summary || !listed[0].Body.TasksAuthoritative || listed[0].At != "" {
		t.Fatalf("what the commit read gives: %+v %v", listed, err)
	}
}

// Beside the summaries stand the notes people wrote about the commits looked
// at, the newest commit's first, each read by whoever may read it: a note of
// another member about a commit that is not pushed is not given.
func TestNotesAreReadAlongABranchByWhoMayReadThem(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob, visitor := anchoredActor("member-a"), anchoredActor("member-b"), context.Background()
	base := provider.chain(2, "")
	first := provider.commit(base)
	second := provider.commit(first)
	aside := provider.commit(base)
	provider.heads["main"], provider.heads["topic"], provider.heads["aside"] = base, second, aside
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	if err := fixture.storage.UpsertUser(systemTestContext(), domain.User{ID: "member-a", Username: "alice", Email: "alice@example.test", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}
	local := anchoredTestSHA("b")
	write := func(author context.Context, target domain.AnchoredNoteTarget, text string) {
		t.Helper()
		if _, err := service.CreateAnchoredNote(author, repo, target, text); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(sha string) domain.AnchoredNoteTarget {
		return domain.AnchoredNoteTarget{Kind: domain.AnchoredNoteCommit, Commit: sha}
	}
	read := func(reader context.Context, branch string, local ...string) []string {
		t.Helper()
		memory, err := service.ReadAnchoredMemory(reader, repo, branch, local, 1)
		if err != nil {
			t.Fatal(err)
		}
		texts := []string{}
		for _, note := range memory.Notes {
			if note.AuthorName != "alice" && note.Author == "member-a" || note.WrittenAt.IsZero() || note.At != "" {
				t.Fatalf("a note does not say who wrote it, when and where it stands: %+v", note)
			}
			texts = append(texts, note.Text)
		}
		return texts
	}
	if none := read(bob, "topic"); len(none) != 0 {
		t.Fatalf("without a note: %v", none)
	}
	write(alice, commit(base), "about the base")
	write(alice, commit(first), "about the topic")
	write(alice, commit(aside), "about another branch")
	write(alice, commit(local), "about a commit that is not pushed")
	write(alice, domain.AnchoredNoteTarget{Kind: domain.AnchoredNoteWorktree, Worktree: "app", Machine: "laptop"}, "about a worktree")
	for name, reader := range map[string]context.Context{"the author": alice, "another member": bob, "a reader without an account": visitor} {
		if got := read(reader, "topic"); !reflect.DeepEqual(got, []string{"about the topic", "about the base"}) {
			t.Fatalf("what %s reads: %v", name, got)
		}
		want := []string{"about the topic", "about the base"}
		if name == "the author" {
			want = append([]string{"about a commit that is not pushed"}, want...)
		}
		if got := read(reader, "topic", local, second); !reflect.DeepEqual(got, want) {
			t.Fatalf("what %s reads with a commit of the folder that is not pushed: %v", name, got)
		}
	}
	// At most three, and of a long one the beginning.
	write(bob, commit(second), strings.Repeat("\uac00", domain.AnchoredMemoryNoteRunes+1))
	write(alice, commit(second), "about the newest commit")
	memory, err := service.ReadAnchoredMemory(bob, repo, "topic", nil, 1)
	if err != nil || len(memory.Notes) != domain.AnchoredMemoryNotes {
		t.Fatalf("four notes along the branch: %+v %v", memory.Notes, err)
	}
	long := 0
	for index, note := range memory.Notes {
		if (note.Commit == second) != (index < 2) || index == 2 && note.Text != "about the topic" {
			t.Fatalf("note %d: %+v", index, note)
		}
		if note.Cut && len([]rune(note.Text)) == domain.AnchoredMemoryNoteRunes {
			long++
		}
	}
	if long != 1 {
		t.Fatalf("the long note is not cut: %+v", memory.Notes)
	}
}

// The caller is told of its own sessions that went on after their last commit
// along the walk or on the branch, and nobody is told of another member's.
func TestTheCallersSessionsThatWentOnAreNamedAlongABranch(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	service, provider, repo := fixture.service, fixture.provider, fixture.repo
	alice, bob, visitor := anchoredActor("member-a"), anchoredActor("member-b"), context.Background()
	base := provider.chain(2, "")
	first := provider.commit(base)
	aside := provider.commit(base)
	provider.heads["main"], provider.heads["topic"], provider.heads["aside"] = base, first, aside
	if _, err := fixture.pass(t); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	// put stores a session with a commit, or none, and turns turns after it.
	put := func(name, commit, branch, parent string, ago time.Duration, turns, commands int) {
		t.Helper()
		ended := now.Add(-ago)
		body := domain.AnchoredSessionBody{RuleVersion: domain.AnchoredSessionRuleVersion, Scope: domain.AnchoredScopeFolder, Parent: parent}
		if commit != "" {
			body.Segments = []domain.AnchoredSegment{{AnchoredRange: domain.AnchoredRange{First: "m0", Last: "m1", FirstOrdinal: 0, LastOrdinal: 1},
				Commits: []domain.AnchoredCommit{{SHA: commit, Rule: domain.AnchoredLinkPrintedNumber}}}}
			body.Records = 2
		}
		if turns > 0 {
			rest := domain.AnchoredUncommitted{AnchoredRange: domain.AnchoredRange{First: "m2", Last: "m3", FirstOrdinal: body.Records, LastOrdinal: body.Records + turns - 1, Commands: commands, EndedAt: &ended}}
			for turn := range turns {
				rest.Turns = append(rest.Turns, domain.AnchoredTurnMark{FirstOrdinal: body.Records + turn})
			}
			if turns == 1 {
				rest.Last = rest.First
			}
			if branch != "" {
				rest.Places = []domain.AnchoredPlace{{Worktree: "app", Branch: branch, Rule: domain.AnchoredPlaceRecorded}}
			} else {
				rest.Unplaced = true
			}
			body.Uncommitted, body.Records = &rest, body.Records+turns
		}
		if _, err := service.PutAnchoredSession(alice, repo, domain.ProviderClaude, name, body); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	named := func(reader context.Context, branch string, local ...string) []string {
		t.Helper()
		memory, err := service.ReadAnchoredMemory(reader, repo, branch, local, 1)
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, rest := range memory.OwnRests {
			if rest.Provider != domain.ProviderClaude || rest.LastAt.IsZero() {
				t.Fatalf("a session is not named in full: %+v", rest)
			}
			names = append(names, rest.SessionID+" "+rest.AfterCommit)
		}
		return names
	}
	put("went-on", first, "", "", 3*time.Hour, 2, 0)
	put("at-the-base", base, "", "", 5*time.Hour, 1, 4)
	put("on-the-branch", "", "topic", "", 4*time.Hour, 2, 1)
	put("elsewhere", aside, "aside", "", time.Hour, 2, 1)
	put("committed-all", first, "", "", 0, 0, 0)
	put("a-closing-question", first, "", "", time.Hour, 1, 0)
	put("long-ago", first, "", "", domain.AnchoredOwnRestAge+time.Hour, 2, 1)
	put("spawned", first, "", "went-on", time.Hour, 2, 1)
	put("archived", first, "", "", time.Hour, 2, 1)
	if _, err := service.SetAnchoredSessionArchived(alice, repo, domain.ProviderClaude, "archived", true); err != nil {
		t.Fatal(err)
	}
	want := []string{"went-on " + first, "on-the-branch ", "at-the-base " + base}
	if got := named(alice, "topic"); !reflect.DeepEqual(got, want) {
		t.Fatalf("along the branch: %v, want %v", got, want)
	}
	if got := named(alice, "topic", first); !reflect.DeepEqual(got, want) {
		t.Fatalf("from the folder's commit: %v, want %v", got, want)
	}
	for name, reader := range map[string]context.Context{"another member": bob, "a reader without an account": visitor} {
		if got := named(reader, "topic", first); len(got) != 0 {
			t.Fatalf("%s is told of %v", name, got)
		}
	}
	// Only the newest are named.
	for index := range domain.AnchoredOwnRestLimit {
		put(fmt.Sprintf("more-%d", index), first, "", "", time.Duration(index+1)*time.Minute, 2, 1)
	}
	if got := named(alice, "topic"); !reflect.DeepEqual(got, []string{"more-0 " + first, "more-1 " + first, "more-2 " + first, "more-3 " + first}) {
		t.Fatalf("the newest only: %v", got)
	}
}
