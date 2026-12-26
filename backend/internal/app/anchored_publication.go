package app

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// anchoredRemoteFacts is what the server's own read of the Git hosting
// provider says about the commits session reports name. It holds nothing of
// branches: a push of a branch opens nothing.
type anchoredRemoteFacts struct {
	// read is false until the provider was read for the repository's current
	// origin. Nothing is then known to be on the remote, nor missing from it.
	read bool
	// complete is false while the last read left commits unread. A commit
	// that is not stored may then still be on the remote.
	complete bool
	held     map[string]struct{}
	copies   map[domain.RemoteCommitKey][]string
}

func anchoredCommitKey(commit domain.AnchoredCommit) (domain.RemoteCommitKey, bool) {
	if commit.AuthoredAt == nil || commit.AuthorEmail == "" || commit.Subject == "" {
		return domain.RemoteCommitKey{}, false
	}
	return domain.RemoteCommitKey{AuthoredAt: commit.AuthoredAt.UTC(), AuthorEmail: commit.AuthorEmail, Subject: commit.Subject}, true
}

// remoteGitCache returns what the server read from the hosting provider for
// the repository's current origin. It answers false when nothing was read
// yet, or what is stored was read from another origin.
func remoteGitCache(ctx context.Context, meta outbound.MetadataStore, repo domain.ContentHash) (outbound.RemoteGitStore, domain.RemoteGitState, bool, error) {
	remote, state, _, read, err := markedRemoteGitCache(ctx, meta, repo)
	return remote, state, read, err
}

// markedRemoteGitCache is remoteGitCache with the marks of the lists, which
// are empty when the store has none.
func markedRemoteGitCache(ctx context.Context, meta outbound.MetadataStore, repo domain.ContentHash) (outbound.RemoteGitStore, domain.RemoteGitState, domain.RemoteGitMarks, bool, error) {
	var state domain.RemoteGitState
	var marks domain.RemoteGitMarks
	remote, ok := meta.(outbound.RemoteGitStore)
	if !ok {
		return nil, state, marks, false, nil
	}
	current, err := meta.GetRepo(ctx, repo)
	if err != nil {
		return nil, state, marks, false, err
	}
	if lists, marked := meta.(outbound.RemoteGitLists); marked {
		state, marks, err = lists.GetMarkedRemoteGitState(ctx, repo)
	} else {
		state, err = remote.GetRemoteGitState(ctx, repo)
	}
	if errors.Is(err, domain.ErrNotFound) || (err == nil && (state.GitOrigin != current.GitRemoteURL || state.SyncedAt == nil)) {
		return nil, domain.RemoteGitState{}, domain.RemoteGitMarks{}, false, nil
	}
	if err != nil {
		return nil, domain.RemoteGitState{}, domain.RemoteGitMarks{}, false, err
	}
	return remote, state, marks, true, nil
}

// readAnchoredRemoteFacts reads, for the commits the sessions name, what the
// remote holds: the commit itself, or a copy of it (same author time, author
// and subject). The branches a session passed through, and when the server
// saw any branch pushed, are not read. A store without the provider cache, or
// a cache of another origin, gives no facts.
func readAnchoredRemoteFacts(ctx context.Context, meta outbound.MetadataStore, repo domain.ContentHash, sessions []domain.AnchoredSession) (anchoredRemoteFacts, error) {
	facts := anchoredRemoteFacts{held: map[string]struct{}{}, copies: map[domain.RemoteCommitKey][]string{}}
	remote, state, ok, err := remoteGitCache(ctx, meta, repo)
	if err != nil || !ok {
		return facts, err
	}
	facts.read, facts.complete = true, !state.Remaining
	seen := map[string]struct{}{}
	var shas []string
	commits := map[string]domain.AnchoredCommit{}
	for _, session := range sessions {
		for _, segment := range session.Body.Segments {
			for _, commit := range segment.Commits {
				if _, dup := seen[commit.SHA]; !dup {
					seen[commit.SHA] = struct{}{}
					shas = append(shas, commit.SHA)
					commits[commit.SHA] = commit
				}
			}
		}
	}
	missing, err := remote.MissingRemoteCommits(ctx, repo, shas)
	if err != nil {
		return facts, err
	}
	absent := make(map[string]struct{}, len(missing))
	var keys []domain.RemoteCommitKey
	wanted := map[domain.RemoteCommitKey]struct{}{}
	for _, sha := range missing {
		absent[sha] = struct{}{}
		if key, ok := anchoredCommitKey(commits[sha]); ok {
			if _, dup := wanted[key]; !dup {
				wanted[key] = struct{}{}
				keys = append(keys, key)
			}
		}
	}
	for _, sha := range shas {
		if _, gone := absent[sha]; !gone {
			facts.held[sha] = struct{}{}
		}
	}
	if len(keys) > 0 {
		found, err := remote.FindRemoteCommitCopies(ctx, repo, keys)
		if err != nil {
			return facts, err
		}
		for _, commit := range found {
			facts.copies[commit.Key()] = append(facts.copies[commit.Key()], commit.SHA)
		}
	}
	return facts, nil
}

// of answers whether the remote holds a commit a session made, and otherwise
// which remote commits are copies of it.
func (f anchoredRemoteFacts) of(commit domain.AnchoredCommit) (bool, []string) {
	if _, held := f.held[commit.SHA]; held {
		return true, nil
	}
	key, ok := anchoredCommitKey(commit)
	if !ok {
		return false, nil
	}
	return false, f.copies[key]
}

// onRemote is the fact the publication rule asks for: the remote commit that
// stands for a commit a session made.
func (f anchoredRemoteFacts) onRemote(commit domain.AnchoredCommit) (string, bool) {
	held, copies := f.of(commit)
	switch {
	case held:
		return commit.SHA, true
	case len(copies) > 0:
		return copies[0], true
	}
	return "", false
}

// anchoredCounting answers what counts of the stored ranges of a repository's
// sessions (domain.AnchoredSessionBody.CountedRanges). A spawned range counts
// only while the spawn point in the parent is open by what counts of the
// parent, so a session is answered after the parents its spawned ranges rest
// on, up the chain of parents: once for each session, as answers are kept
// until what is stored changes. The walk goes up one parent at a time and
// ends at a session whose answer is known, that rests on no parent, or that
// it already passed: a loop of parents, which no report should make, counts
// no spawned range in it, and the rule opens none in it (looped). A parent
// nothing is stored of, or that is not stored at all, opens no spawn point,
// and nor does a parent that another account reported (anchoredSameAccount).
//
// stored and session read what is stored of a session and its report; a
// report is read only for a session whose stored ranges hold a spawned one,
// for the parent it names, or for a session whose chain of parents is asked
// for.
type anchoredCounting struct {
	stored   func(context.Context, anchoredKey) ([]domain.AnchoredPublishedRange, error)
	session  func(context.Context, anchoredKey) (domain.AnchoredSession, error)
	ranges   map[anchoredKey][]domain.AnchoredPublishedRange
	sessions map[anchoredKey]domain.AnchoredSession
	counted  map[anchoredKey][]domain.AnchoredPublishedRange
	loops    map[anchoredKey]bool
}

func newAnchoredCounting(stored func(context.Context, anchoredKey) ([]domain.AnchoredPublishedRange, error),
	session func(context.Context, anchoredKey) (domain.AnchoredSession, error)) *anchoredCounting {
	return &anchoredCounting{stored: stored, session: session, ranges: map[anchoredKey][]domain.AnchoredPublishedRange{},
		sessions: map[anchoredKey]domain.AnchoredSession{}, counted: map[anchoredKey][]domain.AnchoredPublishedRange{},
		loops: map[anchoredKey]bool{}}
}

// anchoredCountingOf counts over what the caller has already read: every
// stored publication and report of the repository.
func anchoredCountingOf(sessions []domain.AnchoredSession, stored map[anchoredKey][]domain.AnchoredPublishedRange) *anchoredCounting {
	counting := newAnchoredCounting(nil, nil)
	for key, ranges := range stored {
		counting.ranges[key] = ranges
	}
	for _, session := range sessions {
		counting.sessions[anchoredKey{session.Provider, session.SessionID}] = session
	}
	return counting
}

// anchoredCountingFrom counts over the stores, reading each session's ranges
// and report once, when they are first asked for.
func anchoredCountingFrom(sessions outbound.AnchoredSessionStore, open outbound.AnchoredPublicationStore, repo domain.ContentHash) *anchoredCounting {
	return newAnchoredCounting(
		func(ctx context.Context, key anchoredKey) ([]domain.AnchoredPublishedRange, error) {
			return open.GetAnchoredPublication(ctx, repo, key.provider, key.id)
		},
		func(ctx context.Context, key anchoredKey) (domain.AnchoredSession, error) {
			session, err := sessions.GetAnchoredSession(ctx, repo, key.provider, key.id)
			if errors.Is(err, domain.ErrNotFound) {
				return domain.AnchoredSession{}, nil
			}
			return session, err
		})
}

// know gives the counting a report already read.
func (c *anchoredCounting) know(session domain.AnchoredSession) {
	key := anchoredKey{session.Provider, session.SessionID}
	if _, known := c.sessions[key]; !known {
		c.sessions[key] = session
	}
}

// set replaces what is stored of a session. Every answer may rest on it.
func (c *anchoredCounting) set(key anchoredKey, ranges []domain.AnchoredPublishedRange) {
	c.ranges[key] = ranges
	clear(c.counted)
}

func (c *anchoredCounting) storedOf(ctx context.Context, key anchoredKey) ([]domain.AnchoredPublishedRange, error) {
	if ranges, read := c.ranges[key]; read {
		return ranges, nil
	}
	var ranges []domain.AnchoredPublishedRange
	if c.stored != nil {
		var err error
		if ranges, err = c.stored(ctx, key); err != nil {
			return nil, err
		}
	}
	c.ranges[key] = ranges
	return ranges, nil
}

// sessionOf answers the session's report as stored, and a session with no
// report and no uploader when none is stored.
func (c *anchoredCounting) sessionOf(ctx context.Context, key anchoredKey) (domain.AnchoredSession, error) {
	if session, read := c.sessions[key]; read {
		return session, nil
	}
	var session domain.AnchoredSession
	if c.session != nil {
		var err error
		if session, err = c.session(ctx, key); err != nil {
			return domain.AnchoredSession{}, err
		}
	}
	c.sessions[key] = session
	return session, nil
}

func (c *anchoredCounting) bodyOf(ctx context.Context, key anchoredKey) (domain.AnchoredSessionBody, error) {
	session, err := c.sessionOf(ctx, key)
	return session.Body, err
}

// anchoredSameAccount reports whether a session was spawned in a parent the
// same account reported. A sub-session's parent comes from the tool's records
// on the machine where both ran, so the CLI reports both with one account; a
// session another account reported under the parent's identifier, which any
// reader of the sub-session learns, says nothing of where it was spawned and
// opens nothing of it.
func anchoredSameAccount(session, parent domain.AnchoredSession) bool {
	return session.Uploader != "" && session.Uploader == parent.Uploader
}

// of answers what counts of what is stored of a session.
func (c *anchoredCounting) of(ctx context.Context, key anchoredKey) ([]domain.AnchoredPublishedRange, error) {
	if counted, done := c.counted[key]; done {
		return counted, nil
	}
	// The chain from the session up through the parents its spawned ranges
	// rest on, to one whose answer is known or that rests on none.
	var chain []anchoredKey
	at, loop := map[anchoredKey]int{}, -1
	for current := key; ; {
		if _, done := c.counted[current]; done {
			break
		}
		if index, passed := at[current]; passed {
			loop = index
			break
		}
		stored, err := c.storedOf(ctx, current)
		if err != nil {
			return nil, err
		}
		at[current] = len(chain)
		chain = append(chain, current)
		if !anchoredSpawnedIn(stored) {
			break
		}
		body, err := c.bodyOf(ctx, current)
		if err != nil {
			return nil, err
		}
		// A spawned range that names the point it opened at rests on the
		// parent whatever the report says of the point now.
		if body.Parent == "" {
			break
		}
		// Whose the parent is, which the answer below asks.
		parent := anchoredKey{current.provider, body.Parent}
		if _, err := c.sessionOf(ctx, parent); err != nil {
			return nil, err
		}
		current = parent
	}
	// Each answered after the parent it rests on.
	for index := len(chain) - 1; index >= 0; index-- {
		current, looped := chain[index], loop >= 0 && index >= loop
		session := c.sessions[current]
		c.counted[current] = session.Body.CountedRanges(c.ranges[current], func(parent string, ordinal int) bool {
			parentKey := anchoredKey{current.provider, parent}
			return !looped && anchoredSameAccount(session, c.sessions[parentKey]) && domain.OrdinalOpen(c.counted[parentKey], ordinal)
		})
	}
	return c.counted[key], nil
}

// looped reports whether the chain of parents the session's report names
// comes back to the session: a loop of parents, which no report should make.
// The rule opens no spawned range in it, since none in it would count (of).
// Reports do not change while a counting is used, so the answer is kept.
func (c *anchoredCounting) looped(ctx context.Context, key anchoredKey) (bool, error) {
	if looped, known := c.loops[key]; known {
		return looped, nil
	}
	passed := map[anchoredKey]bool{}
	looped := false
	for current := key; ; {
		passed[current] = true
		body, err := c.bodyOf(ctx, current)
		if err != nil {
			return false, err
		}
		if body.Parent == "" {
			break
		}
		current = anchoredKey{current.provider, body.Parent}
		if current == key {
			looped = true
			break
		}
		if passed[current] {
			// A loop above the session, which it is not in.
			break
		}
	}
	c.loops[key] = looped
	return looped, nil
}

func anchoredSpawnedIn(ranges []domain.AnchoredPublishedRange) bool {
	for _, published := range ranges {
		if published.By.Kind == domain.AnchoredPublishedBySpawn {
			return true
		}
	}
	return false
}

// openAnchoredSessions applies the publication rule to the repository's
// sessions and stores what is newly open. With only set, that one session is
// looked at; otherwise all of them, parents before the sessions they spawned,
// so that a session opened in this run opens what it spawned in the same run.
//
// It only ever adds: what the facts no longer support stays open. A stored
// range that does not count stays stored and covers nothing, so what opens
// again on grounds that count is added beside it. The open flags of the
// token usage of each session whose counted ranges the run changed, its own
// or through a parent, are computed again from what counts.
func openAnchoredSessions(ctx context.Context, meta outbound.MetadataStore, repo domain.ContentHash, only *anchoredKey, at time.Time) error {
	sessions, ok := meta.(outbound.AnchoredSessionStore)
	if !ok {
		return nil
	}
	all, err := sessions.ListRepositoryAnchoredSessions(ctx, repo)
	if err != nil {
		return err
	}
	return openAnchoredSessionsOf(ctx, meta, repo, all, only, at)
}

// openAnchoredSessionsOf is openAnchoredSessions once the reports of the
// repository were read.
func openAnchoredSessionsOf(ctx context.Context, meta outbound.MetadataStore, repo domain.ContentHash, all []domain.AnchoredSession, only *anchoredKey, at time.Time) error {
	publications, ok := meta.(outbound.AnchoredPublicationStore)
	if !ok || len(all) == 0 {
		return nil
	}
	looked := all
	if only != nil {
		looked = nil
		for _, session := range all {
			if session.Provider == only.provider && session.SessionID == only.id {
				looked = append(looked, session)
			}
		}
	}
	facts, err := readAnchoredRemoteFacts(ctx, meta, repo, looked)
	if err != nil {
		return err
	}
	stored, err := publications.ListAnchoredPublications(ctx, repo)
	if err != nil {
		return err
	}
	open := make(map[anchoredKey][]domain.AnchoredPublishedRange, len(stored))
	for _, publication := range stored {
		open[anchoredKey{publication.Provider, publication.SessionID}] = publication.Ranges
	}
	counting := anchoredCountingOf(all, open)
	before := anchoredCountedSpans(ctx, all, counting)
	put := map[anchoredKey]bool{}
	if err := applyAnchoredRule(ctx, looked, counting, facts, at, func(session domain.AnchoredSession, merged []domain.AnchoredPublishedRange) error {
		put[anchoredKey{session.Provider, session.SessionID}] = true
		return publications.PutAnchoredPublication(ctx, repo, domain.AnchoredPublication{Provider: session.Provider, SessionID: session.SessionID, Ranges: merged})
	}); err != nil {
		return err
	}
	if len(put) == 0 {
		return nil
	}
	usage, ok := meta.(outbound.AnchoredUsageStore)
	if !ok {
		return nil
	}
	for key, spans := range anchoredCountedSpans(ctx, all, counting) {
		if put[key] || !reflect.DeepEqual(spans, before[key]) {
			if err := usage.RefreshAnchoredUsageOpen(ctx, repo, key.provider, key.id, spans); err != nil {
				return err
			}
		}
	}
	return nil
}

// refreshAnchoredUsageOf computes again the open flags of the token usage of
// the sessions named from what counts of what is stored of them. A store
// without usage, or without publications, has nothing to compute.
func refreshAnchoredUsageOf(ctx context.Context, meta outbound.MetadataStore, repo domain.ContentHash, keys []anchoredKey) error {
	sessions, ok := meta.(outbound.AnchoredSessionStore)
	if !ok || len(keys) == 0 {
		return nil
	}
	publications, ok := meta.(outbound.AnchoredPublicationStore)
	if !ok {
		return nil
	}
	usage, ok := meta.(outbound.AnchoredUsageStore)
	if !ok {
		return nil
	}
	counting := anchoredCountingFrom(sessions, publications, repo)
	for _, key := range keys {
		counted, err := counting.of(ctx, key)
		if err != nil {
			return err
		}
		if err := usage.RefreshAnchoredUsageOpen(ctx, repo, key.provider, key.id, domain.PublishedOrdinals(counted)); err != nil {
			return err
		}
	}
	return nil
}

// anchoredCountedSpans answers, for each session, the records open by what
// counts of it, as the usage open flags take them (domain.PublishedOrdinals).
func anchoredCountedSpans(ctx context.Context, sessions []domain.AnchoredSession, counting *anchoredCounting) map[anchoredKey][][2]int {
	spans := make(map[anchoredKey][][2]int, len(sessions))
	for _, session := range sessions {
		key := anchoredKey{session.Provider, session.SessionID}
		// What is counted here was all read before: it does not fail.
		counted, _ := counting.of(ctx, key)
		spans[key] = domain.PublishedOrdinals(counted)
	}
	return spans
}

// applyAnchoredRule applies the publication rule to the sessions with the
// facts given. counting holds what is stored of the repository's sessions and
// answers what of it counts; it is brought up to date in place. added is told
// each session's stored list when the rule added to it, and an error from it
// ends the run. A spawned session is looked at again after its parent opened,
// so that what its parent opened in this run opens it in the same run. A
// chain of parents is at most as long as the list, so the rounds end. A
// session in a loop of parents is spawned at no open point (looped): what
// would open there would not count, and would be offered again every round.
// Nor is a session spawned at an open point of a parent that another account
// reported (anchoredSameAccount).
func applyAnchoredRule(ctx context.Context, looked []domain.AnchoredSession, counting *anchoredCounting, facts anchoredRemoteFacts, at time.Time,
	added func(domain.AnchoredSession, []domain.AnchoredPublishedRange) error) error {
	for _, session := range looked {
		counting.know(session)
	}
	for round := 0; round <= len(looked); round++ {
		changedAny := false
		for _, session := range looked {
			key := anchoredKey{session.Provider, session.SessionID}
			var failed error
			publishable := session.Body.PublishableRanges(domain.AnchoredPublicationFacts{
				OnRemote: facts.onRemote,
				ParentOpen: func(parent string, ordinal int) bool {
					looped, err := counting.looped(ctx, key)
					if failed = errors.Join(failed, err); err != nil || looped {
						return false
					}
					parentKey := anchoredKey{session.Provider, parent}
					reported, err := counting.sessionOf(ctx, parentKey)
					if failed = errors.Join(failed, err); err != nil || !anchoredSameAccount(session, reported) {
						return false
					}
					open, err := counting.of(ctx, parentKey)
					failed = errors.Join(failed, err)
					return domain.OrdinalOpen(open, ordinal)
				},
			})
			stored, err := counting.storedOf(ctx, key)
			if err != nil {
				return err
			}
			counted, err := counting.of(ctx, key)
			if err = errors.Join(failed, err); err != nil {
				return err
			}
			merged, changed := domain.AddCountedRanges(stored, counted, publishable, at)
			if !changed {
				continue
			}
			if err := added(session, merged); err != nil {
				return err
			}
			counting.set(key, merged)
			changedAny = true
		}
		if !changedAny {
			break
		}
	}
	return nil
}

// anchoredRuledOpen answers, for each of the sessions given (owned), what the
// publication rule opens of it with the facts given, stored or not: what
// counts of it after an opening run, whether the run adds to it or to a
// parent it rests on. Nothing is stored. A session the run changes nothing of
// is left out; what counts of what is stored is all that is open of it. all
// are the repository's sessions and stored what is stored of them. The
// sessions a list is answered for are the reader's own: another account's
// parent counts only with what counts of what is stored of it.
func anchoredRuledOpen(ctx context.Context, all, owned []domain.AnchoredSession, stored map[anchoredKey][]domain.AnchoredPublishedRange, facts anchoredRemoteFacts) map[anchoredKey][]domain.AnchoredPublishedRange {
	counting := anchoredCountingOf(all, stored)
	// What is counted here was all read before: nothing below fails.
	before := anchoredCountedSpans(ctx, owned, counting)
	changed := map[anchoredKey]bool{}
	_ = applyAnchoredRule(ctx, owned, counting, facts, time.Time{}, func(session domain.AnchoredSession, _ []domain.AnchoredPublishedRange) error {
		changed[anchoredKey{session.Provider, session.SessionID}] = true
		return nil
	})
	ruled := map[anchoredKey][]domain.AnchoredPublishedRange{}
	if len(changed) == 0 {
		return ruled
	}
	for key, spans := range anchoredCountedSpans(ctx, owned, counting) {
		if changed[key] || !reflect.DeepEqual(spans, before[key]) {
			ruled[key], _ = counting.of(ctx, key)
		}
	}
	return ruled
}
