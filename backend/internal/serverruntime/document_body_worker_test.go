package serverruntime

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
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
// only with CXT_DOCUMENT_MOVER=on, and then only those of sessions cold for
// 30 days, a bounded batch at a time.
func TestWorkerDocumentBodyLoopsFollowTheFlags(test *testing.T) {
	for _, mover := range []bool{false, true} {
		recording := &recordingBodyStore{}
		bindings := documentBodyBindings(&Infrastructure{Store: recording, DocumentBodies: nopBodies{}, DocumentMover: mover})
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
			if options.DryRun || options.Limit != documentMoverBatch || cold < 30*24*time.Hour || cold > 30*24*time.Hour+time.Minute {
				test.Fatalf("a move pass ran with %+v", options)
			}
		}
		recording.mu.Unlock()
	}
	if bindings := documentBodyBindings(&Infrastructure{Store: &recordingBodyStore{}}); len(bindings) != 0 {
		test.Fatal("loops run without an object store")
	}
}
