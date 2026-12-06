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
		return struct{}{}, store.PutCollectorReport(bound, repo, collector, claims)
	})
	return err
}

// collectorByID finds a collector of the repository by the ID readers are
// told.
func collectorByID(ctx context.Context, store outbound.CollectorStore, repo domain.ContentHash, id string) (domain.ReportedCollector, error) {
	collectors, err := store.ListReportedCollectors(ctx, repo)
	if err != nil {
		return domain.ReportedCollector{}, err
	}
	for _, collector := range collectors {
		if collector.ID() == id {
			return collector, nil
		}
	}
	return domain.ReportedCollector{}, domain.ErrNotFound
}

var errCollectorNotOwn = errors.New("collector of another account")

// StopWaitingForCollector stops waiting for one collector in the repository:
// the pushes nobody claimed no longer wait for it. Its next report makes it
// waited for again. The collector's own account may stop, and so may whoever
// manages the repository. It is audited.
func (s *Service) StopWaitingForCollector(ctx context.Context, repo domain.ContentHash, id string) error {
	if err := validateHashes(repo); err != nil {
		return err
	}
	if !domain.ValidCollectorID(id) {
		return fmt.Errorf("%w: collector", domain.ErrValidation)
	}
	stop := func(bound context.Context, own bool) (struct{}, error) {
		store, err := s.collectorStore()
		if err != nil {
			return struct{}{}, err
		}
		actor, err := anchoredSessionActor(bound)
		if err != nil {
			return struct{}{}, err
		}
		collector, err := collectorByID(bound, store, repo, id)
		if own && (errors.Is(err, domain.ErrNotFound) || (err == nil && collector.Account != actor)) {
			// Whether the collector exists is not said to a caller whose it
			// is not before that caller is known to manage the repository.
			return struct{}{}, errCollectorNotOwn
		}
		if err != nil {
			return struct{}{}, err
		}
		if collector.StoppedAt != nil {
			return struct{}{}, nil
		}
		return struct{}{}, store.StopWaitingForCollector(bound, repo, collector.Account, collector.Machine, time.Now(), actor)
	}
	ctx = auditOperation(ctx, "collector.waiting_stopped")
	_, err := repositoryWrite(ctx, s, repo, func(bound context.Context) (struct{}, error) { return stop(bound, true) })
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
		collector, err := collectorByID(bound, store, repo, id)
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
const collectorSessionLimit = 50

// PushOrigins says where the newest pushes of the repository came from, to
// whoever may view it: the pushes collectors claimed and the pushes the
// server saw on the Git host.
func (s *Service) PushOrigins(ctx context.Context, repo domain.ContentHash) (domain.PushOriginView, error) {
	type read struct {
		view       domain.PushOriginView
		collectors []domain.ReportedCollector
		names      map[string]string
		reader     string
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
		if reader != "" {
			accounts := make([]string, 0, len(collectors))
			for _, collector := range collectors {
				accounts = append(accounts, collector.Account)
			}
			given, err := store.CollectorNames(bound, accounts)
			if err != nil {
				return read{}, err
			}
			for _, name := range given {
				names[domain.CollectorID(name.Account, name.Machine)] = name.Name
			}
		}
		view := domain.PushOriginView{Pushes: domain.PushOrigins(seen, claims, collectors, days, time.Now()), WaitDays: days}
		return read{view, collectors, names, reader}, nil
	})
	if err != nil {
		return domain.PushOriginView{}, err
	}
	accounts := map[string]struct{}{}
	for _, collector := range got.collectors {
		accounts[collector.Account] = struct{}{}
	}
	got.view.Collectors = domain.PushCollectors(got.collectors, got.reader, s.anchoredAccountNames(ctx, accounts), got.names)
	if got.reader != "" {
		s.nameCloudCollectors(ctx, repo, got.collectors, got.view)
	}
	return got.view, nil
}

// nameCloudCollectors gives each collector of a cloud session that the
// answer names the session it ran in, when that session is uploaded in the
// repository by the collector's own account and the reader may read it: the
// reader's view names the collector by the session's title.
func (s *Service) nameCloudCollectors(ctx context.Context, repo domain.ContentHash, collectors []domain.ReportedCollector, view domain.PushOriginView) {
	named := map[int]bool{}
	for _, push := range view.Pushes {
		if push.Collector != nil {
			named[*push.Collector] = true
		}
		for _, index := range append(append([]int{}, push.Waiting...), push.Silent...) {
			named[index] = true
		}
	}
	looked := 0
	for index, collector := range collectors {
		if !named[index] || collector.Cloud == nil || collector.Cloud.Transcript == "" || index >= len(view.Collectors) {
			continue
		}
		if looked++; looked > collectorSessionLimit {
			return
		}
		session, err := s.GetAnchoredSession(ctx, repo, domain.ProviderClaude, collector.Cloud.Transcript)
		if err != nil || session.Uploader != collector.Account {
			continue
		}
		view.Collectors[index].Session = &domain.PushCollectorSession{Provider: domain.ProviderClaude, SessionID: collector.Cloud.Transcript}
	}
}

var _ inbound.CollectorReports = (*Service)(nil)
