package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// An enterprise's retention period for session content: its owners set a
// whole number of days, and a worker removes the sessions of the
// repositories of the enterprise's organizations that were last uploaded
// longer ago, as a removal from the server does, and the reports kept after
// a replacement that were replaced longer ago. A period that deletes more
// than the one in place waits domain.RetentionGrace before it deletes, and
// is saved only with the owner's confirmation; a legal hold on a repository
// keeps everything in it. Each change, each hold and each run that deleted
// something is in the enterprise's audit log, by counts and identifiers.

// retentionRepositoriesShown is how many repositories the settings page
// lists, with their holds.
const retentionRepositoriesShown = 200

func (s *IdentityService) retentionStore() (outbound.EnterpriseRetentionStore, error) {
	st, ok := s.repositories.(outbound.EnterpriseRetentionStore)
	if _, transactional := s.repositories.(outbound.IdentityTransactions); !ok || !transactional {
		return nil, domain.ErrRetentionUnavailable
	}
	return st, nil
}

func retentionView(policy domain.EnterpriseRetention, repositories []domain.RetentionRepository, more bool) domain.RetentionView {
	view := domain.RetentionView{Available: true, Repositories: repositories, More: more}
	if policy.Revision == "" {
		return view
	}
	effective, set := policy.EffectiveAt, policy.SetAt
	view.Configured, view.Revision, view.Days, view.PreviousDays = true, policy.Revision, policy.Days, policy.PreviousDays
	view.EffectiveAt, view.SetAt = &effective, &set
	view.LastRunAt, view.LastSessions, view.LastReports, view.LastFailed = policy.LastRunAt, policy.LastRunSessions, policy.LastRunReports, policy.LastRunFailed
	return view
}

func (s *IdentityService) loadRetentionView(ctx context.Context, st outbound.EnterpriseRetentionStore, id string) (domain.RetentionView, error) {
	policy, err := st.GetEnterpriseRetention(ctx, id)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.RetentionView{}, err
	}
	repositories, more, err := st.ListRetentionRepositories(ctx, id, retentionRepositoriesShown)
	if err != nil {
		return domain.RetentionView{}, err
	}
	return retentionView(policy, repositories, more), nil
}

// GetRetentionView answers the enterprise's retention period, its last run
// and its repositories with their holds, to its owners and admins. A server
// that cannot keep a period answers Available false.
func (s *IdentityService) GetRetentionView(ctx context.Context, actor, id string) (domain.RetentionView, error) {
	role, ok := s.EnterpriseRoleOf(ctx, id, actor)
	if !ok || !role.AtLeast(domain.EnterpriseAdmin) {
		return domain.RetentionView{}, domain.ErrForbidden
	}
	st, err := s.retentionStore()
	if err != nil {
		return domain.RetentionView{Repositories: []domain.RetentionRepository{}}, nil
	}
	return s.loadRetentionView(ctx, st, id)
}

// retentionAsOf is when a period saved at now first deletes: now when it
// takes effect at once.
func retentionAsOf(next domain.EnterpriseRetention, now time.Time) time.Time {
	if next.EffectiveAt.After(now) {
		return next.EffectiveAt
	}
	return now
}

// PreviewRetention counts what saving days in place of the period that
// applies now would delete at its first run, to the enterprise's owners. It
// changes nothing.
func (s *IdentityService) PreviewRetention(ctx context.Context, actor, id string, days int) (domain.RetentionPreview, error) {
	if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
		return domain.RetentionPreview{}, err
	}
	if !domain.ValidRetentionDays(days) {
		return domain.RetentionPreview{}, fmt.Errorf("%w: the retention period is a whole number of days from %d to %d", domain.ErrValidation, domain.RetentionMinDays, domain.RetentionMaxDays)
	}
	st, err := s.retentionStore()
	if err != nil {
		return domain.RetentionPreview{}, err
	}
	current, err := st.GetEnterpriseRetention(ctx, id)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.RetentionPreview{}, err
	}
	now := time.Now().UTC()
	next, deletesMore := domain.NextEnterpriseRetention(current, id, actor, days, now)
	asOf := retentionAsOf(next, now)
	preview, err := st.PreviewEnterpriseRetention(ctx, id, domain.RetentionCutoff(asOf, days))
	if err != nil {
		return domain.RetentionPreview{}, err
	}
	preview.Days, preview.AsOf, preview.FirstDeletionAt, preview.DeletesMore = days, asOf, asOf, deletesMore
	return preview, nil
}

// SaveRetention sets the enterprise's retention period, for its owners. A
// period that deletes more than the one that applies now (a first one, or a
// shorter one) needs Confirm and the Enterprise plan, and deletes only after
// domain.RetentionGrace; a longer one, or the same, needs neither and takes
// effect at once. Revision is the period's current revision ("" for none):
// a stale editor is refused.
func (s *IdentityService) SaveRetention(ctx context.Context, actor, id string, in domain.RetentionInput) (domain.RetentionView, error) {
	if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
		return domain.RetentionView{}, err
	}
	if !domain.ValidRetentionDays(in.Days) {
		return domain.RetentionView{}, fmt.Errorf("%w: the retention period is a whole number of days from %d to %d", domain.ErrValidation, domain.RetentionMinDays, domain.RetentionMaxDays)
	}
	st, err := s.retentionStore()
	if err != nil {
		return domain.RetentionView{}, err
	}
	var view domain.RetentionView
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
			return err
		}
		current, err := st.GetEnterpriseRetention(ctx, id)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if current.Revision != in.Revision {
			return domain.ErrConflict
		}
		now := time.Now().UTC()
		next, deletesMore := domain.NextEnterpriseRetention(current, id, actor, in.Days, now)
		if deletesMore {
			if !in.Confirm {
				return domain.ErrRetentionConfirmationRequired
			}
			if err := s.requireEnterpriseSettings(ctx, id); err != nil {
				return err
			}
		}
		if err := st.PutEnterpriseRetention(ctx, next); err != nil {
			return err
		}
		target := fmt.Sprintf("days=%d previous_days=%d effective_at=%s", next.Days, next.PreviousDays, next.EffectiveAt.Format(time.RFC3339))
		if err := s.enterpriseAudit(ctx, id, actor, "enterprise.retention.set", target); err != nil {
			return err
		}
		view, err = s.loadRetentionView(ctx, st, id)
		return err
	})
	if err != nil {
		return domain.RetentionView{}, err
	}
	return view, nil
}

// RemoveRetention removes the enterprise's retention period, for its
// owners, whatever the plan: nothing more is deleted.
func (s *IdentityService) RemoveRetention(ctx context.Context, actor, id, revision string) error {
	if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
		return err
	}
	st, err := s.retentionStore()
	if err != nil {
		return err
	}
	return s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
			return err
		}
		current, err := st.GetEnterpriseRetention(ctx, id)
		if err != nil {
			return err
		}
		if current.Revision != revision {
			return domain.ErrConflict
		}
		if err := st.DeleteEnterpriseRetention(ctx, id); err != nil {
			return err
		}
		return s.enterpriseAudit(ctx, id, actor, "enterprise.retention.removed", current.Revision)
	})
}

// SetLegalHold places (held) or releases a legal hold on a repository of
// one of the enterprise's organizations, for the enterprise's owners,
// whatever the plan. While held, no retention deletes what the repository
// holds and no one removes a session of it. Placing a hold in place, or
// releasing none, changes nothing and records nothing.
func (s *IdentityService) SetLegalHold(ctx context.Context, actor, id, repositoryID string, held bool) (domain.RetentionView, error) {
	if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
		return domain.RetentionView{}, err
	}
	if err := domain.ValidateRepositoryID(repositoryID); err != nil {
		return domain.RetentionView{}, err
	}
	st, err := s.retentionStore()
	if err != nil {
		return domain.RetentionView{}, err
	}
	var view domain.RetentionView
	err = s.withIdentity(ctx, func(ctx context.Context) error {
		if err := s.requireEnterpriseOwner(ctx, actor, id); err != nil {
			return err
		}
		var changed bool
		var err error
		action := "enterprise.retention.hold_released"
		if held {
			action = "enterprise.retention.hold_placed"
			changed, err = st.PutRepositoryLegalHold(ctx, domain.RepositoryLegalHold{RepositoryID: repositoryID, EnterpriseID: id, HeldBy: actor, HeldAt: time.Now().UTC()})
		} else {
			changed, err = st.DeleteRepositoryLegalHold(ctx, id, repositoryID)
		}
		if err != nil {
			return err
		}
		if changed {
			if err := s.enterpriseAudit(ctx, id, actor, action, repositoryID); err != nil {
				return err
			}
		}
		view, err = s.loadRetentionView(ctx, st, id)
		return err
	})
	if err != nil {
		return domain.RetentionView{}, err
	}
	return view, nil
}

// The retention worker's limits: one run takes an enterprise's lease for
// retentionLease and stops after retentionRunSessions sessions,
// retentionRunReportRepos repositories' kept reports or retentionRunBudget,
// whichever comes first, in batches of retentionBatch with retentionPause
// between them; an enterprise with more left runs again after
// retentionAgain, one with none after retentionIdle, one whose run failed
// after retentionRetry.
const (
	retentionLease          = 10 * time.Minute
	retentionRunBudget      = 2 * time.Minute
	retentionRunSessions    = 500
	retentionRunReportRepos = 50
	retentionBatch          = 50
	retentionPause          = 250 * time.Millisecond
	retentionAgain          = time.Minute
	retentionIdle           = time.Hour
	retentionRetry          = 15 * time.Minute
	retentionTick           = time.Minute
	retentionRunsPerTick    = 10
)

// RetentionWorkerConfig is what the worker needs: the stores of the
// sessions, of their documents and of the repositories.
type RetentionWorkerConfig struct {
	Metadata     outbound.MetadataStore
	Blobs        outbound.BlobStore
	Repositories outbound.RepositoryStore
}

// RetentionWorker deletes the session content past the enterprises'
// retention periods. It runs where the other maintenance runs: in the API
// process without external workers, else in cxt-worker. Replicas share the
// work through a lease on each enterprise.
type RetentionWorker struct {
	store outbound.EnterpriseRetentionStore
	meta  outbound.MetadataStore
	blobs outbound.BlobStore
	work  *repositoryWork
	pause time.Duration
	now   func() time.Time
	// runSessions and batch are retentionRunSessions and retentionBatch,
	// which a test lowers.
	runSessions, batch int
}

// NewRetentionWorker answers the worker; on a store without retention
// periods (the development file store) it does nothing.
func NewRetentionWorker(config RetentionWorkerConfig) (*RetentionWorker, error) {
	if !rootAdapterPresent(config.Metadata) || config.Blobs != nil && !rootAdapterPresent(config.Blobs) || config.Repositories != nil && !rootAdapterPresent(config.Repositories) {
		return nil, domain.ErrValidation
	}
	worker := &RetentionWorker{meta: config.Metadata, blobs: config.Blobs, pause: retentionPause, now: func() time.Time { return time.Now().UTC() },
		runSessions: retentionRunSessions, batch: retentionBatch}
	store, ok := config.Metadata.(outbound.EnterpriseRetentionStore)
	_, sessions := config.Metadata.(outbound.AnchoredSessionStore)
	if !ok || !sessions || config.Blobs == nil {
		return worker, nil
	}
	worker.store = store
	worker.work = newRepositoryWork(config.Metadata, config.Repositories, ReadDocumentIdentities(config.Metadata, config.Blobs))
	return worker, nil
}

// workerContext is the system actor's context for repository writes.
func (w *RetentionWorker) workerContext(ctx context.Context) context.Context {
	ctx = inbound.WithSystemActor(ctx)
	return outbound.WithDocumentIdentityCompatibility(inbound.WithDocumentIdentities(ctx, w.work.supported), w.work.supported, w.work.supported)
}

// Process runs the due enterprises' runs, at most retentionRunsPerTick, and
// says how many ran.
func (w *RetentionWorker) Process(ctx context.Context) (int, error) {
	if w == nil || w.store == nil {
		return 0, nil
	}
	var failures []error
	runs := 0
	for runs < retentionRunsPerTick && ctx.Err() == nil {
		policy, err := w.store.ClaimEnterpriseRetentionRun(ctx, w.now(), retentionLease)
		if errors.Is(err, domain.ErrNotFound) {
			break
		}
		if err != nil {
			failures = append(failures, err)
			break
		}
		runs++
		if err := w.run(ctx, policy); err != nil {
			failures = append(failures, err)
		}
	}
	return runs, errors.Join(failures...)
}

// run deletes, for one enterprise whose lease it holds, what is past the
// period that applies now, within the run's limits, and finishes the run.
func (w *RetentionWorker) run(ctx context.Context, policy domain.EnterpriseRetention) error {
	started := w.now()
	days := policy.DaysAt(started)
	result := domain.RetentionRun{Days: days}
	if days == 0 {
		return w.store.FinishEnterpriseRetentionRun(ctx, policy.EnterpriseID, result, started, policy.EffectiveAt)
	}
	cutoff := domain.RetentionCutoff(started, days)
	budget, cancel := context.WithTimeout(ctx, retentionRunBudget)
	defer cancel()
	repositories := map[string]bool{}
	skipped := map[string]bool{}
	var failures []error
	for result.Sessions+result.Failed < w.runSessions && budget.Err() == nil {
		// The sessions left or failed in this run are listed again; the
		// batch grows by as many, so that they hold up no other.
		limit := w.batch + len(skipped)
		targets, err := w.store.ListEnterpriseRetentionTargets(budget, policy.EnterpriseID, cutoff, limit)
		if err != nil {
			failures = append(failures, err)
			break
		}
		fresh := 0
		for _, target := range targets {
			key := string(target.Repo) + "/" + string(target.Provider) + "/" + target.SessionID
			if skipped[key] {
				continue
			}
			if result.Sessions+result.Failed >= w.runSessions || budget.Err() != nil {
				result.More = true
				break
			}
			fresh++
			removed, err := w.removeSession(budget, target, cutoff, started)
			switch {
			case err != nil:
				// A session that cannot be removed is left to the next run
				// and does not stop the others.
				result.Failed++
				skipped[key] = true
				failures = append(failures, fmt.Errorf("repository %s, session %s/%s: %w", target.RepositoryID, target.Provider, target.SessionID, err))
			case removed:
				result.Sessions++
				repositories[string(target.Repo)] = true
			default:
				skipped[key] = true
			}
		}
		if fresh == 0 || len(targets) < limit {
			break
		}
		select {
		case <-budget.Done():
		case <-time.After(w.pause):
		}
	}
	if result.Sessions+result.Failed >= w.runSessions {
		result.More = true
	}
	// The kept reports replaced before the cutoff, of the sessions that stay.
	if budget.Err() == nil {
		repos, err := w.store.ListEnterpriseRetentionReportRepos(budget, policy.EnterpriseID, cutoff, retentionRunReportRepos)
		if err != nil {
			failures = append(failures, err)
		}
		for _, repo := range repos {
			if budget.Err() != nil {
				result.More = true
				break
			}
			purge, err := w.store.PurgeRetainedReplacedReports(budget, repo, cutoff)
			if err != nil {
				result.Failed++
				failures = append(failures, fmt.Errorf("kept reports of %s: %w", repo, err))
				continue
			}
			result.Reports += purge.Reports
			if purge.Reports > 0 || purge.Documents > 0 {
				repositories[string(repo)] = true
			}
			result.More = result.More || purge.Left
		}
		result.More = result.More || len(repos) == retentionRunReportRepos
	} else {
		result.More = true
	}
	result.Repositories = len(repositories)
	finished := w.now()
	next := finished.Add(retentionIdle)
	switch {
	case result.Failed > 0 || len(failures) > 0:
		next = finished.Add(retentionRetry)
	case result.More:
		next = finished.Add(retentionAgain)
	}
	// The run is finished even when ctx ended, so that its lease does not
	// hold the enterprise until it expires.
	finish, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	if err := w.store.FinishEnterpriseRetentionRun(finish, policy.EnterpriseID, result, finished, next); err != nil {
		failures = append(failures, err)
	}
	if result.Sessions+result.Reports+result.Failed > 0 {
		log.Printf("enterprise retention: enterprise %s, %d days: removed %d session(s) and %d kept report(s) in %d repositories, %d failed",
			policy.EnterpriseID, days, result.Sessions, result.Reports, result.Repositories, result.Failed)
	}
	return errors.Join(failures...)
}

// removeSession removes one session past the cutoff, in its repository's
// transaction, as a removal from the server does, remembered with the system
// as its remover. A session uploaded again since it was listed, one already
// gone, and one in a repository held since are left; it says whether it
// removed the session.
func (w *RetentionWorker) removeSession(ctx context.Context, target domain.RetentionTarget, cutoff, now time.Time) (bool, error) {
	sessions, _ := w.meta.(outbound.AnchoredSessionStore)
	return repositoryWriteWithWork(w.workerContext(ctx), w.work, target.Repo, func(bound context.Context) (bool, error) {
		held, err := w.store.ContentUnderLegalHold(bound, target.Repo)
		if err != nil || held {
			return false, err
		}
		session, err := sessions.GetAnchoredSession(bound, target.Repo, target.Provider, target.SessionID)
		if errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !session.UpdatedAt.Before(cutoff) {
			return false, nil
		}
		if _, err := removeAnchoredSessions(bound, w.meta, w.blobs, target.Repo, []domain.AnchoredSession{session}, domain.RetentionSystemActor, now); err != nil {
			return false, err
		}
		return true, nil
	})
}

// Run runs the due runs once a minute until ctx ends.
func (w *RetentionWorker) Run(ctx context.Context) {
	if w == nil || w.store == nil {
		return
	}
	ticker := time.NewTicker(retentionTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := w.Process(ctx); err != nil && ctx.Err() == nil {
				log.Printf("enterprise retention failed: %v", err)
			}
		}
	}
}
