package systemmaintenance_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/app/systemmaintenance"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

type chunkStore struct {
	sweep func(context.Context) (domain.DocChunkSweep, error)
	modes []domain.DocChunkCleanup
}

func (store *chunkStore) SweepNextDocChunks(ctx context.Context, cleanup domain.DocChunkCleanup) (domain.DocChunkSweep, error) {
	store.modes = append(store.modes, cleanup)
	return store.sweep(ctx)
}

type nilChunkFunction func(context.Context, domain.DocChunkCleanup) (domain.DocChunkSweep, error)

func (store nilChunkFunction) SweepNextDocChunks(ctx context.Context, cleanup domain.DocChunkCleanup) (domain.DocChunkSweep, error) {
	return store(ctx, cleanup)
}

// requireChunks builds the worker in delete mode, the behaviour the tests
// below were written for.
func requireChunks(test *testing.T, store systemmaintenance.ChunkStore) *systemmaintenance.Chunks {
	test.Helper()
	return requireChunksIn(test, store, domain.DocChunkCleanupDelete)
}

func requireChunksIn(test *testing.T, store systemmaintenance.ChunkStore, cleanup domain.DocChunkCleanup) *systemmaintenance.Chunks {
	test.Helper()
	worker, err := systemmaintenance.NewChunks(systemmaintenance.ChunksConfig{Profile: systemmaintenance.Complete, Store: store, Cleanup: cleanup})
	if err != nil {
		test.Fatal(err)
	}
	return worker
}

func captureLog(test *testing.T) *bytes.Buffer {
	test.Helper()
	var logs bytes.Buffer
	previous, flags := log.Writer(), log.Flags()
	log.SetOutput(&logs)
	log.SetFlags(0)
	test.Cleanup(func() { log.SetOutput(previous); log.SetFlags(flags) })
	return &logs
}

func chunkRepo(index int) domain.ContentHash {
	return domain.HashContent([]byte{byte(index)})
}

func TestChunksConstructorValidatesProfilesAndStores(test *testing.T) {
	var absent *chunkStore
	var absentFunction nilChunkFunction
	for _, fixture := range []struct {
		name    string
		profile systemmaintenance.Profile
		store   systemmaintenance.ChunkStore
		cleanup domain.DocChunkCleanup
		invalid bool
	}{
		{name: "compatibility-unsupported", profile: systemmaintenance.Compatibility},
		{name: "compatibility-supported", profile: systemmaintenance.Compatibility, store: &chunkStore{}},
		{name: "complete-supported", profile: systemmaintenance.Complete, store: &chunkStore{}},
		{name: "complete-missing", profile: systemmaintenance.Complete, invalid: true},
		{name: "complete-typed-nil", profile: systemmaintenance.Complete, store: absent, invalid: true},
		{name: "complete-nil-function", profile: systemmaintenance.Complete, store: absentFunction, invalid: true},
		{name: "compatibility-typed-nil", profile: systemmaintenance.Compatibility, store: absent, invalid: true},
		{name: "empty-profile", store: &chunkStore{}, invalid: true},
		{name: "unknown-profile", profile: "unknown", store: &chunkStore{}, invalid: true},
		{name: "unknown-cleanup", profile: systemmaintenance.Complete, store: &chunkStore{}, cleanup: "remove", invalid: true},
		{name: "cleanup-is-case-sensitive", profile: systemmaintenance.Complete, store: &chunkStore{}, cleanup: "Delete", invalid: true},
		{name: "cleanup-off", profile: systemmaintenance.Complete, store: &chunkStore{}, cleanup: domain.DocChunkCleanupOff},
		{name: "cleanup-report", profile: systemmaintenance.Complete, store: &chunkStore{}, cleanup: domain.DocChunkCleanupReport},
		{name: "cleanup-delete", profile: systemmaintenance.Complete, store: &chunkStore{}, cleanup: domain.DocChunkCleanupDelete},
	} {
		test.Run(fixture.name, func(test *testing.T) {
			worker, err := systemmaintenance.NewChunks(systemmaintenance.ChunksConfig{Profile: fixture.profile, Store: fixture.store, Cleanup: fixture.cleanup})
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

func TestChunksCompatibilityWithoutStoreIsANoOp(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		worker, err := systemmaintenance.NewChunks(systemmaintenance.ChunksConfig{Profile: systemmaintenance.Compatibility})
		if err != nil {
			test.Fatal(err)
		}
		started := time.Now()
		if visited, err := worker.Process(context.Background()); visited != 0 || err != nil {
			test.Fatal("unsupported chunk cleanup performed work", visited, err)
		}
		worker.Run(context.Background())
		if time.Since(started) != 0 {
			test.Fatal("unsupported chunk cleanup waited", time.Since(started))
		}
	})
}

func TestChunksProcessVisitsUntilIdleWithinItsBounds(test *testing.T) {
	type callerKey struct{}
	for _, fixture := range []struct {
		name      string
		available int
		want      int
	}{
		{name: "idle", available: 0, want: 0},
		{name: "partial", available: 3, want: 3},
		{name: "exact-limit", available: 16, want: 16},
		{name: "more-than-one-tick", available: 40, want: 16},
	} {
		test.Run(fixture.name, func(test *testing.T) {
			calls := 0
			worker := requireChunks(test, &chunkStore{sweep: func(ctx context.Context) (domain.DocChunkSweep, error) {
				calls++
				if ctx.Value(callerKey{}) != "caller" {
					test.Error("chunk cleanup replaced the caller's context")
				}
				if deadline, bounded := ctx.Deadline(); !bounded || time.Until(deadline) > 20*time.Second {
					test.Error("chunk cleanup visit is not bounded by its own limit")
				}
				if calls > fixture.available {
					return domain.DocChunkSweep{}, nil
				}
				return domain.DocChunkSweep{Repo: chunkRepo(calls)}, nil
			}})
			visited, err := worker.Process(context.WithValue(context.Background(), callerKey{}, "caller"))
			if err != nil || visited != fixture.want {
				test.Fatal("visited repositories", visited, err)
			}
			if wantCalls := min(fixture.available+1, 16); calls != wantCalls {
				test.Fatal("store calls", calls, wantCalls)
			}
		})
	}
}

func TestChunksProcessContinuesPastAFailedRepository(test *testing.T) {
	broken := errors.New("repository cannot be classified")
	calls := 0
	worker := requireChunks(test, &chunkStore{sweep: func(context.Context) (domain.DocChunkSweep, error) {
		calls++
		switch calls {
		case 2, 4:
			return domain.DocChunkSweep{Repo: chunkRepo(calls)}, broken
		case 6:
			return domain.DocChunkSweep{}, nil
		}
		return domain.DocChunkSweep{Repo: chunkRepo(calls)}, nil
	}})
	visited, err := worker.Process(context.Background())
	if calls != 6 || !errors.Is(err, broken) || strings.Count(err.Error(), broken.Error()) != 2 {
		test.Fatal("failed repositories stopped or were dropped from the tick", calls, err)
	}
	if visited != 5 {
		test.Fatal("visit count", visited)
	}
}

func TestChunksProcessStopsWhenItsBudgetIsSpent(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		calls := 0
		worker := requireChunks(test, &chunkStore{sweep: func(ctx context.Context) (domain.DocChunkSweep, error) {
			calls++
			if calls < 3 {
				time.Sleep(20 * time.Second)
				return domain.DocChunkSweep{Repo: chunkRepo(calls)}, nil
			}
			<-ctx.Done()
			return domain.DocChunkSweep{}, ctx.Err()
		}})
		started := time.Now()
		visited, err := worker.Process(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) || visited != 2 || calls != 3 || time.Since(started) != 45*time.Second {
			test.Fatal("tick budget", visited, calls, time.Since(started), err)
		}
	})
	// One repository that never finishes costs its own limit, not the tick:
	// the others are still visited, and its failure is reported.
	synctest.Test(test, func(test *testing.T) {
		calls := 0
		started := time.Now()
		worker := requireChunks(test, &chunkStore{sweep: func(ctx context.Context) (domain.DocChunkSweep, error) {
			calls++
			switch calls {
			case 1:
				<-ctx.Done()
				if time.Since(started) != 20*time.Second {
					test.Error("slow repository was not cut off at the visit limit", time.Since(started))
				}
				return domain.DocChunkSweep{Repo: chunkRepo(calls)}, ctx.Err()
			case 2:
				return domain.DocChunkSweep{Repo: chunkRepo(calls)}, nil
			}
			return domain.DocChunkSweep{}, nil
		}})
		visited, err := worker.Process(context.Background())
		if !errors.Is(err, context.DeadlineExceeded) || visited != 2 || calls != 3 || time.Since(started) != 20*time.Second {
			test.Fatal("slow repository used up the tick", visited, calls, time.Since(started), err)
		}
	})
	synctest.Test(test, func(test *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		worker := requireChunks(test, &chunkStore{sweep: func(ctx context.Context) (domain.DocChunkSweep, error) {
			calls++
			cancel()
			return domain.DocChunkSweep{}, ctx.Err()
		}})
		if visited, err := worker.Process(ctx); !errors.Is(err, context.Canceled) || visited != 0 || calls != 1 {
			test.Fatal("canceled tick kept visiting", visited, calls, err)
		}
	})
}

func TestChunksRunTicksEveryMinuteLogsAndStopsOnCancellation(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		logs := captureLog(test)
		repo := chunkRepo(1)
		broken := errors.New("repository cannot be classified")
		ticks := 0
		var at []time.Duration
		started := time.Now()
		worker := requireChunks(test, &chunkStore{sweep: func(context.Context) (domain.DocChunkSweep, error) {
			ticks++
			at = append(at, time.Since(started))
			switch ticks {
			case 1:
				return domain.DocChunkSweep{Repo: repo, Orphans: 9, Removed: 4, Bodies: 3, Bytes: 4096, Deferred: 2, Waiting: 3, Untracked: 1}, nil
			case 3:
				return domain.DocChunkSweep{Repo: repo, Orphans: 5, Waiting: 5}, nil
			case 5:
				return domain.DocChunkSweep{Repo: repo}, broken
			}
			return domain.DocChunkSweep{}, nil
		}})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { worker.Run(ctx); close(done) }()
		synctest.Wait()
		if ticks != 0 {
			test.Fatal("chunk cleanup ran before its first tick")
		}
		time.Sleep(3*time.Minute + time.Second)
		synctest.Wait()
		cancel()
		<-done
		// Tick one visits a repository and then finds the pass idle; tick two
		// visits a repository with nothing due; tick three fails once.
		if ticks != 6 || at[0] != time.Minute || at[2] != 2*time.Minute || at[4] != 3*time.Minute {
			test.Fatal("tick schedule", ticks, at)
		}
		output := logs.String()
		// Delete mode says so when it starts, like the other modes, so the log
		// of every process shows which mode it got.
		start := "chunk cleanup deletes (CXT_CHUNK_CLEANUP=delete): orphan document chunks are removed after their grace period; set CXT_CHUNK_CLEANUP=report or off and restart to stop\n"
		if !strings.HasPrefix(output, start) {
			test.Fatal("delete mode did not say so at start", output)
		}
		// Of the three orphans waiting, one is not tracked yet: its grace
		// period has not started, and the line says so apart.
		want := "chunk cleanup: repository " + string(repo) + ": removed 4 orphan chunk(s), freed 4096 stored byte(s) in 3 chunk bodies; 2 left for a later visit, 2 waiting for the grace period, 1 not tracked yet\n"
		if !strings.Contains(output, want) {
			test.Fatal("removal was not reported", output)
		}
		if !strings.Contains(output, "chunk cleanup failed: "+broken.Error()) {
			test.Fatal("failure was not reported", output)
		}
		if strings.Count(output, "\n") != 3 {
			test.Fatal("visits that changed nothing must stay quiet", output)
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if ticks != 6 {
			test.Fatal("chunk cleanup kept running after cancellation", ticks)
		}
	})
}

// Without a setting the worker reports and never asks the store to delete.
func TestChunksDefaultToReport(test *testing.T) {
	for _, configured := range []domain.DocChunkCleanup{"", " report "} {
		store := &chunkStore{sweep: func(context.Context) (domain.DocChunkSweep, error) { return domain.DocChunkSweep{}, nil }}
		worker, err := systemmaintenance.NewChunks(systemmaintenance.ChunksConfig{Profile: systemmaintenance.Complete, Store: store, Cleanup: configured})
		if err != nil {
			test.Fatal(err)
		}
		if _, err := worker.Process(context.Background()); err != nil {
			test.Fatal(err)
		}
		if len(store.modes) != 1 || store.modes[0] != domain.DocChunkCleanupReport {
			test.Fatalf("cleanup %q asked the store for %v", configured, store.modes)
		}
	}
}

// Off starts nothing: no visit, no tick, one line at start.
func TestChunksOffStartsNothing(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		logs := captureLog(test)
		store := &chunkStore{sweep: func(context.Context) (domain.DocChunkSweep, error) {
			test.Error("chunk cleanup that is off visited a repository")
			return domain.DocChunkSweep{}, nil
		}}
		worker := requireChunksIn(test, store, domain.DocChunkCleanupOff)
		if visited, err := worker.Process(context.Background()); visited != 0 || err != nil {
			test.Fatal("chunk cleanup that is off did work", visited, err)
		}
		started := time.Now()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan struct{})
		go func() { worker.Run(ctx); close(done) }()
		<-done
		if time.Since(started) != 0 {
			test.Fatal("chunk cleanup that is off kept running", time.Since(started))
		}
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		if len(store.modes) != 0 {
			test.Fatal("chunk cleanup that is off visited repositories", store.modes)
		}
		want := "chunk cleanup is off (CXT_CHUNK_CLEANUP=off): orphan document chunks are neither reported nor removed\n"
		if logs.String() != want {
			test.Fatalf("chunk cleanup that is off must say so once: %q", logs.String())
		}
	})
}

// Report mode asks the store for reports only, logs per repository what it
// would remove, and treats a store that deleted anyway as a failure.
func TestChunksReportLogsWhatWouldBeRemoved(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		logs := captureLog(test)
		repo, other, broken, large, huge := chunkRepo(1), chunkRepo(2), chunkRepo(3), chunkRepo(4), chunkRepo(5)
		ticks := 0
		store := &chunkStore{sweep: func(context.Context) (domain.DocChunkSweep, error) {
			ticks++
			switch ticks {
			case 1:
				return domain.DocChunkSweep{Repo: repo, Orphans: 9, WouldRemove: 4, WouldFreeBodies: 3, WouldFreeBytes: 4096, Deferred: 2, Waiting: 3, Untracked: 2, Read: 7}, nil
			case 2:
				return domain.DocChunkSweep{Repo: other, Orphans: 5, Waiting: 5, Read: 3}, nil
			case 3:
				// More documents than one visit reads: no orphans listed yet.
				return domain.DocChunkSweep{Repo: large, Read: 4289, Unread: 20511}, nil
			case 4:
				return domain.DocChunkSweep{Repo: broken, Orphans: 1, Removed: 1, Bodies: 1, Bytes: 10}, nil
			case 5:
				// More documents than one visit lists: the listing goes on.
				return domain.DocChunkSweep{Repo: huge, Read: 12, Unread: 3, Listing: true, Listed: 120000}, nil
			}
			return domain.DocChunkSweep{}, nil
		}}
		worker := requireChunksIn(test, store, domain.DocChunkCleanupReport)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { worker.Run(ctx); close(done) }()
		synctest.Wait()
		if ticks != 0 {
			test.Fatal("chunk cleanup ran before its first tick")
		}
		time.Sleep(time.Minute + time.Second)
		synctest.Wait()
		cancel()
		<-done
		if ticks != 6 {
			test.Fatal("tick visits", ticks)
		}
		for _, mode := range store.modes {
			if mode != domain.DocChunkCleanupReport {
				test.Fatal("report mode asked the store for", store.modes)
			}
		}
		output := logs.String()
		for _, want := range []string{
			"chunk cleanup reports only (CXT_CHUNK_CLEANUP=report): it logs what it would remove and deletes nothing; set CXT_CHUNK_CLEANUP=delete to remove orphan chunks\n",
			"chunk cleanup report: repository " + string(repo) + ": would remove 4 orphan chunk(s), freeing 4096 stored byte(s) in 3 chunk bodies; 2 left for a later visit, 1 waiting for the grace period, 2 not tracked yet; nothing was deleted\n",
			"chunk cleanup: repository " + string(large) + ": read 4289 stored document(s), 20511 left to read; its orphans are listed once every document is read\n",
			"chunk cleanup: repository " + string(huge) + ": listed 120000 stored document(s) so far and read 12; the listing goes on in the next visit, and the orphans are listed once it is done\n",
			"chunk cleanup failed: repository " + string(broken) + ": " + domain.ErrIntegrity.Error() + ": chunk cleanup deleted 1 chunk grant(s) in report mode\n",
		} {
			if !strings.Contains(output, want) {
				test.Fatalf("missing %q in %q", want, output)
			}
		}
		if strings.Count(output, "\n") != 5 || strings.Contains(output, string(other)) || strings.Contains(output, "removed ") {
			test.Fatal("report mode logged more than its start, its reports, its reading and its failure", output)
		}
	})
}
