package systemmaintenance_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app/systemmaintenance"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type replacedStore struct {
	purge  func(ctx context.Context, now time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error)
	afters []domain.ContentHash
}

func (store *replacedStore) PurgeNextReplacedAnchoredReports(ctx context.Context, now time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
	store.afters = append(store.afters, after)
	return store.purge(ctx, now, after)
}

type nilReplacedFunction func(context.Context, time.Time, domain.ContentHash) (domain.AnchoredReplacedPurge, error)

func (store nilReplacedFunction) PurgeNextReplacedAnchoredReports(ctx context.Context, now time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
	return store(ctx, now, after)
}

func requireReplaced(test *testing.T, store systemmaintenance.ReplacedStore) *systemmaintenance.Replaced {
	test.Helper()
	worker, err := systemmaintenance.NewReplaced(systemmaintenance.ReplacedConfig{Profile: systemmaintenance.Complete, Store: store})
	if err != nil {
		test.Fatal(err)
	}
	return worker
}

// repositories answers like the store does: the first repository after the
// one given that still holds expired reports, up to limit of them per call.
func repositories(pending map[domain.ContentHash]int, limit int) func(context.Context, time.Time, domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
	return func(_ context.Context, _ time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
		var next domain.ContentHash
		for repo, left := range pending {
			if left > 0 && repo > after && (next == "" || repo < next) {
				next = repo
			}
		}
		if next == "" {
			return domain.AnchoredReplacedPurge{}, nil
		}
		deleted := min(pending[next], limit)
		pending[next] -= deleted
		return domain.AnchoredReplacedPurge{Repo: next, Reports: deleted, Documents: deleted * 2, Left: pending[next] > 0}, nil
	}
}

func TestReplacedConstructorValidatesProfilesAndStores(test *testing.T) {
	var absent *replacedStore
	var absentFunction nilReplacedFunction
	for _, fixture := range []struct {
		name    string
		profile systemmaintenance.Profile
		store   systemmaintenance.ReplacedStore
		invalid bool
	}{
		{name: "compatibility-unsupported", profile: systemmaintenance.Compatibility},
		{name: "compatibility-supported", profile: systemmaintenance.Compatibility, store: &replacedStore{}},
		{name: "complete-supported", profile: systemmaintenance.Complete, store: &replacedStore{}},
		{name: "complete-missing", profile: systemmaintenance.Complete, invalid: true},
		{name: "complete-typed-nil", profile: systemmaintenance.Complete, store: absent, invalid: true},
		{name: "complete-nil-function", profile: systemmaintenance.Complete, store: absentFunction, invalid: true},
		{name: "compatibility-typed-nil", profile: systemmaintenance.Compatibility, store: absent, invalid: true},
		{name: "empty-profile", store: &replacedStore{}, invalid: true},
		{name: "unknown-profile", profile: "unknown", store: &replacedStore{}, invalid: true},
	} {
		test.Run(fixture.name, func(test *testing.T) {
			worker, err := systemmaintenance.NewReplaced(systemmaintenance.ReplacedConfig{Profile: fixture.profile, Store: fixture.store})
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

func TestReplacedCompatibilityWithoutStoreIsANoOp(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		worker, err := systemmaintenance.NewReplaced(systemmaintenance.ReplacedConfig{Profile: systemmaintenance.Compatibility})
		if err != nil {
			test.Fatal(err)
		}
		started := time.Now()
		if visited, err := worker.Process(context.Background()); visited != 0 || err != nil {
			test.Fatal("unsupported replaced report cleanup performed work", visited, err)
		}
		worker.Run(context.Background())
		if time.Since(started) != 0 {
			test.Fatal("unsupported replaced report cleanup waited", time.Since(started))
		}
	})
}

func TestReplacedProcessWalksRepositoriesInOrderAndRevisitsWhatIsLeft(test *testing.T) {
	type callerKey struct{}
	logs := captureLog(test)
	first, second, third := chunkRepo(1), chunkRepo(2), chunkRepo(3)
	ordered := []domain.ContentHash{first, second, third}
	for i := range ordered {
		for j := i + 1; j < len(ordered); j++ {
			if ordered[j] < ordered[i] {
				ordered[i], ordered[j] = ordered[j], ordered[i]
			}
		}
	}
	// The middle repository holds more than one call deletes.
	pending := map[domain.ContentHash]int{ordered[0]: 1, ordered[1]: 5, ordered[2]: 2}
	answer := repositories(pending, 2)
	store := &replacedStore{purge: func(ctx context.Context, now time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
		if ctx.Value(callerKey{}) != "caller" {
			test.Error("the cleanup replaced the caller's context")
		}
		if deadline, bounded := ctx.Deadline(); !bounded || time.Until(deadline) > 20*time.Second {
			test.Error("one visit is not bounded by its own limit")
		}
		if now.Location() != time.UTC || now.After(time.Now()) || time.Since(now) > time.Second {
			test.Error("the cleanup did not give the current UTC time", now)
		}
		return answer(ctx, now, after)
	}}
	visited, err := requireReplaced(test, store).Process(context.WithValue(context.Background(), callerKey{}, "caller"))
	if err != nil || visited != 5 {
		test.Fatal("visits", visited, err)
	}
	want := []domain.ContentHash{"", ordered[0], ordered[0], ordered[0], ordered[1], ordered[2]}
	if len(store.afters) != len(want) {
		test.Fatal("store calls", store.afters)
	}
	for index := range want {
		if store.afters[index] != want[index] {
			test.Fatal("the cursor did not move past finished repositories only", index, store.afters)
		}
	}
	for repo, left := range pending {
		if left != 0 {
			test.Fatal("a repository was left with expired reports", repo, left)
		}
	}
	output := logs.String()
	line := "replaced session reports: repository " + string(ordered[1]) + ": deleted 2 kept report(s) past their retention and 4 conversation document(s) only they named\n"
	if strings.Count(output, line) != 2 || strings.Count(output, "\n") != 5 {
		test.Fatal("each visit is logged once", output)
	}
}

func TestReplacedProcessStopsAtItsVisitLimit(test *testing.T) {
	calls := 0
	worker := requireReplaced(test, &replacedStore{purge: func(context.Context, time.Time, domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
		calls++
		// One repository that always has more left: the limit ends the tick.
		return domain.AnchoredReplacedPurge{Repo: chunkRepo(1), Reports: 64, Left: true}, nil
	}})
	captureLog(test)
	if visited, err := worker.Process(context.Background()); visited != 16 || err != nil || calls != 16 {
		test.Fatal("visit limit", visited, calls, err)
	}
}

func TestReplacedProcessContinuesPastAFailedRepository(test *testing.T) {
	captureLog(test)
	broken := errors.New("kept report does not decode")
	first, second := chunkRepo(1), chunkRepo(2)
	if second < first {
		first, second = second, first
	}
	store := &replacedStore{}
	store.purge = func(_ context.Context, _ time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
		switch after {
		case "":
			return domain.AnchoredReplacedPurge{Repo: first}, broken
		case first:
			return domain.AnchoredReplacedPurge{Repo: second, Reports: 1}, nil
		}
		return domain.AnchoredReplacedPurge{}, nil
	}
	visited, err := requireReplaced(test, store).Process(context.Background())
	if !errors.Is(err, broken) || visited != 2 || len(store.afters) != 3 || store.afters[1] != first || store.afters[2] != second {
		test.Fatal("a failed repository stopped the tick or was visited again", visited, store.afters, err)
	}
	// A failure that names no repository, or one the cursor has passed,
	// cannot move the cursor: the tick ends instead of asking again.
	for _, fixture := range []struct {
		name string
		repo domain.ContentHash
	}{
		{name: "no-repository"},
		{name: "repository-not-after-the-cursor", repo: first},
	} {
		test.Run(fixture.name, func(test *testing.T) {
			store := &replacedStore{}
			store.purge = func(_ context.Context, _ time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
				if after == "" {
					return domain.AnchoredReplacedPurge{Repo: second, Reports: 1}, nil
				}
				return domain.AnchoredReplacedPurge{Repo: fixture.repo}, broken
			}
			visited, err := requireReplaced(test, store).Process(context.Background())
			if !errors.Is(err, broken) || visited != 1 || len(store.afters) != 2 {
				test.Fatal("the tick kept asking after a failure it cannot pass", visited, store.afters, err)
			}
		})
	}
}

func TestReplacedProcessStopsWhenItsBudgetIsSpent(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		captureLog(test)
		calls := 0
		worker := requireReplaced(test, &replacedStore{purge: func(ctx context.Context, _ time.Time, _ domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
			calls++
			if calls < 3 {
				time.Sleep(20 * time.Second)
				return domain.AnchoredReplacedPurge{Repo: chunkRepo(calls), Reports: 1, Left: true}, nil
			}
			<-ctx.Done()
			return domain.AnchoredReplacedPurge{Repo: chunkRepo(calls)}, ctx.Err()
		}})
		started := time.Now()
		visited, err := worker.Process(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) || visited != 2 || calls != 3 || time.Since(started) != 45*time.Second {
			test.Fatal("tick budget", visited, calls, time.Since(started), err)
		}
	})
}

func TestReplacedRunTicksEveryMinuteLogsAndStopsOnCancellation(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		logs := captureLog(test)
		repo := chunkRepo(1)
		broken := errors.New("kept report does not decode")
		calls := 0
		var at []time.Duration
		started := time.Now()
		worker := requireReplaced(test, &replacedStore{purge: func(_ context.Context, _ time.Time, after domain.ContentHash) (domain.AnchoredReplacedPurge, error) {
			calls++
			at = append(at, time.Since(started))
			switch calls {
			case 1:
				return domain.AnchoredReplacedPurge{Repo: repo, Reports: 3, Documents: 7}, nil
			case 4:
				return domain.AnchoredReplacedPurge{}, broken
			}
			return domain.AnchoredReplacedPurge{}, nil
		}})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { worker.Run(ctx); close(done) }()
		synctest.Wait()
		if calls != 0 {
			test.Fatal("the cleanup ran before its first tick")
		}
		time.Sleep(3*time.Minute + time.Second)
		synctest.Wait()
		cancel()
		<-done
		if calls != 4 || at[0] != time.Minute || at[2] != 2*time.Minute || at[3] != 3*time.Minute {
			test.Fatal("tick schedule", calls, at)
		}
		output := logs.String()
		if !strings.Contains(output, "replaced session reports: repository "+string(repo)+": deleted 3 kept report(s) past their retention and 7 conversation document(s) only they named\n") {
			test.Fatal("the purge was not logged", output)
		}
		if !strings.Contains(output, "replaced session report cleanup failed: "+broken.Error()) || strings.Count(output, "\n") != 2 {
			test.Fatal("only the purge and the failure are logged", output)
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if calls != 4 {
			test.Fatal("the cleanup kept running after cancellation", calls)
		}
	})
}
