package app

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// searchedRemoteBytes bounds what the lists kept of all repositories take
	// together, and searchedRemoteListBytes one list: a longer one is read
	// for each search.
	searchedRemoteBytes     = 16 << 20
	searchedRemoteListBytes = 4 << 20
	// searchedRemoteCommits is how many commits are read to be kept. Of a
	// repository with more, the store finds those that match.
	searchedRemoteCommits = 20000
)

// searchedRemote is what a search reads of a repository's Git hosting
// provider: the pull requests, the branches and the commits, each as it was
// stored under its mark. A list without a mark is not kept. It is never
// changed once it is made.
type searchedRemote struct {
	origin   string
	marks    domain.RemoteGitMarks
	pulls    []searchedPull
	branches []searchedBranch
	commits  []domain.RemoteCommitTitle
	// numbers are those of the commits, for whether a commit is among them.
	numbers map[string]struct{}
	// many says that there are too many commits to keep, which stays so as
	// long as the origin does: none is ever removed. ask says that the store
	// has to find the commits of this search.
	many, ask bool
}

// searchedPull is a pull request, and its title and head branch in lower case.
type searchedPull struct {
	number      int
	title, head string
	lowTitle    string
	lowHead     string
	updated     time.Time
}

func (p searchedPull) hit() domain.AnchoredSearchHit {
	return domain.AnchoredSearchHit{Kind: domain.AnchoredHitPull, Title: p.title, Pull: p.number, Branch: p.head, At: &p.updated}
}

// searchedBranch is a branch, and its name in lower case.
type searchedBranch struct{ name, low, sha string }

func (b searchedBranch) hit() domain.AnchoredSearchHit {
	return domain.AnchoredSearchHit{Kind: domain.AnchoredHitBranch, Title: b.name, Branch: b.name, Commit: b.sha}
}

func commitSearchHit(commit domain.RemoteCommitTitle) domain.AnchoredSearchHit {
	return domain.AnchoredSearchHit{Kind: domain.AnchoredHitCommit, Title: commit.Subject, Commit: commit.SHA, At: &commit.CommittedAt}
}

// searchedBytes is about how much memory a text and the same in lower case
// take: one that has no other letters is kept once.
func searchedBytes(text, low string) int {
	if text == low {
		return len(text)
	}
	return len(text) + len(low)
}

func (r *searchedRemote) pullBytes() int {
	size := 0
	for _, pull := range r.pulls {
		size += 96 + searchedBytes(pull.title, pull.lowTitle) + searchedBytes(pull.head, pull.lowHead)
	}
	return size
}

func (r *searchedRemote) branchBytes() int {
	size := 0
	for _, branch := range r.branches {
		size += 48 + searchedBytes(branch.name, branch.low) + len(branch.sha)
	}
	return size
}

func (r *searchedRemote) commitBytes() int {
	size := 0
	for _, commit := range r.commits {
		size += 72 + searchedBytes(commit.Subject, commit.Lower) + len(commit.SHA)
	}
	return size
}

func (r *searchedRemote) bytes() int {
	return 512 + len(r.origin) + r.pullBytes() + r.branchBytes() + r.commitBytes() + 40*len(r.numbers)
}

// kept is what of it is kept for the next search.
func (r searchedRemote) kept() *searchedRemote {
	if r.marks.Pulls == "" || r.pullBytes() > searchedRemoteListBytes {
		r.marks.Pulls, r.pulls = "", nil
	}
	if r.marks.Branches == "" || r.branchBytes() > searchedRemoteListBytes {
		r.marks.Branches, r.branches = "", nil
	}
	if r.marks.Commits == "" || r.many {
		r.marks.Commits, r.commits, r.numbers = "", nil, nil
	}
	return &r
}

// searchedRemotes keeps the lists of the repositories searched last. When
// they take too much it begins again. The zero value is ready for use.
type searchedRemotes struct {
	mu      sync.Mutex
	entries map[domain.ContentHash]*searchedRemote
	size    int
}

func (c *searchedRemotes) get(repo domain.ContentHash) *searchedRemote {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries[repo]
}

func (c *searchedRemotes) put(repo domain.ContentHash, lists *searchedRemote) {
	size := lists.bytes()
	c.mu.Lock()
	defer c.mu.Unlock()
	if before := c.entries[repo]; before != nil {
		c.size -= before.bytes()
		delete(c.entries, repo)
	}
	if c.entries == nil || c.size+size > searchedRemoteBytes {
		c.entries, c.size = map[domain.ContentHash]*searchedRemote{}, 0
	}
	c.entries[repo] = lists
	c.size += size
}

// readSearchedRemote answers what the provider's lists hold of a repository,
// and the store they are in, or nil when nothing was read of its origin yet.
// They are kept from one search to the next, and one is read again when its
// mark is not the one it was kept under. Whatever changes a list moves its
// mark in the same transaction (outbound.RemoteGitLists), and the marks are
// read before the lists: a list is never older than the mark it is kept under.
func (s *Service) readSearchedRemote(ctx context.Context, repo domain.ContentHash) (outbound.RemoteGitStore, *searchedRemote, error) {
	remote, state, marks, read, err := markedRemoteGitCache(ctx, s.meta, repo)
	if err != nil || !read {
		return nil, nil, err
	}
	lists := searchedRemote{origin: state.GitOrigin}
	if before := s.searchRemotes.get(repo); before != nil && before.origin == state.GitOrigin {
		lists = *before
	}
	changed := false
	if marks.Pulls == "" || lists.marks.Pulls != marks.Pulls {
		if lists.pulls, err = readSearchedPulls(ctx, remote, repo); err != nil {
			return nil, nil, err
		}
		lists.marks.Pulls, changed = marks.Pulls, true
	}
	if marks.Branches == "" || lists.marks.Branches != marks.Branches {
		branches, err := remote.ListRemoteBranches(ctx, repo)
		if err != nil {
			return nil, nil, err
		}
		lists.branches = make([]searchedBranch, 0, len(branches))
		for _, branch := range branches {
			lists.branches = append(lists.branches, searchedBranch{name: branch.Name, low: strings.ToLower(branch.Name), sha: branch.SHA})
		}
		lists.marks.Branches, changed = marks.Branches, true
	}
	titles, listed := s.meta.(outbound.RemoteGitLists)
	lists.ask = lists.many || !listed || marks.Commits == ""
	if !lists.ask && lists.marks.Commits != marks.Commits {
		var all bool
		if lists.commits, all, err = titles.ListRemoteCommitTitles(ctx, repo, searchedRemoteCommits); err != nil {
			return nil, nil, err
		}
		lists.marks.Commits, changed = marks.Commits, true
		lists.many = !all || lists.commitBytes() > searchedRemoteListBytes
		lists.ask = lists.many
		// The lists kept before may be in use: theirs is not changed.
		lists.numbers = make(map[string]struct{}, len(lists.commits))
		for _, commit := range lists.commits {
			lists.numbers[commit.SHA] = struct{}{}
		}
	}
	if changed {
		s.searchRemotes.put(repo, lists.kept())
	}
	return remote, &lists, nil
}

func readSearchedPulls(ctx context.Context, remote outbound.RemoteGitStore, repo domain.ContentHash) ([]searchedPull, error) {
	list := remote.ListRemotePulls
	if titles, short := remote.(outbound.RemotePullTitles); short {
		list = titles.ListRemotePullTitles
	}
	pulls, err := list(ctx, repo)
	if err != nil {
		return nil, err
	}
	searched := make([]searchedPull, 0, len(pulls))
	for _, pull := range pulls {
		searched = append(searched, searchedPull{number: pull.Number, title: pull.Title, head: pull.HeadRef,
			lowTitle: strings.ToLower(pull.Title), lowHead: strings.ToLower(pull.HeadRef), updated: pull.UpdatedAt})
	}
	return searched, nil
}

// searchRemote puts the pull requests, branches and commits of the provider
// that match the query among what is found, and answers the numbers of those
// commits, and the lists they are in.
func (s *Service) searchRemote(ctx context.Context, repo domain.ContentHash, query string, found *domain.AnchoredSearchResult) (map[string]struct{}, *searchedRemote, error) {
	commits := map[string]struct{}{}
	remote, lists, err := s.readSearchedRemote(ctx, repo)
	if err != nil || lists == nil {
		return commits, nil, err
	}
	limit := domain.AnchoredSearchKindLimit
	count := 0
	for _, pull := range lists.pulls {
		number := strconv.Itoa(pull.number)
		if !strings.Contains(pull.lowTitle, query) && !strings.Contains(pull.lowHead, query) && query != number && query != "#"+number {
			continue
		}
		if count == limit {
			found.Truncated = true
			break
		}
		count++
		found.Hits = append(found.Hits, pull.hit())
	}
	count = 0
	for _, branch := range lists.branches {
		if !strings.Contains(branch.low, query) {
			continue
		}
		if count == limit {
			found.Truncated = true
			break
		}
		count++
		found.Hits = append(found.Hits, branch.hit())
	}
	matched, err := lists.matchingCommits(ctx, remote, repo, query, limit+1)
	if err != nil {
		return commits, nil, err
	}
	if len(matched) > limit {
		matched, found.Truncated = matched[:limit], true
	}
	for _, commit := range matched {
		commits[commit.SHA] = struct{}{}
		found.Hits = append(found.Hits, commitSearchHit(commit))
	}
	return commits, lists, nil
}

// matchingCommits lists the commits SearchRemoteCommits finds, from the list
// when there is one.
func (r *searchedRemote) matchingCommits(ctx context.Context, remote outbound.RemoteGitStore, repo domain.ContentHash, query string, limit int) ([]domain.RemoteCommitTitle, error) {
	var matched []domain.RemoteCommitTitle
	if r.ask {
		stored, err := remote.SearchRemoteCommits(ctx, repo, query, limit)
		for _, commit := range stored {
			matched = append(matched, domain.RemoteCommitTitle{SHA: commit.SHA, Subject: commit.Subject, CommittedAt: commit.CommittedAt})
		}
		return matched, err
	}
	for _, commit := range r.commits {
		if !strings.Contains(commit.Lower, query) && !strings.HasPrefix(commit.SHA, query) {
			continue
		}
		if matched = append(matched, commit); len(matched) == limit {
			break
		}
	}
	return matched, nil
}
