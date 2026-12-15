package systemmaintenance

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type Profile string

const (
	Compatibility Profile = "compatibility"
	Complete      Profile = "complete"
)

type RuntimeStore interface {
	PruneRuntimeState(context.Context, time.Time) error
}

type StorageStore interface {
	ReconcileNextStorageUsage(context.Context) (bool, error)
}

// StorageMeasureStore measures, once, the spaces and repositories that
// migration 0179 left unmeasured. MeasureNextStorage measures one in its own
// transaction and says which kind it was ("space" or "repository"), or ""
// when none is left; the store records the progress, so a restart resumes.
type StorageMeasureStore interface {
	MeasureNextStorage(context.Context) (string, error)
	UnmeasuredStorage(context.Context) (int64, error)
}

// ChunkStore removes document chunks no stored manifest or pending
// finalization job names, or with domain.DocChunkCleanupReport only reports
// what it would remove. One call visits at most one repository; a result
// without a repository means nothing is left to visit for now.
type ChunkStore interface {
	SweepNextDocChunks(context.Context, domain.DocChunkCleanup) (domain.DocChunkSweep, error)
}

// ReplacedStore deletes the session reports kept after a replacement that
// dropped records (domain.AnchoredReplacedReport) once the retention period
// of their repository has ended, with every conversation document only they
// named; a repository with no period keeps every report. One call handles
// the first repository after the one given, in identifier order, that holds a
// kept report past its repository's retention period at that time; a result
// without a repository means there is none. A call that fails names the repository it failed in
// when it got as far as choosing one.
type ReplacedStore interface {
	PurgeNextReplacedAnchoredReports(ctx context.Context, now time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error)
}

type RuntimeConfig struct {
	Profile Profile
	Store   RuntimeStore
}

type StorageConfig struct {
	Profile Profile
	Store   StorageStore
}

type ChunksConfig struct {
	Profile Profile
	Store   ChunkStore
	// Cleanup is what the worker may do (CXT_CHUNK_CLEANUP). The zero value
	// is the default, report.
	Cleanup domain.DocChunkCleanup
}

type ReplacedConfig struct {
	Profile Profile
	Store   ReplacedStore
}

type Runtime struct {
	store RuntimeStore
}

type Storage struct {
	store   StorageStore
	measure StorageMeasureStore
	// pending is what the first measurement had left at the last look, or -1
	// before the first look.
	pending int64
}

type Chunks struct {
	store   ChunkStore
	cleanup domain.DocChunkCleanup
}

// Replaced deletes the replaced session reports past their retention.
type Replaced struct {
	store ReplacedStore
}

func NewRuntime(config RuntimeConfig) (*Runtime, error) {
	if !validProfile(config.Profile) || ((config.Store != nil || config.Profile == Complete) && !present(config.Store)) {
		return nil, domain.ErrValidation
	}
	return &Runtime{store: config.Store}, nil
}

func NewStorage(config StorageConfig) (*Storage, error) {
	if !validProfile(config.Profile) || ((config.Store != nil || config.Profile == Complete) && !present(config.Store)) {
		return nil, domain.ErrValidation
	}
	measure, _ := config.Store.(StorageMeasureStore)
	return &Storage{store: config.Store, measure: measure, pending: -1}, nil
}

func NewChunks(config ChunksConfig) (*Chunks, error) {
	if !validProfile(config.Profile) || ((config.Store != nil || config.Profile == Complete) && !present(config.Store)) {
		return nil, domain.ErrValidation
	}
	cleanup, err := domain.ParseDocChunkCleanup(string(config.Cleanup))
	if err != nil {
		return nil, err
	}
	return &Chunks{store: config.Store, cleanup: cleanup}, nil
}

func NewReplaced(config ReplacedConfig) (*Replaced, error) {
	if !validProfile(config.Profile) || ((config.Store != nil || config.Profile == Complete) && !present(config.Store)) {
		return nil, domain.ErrValidation
	}
	return &Replaced{store: config.Store}, nil
}

func validProfile(profile Profile) bool {
	return profile == Compatibility || profile == Complete
}

func present(dependency any) bool {
	if dependency == nil {
		return false
	}
	switch reflected := reflect.ValueOf(dependency); reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return !reflected.IsNil()
	}
	return true
}

func (worker *Runtime) Process(ctx context.Context) error {
	if worker.store == nil {
		return nil
	}
	prune, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return worker.store.PruneRuntimeState(prune, time.Now().UTC())
}

func (worker *Runtime) Run(ctx context.Context) {
	if worker.store == nil {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := worker.Process(ctx); err != nil && ctx.Err() == nil {
				log.Printf("runtime state cleanup: %v", err)
			}
		}
	}
}

// The first measurement runs slowly, so that a small database keeps serving
// the API: one space or repository per transaction, a pause between them,
// and at most measureBudget of each minute's tick.
const (
	measureBudget = 20 * time.Second
	measureCall   = 5 * time.Minute
	measurePause  = 250 * time.Millisecond
)

// measureAlertFailures is how many failed first measurements of one space
// or repository the operator is told about, once.
const measureAlertFailures = 5

// Measure measures spaces and repositories that migration 0179 left
// unmeasured, until none is due, or the tick's budget is spent, and logs its
// progress and when it is done. A space or repository whose measurement
// fails waits before it is tried again, and the others go on; past
// measureAlertFailures failures the operator is told. It reports how many it
// measured in this tick.
func (worker *Storage) Measure(ctx context.Context) (int, error) {
	if worker.measure == nil || worker.pending == 0 {
		return 0, nil
	}
	if worker.pending < 0 {
		left, err := worker.measure.UnmeasuredStorage(ctx)
		if err != nil {
			return 0, err
		}
		if left == 0 {
			worker.pending = 0
			return 0, nil
		}
		log.Printf("storage: first measurement: %d spaces and repositories to measure", left)
		worker.pending = left
	}
	started := time.Now()
	spaces, repositories := 0, 0
	var failures []error
	var alerts []string
	pause := func() {
		select {
		case <-ctx.Done():
		case <-time.After(measurePause):
		}
	}
	for time.Since(started) < measureBudget && ctx.Err() == nil {
		call, cancel := context.WithTimeout(ctx, measureCall)
		kind, err := worker.measure.MeasureNextStorage(call)
		cancel()
		var failed *domain.StorageMeasureError
		if errors.As(err, &failed) {
			// That one waits; the others go on, as slowly as after a
			// measurement.
			if failed.Failures == measureAlertFailures {
				alerts = append(alerts, failed.Kind+" "+failed.ID)
			}
			failures = append(failures, err)
			pause()
			continue
		}
		if err != nil {
			failures = append(failures, err)
			break
		}
		if kind == "" {
			break
		}
		if kind == "space" {
			spaces++
		} else {
			repositories++
		}
		pause()
	}
	// One line for the tick's failures, and one alert.
	if len(failures) > 0 {
		log.Printf("storage: first measurement: %d failed in this tick, each tried again later; the first: %v", len(failures), failures[0])
	}
	if len(alerts) > 0 {
		log.Printf("storage: operator alert: the first measurement failed %d times of %s; each is tried again at most every six hours", measureAlertFailures, strings.Join(alerts, ", "))
	}
	left, err := worker.measure.UnmeasuredStorage(ctx)
	if err != nil {
		return spaces + repositories, errors.Join(append(failures, err)...)
	}
	worker.pending = left
	if spaces+repositories > 0 {
		log.Printf("storage: first measurement: measured %d spaces and %d repositories, %d left", spaces, repositories, left)
	}
	if left == 0 {
		log.Printf("storage: first measurement done: every space and repository is measured")
	}
	return spaces + repositories, errors.Join(failures...)
}

func (worker *Storage) Process(ctx context.Context) (int, error) {
	if worker.store == nil {
		return 0, nil
	}
	// The daily reconciliation waits while the first measurement has work
	// to do; once what is left is only waiting after failures, or none is
	// left, it goes on.
	measured, err := worker.Measure(ctx)
	if measured > 0 {
		return 0, err
	}
	if err != nil {
		log.Printf("storage reconciliation: first measurement: %v", err)
	}
	for processed := 0; processed < 8; processed++ {
		call, cancel := context.WithTimeout(ctx, 30*time.Second)
		did, err := worker.store.ReconcileNextStorageUsage(call)
		cancel()
		if err != nil {
			return processed, err
		}
		if !did {
			return processed, nil
		}
	}
	return 8, nil
}

func (worker *Storage) Run(ctx context.Context) {
	if worker.store == nil {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := worker.Process(ctx); err != nil {
				log.Printf("storage reconciliation failed: %v", err)
			}
		}
	}
}

// One tick of the chunk cleanup visits at most chunkVisits repositories and
// ends when chunkBudget is spent. A single repository gets at most chunkVisit,
// so one slow repository cannot use up the tick.
const (
	chunkVisits = 16
	chunkBudget = 45 * time.Second
	chunkVisit  = 20 * time.Second
)

// Process visits repositories until the store has none left for now, the
// visit limit is reached or the budget is spent. A repository that cannot be
// swept does not stop the others; its error is returned with the count of
// repositories visited. With cleanup off it does nothing.
func (worker *Chunks) Process(ctx context.Context) (int, error) {
	if worker.store == nil || worker.cleanup == domain.DocChunkCleanupOff {
		return 0, nil
	}
	tick, cancel := context.WithTimeout(ctx, chunkBudget)
	defer cancel()
	var failures []error
	for visited := 0; visited < chunkVisits; visited++ {
		visit, done := context.WithTimeout(tick, chunkVisit)
		sweep, err := worker.store.SweepNextDocChunks(visit, worker.cleanup)
		done()
		if err != nil {
			if tick.Err() != nil {
				return visited, errors.Join(append(failures, err)...)
			}
			failures = append(failures, err)
			continue
		}
		if sweep.Repo == "" {
			return visited, errors.Join(failures...)
		}
		if sweep.Listing {
			// A repository whose documents one visit cannot list is listed
			// over several; say how far it got.
			log.Printf("chunk cleanup: repository %s: listed %d stored document(s) so far and read %d; the listing goes on in the next visit, and the orphans are listed once it is done",
				sweep.Repo, sweep.Listed, sweep.Read)
		} else if sweep.Unread > 0 {
			// A repository with more documents than one visit can read is
			// read over several; say how far it got.
			log.Printf("chunk cleanup: repository %s: read %d stored document(s), %d left to read; its orphans are listed once every document is read",
				sweep.Repo, sweep.Read, sweep.Unread)
		}
		if worker.cleanup == domain.DocChunkCleanupReport {
			if sweep.Removed > 0 || sweep.Bodies > 0 || sweep.Bytes > 0 {
				failures = append(failures, fmt.Errorf("repository %s: %w: chunk cleanup deleted %d chunk grant(s) in report mode", sweep.Repo, domain.ErrIntegrity, sweep.Removed))
			}
			if sweep.WouldRemove > 0 || sweep.Deferred > 0 {
				log.Printf("chunk cleanup report: repository %s: would remove %d orphan chunk(s), freeing %d stored byte(s) in %d chunk bodies; %d left for a later visit, %d waiting for the grace period, %d not tracked yet; nothing was deleted",
					sweep.Repo, sweep.WouldRemove, sweep.WouldFreeBytes, sweep.WouldFreeBodies, sweep.Deferred, sweep.Waiting-sweep.Untracked, sweep.Untracked)
			}
			continue
		}
		if sweep.Removed > 0 || sweep.Deferred > 0 {
			log.Printf("chunk cleanup: repository %s: removed %d orphan chunk(s), freed %d stored byte(s) in %d chunk bodies; %d left for a later visit, %d waiting for the grace period, %d not tracked yet",
				sweep.Repo, sweep.Removed, sweep.Bytes, sweep.Bodies, sweep.Deferred, sweep.Waiting-sweep.Untracked, sweep.Untracked)
		}
	}
	return chunkVisits, errors.Join(failures...)
}

// Run logs once at start what the cleanup may do, so that the log of every
// process says which mode it got; with cleanup off it then returns.
func (worker *Chunks) Run(ctx context.Context) {
	if worker.store == nil {
		return
	}
	switch worker.cleanup {
	case domain.DocChunkCleanupOff:
		log.Print("chunk cleanup is off (CXT_CHUNK_CLEANUP=off): orphan document chunks are neither reported nor removed")
		return
	case domain.DocChunkCleanupReport:
		log.Print("chunk cleanup reports only (CXT_CHUNK_CLEANUP=report): it logs what it would remove and deletes nothing; set CXT_CHUNK_CLEANUP=delete to remove orphan chunks")
	case domain.DocChunkCleanupDelete:
		log.Print("chunk cleanup deletes (CXT_CHUNK_CLEANUP=delete): orphan document chunks are removed after their grace period; set CXT_CHUNK_CLEANUP=report or off and restart to stop")
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := worker.Process(ctx); err != nil && ctx.Err() == nil {
				log.Printf("chunk cleanup failed: %v", err)
			}
		}
	}
}

// One tick of the replaced report cleanup visits at most replacedVisits
// repositories and ends when replacedBudget is spent; one repository gets at
// most replacedVisit.
const (
	replacedVisits = 16
	replacedBudget = 45 * time.Second
	replacedVisit  = 20 * time.Second
)

// Process deletes, repository by repository in identifier order, the
// replaced session reports past their retention and the documents only they
// named, until none is left for now, the visit limit is reached or the budget
// is spent. A repository with more than one call deletes is visited again;
// one that fails does not stop the ones after it, and its error is returned
// with the count of repositories visited. The time it gives the store is the
// current UTC time.
func (worker *Replaced) Process(ctx context.Context) (int, error) {
	if worker.store == nil {
		return 0, nil
	}
	tick, cancel := context.WithTimeout(ctx, replacedBudget)
	defer cancel()
	var failures []error
	var after domain.ContentHash
	for visited := 0; visited < replacedVisits; visited++ {
		visit, done := context.WithTimeout(tick, replacedVisit)
		purge, err := worker.store.PurgeNextReplacedAnchoredReports(visit, time.Now().UTC(), after)
		done()
		if err != nil {
			failures = append(failures, err)
			if tick.Err() != nil || purge.Repo == "" || purge.Repo <= after {
				return visited, errors.Join(failures...)
			}
			after = purge.Repo
			continue
		}
		if purge.Repo == "" {
			return visited, errors.Join(failures...)
		}
		log.Printf("replaced session reports: repository %s: deleted %d kept report(s) past their retention and %d conversation document(s) only they named",
			purge.Repo, purge.Reports, purge.Documents)
		if !purge.Left {
			after = purge.Repo
		}
	}
	return replacedVisits, errors.Join(failures...)
}

// replacedSettle is how many sessions with reports kept before migration 0195
// one tick settles, so that what only they hold stops counting toward
// storage.
const replacedSettle = 16

// KeptStorageSettler is a ReplacedStore that also leaves what kept reports
// alone hold out of storage (outbound.KeptStorageStore).
type KeptStorageSettler interface {
	SettleNextKeptStorage(ctx context.Context, limit int) (int, error)
}

// settle settles at most replacedSettle sessions whose kept reports were
// never looked at, when the store can.
func (worker *Replaced) settle(ctx context.Context) error {
	settler, ok := worker.store.(KeptStorageSettler)
	if !ok {
		return nil
	}
	settled, err := settler.SettleNextKeptStorage(ctx, replacedSettle)
	if settled > 0 {
		log.Printf("replaced session reports: what only the kept reports of %d session(s) hold no longer counts toward storage", settled)
	}
	return err
}

// Run deletes what is past its retention once a minute.
func (worker *Replaced) Run(ctx context.Context) {
	if worker.store == nil {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := worker.Process(ctx); err != nil && ctx.Err() == nil {
				log.Printf("replaced session report cleanup failed: %v", err)
			}
			if err := worker.settle(ctx); err != nil && ctx.Err() == nil {
				log.Printf("replaced session report storage settling failed: %v", err)
			}
		}
	}
}
