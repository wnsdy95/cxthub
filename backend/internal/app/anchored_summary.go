package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// anchoredSummaryCommits is the most commits one read of summaries names.
const anchoredSummaryCommits = 200

// anchoredMemoryCommits is how many of the commits the server holds a walk
// along a branch looks at: the newest ones, or those older than where a
// walk from the caller's own commits starts.
const anchoredMemoryCommits = 1000

// anchoredMemoryClockMargin is how much newer than the newest commit a walk
// starts at a commit may be and still be looked at: a parent whose
// committer's clock ran ahead of its child's is not left out.
const anchoredMemoryClockMargin = 24 * time.Hour

func (s *Service) anchoredSummaryStore() (outbound.AnchoredSummaryStore, error) {
	store, ok := s.meta.(outbound.AnchoredSummaryStore)
	if !ok {
		return nil, fmt.Errorf("%w: anchored summary storage unavailable", domain.ErrConflict)
	}
	return store, nil
}

// PutAnchoredSummary stores the summary a member's CLI made of one of that
// member's sessions at a commit. The session's report must hold a segment
// that ends at the commit: a summary is what was done up to a commit, and a
// session that made none has no summary. The same text again changes nothing.
func (s *Service) PutAnchoredSummary(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID, commit string, body domain.AnchoredSummaryBody) (domain.AnchoredSummaryReceipt, error) {
	if err := anchoredSessionKey(repo, provider, sessionID); err != nil {
		return domain.AnchoredSummaryReceipt{}, err
	}
	if !domain.ValidAnchoredCommitSHA(commit) {
		return domain.AnchoredSummaryReceipt{}, fmt.Errorf("%w: a summary is stored at a full commit number", domain.ErrValidation)
	}
	body = body.Canonical()
	if err := body.Validate(); err != nil {
		return domain.AnchoredSummaryReceipt{}, err
	}
	hash, err := body.Hash()
	if err != nil {
		return domain.AnchoredSummaryReceipt{}, err
	}
	ctx = auditOperation(ctx, "anchored_summary.stored")
	return repositoryWrite(ctx, s, repo, func(bound context.Context) (domain.AnchoredSummaryReceipt, error) {
		sessions, err := s.anchoredSessionStore()
		if err != nil {
			return domain.AnchoredSummaryReceipt{}, err
		}
		summaries, err := s.anchoredSummaryStore()
		if err != nil {
			return domain.AnchoredSummaryReceipt{}, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return domain.AnchoredSummaryReceipt{}, err
		}
		session, err := sessions.GetAnchoredSession(bound, repo, provider, sessionID)
		if err != nil {
			return domain.AnchoredSummaryReceipt{}, err
		}
		if session.Uploader != actor {
			// Another account's session is not there to be written to.
			return domain.AnchoredSummaryReceipt{}, domain.ErrNotFound
		}
		if session.Body.SegmentOfCommit(commit) == 0 {
			return domain.AnchoredSummaryReceipt{}, fmt.Errorf("%w: no segment of the session ends at that commit", domain.ErrValidation)
		}
		now := time.Now().UTC()
		next := domain.AnchoredSummary{RepoID: repo, Provider: provider, SessionID: sessionID, Commit: commit, BodyHash: hash, Body: body, CreatedAt: now, UpdatedAt: now}
		existing, err := summaries.GetAnchoredSummary(bound, repo, provider, sessionID, commit)
		switch {
		case errors.Is(err, domain.ErrNotFound):
		case err != nil:
			return domain.AnchoredSummaryReceipt{}, err
		case existing.BodyHash == hash:
			return domain.AnchoredSummaryReceipt{BodyHash: hash}, nil
		default:
			next.CreatedAt = existing.CreatedAt
		}
		if err := summaries.PutAnchoredSummary(bound, next); err != nil {
			return domain.AnchoredSummaryReceipt{}, err
		}
		return domain.AnchoredSummaryReceipt{BodyHash: hash, Changed: true}, nil
	})
}

// ListAnchoredSummaries lists the summaries at the commits that the caller
// may read, by commit, tool, then session. A summary is read under the rule
// of the segment it belongs to: by the session's uploader always, by anyone
// else when that segment is open.
func (s *Service) ListAnchoredSummaries(ctx context.Context, repo domain.ContentHash, commits []string) ([]domain.AnchoredSummary, error) {
	if err := validateHashes(repo); err != nil {
		return nil, err
	}
	if len(commits) == 0 || len(commits) > anchoredSummaryCommits {
		return nil, fmt.Errorf("%w: summaries are read for 1 to %d commits", domain.ErrValidation, anchoredSummaryCommits)
	}
	for _, commit := range commits {
		if !domain.ValidAnchoredCommitSHA(commit) {
			return nil, fmt.Errorf("%w: summaries are read by full commit numbers", domain.ErrValidation)
		}
	}
	listed, err := repositoryRead(ctx, s, func(bound context.Context) ([]domain.AnchoredSummary, error) {
		reader, err := s.anchoredReader(bound)
		if err != nil {
			return nil, err
		}
		summaries, err := s.anchoredSummaryStore()
		if err != nil {
			return nil, err
		}
		stored, err := summaries.ListCommitAnchoredSummaries(bound, repo, commits)
		if err != nil {
			return nil, err
		}
		return reader.summaries(bound, repo, stored)
	})
	if err != nil {
		return nil, err
	}
	s.nameAnchoredSummaries(ctx, listed)
	return listed, nil
}

// ReadAnchoredMemory lists the summaries along a branch that the caller may
// read, the summary of the newest commit first, each as another session is
// given it (AnchoredSummaryBody.Carried). The walk goes back through the
// commits the server read from the hosting provider, so after the branch's
// own commits come those of the branch it was made from. A commit a pull
// request was merged as, also by a squash, stands for that pull request's
// commits; a commit that was rebased or cherry-picked is found at its copy.
// Each summary says which commit of the walk it stands at, and through which
// pull request.
//
// local names the newest commits of the branch as the caller's own folder
// has it, the newest first. They are looked at first, in that order: what a
// member committed and did not push, or pushed a moment ago, is newer than
// anything the server read of that branch. When the server holds some of
// them, the walk starts at those and not at the branch's newest commit on
// the remote, whether the remote holds the branch or not: a folder behind
// its remote branch, or cloned without its whole history, is given only
// what stands at a commit it has. When it holds none of them, a branch the
// remote holds is walked from its newest commit, and one it does not hold is
// not walked at all: the default branch's newest work is not in that folder.
// Only a caller that names no commit (an agent through the session tools)
// is read along the default branch when the remote holds no branch of the
// name asked for.
//
// Beside the summaries it gives the newest notes people wrote by hand about
// the commits looked at, as far as the caller may read them
// (ListAnchoredNotes), and names the caller's own sessions that went on after
// their last commit there.
//
// It also says where teammates show the caller what is not pushed yet in the
// repository (Rests), whatever the branch, with the agent's last answer there.
func (s *Service) ReadAnchoredMemory(ctx context.Context, repo domain.ContentHash, branch string, local []string, limit int) (domain.AnchoredMemory, error) {
	if err := validateHashes(repo); err != nil {
		return domain.AnchoredMemory{}, err
	}
	valid := limit >= 1 && limit <= domain.AnchoredMemoryLimit && len(local) <= domain.AnchoredMemoryLocalCommits && (branch == "" || domain.ValidRemoteBranchName(branch))
	for _, sha := range local {
		valid = valid && domain.ValidRemoteCommitSHA(sha)
	}
	if !valid {
		return domain.AnchoredMemory{}, fmt.Errorf("%w: summaries along a branch are read for a branch name, 1 to %d at a time, with at most %d full commit numbers of the caller's folder",
			domain.ErrValidation, domain.AnchoredMemoryLimit, domain.AnchoredMemoryLocalCommits)
	}
	var shownRests []shownRest
	memory, err := repositoryRead(ctx, s, func(bound context.Context) (domain.AnchoredMemory, error) {
		memory := domain.AnchoredMemory{Summaries: []domain.AnchoredSummary{}}
		shownRests = nil
		reader, err := s.anchoredReader(bound)
		if err != nil {
			return memory, err
		}
		summaries, err := s.anchoredSummaryStore()
		if err != nil {
			return memory, err
		}
		remote, state, read, err := remoteGitCache(bound, s.meta, repo)
		if err != nil {
			return memory, err
		}
		var ancestors []domain.RemoteCommit
		merged := map[string]domain.RemotePull{}
		if read {
			if ancestors, merged, err = walkAnchoredMemory(bound, repo, remote, state.DefaultBranch, branch, local, &memory); err != nil {
				return memory, err
			}
		}
		// Where summaries are looked for, newest first: each commit, and after
		// a commit a pull request was merged as, that pull request's commits.
		// Each stands at a commit of the walk, through a pull request or not.
		position, asked := map[string]int{}, []string{}
		standsAt, viaPull := map[string]string{}, map[string]int{}
		one := func(sha, at string, number int) {
			if _, dup := position[sha]; !dup {
				position[sha] = len(asked)
				asked = append(asked, sha)
				standsAt[sha], viaPull[sha] = at, number
			}
		}
		place := func(sha string) {
			one(sha, sha, 0)
			if pull, ok := merged[sha]; ok {
				for index := len(pull.Commits) - 1; index >= 0; index-- {
					one(pull.Commits[index], sha, pull.Number)
				}
			}
		}
		for _, sha := range local {
			place(sha)
		}
		for _, commit := range ancestors {
			place(commit.SHA)
		}
		sessions, err := reader.store.ListRepositoryAnchoredSessions(bound, repo)
		if err != nil {
			return memory, err
		}
		shown, err := reader.showsRests(bound, repo)
		if err != nil {
			return memory, err
		}
		if read {
			// A commit a session made may be on the remote as a copy only: its
			// summary stands where the copy does.
			facts, err := readAnchoredRemoteFacts(bound, s.meta, repo, sessions)
			if err != nil {
				return memory, err
			}
			for _, session := range sessions {
				for _, segment := range session.Body.Segments {
					for _, commit := range segment.Commits {
						if _, direct := position[commit.SHA]; direct {
							continue
						}
						held, copies := facts.of(commit)
						at := -1
						for _, sha := range copies {
							if found, ok := position[sha]; ok && (at < 0 || found < at) {
								at = found
							}
						}
						if !held && at >= 0 {
							position[commit.SHA] = at
							asked = append(asked, commit.SHA)
							standsAt[commit.SHA], viaPull[commit.SHA] = standsAt[asked[at]], viaPull[asked[at]]
						}
					}
				}
			}
		}
		memory.OwnRests = ownRests(reader.actor, sessions, cmp.Or(branch, memory.Branch), standsAt)
		if shown {
			if shownRests, err = reader.rests(bound, repo, sessions, standsAt); err != nil {
				return memory, err
			}
		}
		if len(asked) == 0 {
			return memory, nil
		}
		if memory.Notes, err = s.memoryNotes(bound, repo, reader.actor, position, standsAt); err != nil {
			return memory, err
		}
		kept, err := summaries.ListCommitAnchoredSummaries(bound, repo, asked)
		if err != nil {
			return memory, err
		}
		readable, err := reader.summaries(bound, repo, kept)
		if err != nil {
			return memory, err
		}
		sort.SliceStable(readable, func(left, right int) bool { return position[readable[left].Commit] < position[readable[right].Commit] })
		// Each is given as another session is given it. One that then tells
		// another session nothing is passed over, so that an older one that
		// does is given in its place: a CLI gives a session the first summary
		// it is answered, and none gives the other session's tasks.
		given := make([]domain.AnchoredSummary, 0, min(len(readable), limit))
		for _, summary := range readable {
			if len(given) == limit {
				break
			}
			summary.At, summary.Pull = standsAt[summary.Commit], viaPull[summary.Commit]
			summary.Body = summary.Body.Carried()
			if summary.Body.TellsAnotherSession() {
				given = append(given, summary)
			}
		}
		memory.Summaries = given
		return memory, nil
	})
	if err != nil {
		return domain.AnchoredMemory{}, err
	}
	memory.Rests = s.answered(ctx, repo, shownRests)
	s.nameAnchoredSummaries(ctx, memory.Summaries)
	accounts := map[string]struct{}{}
	for _, note := range memory.Notes {
		accounts[note.Author] = struct{}{}
	}
	for _, rest := range memory.Rests {
		accounts[rest.Uploader] = struct{}{}
	}
	names := s.anchoredAccountNames(ctx, accounts)
	for index := range memory.Notes {
		memory.Notes[index].AuthorName = names[memory.Notes[index].Author]
	}
	for index := range memory.Rests {
		memory.Rests[index].Name = names[memory.Rests[index].Uploader]
	}
	return memory, nil
}

// ownRests lists the actor's own sessions whose part after the last commit
// belongs to the walk, the newest first. standsAt names the commits looked at,
// each by the one it stands at.
func ownRests(actor string, sessions []domain.AnchoredSession, branch string, standsAt map[string]string) []domain.AnchoredOwnRest {
	var rests []domain.AnchoredOwnRest
	now := time.Now()
	for _, session := range sessions {
		if !anchoredOwn(actor, session.Uploader) {
			continue
		}
		if rest, ok := domain.AnchoredOwnRestOf(session, branch, now, func(sha string) (string, bool) { at, there := standsAt[sha]; return at, there }); ok {
			rests = append(rests, rest)
		}
	}
	slices.SortStableFunc(rests, func(left, right domain.AnchoredOwnRest) int { return right.LastAt.Compare(left.LastAt) })
	return rests[:min(len(rests), domain.AnchoredOwnRestLimit)]
}

// showsRests reports whether anybody shows this reader what is not pushed yet
// in the repository.
func (r anchoredReader) showsRests(ctx context.Context, repo domain.ContentHash) (bool, error) {
	pieces := r.piecesOf(repo)
	err := pieces.load(ctx)
	return len(pieces.shares) > 0, err
}

// rests lists where other people show the reader what is not pushed yet, the
// newest first. standsAt names the commits looked at, each by the one it
// stands at. An archived session is left out, as in every list.
func (r anchoredReader) rests(ctx context.Context, repo domain.ContentHash, sessions []domain.AnchoredSession, standsAt map[string]string) ([]shownRest, error) {
	var rests []shownRest
	now := time.Now()
	for _, session := range sessions {
		// The rule needs no more of an old session than when it ended.
		if ended := session.Body.EndedAt; anchoredOwn(r.actor, session.Uploader) || ended == nil || now.Sub(*ended) >= domain.AnchoredRestAge {
			continue
		}
		piece, err := r.piece(ctx, repo, session)
		if err != nil {
			return nil, err
		}
		if piece == nil {
			continue
		}
		view, ok, err := r.listed(ctx, repo, session)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if rest, ok := domain.AnchoredRestOf(view, *piece, now, func(sha string) (string, bool) { at, there := standsAt[sha]; return at, there }); ok {
			open, err := r.counted(ctx, repo, session)
			if err != nil {
				return nil, err
			}
			rests = append(rests, shownRest{rest: rest, body: session.Body, open: open, piece: *piece})
		}
	}
	sort.SliceStable(rests, func(left, right int) bool { return rests[left].rest.LastAt.After(rests[right].rest.LastAt) })
	return rests[:min(len(rests), domain.AnchoredRestLimit)], nil
}

// walkAnchoredMemory reads the commits along a branch on the remote, newest
// first: those the walk's start descends from, among the commits the server
// holds. The walk starts at the commits of local the server holds, when it
// holds any. Otherwise it starts at the branch's newest commit on the remote;
// a caller that named commits of its folder, none of them held, on a branch
// the remote does not hold, walks nothing; and a caller that named none is
// walked along the default branch in place of a branch the remote does not
// hold. It also answers the merged pull requests by the commit each became,
// and says in memory where it walked.
func walkAnchoredMemory(ctx context.Context, repo domain.ContentHash, remote outbound.RemoteGitStore, defaultBranch, branch string, local []string, memory *domain.AnchoredMemory) ([]domain.RemoteCommit, map[string]domain.RemotePull, error) {
	merged := map[string]domain.RemotePull{}
	pulls, err := remote.ListRemotePulls(ctx, repo)
	if err != nil {
		return nil, nil, err
	}
	for _, pull := range pulls {
		if pull.MergeSHA != "" {
			merged[pull.MergeSHA] = pull
		}
	}
	branches, err := remote.ListRemoteBranches(ctx, repo)
	if err != nil {
		return nil, nil, err
	}
	heads := make(map[string]string, len(branches))
	for _, listed := range branches {
		heads[listed.Name] = listed.SHA
	}
	head, held := heads[branch]
	if held {
		memory.Branch, memory.Head = branch, head
	}
	// The folder's own commits that the remote holds: the walk starts at
	// them. The commits listed are those older than the newest of them, with
	// a day's margin for a committer clock that ran ahead of a child's.
	cursor, seeds := domain.RemoteCommitCursor{}, []string(nil)
	if len(local) > 0 {
		found, err := remote.GetRemoteCommits(ctx, repo, local)
		if err != nil {
			return nil, nil, err
		}
		if len(found) > 0 {
			memory.Base = found[0].SHA
			latest := found[0].CommittedAt
			for _, commit := range found {
				seeds = append(seeds, commit.SHA)
				if commit.CommittedAt.After(latest) {
					latest = commit.CommittedAt
				}
			}
			cursor = domain.RemoteCommitCursor{CommittedAt: latest.Add(anchoredMemoryClockMargin)}
		}
	}
	switch {
	case len(seeds) > 0:
	case held:
		seeds = []string{head}
	case len(local) > 0:
		// Neither the folder's branch nor any of its commits is on the
		// remote: nothing the remote holds is known to be in the folder.
		return nil, merged, nil
	default:
		if head, held = heads[defaultBranch]; !held {
			return nil, merged, nil
		}
		memory.Branch, memory.Head = defaultBranch, head
		seeds = []string{head}
	}
	stored, err := remote.ListRemoteCommits(ctx, repo, cursor, anchoredMemoryCommits)
	if err != nil {
		return nil, nil, err
	}
	bySHA := make(map[string]domain.RemoteCommit, len(stored))
	for _, commit := range stored {
		bySHA[commit.SHA] = commit
	}
	// The start and what it descends from, among the commits held.
	var ancestors []domain.RemoteCommit
	seen, queue := make(map[string]struct{}, len(seeds)), append([]string{}, seeds...)
	for _, sha := range seeds {
		seen[sha] = struct{}{}
	}
	for len(queue) > 0 {
		commit, ok := bySHA[queue[0]]
		queue = queue[1:]
		if !ok {
			continue
		}
		ancestors = append(ancestors, commit)
		for _, parent := range commit.Parents {
			if _, dup := seen[parent]; !dup {
				seen[parent] = struct{}{}
				queue = append(queue, parent)
			}
		}
	}
	sort.SliceStable(ancestors, func(left, right int) bool {
		if !ancestors[left].CommittedAt.Equal(ancestors[right].CommittedAt) {
			return ancestors[left].CommittedAt.After(ancestors[right].CommittedAt)
		}
		return ancestors[left].SHA > ancestors[right].SHA
	})
	memory.Walked = len(ancestors)
	return ancestors, merged, nil
}

// summaries keeps of the stored summaries those the reader may read and whose
// session is not archived, and
// says for each which segment it belongs to and whose session it is. A
// summary retells the session from its beginning, so what the uploader shows
// teammates before it is pushed opens none.
func (r anchoredReader) summaries(ctx context.Context, repo domain.ContentHash, stored []domain.AnchoredSummary) ([]domain.AnchoredSummary, error) {
	readable := []domain.AnchoredSummary{}
	views := map[anchoredKey]*domain.AnchoredSession{}
	for _, summary := range stored {
		key := anchoredKey{summary.Provider, summary.SessionID}
		view, seen := views[key]
		if !seen {
			session, err := r.store.GetAnchoredSession(ctx, repo, summary.Provider, summary.SessionID)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return nil, err
			}
			if err == nil && !session.Archived() {
				given, ok, err := r.opened(ctx, repo, session)
				if err != nil {
					return nil, err
				}
				if ok {
					given.Uploader = session.Uploader
					view = &given
				}
			}
			views[key] = view
		}
		if view == nil {
			continue
		}
		segment := view.Body.SegmentOfCommit(summary.Commit)
		if segment == 0 {
			continue
		}
		summary.SegmentNo, summary.Uploader = segment, view.Uploader
		readable = append(readable, summary)
	}
	return readable, nil
}

// nameAnchoredSummaries gives each summary its uploader's public handle.
func (s *Service) nameAnchoredSummaries(ctx context.Context, summaries []domain.AnchoredSummary) {
	accounts := map[string]struct{}{}
	for _, summary := range summaries {
		accounts[summary.Uploader] = struct{}{}
	}
	names := s.anchoredAccountNames(ctx, accounts)
	for index := range summaries {
		summaries[index].UploaderName = names[summaries[index].Uploader]
	}
}

var _ inbound.AnchoredSummaries = (*Service)(nil)
