package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

func (s *Service) collectorStore() (outbound.CollectorStore, error) {
	store, ok := s.meta.(outbound.CollectorStore)
	if !ok {
		return nil, fmt.Errorf("%w: collector storage unavailable", domain.ErrConflict)
	}
	return store, nil
}

// ReportCollector takes what the collector on one of the caller's machines
// says about itself: which pushes its clone made, and what went wrong in its
// run. It moves the repository revision, because the Sessions tab shows what
// follows from it. A collector someone stopped waiting for is waited for
// again.
func (s *Service) ReportCollector(ctx context.Context, repo domain.ContentHash, report domain.CollectorReport) error {
	if err := report.Validate(); err != nil {
		return err
	}
	ctx = auditOperation(ctx, "collector.reported")
	_, err := repositoryWrite(ctx, s, repo, func(bound context.Context) (struct{}, error) {
		store, err := s.collectorStore()
		if err != nil {
			return struct{}{}, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return struct{}{}, err
		}
		collector, claims := report.Heard(actor, time.Now())
		if err := store.PutCollectorReport(bound, repo, collector, claims); err != nil {
			return struct{}{}, err
		}
		if collector.Cloud != nil {
			return struct{}{}, nil
		}
		return struct{}{}, s.numberComputer(bound, actor, collector.Machine)
	})
	return err
}

// collectorByID finds a collector of the repository by the ID readers are
// told, which is keyed with its account's key (domain.ComputerNames).
func (s *Service) collectorByID(ctx context.Context, store outbound.CollectorStore, repo domain.ContentHash, id string) (domain.ReportedCollector, error) {
	collectors, err := store.ListReportedCollectors(ctx, repo)
	if err != nil {
		return domain.ReportedCollector{}, err
	}
	computers, err := s.computerNames(ctx, "", collectorAccounts(collectors))
	if err != nil {
		return domain.ReportedCollector{}, err
	}
	for _, collector := range collectors {
		if found := collector.ID(computers); found != "" && found == id {
			return collector, nil
		}
	}
	return domain.ReportedCollector{}, domain.ErrNotFound
}

func collectorAccounts(collectors []domain.ReportedCollector) map[string]struct{} {
	accounts := make(map[string]struct{}, len(collectors))
	for _, collector := range collectors {
		accounts[collector.Account] = struct{}{}
	}
	return accounts
}

var errCollectorNotOwn = errors.New("collector of another account")

// StopWaitingForCollector stops waiting for one collector in the repository:
// the pushes nobody claimed no longer wait for it. Its next report makes it
// waited for again. The collector's own account may stop, and so may whoever
// manages the repository. The audit entry names whose collector it is and
// which; stopping a collector that is stopped already changes and audits
// nothing.
func (s *Service) StopWaitingForCollector(ctx context.Context, repo domain.ContentHash, id string) error {
	if err := validateHashes(repo); err != nil {
		return err
	}
	if !domain.ValidCollectorID(id) {
		return fmt.Errorf("%w: collector", domain.ErrValidation)
	}
	store, err := s.collectorStore()
	if err != nil {
		return err
	}
	// The audit entry's reason is known before the write: whose collector,
	// which, and whether there is anything to do.
	found, err := repositoryRead(ctx, s, func(bound context.Context) (domain.ReportedCollector, error) {
		return s.collectorByID(bound, store, repo, id)
	})
	if errors.Is(err, domain.ErrNotFound) {
		// A collector that is not there is answered as one of another account
		// to a caller who does not manage the repository.
		found, err = domain.ReportedCollector{}, nil
	}
	if err != nil {
		return err
	}
	if found.StoppedAt != nil {
		return nil
	}
	stop := func(bound context.Context, own bool) (struct{}, error) {
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return struct{}{}, err
		}
		collector, err := s.collectorByID(bound, store, repo, id)
		if own && (errors.Is(err, domain.ErrNotFound) || (err == nil && collector.Account != actor)) {
			// Whether the collector exists is not said to a caller whose it
			// is not before that caller is known to manage the repository.
			return struct{}{}, errCollectorNotOwn
		}
		if err != nil {
			return struct{}{}, err
		}
		if collector.Account != found.Account || collector.Machine != found.Machine {
			return struct{}{}, domain.ErrConflict
		}
		return struct{}{}, store.StopWaitingForCollector(bound, repo, collector.Account, collector.Machine, time.Now(), actor)
	}
	ctx = auditOperation(ctx, "collector.waiting_stopped")
	if found.Account != "" {
		ctx = auditReason(ctx, "collector "+id+" ("+found.Label()+") of "+found.Account)
	}
	_, err = repositoryWrite(ctx, s, repo, func(bound context.Context) (struct{}, error) { return stop(bound, true) })
	if !errors.Is(err, errCollectorNotOwn) {
		return err
	}
	_, err = repositoryWrite(writeAction(ctx, "manage"), s, repo, func(bound context.Context) (struct{}, error) { return stop(bound, false) })
	return err
}

// SetPushOriginWait sets how many days a push nobody claimed waits for its
// collectors in the repository. Whoever manages the repository may set it.
// It is audited with what it changed from and to, as read just before.
func (s *Service) SetPushOriginWait(ctx context.Context, repo domain.ContentHash, days int) (int, error) {
	if err := validateHashes(repo); err != nil {
		return 0, err
	}
	if !domain.ValidPushOriginWaitDays(days) {
		return 0, fmt.Errorf("%w: wait days are a whole number from 0 to %d", domain.ErrValidation, domain.MaxPushOriginWaitDays)
	}
	store, err := s.collectorStore()
	if err != nil {
		return 0, err
	}
	before, err := repositoryRead(ctx, s, func(bound context.Context) (int, error) { return store.PushOriginWaitDays(bound, repo) })
	if err != nil {
		return 0, err
	}
	ctx = auditReason(auditOperation(ctx, "collector.wait_days.updated"), "wait days: "+strconv.Itoa(before)+" -> "+strconv.Itoa(days))
	return repositoryWrite(writeAction(ctx, "manage"), s, repo, func(bound context.Context) (int, error) {
		// The audit entry says what it changed from: a change made since that
		// was read is answered as a conflict, and the caller reads again.
		if now, err := store.PushOriginWaitDays(bound, repo); err != nil || now != before {
			if err == nil {
				err = fmt.Errorf("%w: the wait changed meanwhile", domain.ErrConflict)
			}
			return 0, err
		}
		return days, store.SetPushOriginWaitDays(bound, repo, days)
	})
}

// NameCollector gives one of the caller's collectors a name, or removes its
// name when name is empty. The name is the caller's: it holds in every
// repository the collector reports to.
func (s *Service) NameCollector(ctx context.Context, repo domain.ContentHash, id, name string) error {
	if err := validateHashes(repo); err != nil {
		return err
	}
	if !domain.ValidCollectorID(id) || !domain.ValidCollectorName(name) {
		return fmt.Errorf("%w: a collector's name is one line of at most %d bytes", domain.ErrValidation, domain.CollectorNameLimit)
	}
	ctx = auditOperation(ctx, "collector.renamed")
	_, err := repositoryWrite(ctx, s, repo, func(bound context.Context) (struct{}, error) {
		store, err := s.collectorStore()
		if err != nil {
			return struct{}{}, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return struct{}{}, err
		}
		collector, err := s.collectorByID(bound, store, repo, id)
		if err != nil {
			return struct{}{}, err
		}
		if collector.Account != actor {
			return struct{}{}, domain.ErrNotFound
		}
		return struct{}{}, store.SetCollectorName(bound, domain.CollectorName{Account: actor, Machine: collector.Machine, Name: name})
	})
	return err
}

// collectorSessionLimit bounds how many cloud sessions one answer looks up to
// name the collectors that ran in them.
const collectorSessionLimit = 20

// PushOrigins says where the newest pushes of the repository came from, to
// whoever may view it: the pushes collectors claimed and the pushes the
// server saw on the Git host.
func (s *Service) PushOrigins(ctx context.Context, repo domain.ContentHash) (domain.PushOriginView, error) {
	type read struct {
		view       domain.PushOriginView
		collectors []domain.ReportedCollector
		names      map[string]string
		computers  domain.ComputerNames
	}
	got, err := repositoryRead(ctx, s, func(bound context.Context) (read, error) {
		store, err := s.collectorStore()
		if err != nil {
			return read{}, err
		}
		reader, err := anchoredReadActor(bound)
		if err != nil {
			return read{}, err
		}
		collectors, err := store.ListReportedCollectors(bound, repo)
		if err != nil {
			return read{}, err
		}
		claims, err := store.ListClaimedPushes(bound, repo, domain.PushOriginLimit)
		if err != nil {
			return read{}, err
		}
		days, err := store.PushOriginWaitDays(bound, repo)
		if err != nil {
			return read{}, err
		}
		seen := []domain.RemoteBranchPush{}
		if log, ok := s.meta.(outbound.RemotePushStore); ok {
			if seen, err = log.ListRecentRemotePushes(bound, repo, domain.PushOriginLimit); err != nil {
				return read{}, err
			}
		}
		names := map[string]string{}
		computers := domain.ComputerNames{Reader: reader}
		if reader != "" {
			if computers, err = s.computerNames(bound, reader, collectorAccounts(collectors)); err != nil {
				return read{}, err
			}
			accounts := make([]string, 0, len(collectors))
			seen := map[string]bool{}
			for _, collector := range collectors {
				if !seen[collector.Account] {
					seen[collector.Account] = true
					accounts = append(accounts, collector.Account)
				}
			}
			given, err := store.CollectorNames(bound, accounts)
			if err != nil {
				return read{}, err
			}
			for _, name := range given {
				if id := computers.CollectorID(name.Account, name.Machine); id != "" {
					names[id] = name.Name
				}
			}
		}
		now := time.Now()
		kept, origins := domain.NamedCollectors(domain.PushOrigins(seen, claims, collectors, days, now), collectors, reader, now)
		view := domain.PushOriginView{Pushes: origins, WaitDays: days}
		return read{view, kept, names, computers}, nil
	})
	if err != nil {
		return domain.PushOriginView{}, err
	}
	accounts := map[string]struct{}{}
	for _, collector := range got.collectors {
		accounts[collector.Account] = struct{}{}
	}
	handles, shown := s.anchoredPublicNames(ctx, accounts)
	got.view.Collectors = domain.PushCollectors(got.collectors, got.computers, handles, shown, got.names)
	if got.computers.Reader != "" {
		s.nameCloudCollectors(ctx, repo, got.collectors, got.view)
	}
	return got.view, nil
}

// nameCloudCollectors gives each collector of a cloud session the answer
// names the session it ran in, when that session is uploaded in the
// repository by the collector's own account and the reader may read it: the
// reader's view names the collector by the session's title. The sessions are
// read in one transaction, at most collectorSessionLimit of them.
func (s *Service) nameCloudCollectors(ctx context.Context, repo domain.ContentHash, collectors []domain.ReportedCollector, view domain.PushOriginView) {
	named, err := repositoryRead(ctx, s, func(bound context.Context) (map[int]domain.PushCollectorSession, error) {
		reader, err := s.anchoredReader(bound)
		if err != nil {
			return nil, err
		}
		named := map[int]domain.PushCollectorSession{}
		looked := 0
		for index, collector := range collectors {
			if collector.Cloud == nil || collector.Cloud.Transcript == "" || index >= len(view.Collectors) {
				continue
			}
			if looked++; looked > collectorSessionLimit {
				break
			}
			session, err := reader.store.GetAnchoredSession(bound, repo, domain.ProviderClaude, collector.Cloud.Transcript)
			if err != nil || session.Uploader != collector.Account {
				continue
			}
			if _, readable, err := reader.view(bound, repo, session); err != nil || !readable {
				continue
			}
			named[index] = domain.PushCollectorSession{Provider: domain.ProviderClaude, SessionID: collector.Cloud.Transcript}
		}
		return named, nil
	})
	if err != nil {
		return
	}
	for index, session := range named {
		session := session
		view.Collectors[index].Session = &session
	}
}

var _ inbound.CollectorReports = (*Service)(nil)
