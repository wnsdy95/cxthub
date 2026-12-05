package systemmaintenance_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app/systemmaintenance"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// measuringStore is a storage store that also measures: left spaces and
// repositories wait to be measured, spaces first.
type measuringStore struct {
	spaces, repositories int
	measured             []string
	reconciled           int
	fail                 error
}

func (store *measuringStore) ReconcileNextStorageUsage(context.Context) (bool, error) {
	store.reconciled++
	return false, nil
}

func (store *measuringStore) MeasureNextStorage(context.Context) (string, error) {
	if store.fail != nil {
		return "", store.fail
	}
	switch {
	case store.spaces > 0:
		store.spaces--
		store.measured = append(store.measured, "space")
		return "space", nil
	case store.repositories > 0:
		store.repositories--
		store.measured = append(store.measured, "repository")
		return "repository", nil
	}
	return "", nil
}

func (store *measuringStore) UnmeasuredStorage(context.Context) (int64, error) {
	return int64(store.spaces + store.repositories), nil
}

// The first measurement measures one subject at a time within a budget per
// tick, holds back the daily reconciliation until it is done, and resumes
// from what the store has left.
func TestStorageWorkerMeasuresFirstWithinItsBudget(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		store := &measuringStore{spaces: 30, repositories: 100}
		worker := requireStorage(test, store)
		started := time.Now()
		if processed, err := worker.Process(context.Background()); processed != 0 || err != nil {
			test.Fatal("the first tick reconciled while subjects were unmeasured", processed, err)
		}
		if elapsed := time.Since(started); elapsed < 20*time.Second || elapsed > 21*time.Second {
			test.Fatal("the first tick did not keep to its budget", elapsed)
		}
		if len(store.measured) == 0 || len(store.measured) >= 130 || store.measured[0] != "space" || store.reconciled != 0 {
			test.Fatal("the first tick measured", len(store.measured), store.reconciled)
		}
		for range 10 {
			if _, err := worker.Process(context.Background()); err != nil {
				test.Fatal(err)
			}
		}
		if store.spaces != 0 || store.repositories != 0 || len(store.measured) != 130 {
			test.Fatal("the measurement did not finish", store.spaces, store.repositories, len(store.measured))
		}
		if store.reconciled == 0 {
			test.Fatal("the daily reconciliation did not resume after the measurement")
		}
		// A worker that starts after the measurement is done goes straight to
		// the daily reconciliation.
		done := &measuringStore{}
		if _, err := requireStorage(test, done).Process(context.Background()); err != nil || done.reconciled != 1 || len(done.measured) != 0 {
			test.Fatal("a measured database", err, done.reconciled, done.measured)
		}
	})
}

// failingStore has one space whose measurement keeps failing, and whose
// retry is not due within a tick, as the store's backoff decides.
type failingStore struct {
	measuringStore
	failures int
	due      bool
}

func (store *failingStore) MeasureNextStorage(ctx context.Context) (string, error) {
	if store.due {
		store.due = false
		store.failures++
		return "space", &domain.StorageMeasureError{Kind: "space", ID: "ns_broken", Failures: store.failures, Err: errors.New("measure failed")}
	}
	return store.measuringStore.MeasureNextStorage(ctx)
}

func (store *failingStore) UnmeasuredStorage(ctx context.Context) (int64, error) {
	left, err := store.measuringStore.UnmeasuredStorage(ctx)
	return left + 1, err
}

// A space whose measurement fails waits while the others are measured; once
// only it is left, the daily reconciliation goes on.
func TestStorageWorkerGoesOnPastAFailedMeasurement(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		store := &failingStore{measuringStore: measuringStore{repositories: 3}, due: true}
		worker := requireStorage(test, store)
		var failed *domain.StorageMeasureError
		if _, err := worker.Process(context.Background()); !errors.As(err, &failed) || failed.ID != "ns_broken" {
			test.Fatal("the failed measurement was not reported", err)
		}
		if store.failures != 1 || store.repositories != 0 || store.reconciled != 0 {
			test.Fatal("the failed space held back the others", store.failures, store.repositories, store.reconciled)
		}
		// Only the failing space is left, and its retry is not due: the
		// reconciliation goes on.
		if _, err := worker.Process(context.Background()); err != nil {
			test.Fatal(err)
		}
		if store.reconciled == 0 {
			test.Fatal("the reconciliation waited on a space that is not due")
		}
	})
}

var _ systemmaintenance.StorageMeasureStore = (*measuringStore)(nil)
