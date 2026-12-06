//go:build postgres

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// A first measurement that ran out of time still records its backoff: the
// measuring context is over by then, so the record takes one of its own.
// Otherwise the same subject would be tried first again at once, holding
// its lock for a whole call each time.
func TestPGFailedFirstMeasurementRecordsItsBackoffPastItsContext(test *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	storage, err := NewPostgresStore(ctx, rootProjectionIsolatedDSN(test, ctx))
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(storage.Close)
	if _, err := storage.ApplyMigrations(ctx, "../../../../schemas/db/migrations"); err != nil {
		test.Fatal(err)
	}
	_, namespace := rootPGRepo(test, ctx, storage)
	if _, err := storage.pool.Exec(ctx, `INSERT INTO storage_accounts(namespace_id, measured) VALUES($1, false) ON CONFLICT (namespace_id) DO UPDATE SET measured=false`, namespace); err != nil {
		test.Fatal(err)
	}
	over, stop := context.WithCancel(ctx)
	stop()
	cause := context.Canceled
	err = storage.measureFailed(over, "space", "storage_accounts", "namespace_id", namespace, cause)
	var failed *domain.StorageMeasureError
	if !errors.As(err, &failed) || failed.Failures != 1 || !errors.Is(err, context.Canceled) {
		test.Fatalf("the failure %v", err)
	}
	var waits bool
	if err := storage.pool.QueryRow(ctx, `SELECT measure_after>clock_timestamp() AND measure_failures=1 FROM storage_accounts WHERE namespace_id=$1`, namespace).Scan(&waits); err != nil || !waits {
		test.Fatalf("the backoff was not recorded: %v %v", waits, err)
	}
	// Not due, it is not picked again.
	if kind, err := storage.MeasureNextStorage(ctx); err != nil || kind == "space" {
		var still bool
		_ = storage.pool.QueryRow(ctx, `SELECT NOT measured FROM storage_accounts WHERE namespace_id=$1`, namespace).Scan(&still)
		if !still {
			test.Fatalf("a space in its backoff was measured: %q %v", kind, err)
		}
	}
}
