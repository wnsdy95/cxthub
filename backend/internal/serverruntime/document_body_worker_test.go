package serverruntime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/executionprofile"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type recordingBodyStore struct {
	store.Store
	mu      sync.Mutex
	moves   []store.DocumentMoveOptions
	deletes int
}

func (recording *recordingBodyStore) MoveColdDocumentBodies(_ context.Context, options store.DocumentMoveOptions) (store.DocumentMoveReport, error) {
	recording.mu.Lock()
	defer recording.mu.Unlock()
	recording.moves = append(recording.moves, options)
	return store.DocumentMoveReport{}, nil
}

func (recording *recordingBodyStore) DeleteQueuedDocumentBodies(context.Context, int) (store.DocumentDeletionReport, error) {
	recording.mu.Lock()
	defer recording.mu.Unlock()
	recording.deletes++
	return store.DocumentDeletionReport{}, nil
}

type nopBodies struct{ outbound.DocumentBodyStore }

// With s3 the worker deletes the objects of deleted bodies; it moves bodies
// only with CXT_DOCUMENT_MOVER=on, and then keeps the chunks of sessions
// updated within the configured days, a bounded batch at a time.
func TestWorkerDocumentBodyLoopsFollowTheFlags(test *testing.T) {
	for _, mover := range []bool{false, true} {
		recording := &recordingBodyStore{}
		bindings := documentBodyBindings(&Infrastructure{Store: recording, DocumentBodies: nopBodies{}, DocumentMover: mover, DocumentMoverColdAge: 7 * 24 * time.Hour})
		names := map[string]bool{}
		for _, binding := range bindings {
			names[binding.name] = true
		}
		if !names["document-body-deletion"] || names["document-body-mover"] != mover || len(bindings) != map[bool]int{false: 1, true: 2}[mover] {
			test.Fatalf("mover %v: loops %v", mover, names)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		var running sync.WaitGroup
		for _, binding := range bindings {
			running.Add(1)
			go func() {
				defer running.Done()
				binding.run(ctx)
			}()
		}
		running.Wait()
		cancel()
		recording.mu.Lock()
		if recording.deletes != 1 || len(recording.moves) != map[bool]int{false: 0, true: 1}[mover] {
			test.Fatalf("mover %v: %d deletion passes, %d move passes", mover, recording.deletes, len(recording.moves))
		}
		for _, options := range recording.moves {
			cold := time.Since(options.ColdBefore)
			if options.DryRun || options.Limit != documentMoverBatch || cold < 7*24*time.Hour || cold > 7*24*time.Hour+time.Minute ||
				options.Recent == nil || options.After != "" || options.RepoID != "" {
				test.Fatalf("a move pass ran with %+v", options)
			}
		}
		recording.mu.Unlock()
	}
	if bindings := documentBodyBindings(&Infrastructure{Store: &recordingBodyStore{}}); len(bindings) != 0 {
		test.Fatal("loops run without an object store")
	}
}

// cxtd runs the loops for moved bodies itself, as its other workers, unless
// cxt-worker runs them (the bounded workers profile); the MCP process never
// runs them, and none run without an object store.
func TestAPIRunsDocumentBodyLoopsWithoutExternalWorkers(test *testing.T) {
	running := func(workers DocumentBodyWorkers) (deletion, mover bool) {
		return workers.Deletion != nil, workers.Mover != nil
	}
	for _, mover := range []bool{false, true} {
		infrastructure := &Infrastructure{Store: &recordingBodyStore{}, DocumentBodies: nopBodies{}, DocumentMover: mover}
		api := &Runtime{Context: &app.Service{}, infrastructure: infrastructure}
		if deletion, moving := running(api.DocumentBodyWorkers()); !deletion || moving != mover {
			test.Fatalf("mover %v: the API runs deletion %v, mover %v", mover, deletion, moving)
		}
		bounded := &Runtime{Context: &app.Service{}, infrastructure: infrastructure,
			execution: &executionProfile{budget: executionprofile.Budget{Profile: outbound.BoundedDocumentsProfile}}}
		if deletion, moving := running(bounded.DocumentBodyWorkers()); !deletion || moving != mover {
			test.Fatalf("mover %v: the API in the bounded documents profile runs deletion %v, mover %v", mover, deletion, moving)
		}
		external := &Runtime{Context: &app.Service{}, infrastructure: infrastructure,
			execution: &executionProfile{budget: executionprofile.Budget{Profile: outbound.BoundedWorkersProfile}}}
		if deletion, moving := running(external.DocumentBodyWorkers()); deletion || moving {
			test.Fatalf("mover %v: the API runs loops beside cxt-worker", mover)
		}
		mcp := &Runtime{infrastructure: infrastructure}
		if deletion, moving := running(mcp.DocumentBodyWorkers()); deletion || moving {
			test.Fatalf("mover %v: the MCP process runs loops", mover)
		}
		// The loops the API runs are the worker's own.
		recording := infrastructure.Store.(*recordingBodyStore)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		workers := api.DocumentBodyWorkers()
		var loops sync.WaitGroup
		for _, run := range []func(context.Context){workers.Deletion, workers.Mover} {
			if run == nil {
				continue
			}
			loops.Add(1)
			go func() {
				defer loops.Done()
				run(ctx)
			}()
		}
		loops.Wait()
		cancel()
		recording.mu.Lock()
		if recording.deletes != 1 || len(recording.moves) != map[bool]int{false: 0, true: 1}[mover] {
			test.Fatalf("mover %v: %d deletion passes, %d move passes", mover, recording.deletes, len(recording.moves))
		}
		recording.mu.Unlock()
	}
	postgresOnly := &Runtime{Context: &app.Service{}, infrastructure: &Infrastructure{Store: &recordingBodyStore{}}}
	if deletion, moving := running(postgresOnly.DocumentBodyWorkers()); deletion || moving {
		test.Fatal("the API runs body loops without an object store")
	}
	var missing *Runtime
	if deletion, moving := running(missing.DocumentBodyWorkers()); deletion || moving {
		test.Fatal("a nil runtime has body loops")
	}
}

type scriptedMoves struct {
	documentBodyWorker
	reports []store.DocumentMoveReport
	errs    []error
	seen    []store.DocumentMoveOptions
}

func (scripted *scriptedMoves) MoveColdDocumentBodies(_ context.Context, options store.DocumentMoveOptions) (store.DocumentMoveReport, error) {
	scripted.seen = append(scripted.seen, options)
	n := len(scripted.seen) - 1
	return scripted.reports[n], scripted.errs[n]
}

// The mover keeps its cycle from pass to pass: a full batch resumes after the
// pass's Next 30 s later with the same record of recent chunks; a pass that
// fails is tried again from the same place; a finished cycle waits a day and
// the next one starts from the first body with a new record.
func TestDocumentMoverPassKeepsItsCycle(test *testing.T) {
	first, second := domain.HashContent([]byte("first")), domain.HashContent([]byte("second"))
	failure := errors.New("bucket unavailable")
	scripted := &scriptedMoves{
		reports: []store.DocumentMoveReport{{More: true, Next: first}, {}, {More: true, Next: second}, {}, {}},
		errs:    []error{nil, failure, nil, nil, nil},
	}
	pass := documentMoverPass(scripted, 30*24*time.Hour)
	want := []struct {
		pause time.Duration
		err   error
	}{{documentMoverBusyPause, nil}, {documentBodyFailurePause, failure}, {documentMoverBusyPause, nil}, {documentMoverCyclePause, nil}, {documentMoverCyclePause, nil}}
	for i, step := range want {
		pause, err := pass(context.Background())
		if pause != step.pause || !errors.Is(err, step.err) {
			test.Fatalf("pass %d: pause %v, error %v; want %v, %v", i, pause, err, step.pause, step.err)
		}
	}
	seen := scripted.seen
	afters := []domain.ContentHash{"", first, first, second, ""}
	for i, options := range seen {
		if options.After != afters[i] || options.Recent == nil || options.Limit != documentMoverBatch {
			test.Fatalf("pass %d ran with %+v, want after %q", i, options, afters[i])
		}
	}
	if seen[1].Recent != seen[0].Recent || seen[2].Recent != seen[0].Recent || seen[3].Recent != seen[0].Recent {
		test.Fatal("a cycle did not keep its record of recent chunks")
	}
	if seen[4].Recent == seen[0].Recent {
		test.Fatal("a new cycle kept the record of the last one")
	}
}
