package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func (s *Service) anchoredUsageStore() (outbound.AnchoredUsageStore, error) {
	store, ok := s.meta.(outbound.AnchoredUsageStore)
	if !ok {
		return nil, fmt.Errorf("%w: session usage storage unavailable", domain.ErrConflict)
	}
	return store, nil
}

// PutAnchoredSessionUsage replaces the token usage of one of the caller's
// sessions with what the caller's CLI counted. The usage names the stored
// report it was counted against: its ordinals are that report's, and usage
// of another report, as when the server kept an earlier one or an older CLI
// sent the report again since, is refused until it is counted again.
//
// Usage is derived data: it moves no repository revision. It is written
// inside the repository's write, which holds the repository's lock, so a
// publication stored at the same time cannot leave a slot's open flag stale.
func (s *Service) PutAnchoredSessionUsage(ctx context.Context, repo domain.ContentHash, provider domain.ProviderKind, sessionID string, usage domain.AnchoredSessionUsage) (domain.AnchoredUsageReceipt, error) {
	if err := anchoredSessionKey(repo, provider, sessionID); err != nil {
		return domain.AnchoredUsageReceipt{}, err
	}
	if err := usage.Validate(); err != nil {
		return domain.AnchoredUsageReceipt{}, err
	}
	ctx = context.WithValue(auditOperation(ctx, "anchored_session.usage_reported"), revisionScopeKey{}, "none")
	return repositoryWrite(ctx, s, repo, func(bound context.Context) (domain.AnchoredUsageReceipt, error) {
		sessions, err := s.anchoredSessionStore()
		if err != nil {
			return domain.AnchoredUsageReceipt{}, err
		}
		publications, err := s.anchoredPublicationStore()
		if err != nil {
			return domain.AnchoredUsageReceipt{}, err
		}
		usages, err := s.anchoredUsageStore()
		if err != nil {
			return domain.AnchoredUsageReceipt{}, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return domain.AnchoredUsageReceipt{}, err
		}
		session, err := sessions.GetAnchoredSession(bound, repo, provider, sessionID)
		if err != nil {
			return domain.AnchoredUsageReceipt{}, err
		}
		if session.Uploader != actor {
			return domain.AnchoredUsageReceipt{}, fmt.Errorf("%w: this session is reported by another account", domain.ErrConflict)
		}
		if session.BodyHash != usage.BodyHash {
			return domain.AnchoredUsageReceipt{}, fmt.Errorf("%w: the usage was counted against another report of this session than the one stored; count it again against the stored report", domain.ErrConflict)
		}
		slots, err := usage.ForReport(session, time.Now())
		if err != nil {
			return domain.AnchoredUsageReceipt{}, err
		}
		// A slot is open when what counts of the session's ranges opens
		// every record it counts.
		counting := anchoredCountingFrom(sessions, publications, repo)
		counting.know(session)
		ranges, err := counting.of(bound, anchoredKey{provider, sessionID})
		if err != nil {
			return domain.AnchoredUsageReceipt{}, err
		}
		stored, err := usages.PutAnchoredSessionUsage(bound, repo, provider, sessionID, session.Uploader, slots, domain.PublishedOrdinals(ranges))
		if err != nil {
			return domain.AnchoredUsageReceipt{}, err
		}
		return domain.AnchoredUsageReceipt{Stored: stored}, nil
	})
}

// TokenActivity adds up the token activity of the person with that handle
// per day of the viewer's zone. Only repositories the viewer may open count:
// public ones, and those the viewer holds a role in, inherited roles
// included; a break-glass grant opens nothing here. The profile user counts
// whole sessions, everyone else only what is open of them. A session that is
// archived, or whose parent or a parent's parent is, is not counted for
// anyone, so a repository manager who archives someone's session also takes
// it off that person's page.
//
// What is counted is only work the viewer can already open. The amount of it
// per day is new information all the same, so a person who hides their token
// activity is answered as hidden to everyone but themselves.
//
// An organization's handle, like an unknown one, is ErrNotFound; an invalid
// to or days is ErrValidation.
func (s *Service) TokenActivity(ctx context.Context, username, viewer string, request domain.TokenActivityRequest) (domain.TokenActivity, error) {
	if s.repositories == nil {
		return domain.TokenActivity{}, domain.ErrNotFound
	}
	usages, err := s.anchoredUsageStore()
	if err != nil {
		return domain.TokenActivity{}, err
	}
	user, err := s.repositories.GetUserByUsername(ctx, username)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && user.ID == "") {
		return domain.TokenActivity{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.TokenActivity{}, err
	}
	days, err := domain.ParseTokenActivityRange(request, s.tokenActivityNow())
	if err != nil {
		return domain.TokenActivity{}, err
	}
	self := viewer != "" && viewer == user.ID
	view := domain.TokenActivityViewOpen
	if self {
		view = domain.TokenActivityViewUploader
	}
	out := days.Empty(view)
	if !self && !user.TokenActivityShown() {
		out.Hidden = true
		return out, nil
	}
	key := tokenActivityKey{user: user.ID, zone: days.Zone, from: out.From, to: out.To}
	if viewer == "" {
		if cached, ok := s.tokenActivityCache.get(key, s.tokenActivityNow()); ok {
			return cached, nil
		}
	}
	from, to := days.Window()
	query := domain.TokenUsageQuery{Uploader: user.ID, From: from, To: to, OpenOnly: !self}
	if viewer == "" {
		// What a reader who is not signed in may open is decided by the
		// store, so that nothing of a private repository is read for them.
		query.PublicOnly = true
	} else {
		repos, err := usages.ListTokenUsageRepos(ctx, user.ID, from, to)
		if err != nil {
			return domain.TokenActivity{}, err
		}
		query.Repos = []domain.ContentHash{}
		for _, repo := range repos {
			visible, err := s.tokenActivityRepoVisible(ctx, repo, viewer)
			if err != nil {
				return domain.TokenActivity{}, err
			}
			if visible {
				query.Repos = append(query.Repos, repo)
			}
		}
	}
	if query.PublicOnly || len(query.Repos) > 0 {
		slots, err := usages.SumTokenUsage(ctx, query)
		if err != nil {
			return domain.TokenActivity{}, err
		}
		out.Days, out.Total = days.Count(slots)
	}
	if viewer == "" {
		s.tokenActivityCache.put(key, out, s.tokenActivityNow())
	}
	return out, nil
}

// tokenActivityRepoVisible reports whether the viewer may open the repository
// a stored repo belongs to: a public one, or one the viewer holds at least
// the viewer role in. A repo bound to no repository is never counted.
func (s *Service) tokenActivityRepoVisible(ctx context.Context, repo domain.ContentHash, viewer string) (bool, error) {
	stored, err := s.meta.GetRepo(ctx, repo)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if stored.RepositoryID == "" {
		return false, nil
	}
	record, err := s.repositories.GetRepository(ctx, stored.RepositoryID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if record.IsPublic() {
		return true, nil
	}
	role, exists, err := repositoryRoleFor(ctx, s.repositories, record, viewer)
	if err != nil {
		return false, err
	}
	return exists && role.AtLeast(domain.RoleViewer), nil
}

func (s *Service) tokenActivityNow() time.Time {
	if s.tokenActivityClock != nil {
		return s.tokenActivityClock()
	}
	return time.Now()
}

const (
	// tokenActivityCacheTTL is how long an answer to a reader who is not
	// signed in is reused. Such readers share one request allowance behind
	// the platform's proxy, so they are not limited one by one; a profile
	// read again within a minute costs nothing instead.
	tokenActivityCacheTTL = time.Minute
	// tokenActivityCacheEntries bounds the cache. Each entry holds at most
	// 371 days.
	tokenActivityCacheEntries = 4096
)

type tokenActivityKey struct {
	user, zone, from, to string
}

type tokenActivityEntry struct {
	activity domain.TokenActivity
	expires  time.Time
}

// tokenActivityCache keeps, in this process, what readers who are not signed
// in were answered, by person, zone and days.
type tokenActivityCache struct {
	mu      sync.Mutex
	entries map[tokenActivityKey]tokenActivityEntry
}

func (c *tokenActivityCache) get(key tokenActivityKey, now time.Time) (domain.TokenActivity, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || !now.Before(entry.expires) {
		return domain.TokenActivity{}, false
	}
	activity := entry.activity
	activity.Days = append([]domain.TokenActivityDay{}, entry.activity.Days...)
	return activity, true
}

func (c *tokenActivityCache) put(key tokenActivityKey, activity domain.TokenActivity, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[tokenActivityKey]tokenActivityEntry{}
	}
	if len(c.entries) >= tokenActivityCacheEntries {
		for stale, entry := range c.entries {
			if !now.Before(entry.expires) {
				delete(c.entries, stale)
			}
		}
		if len(c.entries) >= tokenActivityCacheEntries {
			clear(c.entries)
		}
	}
	activity.Days = append([]domain.TokenActivityDay{}, activity.Days...)
	c.entries[key] = tokenActivityEntry{activity: activity, expires: now.Add(tokenActivityCacheTTL)}
}

var _ inbound.AnchoredUsage = (*Service)(nil)
