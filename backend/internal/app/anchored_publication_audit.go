package app

import (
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

// AnchoredPublicationAuditOptions says which repositories the audit of the
// ranges a branch push opened reads, and what it does besides reading them.
type AnchoredPublicationAuditOptions struct {
	// Repo limits the audit to one repository; empty reads every repository
	// the store lists.
	Repo domain.ContentHash
	// Reopen runs the publication rule once for each repository listed, then
	// lists it again. The rule only adds what commits and spawn points open
	// now: a session spawned at a point a commit opens, whose only stored
	// range a branch push opened, gets its spawned range back.
	Reopen bool
	// RefreshUsage computes the open flags of the token usage of every
	// session listed again, from what counts of its ranges.
	RefreshUsage bool
	// At stamps what Reopen adds.
	At time.Time
}

// AuditBranchPushPublications lists, for each repository that holds one,
// the ranges a branch push opened before the server stopped opening that
// way (domain.AnchoredPublicationAudit). Without Reopen or RefreshUsage it
// reads and writes nothing. It answers every account's sessions, so only the
// server's own context may ask: an operator's command. What it writes, it
// writes as the read of the Git hosting provider does, declaring the
// document identities this server knows, so that a repository that requires
// manifest-root documents takes it.
func (s *Service) AuditBranchPushPublications(ctx context.Context, options AnchoredPublicationAuditOptions) (domain.AnchoredPublicationAudit, error) {
	audit := domain.AnchoredPublicationAudit{Repos: []domain.AnchoredPublicationAuditRepo{}}
	if _, system := inbound.RepositoryActor(ctx); !system {
		return audit, domain.ErrForbidden
	}
	ctx = s.systemDocumentContext(ctx)
	if _, ok := s.meta.(outbound.AnchoredPublicationStore); !ok {
		return audit, fmt.Errorf("%w: publication storage unavailable", domain.ErrConflict)
	}
	var repos []domain.Repo
	if options.Repo != "" {
		if err := validateHashes(options.Repo); err != nil {
			return audit, err
		}
		repo, err := s.meta.GetRepo(ctx, options.Repo)
		if err != nil {
			return audit, err
		}
		repos = []domain.Repo{repo}
	} else {
		listed, err := s.meta.ListRepos(ctx, "default")
		if err != nil {
			return audit, err
		}
		repos = listed
	}
	sort.Slice(repos, func(left, right int) bool { return repos[left].ID < repos[right].ID })
	at := options.At
	if at.IsZero() {
		at = time.Now()
	}
	for _, repo := range repos {
		listed, keys, err := s.auditBranchPushRepo(ctx, repo)
		if err != nil {
			return audit, fmt.Errorf("repository %s: %w", repo.ID, err)
		}
		if len(listed.Sessions) == 0 && len(listed.Children) == 0 {
			continue
		}
		if options.Reopen {
			reopened, err := s.reopenAnchoredSessions(ctx, repo.ID, at)
			if err != nil {
				return audit, fmt.Errorf("repository %s: %w", repo.ID, err)
			}
			// What is hidden is told as it stands after the run.
			again, more, err := s.auditBranchPushRepo(ctx, repo)
			if err != nil {
				return audit, fmt.Errorf("repository %s: %w", repo.ID, err)
			}
			listed, keys = again, anchoredKeyUnion(keys, more)
			listed.Reopened = reopened
		}
		if options.RefreshUsage {
			write := context.WithValue(auditOperation(ctx, "anchored_session.usage_refreshed"), revisionScopeKey{}, "none")
			if err := repositoryWriteError(write, s, repo.ID, func(bound context.Context) error {
				return refreshAnchoredUsageOf(bound, s.meta, repo.ID, keys)
			}); err != nil {
				return audit, fmt.Errorf("repository %s: %w", repo.ID, err)
			}
		}
		audit.Repos = append(audit.Repos, listed)
	}
	audit.Reopened, audit.UsageRefreshed = options.Reopen, options.RefreshUsage
	return audit, nil
}

// reopenAnchoredSessions runs the publication rule once for all of the
// repository's sessions and answers the sessions it added to, as provider/id.
func (s *Service) reopenAnchoredSessions(ctx context.Context, repo domain.ContentHash, at time.Time) ([]string, error) {
	ctx = auditOperation(ctx, "anchored_session.publications_reopened")
	return repositoryWrite(ctx, s, repo, func(bound context.Context) ([]string, error) {
		publications, err := s.anchoredPublicationStore()
		if err != nil {
			return nil, err
		}
		count := func() (map[anchoredKey]int, error) {
			stored, err := publications.ListAnchoredPublications(bound, repo)
			counts := make(map[anchoredKey]int, len(stored))
			for _, publication := range stored {
				counts[anchoredKey{publication.Provider, publication.SessionID}] = len(publication.Ranges)
			}
			return counts, err
		}
		before, err := count()
		if err != nil {
			return nil, err
		}
		if err := openAnchoredSessions(bound, s.meta, repo, nil, at); err != nil {
			return nil, err
		}
		after, err := count()
		if err != nil {
			return nil, err
		}
		reopened := []string{}
		for key, ranges := range after {
			if ranges > before[key] {
				reopened = append(reopened, string(key.provider)+"/"+key.id)
			}
		}
		sort.Strings(reopened)
		return reopened, nil
	})
}

// auditBranchPushRepo reads what the audit lists of one repository, and the
// sessions listed.
func (s *Service) auditBranchPushRepo(ctx context.Context, repo domain.Repo) (domain.AnchoredPublicationAuditRepo, []anchoredKey, error) {
	type answer struct {
		listed domain.AnchoredPublicationAuditRepo
		keys   []anchoredKey
	}
	got, err := repositoryRead(ctx, s, func(bound context.Context) (answer, error) {
		listed := domain.AnchoredPublicationAuditRepo{Repo: repo.ID, Address: repo.RemoteURL, Sessions: []domain.AnchoredPublicationAuditEntry{},
			Children: []domain.AnchoredPublicationAuditChild{}, Pushes: []domain.AnchoredPublicationAuditPush{}}
		sessions, err := s.anchoredSessionStore()
		if err != nil {
			return answer{}, err
		}
		publications, err := s.anchoredPublicationStore()
		if err != nil {
			return answer{}, err
		}
		all, err := sessions.ListRepositoryAnchoredSessions(bound, repo.ID)
		if err != nil {
			return answer{}, err
		}
		stored, err := publications.ListAnchoredPublications(bound, repo.ID)
		if err != nil {
			return answer{}, err
		}
		ranges := make(map[anchoredKey][]domain.AnchoredPublishedRange, len(stored))
		for index, publication := range stored {
			held := slices.DeleteFunc(slices.Clone(publication.Ranges), domain.AnchoredPublishedRange.StandsForNone)
			stored[index].Ranges, ranges[anchoredKey{publication.Provider, publication.SessionID}] = held, held
		}
		byKey := make(map[anchoredKey]domain.AnchoredSession, len(all))
		for _, session := range all {
			byKey[anchoredKey{session.Provider, session.SessionID}] = session
		}
		counting := anchoredCountingOf(all, ranges)
		var keys []anchoredKey
		branches := map[string]struct{}{}
		for _, publication := range stored {
			key := anchoredKey{publication.Provider, publication.SessionID}
			// Everything counted here was read above: it does not fail.
			counted, _ := counting.of(bound, key)
			records, events := domain.AnchoredHiddenSpans(publication.Ranges, counted)
			session := byKey[key]
			entry := domain.AnchoredPublicationAuditEntry{Provider: key.provider, SessionID: key.id, Uploader: session.Uploader,
				Ranges: []domain.AnchoredPublicationAuditRange{}, HiddenRecords: records, HiddenEvents: events}
			spawnedHidden, point, placed := false, 0, false
			for _, published := range publication.Ranges {
				switch {
				case !published.Honoured():
					entry.Ranges = append(entry.Ranges, domain.AnchoredPublicationAuditRange{FirstOrdinal: published.FirstOrdinal, LastOrdinal: published.LastOrdinal,
						FirstEvent: published.FirstEvent, Events: published.Events, At: published.At.UTC(), Branch: published.By.Branch})
					if published.By.Branch != "" {
						branches[published.By.Branch] = struct{}{}
					}
				case published.By.Kind == domain.AnchoredPublishedBySpawn && !anchoredRangeIn(counted, published) && anchoredHides(published, counted):
					// A spawned range that does not count and that what
					// counts covers hides nothing, as one an earlier server
					// stored that is kept at its point (KeepSpawnPoints).
					if !spawnedHidden {
						// The point the first such range rests on: the one it
						// opened at, or the one the report names.
						point, placed = session.Body.SpawnPoint(published)
					}
					spawnedHidden = true
				}
			}
			if len(entry.Ranges) > 0 {
				listed.Sessions = append(listed.Sessions, entry)
			}
			if spawnedHidden {
				child := domain.AnchoredPublicationAuditChild{Provider: key.provider, SessionID: key.id, Uploader: session.Uploader, Parent: session.Body.Parent,
					SpawnOrdinal: -1, HiddenRecords: records, HiddenEvents: events}
				if placed {
					child.SpawnOrdinal = point
					for _, published := range ranges[anchoredKey{key.provider, session.Body.Parent}] {
						child.SpawnStored = child.SpawnStored || (published.FirstOrdinal <= point && point <= published.LastOrdinal)
					}
				}
				listed.Children = append(listed.Children, child)
			}
			if len(entry.Ranges) > 0 || spawnedHidden {
				keys = append(keys, key)
			}
		}
		if listed.Pushes, err = s.auditBranchPushes(bound, repo.ID, branches); err != nil {
			return answer{}, err
		}
		return answer{listed: listed, keys: keys}, nil
	})
	return got.listed, got.keys, err
}

// auditBranchPushes lists the pushes the server recorded of the branches
// named, oldest first, each with the committer time of the commit it moved
// the branch to, when the server holds that commit.
func (s *Service) auditBranchPushes(ctx context.Context, repo domain.ContentHash, branches map[string]struct{}) ([]domain.AnchoredPublicationAuditPush, error) {
	out := []domain.AnchoredPublicationAuditPush{}
	log, ok := s.meta.(outbound.RemotePushStore)
	if !ok || len(branches) == 0 {
		return out, nil
	}
	names := make([]string, 0, len(branches))
	for name := range branches {
		names = append(names, name)
	}
	sort.Strings(names)
	pushes, err := log.ListRemotePushes(ctx, repo, names)
	if err != nil {
		return nil, err
	}
	committed := map[string]time.Time{}
	if remote, ok := s.meta.(outbound.RemoteGitStore); ok && len(pushes) > 0 {
		shas := make([]string, 0, len(pushes))
		for _, push := range pushes {
			shas = append(shas, push.SHA)
		}
		commits, err := remote.GetRemoteCommits(ctx, repo, shas)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
		for _, commit := range commits {
			committed[commit.SHA] = commit.CommittedAt.UTC()
		}
	}
	for _, push := range pushes {
		row := domain.AnchoredPublicationAuditPush{Branch: push.Branch, SHA: push.SHA, SeenAt: push.SeenAt.UTC()}
		if at, held := committed[push.SHA]; held {
			row.CommittedAt = &at
		}
		out = append(out, row)
	}
	return out, nil
}

// anchoredRangeIn reports whether one of ranges is that range.
func anchoredRangeIn(ranges []domain.AnchoredPublishedRange, want domain.AnchoredPublishedRange) bool {
	for _, published := range ranges {
		if published == want {
			return true
		}
	}
	return false
}

// anchoredHides reports whether a stored range holds records or events that
// what counts does not cover.
func anchoredHides(published domain.AnchoredPublishedRange, counted []domain.AnchoredPublishedRange) bool {
	records, events := domain.AnchoredHiddenSpans([]domain.AnchoredPublishedRange{published}, counted)
	return len(records) > 0 || len(events) > 0
}

// anchoredKeyUnion answers the keys of both lists, each once, in order.
func anchoredKeyUnion(first, second []anchoredKey) []anchoredKey {
	seen := map[anchoredKey]bool{}
	var out []anchoredKey
	for _, key := range append(append([]anchoredKey{}, first...), second...) {
		if !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	return out
}
