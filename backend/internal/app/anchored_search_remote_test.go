package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// countedRemoteLists is a store that notes which lists of the provider are
// read from it.
type countedRemoteLists struct {
	outbound.RemoteGitStore
	titles outbound.RemoteGitLists
	reads  *[]string
}

func (c countedRemoteLists) ListRemotePulls(ctx context.Context, repo domain.ContentHash) ([]domain.RemotePull, error) {
	*c.reads = append(*c.reads, "pulls")
	return c.RemoteGitStore.ListRemotePulls(ctx, repo)
}

func (c countedRemoteLists) ListRemoteBranches(ctx context.Context, repo domain.ContentHash) ([]domain.RemoteBranch, error) {
	*c.reads = append(*c.reads, "branches")
	return c.RemoteGitStore.ListRemoteBranches(ctx, repo)
}

func (c countedRemoteLists) SearchRemoteCommits(ctx context.Context, repo domain.ContentHash, query string, limit int) ([]domain.RemoteCommit, error) {
	*c.reads = append(*c.reads, "commit search")
	return c.RemoteGitStore.SearchRemoteCommits(ctx, repo, query, limit)
}

func (c countedRemoteLists) ListRemoteCommitTitles(ctx context.Context, repo domain.ContentHash, most int) ([]domain.RemoteCommitTitle, bool, error) {
	*c.reads = append(*c.reads, "commits")
	return c.titles.ListRemoteCommitTitles(ctx, repo, most)
}

// countedFSRemoteLists is the development store that notes those reads.
type countedFSRemoteLists struct {
	*remoteGitTestStore
	counted countedRemoteLists
}

func newCountedFSRemoteLists(storage *remoteGitTestStore) *countedFSRemoteLists {
	return &countedFSRemoteLists{remoteGitTestStore: storage, counted: countedRemoteLists{RemoteGitStore: storage, titles: storage, reads: new([]string)}}
}

func (s *countedFSRemoteLists) ListRemotePulls(ctx context.Context, repo domain.ContentHash) ([]domain.RemotePull, error) {
	return s.counted.ListRemotePulls(ctx, repo)
}

func (s *countedFSRemoteLists) ListRemoteBranches(ctx context.Context, repo domain.ContentHash) ([]domain.RemoteBranch, error) {
	return s.counted.ListRemoteBranches(ctx, repo)
}

func (s *countedFSRemoteLists) SearchRemoteCommits(ctx context.Context, repo domain.ContentHash, query string, limit int) ([]domain.RemoteCommit, error) {
	return s.counted.SearchRemoteCommits(ctx, repo, query, limit)
}

func (s *countedFSRemoteLists) ListRemoteCommitTitles(ctx context.Context, repo domain.ContentHash, most int) ([]domain.RemoteCommitTitle, bool, error) {
	return s.counted.ListRemoteCommitTitles(ctx, repo, most)
}

// remoteListsServer is a server whose searches are asked, and what its store
// notes of them.
type remoteListsServer struct {
	name    string
	service *Service
	reads   *[]string
}

// remoteListsFixture is a repository and what changes it: passes over its
// provider, and the store itself.
type remoteListsFixture struct {
	repo     domain.ContentHash
	reader   context.Context
	provider *remoteGitTestProvider
	pass     func()
	// storage writes what no pass does, as another process would.
	storage outbound.RemoteGitStore
	servers []remoteListsServer
}

// checkSearchFollowsTheRemote is what a search promises over both stores: it
// reads no list of the provider that did not change since the last one, and
// finds every change at once, whichever process wrote it.
func checkSearchFollowsTheRemote(t *testing.T, fixture remoteListsFixture) {
	t.Helper()
	provider, repo := fixture.provider, fixture.repo
	// finds checks the hits of a query on every server, and which lists each
	// read for it.
	finds := func(when, query, want string, reads ...string) {
		t.Helper()
		for _, server := range fixture.servers {
			*server.reads = nil
			found, err := server.service.SearchAnchored(fixture.reader, repo, query)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(anchoredSearchKinds(found), "|"); got != want {
				t.Fatalf("%s, %s finds for %q: %s, want %s", when, server.name, query, got, want)
			}
			if !slices.Equal(*server.reads, reads) {
				t.Fatalf("%s, %s read %q for %q, want %q", when, server.name, *server.reads, query, reads)
			}
		}
	}
	first := provider.chain(1, "")
	named := func(sha, subject string) {
		commit := provider.commits[sha]
		commit.Subject = subject
		provider.commits[sha] = commit
	}
	named(first, "Add the Parser")
	provider.heads["main"], provider.heads["Parser-Work"] = first, first
	provider.pull(7, 60, first, first)
	rename := func(number int, title string, updated int) {
		pull := provider.pulls[number]
		pull.Title, pull.UpdatedAt = title, remoteGitTestTime(updated)
		provider.pulls[number] = pull
	}
	rename(7, "Parser fixes", 60)
	finds("before the first pass", "parser", "")
	fixture.pass()
	finds("after the first pass", "parser", "branch:Parser-Work|commit:Add the Parser|pull:Parser fixes", "pulls", "branches", "commits")
	finds("with nothing changed", "parser", "branch:Parser-Work|commit:Add the Parser|pull:Parser fixes")
	finds("with nothing changed", "#7", "pull:Parser fixes")
	finds("with nothing changed", "topic-7", "pull:Parser fixes")
	finds("with nothing changed", first[:39], "commit:Add the Parser")
	fixture.pass()
	finds("after a pass that found nothing new", "parser", "branch:Parser-Work|commit:Add the Parser|pull:Parser fixes")

	rename(7, "Lexer fixes", 70)
	fixture.pass()
	finds("after a pull request was renamed", "parser", "branch:Parser-Work|commit:Add the Parser", "pulls")
	finds("after a pull request was renamed", "lexer", "pull:Lexer fixes")

	provider.heads["lexer-work"] = first
	fixture.pass()
	finds("after a branch was made", "lexer", "branch:lexer-work|pull:Lexer fixes", "branches")

	second := provider.commit(first)
	named(second, "Rework the Lexer")
	provider.heads["main"] = second
	fixture.pass()
	finds("after a commit was pushed", "lexer", "branch:lexer-work|commit:Rework the Lexer|pull:Lexer fixes", "branches", "commits")

	delete(provider.heads, "lexer-work")
	fixture.pass()
	finds("after a branch was deleted", "lexer", "commit:Rework the Lexer|pull:Lexer fixes", "branches")

	// Each write is found by itself, also while a pass is still running.
	ctx := systemTestContext()
	third := domain.RemoteCommit{SHA: anchoredTestSHA("c"), Parents: []string{second}, AuthoredAt: remoteGitTestTime(90), CommittedAt: remoteGitTestTime(90), Subject: "Lexer again"}
	if _, err := fixture.storage.PutRemoteCommits(ctx, repo, []domain.RemoteCommit{third}); err != nil {
		t.Fatal(err)
	}
	finds("after a commit was stored", "lexer", "commit:Lexer again|commit:Rework the Lexer|pull:Lexer fixes", "commits")
	if err := fixture.storage.PutRemotePull(ctx, repo, domain.RemotePull{Number: 8, Title: "One more lexer", State: domain.RemotePullOpen, HeadRef: "more", HeadSHA: second, BaseRef: "main", UpdatedAt: remoteGitTestTime(90)}); err != nil {
		t.Fatal(err)
	}
	finds("after a pull request was stored", "lexer", "commit:Lexer again|commit:Rework the Lexer|pull:Lexer fixes|pull:One more lexer", "pulls")
	if err := fixture.storage.ReplaceRemoteBranches(ctx, repo, []domain.RemoteBranch{{Name: "LEXER", SHA: second}}); err != nil {
		t.Fatal(err)
	}
	finds("after the branches were stored", "lexer", "branch:LEXER|commit:Lexer again|commit:Rework the Lexer|pull:Lexer fixes|pull:One more lexer", "branches")
	finds("at the end", "parser", "commit:Add the Parser")

	// The newest of too many are listed, and the answer says there are more.
	var many []domain.RemoteCommit
	for number := range domain.AnchoredSearchKindLimit + 1 {
		commit := third
		commit.SHA, commit.Subject, commit.CommittedAt = fmt.Sprintf("%040x", 0xf000+number), fmt.Sprintf("Token %02d", number), remoteGitTestTime(100+number)
		many = append(many, commit)
	}
	if _, err := fixture.storage.PutRemoteCommits(ctx, repo, many); err != nil {
		t.Fatal(err)
	}
	for _, server := range fixture.servers {
		found, err := server.service.SearchAnchored(fixture.reader, repo, "TOKEN")
		if err != nil || !found.Truncated || len(found.Hits) != domain.AnchoredSearchKindLimit || found.Hits[0].Title != "Token 20" || found.Hits[len(found.Hits)-1].Title != "Token 01" {
			t.Fatalf("%s: the newest of too many: %+v %v", server.name, found, err)
		}
	}
}

func TestSearchFollowsTheRemote(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	lists := remoteListsFixture{repo: fixture.repo, reader: anchoredActor("member-a"), provider: fixture.provider, storage: fixture.storage, pass: func() {
		t.Helper()
		fixture.nextPass(t)
	}}
	for _, name := range []string{"one server", "another"} {
		counted := newCountedFSRemoteLists(fixture.storage)
		lists.servers = append(lists.servers, remoteListsServer{name: name, service: NewService(counted, counted, counted), reads: counted.counted.reads})
	}
	checkSearchFollowsTheRemote(t, lists)

	// A repository that is given another origin shows nothing of the first,
	// and nothing it kept of it when it is given the first again.
	search := func(query string) string {
		t.Helper()
		found, err := lists.servers[0].service.SearchAnchored(lists.reader, fixture.repo, query)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(anchoredSearchKinds(found), "|")
	}
	fixture.setOrigin(remoteGitTestOrigin + "-moved")
	if got := search("lexer"); got != "" {
		t.Fatalf("before the other origin is read: %s", got)
	}
	fixture.provider.heads, fixture.provider.pulls = map[string]string{"main": remoteGitTestSHA(1)}, map[int]domain.RemotePull{}
	fixture.nextPass(t)
	if got := search("lexer") + "/" + search("parser"); got != "/commit:Add the Parser" {
		t.Fatalf("what is found of the other origin: %s", got)
	}
	fixture.setOrigin(remoteGitTestOrigin)
	fixture.nextPass(t)
	if got := search("lexer") + "/" + search("parser"); got != "/commit:Add the Parser" {
		t.Fatalf("what is found of the first origin again: %s", got)
	}
}

// Of a repository with more commits than are kept, the store finds those that
// match, as before, and the other lists are kept.
func TestSearchKeepsNoListOfTooManyCommits(t *testing.T) {
	fixture := anchoredPublicationFixture(t)
	fixture.provider.heads["main"] = fixture.provider.chain(1, "")
	fixture.nextPass(t)
	put := func(from, count int) {
		t.Helper()
		commits := make([]domain.RemoteCommit, count)
		for index := range commits {
			at := remoteGitTestTime(from + index)
			commits[index] = domain.RemoteCommit{SHA: fmt.Sprintf("%040x", 0x100000+from+index), Parents: []string{}, AuthoredAt: at, CommittedAt: at, Subject: fmt.Sprintf("Step %d of many", from+index)}
		}
		if _, err := fixture.storage.PutRemoteCommits(systemTestContext(), fixture.repo, commits); err != nil {
			t.Fatal(err)
		}
	}
	put(0, searchedRemoteCommits)
	counted := newCountedFSRemoteLists(fixture.storage)
	service := NewService(counted, counted, counted)
	for round, want := range [][]string{{"pulls", "branches", "commits", "commit search"}, {"commit search"}} {
		*counted.counted.reads = nil
		found, err := service.SearchAnchored(anchoredActor("member-a"), fixture.repo, "step 19999 ")
		if err != nil || strings.Join(anchoredSearchKinds(found), "|") != "commit:Step 19999 of many" || !slices.Equal(*counted.counted.reads, want) {
			t.Fatalf("search %d: %+v %v, read %q, want %q", round+1, found, err, *counted.counted.reads, want)
		}
	}
	if kept := service.searchRemotes.get(fixture.repo); kept == nil || !kept.many || len(kept.commits) != 0 || len(kept.branches) != 1 {
		t.Fatalf("what is kept of it: %+v", kept)
	}
	put(searchedRemoteCommits, 1)
	*counted.counted.reads = nil
	if found, err := service.SearchAnchored(anchoredActor("member-a"), fixture.repo, "step 20000 "); err != nil || strings.Join(anchoredSearchKinds(found), "|") != "commit:Step 20000 of many" ||
		!slices.Equal(*counted.counted.reads, []string{"commit search"}) {
		t.Fatalf("after another commit: %+v %v, read %q", found, err, *counted.counted.reads)
	}
}

// What is kept of all repositories together stays within its size, and a list
// that is too long by itself, or that nothing says is current, is not kept.
func TestSearchedRemotesAreBounded(t *testing.T) {
	marks := domain.RemoteGitMarks{}.Complete()
	long := strings.Repeat("x", 1000)
	lists := func(count int) searchedRemote {
		made := searchedRemote{origin: remoteGitTestOrigin, marks: marks}
		for number := range count {
			made.pulls = append(made.pulls, searchedPull{number: number, title: long, lowTitle: long, updated: time.Now()})
			made.branches = append(made.branches, searchedBranch{name: long, low: long})
			made.commits = append(made.commits, domain.RemoteCommitTitle{Subject: long, Lower: long})
		}
		return made
	}
	var kept searchedRemotes
	for number := range 40 {
		repo := hh(fmt.Sprint(t.Name(), number%25))
		kept.put(repo, lists(1000).kept())
		if kept.get(repo) == nil {
			t.Fatal("the repository searched last is not kept")
		}
		size := 0
		for _, entry := range kept.entries {
			size += entry.bytes()
		}
		if size != kept.size || size > searchedRemoteBytes {
			t.Fatalf("after %d repositories %d bytes are kept and %d counted, at most %d", number+1, size, kept.size, searchedRemoteBytes)
		}
	}
	if len(kept.entries) < 2 {
		t.Fatalf("%d repositories are kept", len(kept.entries))
	}
	if most := lists(1000).kept(); most.bytes() < 3<<20 || most.marks != marks {
		t.Fatalf("lists that are not too long: %d bytes under %+v", most.bytes(), most.marks)
	}
	if none := lists(5000).kept(); len(none.pulls) != 0 || len(none.branches) != 0 || none.marks.Pulls != "" || none.marks.Branches != "" {
		t.Fatalf("lists that are too long are kept: %d pull requests, %d branches", len(none.pulls), len(none.branches))
	}
	unmarked := lists(1)
	unmarked.marks = domain.RemoteGitMarks{}
	if none := unmarked.kept(); len(none.pulls)+len(none.branches)+len(none.commits) != 0 {
		t.Fatalf("lists without a mark are kept: %+v", none)
	}
}
