package systemmaintenance

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// DeletedStore deletes the content of deleted repositories (migration
// 0196) that somebody, or the end of the year, deleted for good, one bounded
// batch per call (outbound.DeletedRepositoryPurgeStore): a result without a
// repository means none is left to purge.
type DeletedStore interface {
	PurgeNextDeletedRepository(ctx context.Context, after string) (domain.DeletedRepositoryPurge, error)
}

// DeletionFinisher is a DeletedStore that ends a deletion once its
// repositories hold nothing any more (outbound.DeletedRepositoryPurgeStore):
// "" means none is ready.
type DeletionFinisher interface {
	FinishDeletion(ctx context.Context) (string, error)
}

// DeletedAuditSinkDropper is a DeletedStore that also deletes the audit
// sinks of deleted enterprises once their outbox is delivered
// (outbound.DeletedRepositoryPurgeStore).
type DeletedAuditSinkDropper interface {
	DropDeletedEnterpriseAuditSinks(ctx context.Context, now time.Time) (int, error)
}

// DeletedAuditEraser is a DeletedStore that also erases the audit logs of
// organizations and enterprises a year after they were deleted for good, a
// batch per call (outbound.DeletedRepositoryPurgeStore): 0 means none is left
// for now.
type DeletedAuditEraser interface {
	EraseDeletedAudit(ctx context.Context) (int, error)
}

type DeletedConfig struct {
	Profile Profile
	Store   DeletedStore
	// Pause is the wait between two batches; zero means deletedPause.
	Pause time.Duration
}

// Deleted purges what deleted repositories held, a batch at a time with a
// pause between batches, so that uploads to the same space never wait long
// on its storage row.
type Deleted struct {
	store DeletedStore
	pause time.Duration
}

// One tick of the purge of deleted repositories runs batches until none is
// left or deletedBudget is spent, pausing deletedPause after each; one batch
// gets at most deletedBatch.
const (
	deletedBudget = 45 * time.Second
	deletedBatch  = 10 * time.Second
	deletedPause  = 250 * time.Millisecond
)

func NewDeleted(config DeletedConfig) (*Deleted, error) {
	if !validProfile(config.Profile) || (config.Store != nil && !present(config.Store)) || config.Pause < 0 {
		return nil, domain.ErrValidation
	}
	pause := config.Pause
	if pause == 0 {
		pause = deletedPause
	}
	return &Deleted{store: config.Store, pause: pause}, nil
}

// Process runs batches of the purge, repository by repository in identifier
// order, until none is left for now or the budget is spent, and then drops
// the audit sinks of deleted enterprises that have delivered everything, and
// erases the audit logs whose year is over. A
// repository whose batch fails is left to the next tick, and does not stop
// the ones after it; the errors are returned with the count of batches run.
func (worker *Deleted) Process(ctx context.Context) (int, error) {
	if worker.store == nil {
		return 0, nil
	}
	tick, cancel := context.WithTimeout(ctx, deletedBudget)
	defer cancel()
	var failures []error
	after, batches := "", 0
	for tick.Err() == nil {
		batch, done := context.WithTimeout(tick, deletedBatch)
		purge, err := worker.store.PurgeNextDeletedRepository(batch, after)
		done()
		if err != nil {
			failures = append(failures, err)
			if purge.Repository == "" || purge.Repository <= after {
				break
			}
			after = purge.Repository
			continue
		}
		if purge.Repository == "" {
			break
		}
		batches++
		if purge.Purged {
			log.Printf("deleted repositories: repository %s, deleted %s, holds nothing any more", purge.Repository, purge.DeletedAt.Format(time.RFC3339))
		}
		select {
		case <-tick.Done():
		case <-time.After(worker.pause):
		}
	}
	if err := worker.finish(ctx); err != nil && ctx.Err() == nil {
		failures = append(failures, err)
	}
	if ctx.Err() == nil {
		if err := worker.dropAuditSinks(ctx); err != nil {
			failures = append(failures, err)
		}
	}
	if err := worker.eraseAudit(ctx); err != nil && ctx.Err() == nil {
		failures = append(failures, err)
	}
	return batches, errors.Join(failures...)
}

// deletionsPerTick is how many deletions one tick ends at most.
const deletionsPerTick = 100

// finish ends the deletions whose content is gone, when the store can.
func (worker *Deleted) finish(ctx context.Context) error {
	finisher, ok := worker.store.(DeletionFinisher)
	if !ok {
		return nil
	}
	for range deletionsPerTick {
		id, err := finisher.FinishDeletion(ctx)
		if err != nil || id == "" {
			return err
		}
		log.Printf("deletions: %s is deleted for good", id)
	}
	return nil
}

// dropAuditSinks deletes the audit sinks of deleted enterprises that have
// delivered everything, when the store can.
func (worker *Deleted) dropAuditSinks(ctx context.Context) error {
	dropper, ok := worker.store.(DeletedAuditSinkDropper)
	if !ok {
		return nil
	}
	dropped, err := dropper.DropDeletedEnterpriseAuditSinks(ctx, time.Now().UTC())
	if dropped > 0 {
		log.Printf("deleted enterprises: dropped %d audit sink(s) and their secrets once their outbox was delivered", dropped)
	}
	return err
}

// auditBatchesPerTick is how many batches of audit events one tick erases at
// most.
const auditBatchesPerTick = 20

// eraseAudit erases the audit logs of what was deleted for good more than a
// year ago, when the store can. Its log names nothing: that is over as well.
func (worker *Deleted) eraseAudit(ctx context.Context) error {
	eraser, ok := worker.store.(DeletedAuditEraser)
	if !ok {
		return nil
	}
	total := 0
	defer func() {
		if total > 0 {
			log.Printf("deleted organizations and enterprises: erased %d audit event(s), a year after they were deleted for good", total)
		}
	}()
	for range auditBatchesPerTick {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		batch, done := context.WithTimeout(ctx, deletedBatch)
		erased, err := eraser.EraseDeletedAudit(batch)
		done()
		if err != nil || erased == 0 {
			return err
		}
		total += erased
	}
	return nil
}

// Run purges once a minute.
func (worker *Deleted) Run(ctx context.Context) {
	if worker.store == nil {
		return
	}
	everyMinute(ctx, func() {
		if _, err := worker.Process(ctx); err != nil && ctx.Err() == nil {
			log.Printf("deleted repository purge failed: %v", err)
		}
	})
}
