package systemmaintenance_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app/systemmaintenance"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type deletedStore struct {
	purge  func(ctx context.Context, after string) (domain.DeletedRepositoryPurge, error)
	afters []string
}

func (store *deletedStore) PurgeNextDeletedRepository(ctx context.Context, after string) (domain.DeletedRepositoryPurge, error) {
	store.afters = append(store.afters, after)
	return store.purge(ctx, after)
}

// deletedSinkStore can also drop the audit sinks of deleted enterprises.
type deletedSinkStore struct {
	deletedStore
	drop  func(ctx context.Context, now time.Time) (int, error)
	drops int
}

func (store *deletedSinkStore) DropDeletedEnterpriseAuditSinks(ctx context.Context, now time.Time) (int, error) {
	store.drops++
	return store.drop(ctx, now)
}

type nilDeletedFunction func(context.Context, string) (domain.DeletedRepositoryPurge, error)

func (store nilDeletedFunction) PurgeNextDeletedRepository(ctx context.Context, after string) (domain.DeletedRepositoryPurge, error) {
	return store(ctx, after)
}

func requireDeleted(test *testing.T, store systemmaintenance.DeletedStore) *systemmaintenance.Deleted {
	test.Helper()
	worker, err := systemmaintenance.NewDeleted(systemmaintenance.DeletedConfig{Profile: systemmaintenance.Complete, Store: store})
	if err != nil {
		test.Fatal(err)
	}
	return worker
}

// tombstones answers like the store does: the first deleted repository after
// the one given whose content is not purged yet, one batch per call, purged
// on its last batch.
func tombstones(batches map[string]int) func(context.Context, string) (domain.DeletedRepositoryPurge, error) {
	return func(_ context.Context, after string) (domain.DeletedRepositoryPurge, error) {
		next := ""
		for repository, left := range batches {
			if left > 0 && repository > after && (next == "" || repository < next) {
				next = repository
			}
		}
		if next == "" {
			return domain.DeletedRepositoryPurge{}, nil
		}
		batches[next]--
		purged := batches[next] == 0
		return domain.DeletedRepositoryPurge{Repository: next, Grants: 200, Purged: purged, Left: !purged,
			DeletedAt: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)}, nil
	}
}

func TestDeletedConstructorValidatesProfilesStoresAndPause(test *testing.T) {
	var absent *deletedStore
	var absentFunction nilDeletedFunction
	for _, fixture := range []struct {
		name    string
		profile systemmaintenance.Profile
		store   systemmaintenance.DeletedStore
		pause   time.Duration
		invalid bool
	}{
		{name: "compatibility-unsupported", profile: systemmaintenance.Compatibility},
		{name: "compatibility-supported", profile: systemmaintenance.Compatibility, store: &deletedStore{}},
		{name: "complete-supported", profile: systemmaintenance.Complete, store: &deletedStore{}},
		{name: "complete-with-pause", profile: systemmaintenance.Complete, store: &deletedStore{}, pause: time.Second},
		// A store that cannot delete repositories has nothing to purge.
		{name: "complete-without-store", profile: systemmaintenance.Complete},
		{name: "complete-typed-nil", profile: systemmaintenance.Complete, store: absent, invalid: true},
		{name: "complete-nil-function", profile: systemmaintenance.Complete, store: absentFunction, invalid: true},
		{name: "negative-pause", profile: systemmaintenance.Complete, store: &deletedStore{}, pause: -time.Second, invalid: true},
		{name: "empty-profile", store: &deletedStore{}, invalid: true},
		{name: "unknown-profile", profile: "unknown", store: &deletedStore{}, invalid: true},
	} {
		test.Run(fixture.name, func(test *testing.T) {
			worker, err := systemmaintenance.NewDeleted(systemmaintenance.DeletedConfig{Profile: fixture.profile, Store: fixture.store, Pause: fixture.pause})
			if fixture.invalid {
				if worker != nil || !errors.Is(err, domain.ErrValidation) {
					test.Fatal("invalid configuration was accepted", worker, err)
				}
				return
			}
			if worker == nil || err != nil {
				test.Fatal("supported configuration was rejected", worker, err)
			}
		})
	}
}

func TestDeletedWithoutStoreIsANoOp(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		worker, err := systemmaintenance.NewDeleted(systemmaintenance.DeletedConfig{Profile: systemmaintenance.Compatibility})
		if err != nil {
			test.Fatal(err)
		}
		started := time.Now()
		if batches, err := worker.Process(context.Background()); batches != 0 || err != nil {
			test.Fatal("the purge without a store did work", batches, err)
		}
		worker.Run(context.Background())
		if time.Since(started) != 0 {
			test.Fatal("the purge without a store waited", time.Since(started))
		}
	})
}

// A repository is purged a batch at a time, with a pause after each batch,
// before the next one is taken; then the audit sinks are dropped once.
func TestDeletedProcessPurgesOneRepositoryAfterAnotherWithAPause(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		type callerKey struct{}
		logs := captureLog(test)
		first, second := "ws_0001", "ws_0002"
		batches := map[string]int{first: 3, second: 1}
		answer := tombstones(batches)
		store := &deletedSinkStore{drop: func(ctx context.Context, now time.Time) (int, error) {
			if now.Location() != time.UTC {
				test.Error("the sinks were not dropped at the current UTC time", now)
			}
			return 2, nil
		}}
		var at []time.Duration
		started := time.Now()
		store.purge = func(ctx context.Context, after string) (domain.DeletedRepositoryPurge, error) {
			if ctx.Value(callerKey{}) != "caller" {
				test.Error("the purge replaced the caller's context")
			}
			if deadline, bounded := ctx.Deadline(); !bounded || time.Until(deadline) > 10*time.Second {
				test.Error("one batch is not bounded by its own limit")
			}
			at = append(at, time.Since(started))
			return answer(ctx, after)
		}
		worker, err := systemmaintenance.NewDeleted(systemmaintenance.DeletedConfig{Profile: systemmaintenance.Complete, Store: store, Pause: time.Second})
		if err != nil {
			test.Fatal(err)
		}
		ran, err := worker.Process(context.WithValue(context.Background(), callerKey{}, "caller"))
		if err != nil || ran != 4 {
			test.Fatal("batches", ran, err)
		}
		if len(store.afters) != 5 || strings.Join(store.afters, ",") != ",,,," {
			test.Fatal("the cursor moved although no batch failed", store.afters)
		}
		for index, want := range []time.Duration{0, time.Second, 2 * time.Second, 3 * time.Second, 4 * time.Second} {
			if at[index] != want {
				test.Fatal("the batches were not a pause apart", at)
			}
		}
		if batches[first] != 0 || batches[second] != 0 || store.drops != 1 {
			test.Fatal("left to purge or sinks not dropped once", batches, store.drops)
		}
		output := logs.String()
		for _, line := range []string{
			"deleted repositories: repository " + first + ", deleted 2026-12-07T09:00:00Z, holds nothing any more\n",
			"deleted repositories: repository " + second + ", deleted 2026-12-07T09:00:00Z, holds nothing any more\n",
			"deleted enterprises: dropped 2 audit sink(s) and their secrets once their outbox was delivered\n",
		} {
			if strings.Count(output, line) != 1 {
				test.Fatal("each purged repository and the dropped sinks are logged once", output)
			}
		}
		if strings.Count(output, "\n") != 3 {
			test.Fatal("a batch that left something was logged", output)
		}
	})
}

func TestDeletedProcessContinuesPastAFailedRepository(test *testing.T) {
	captureLog(test)
	broken := errors.New("a row refers to the repository")
	first, second := "ws_0001", "ws_0002"
	store := &deletedStore{}
	store.purge = func(_ context.Context, after string) (domain.DeletedRepositoryPurge, error) {
		switch after {
		case "":
			return domain.DeletedRepositoryPurge{Repository: first}, broken
		case first:
			if len(store.afters) == 2 {
				return domain.DeletedRepositoryPurge{Repository: second, Purged: true}, nil
			}
		}
		return domain.DeletedRepositoryPurge{}, nil
	}
	worker, err := systemmaintenance.NewDeleted(systemmaintenance.DeletedConfig{Profile: systemmaintenance.Complete, Store: store, Pause: time.Millisecond})
	if err != nil {
		test.Fatal(err)
	}
	ran, err := worker.Process(context.Background())
	if !errors.Is(err, broken) || ran != 1 || strings.Join(store.afters, ",") != ","+first+","+first {
		test.Fatal("a failed repository stopped the tick or was taken again", ran, store.afters, err)
	}
	// A failure that names no repository, or one the cursor has passed,
	// cannot move the cursor: the tick ends instead of asking again.
	for _, fixture := range []struct {
		name       string
		repository string
	}{
		{name: "no-repository"},
		{name: "repository-not-after-the-cursor", repository: first},
	} {
		test.Run(fixture.name, func(test *testing.T) {
			store := &deletedStore{}
			store.purge = func(_ context.Context, after string) (domain.DeletedRepositoryPurge, error) {
				if len(store.afters) == 1 {
					return domain.DeletedRepositoryPurge{Repository: second}, broken
				}
				return domain.DeletedRepositoryPurge{Repository: fixture.repository}, broken
			}
			ran, err := requireDeleted(test, store).Process(context.Background())
			if !errors.Is(err, broken) || ran != 0 || len(store.afters) != 2 || store.afters[1] != second {
				test.Fatal("the tick kept asking after a failure it cannot pass", ran, store.afters, err)
			}
		})
	}
}

func TestDeletedProcessStopsWhenItsBudgetIsSpent(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		captureLog(test)
		calls := 0
		store := &deletedStore{purge: func(ctx context.Context, _ string) (domain.DeletedRepositoryPurge, error) {
			calls++
			// Every batch takes as long as it may.
			<-ctx.Done()
			return domain.DeletedRepositoryPurge{Repository: fmt.Sprintf("ws_%04d", calls)}, ctx.Err()
		}}
		started := time.Now()
		ran, err := requireDeleted(test, store).Process(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) || ran != 0 || calls != 5 || time.Since(started) != 45*time.Second {
			test.Fatal("tick budget", ran, calls, time.Since(started), err)
		}
	})
}

func TestDeletedReturnsTheFailureToDropAuditSinks(test *testing.T) {
	captureLog(test)
	broken := errors.New("the outbox is locked")
	store := &deletedSinkStore{drop: func(context.Context, time.Time) (int, error) { return 0, broken }}
	store.purge = tombstones(map[string]int{})
	if ran, err := requireDeleted(test, store).Process(context.Background()); !errors.Is(err, broken) || ran != 0 || store.drops != 1 {
		test.Fatal("the failure to drop the sinks was lost", ran, store.drops, err)
	}
	// A cancelled caller drops nothing.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	store.drops = 0
	if _, err := requireDeleted(test, store).Process(cancelled); err != nil || store.drops != 0 {
		test.Fatal("the sinks were dropped for a cancelled caller", store.drops, err)
	}
}

// deletedAuditStore can also erase old audit logs.
type deletedAuditStore struct {
	deletedStore
	left   int
	broken error
	calls  int
}

func (store *deletedAuditStore) EraseDeletedAudit(context.Context) (int, error) {
	store.calls++
	if store.broken != nil && store.calls > 1 {
		return 0, store.broken
	}
	erased := min(store.left, 500)
	store.left -= erased
	return erased, nil
}

func TestDeletedErasesOldAuditLogsInBatches(test *testing.T) {
	logs := captureLog(test)
	run := func(store *deletedAuditStore) error {
		store.purge = tombstones(map[string]int{})
		_, err := requireDeleted(test, store).Process(context.Background())
		return err
	}
	store := &deletedAuditStore{left: 1200}
	if err := run(store); err != nil || store.left != 0 || store.calls != 4 || !strings.Contains(logs.String(), "erased 1200 audit event(s)") {
		test.Fatal("three batches", err, store.left, store.calls, logs.String())
	}
	logs.Reset()
	if err := run(store); err != nil || store.calls != 5 || logs.Len() != 0 {
		test.Fatal("nothing left", err, store.calls, logs.String())
	}
	// One tick does not take all of a very long log.
	store = &deletedAuditStore{left: 11000}
	if err := run(store); err != nil || store.left != 1000 || store.calls != 20 {
		test.Fatal("the bound of a tick", err, store.left, store.calls)
	}
	// A failure is told, and so is what was erased before it.
	logs.Reset()
	broken := errors.New("the database went away")
	if err := run(&deletedAuditStore{left: 1200, broken: broken}); !errors.Is(err, broken) || !strings.Contains(logs.String(), "erased 500 audit event(s)") {
		test.Fatal("the failure", err, logs.String())
	}
}

func TestDeletedRunTicksEveryMinuteAndStopsOnCancellation(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		logs := captureLog(test)
		broken := errors.New("a row refers to the repository")
		calls := 0
		worker := requireDeleted(test, &deletedStore{purge: func(context.Context, string) (domain.DeletedRepositoryPurge, error) {
			calls++
			if calls == 2 {
				return domain.DeletedRepositoryPurge{}, broken
			}
			return domain.DeletedRepositoryPurge{}, nil
		}})
		ctx, cancel := context.WithCancel(context.Background())
		stopped := make(chan struct{})
		go func() {
			worker.Run(ctx)
			close(stopped)
		}()
		synctest.Wait()
		if calls != 0 {
			test.Fatal("the purge ran before its first minute", calls)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls != 1 {
			test.Fatal("the purge did not run after a minute", calls)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if calls != 2 || !strings.Contains(logs.String(), "deleted repository purge failed: "+broken.Error()) {
			test.Fatal("the failed tick was not logged", calls, logs.String())
		}
		cancel()
		<-stopped
		time.Sleep(time.Minute)
		if calls != 2 {
			test.Fatal("the purge ran after cancellation", calls)
		}
	})
}
