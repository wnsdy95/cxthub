package serverruntime

import (
	"context"
	"log"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The worker's loops for moved chunk bodies (CXT_DOCUMENT_STORAGE=s3): the
// deletion of the objects of deleted bodies always, and the mover of cold
// chunk bodies with CXT_DOCUMENT_MOVER=on. cxt-worker runs them in the bounded
// workers profile; otherwise the API process runs them (DocumentBodyLoops).
const (
	// documentMoverColdAge is how long a session's stored report has not
	// changed before the chunks it names may move; the chunks of the other
	// sessions stay, and every other chunk body may move.
	documentMoverColdAge = 30 * 24 * time.Hour
	// documentMoverBatch bounds the bodies one pass moves.
	documentMoverBatch = 500
	// A cycle walks every body once, a batch per pass; a full batch is
	// followed by the next one soon, and a finished cycle by the next one a
	// day later, which then starts by reading the recent sessions again.
	documentMoverBusyPause   = 30 * time.Second
	documentMoverCyclePause  = 24 * time.Hour
	documentDeletionBatch    = 200
	documentDeletionPause    = time.Minute
	documentBodyFailurePause = 5 * time.Minute

	documentBodyDeletionLoop = "document-body-deletion"
	documentBodyMoverLoop    = "document-body-mover"
)

type documentBodyWorker interface {
	MoveColdDocumentBodies(context.Context, store.DocumentMoveOptions) (store.DocumentMoveReport, error)
	DeleteQueuedDocumentBodies(context.Context, int) (store.DocumentDeletionReport, error)
}

// DocumentBodyWorkers are the loops for moved bodies that the API process
// runs itself when no external worker runs them, as it runs its other
// workers: cxtd alone would otherwise neither move cold bodies with
// CXT_DOCUMENT_MOVER=on nor delete the objects of deleted bodies, whose
// deletions would wait in their queue. A loop that does not run is nil.
type DocumentBodyWorkers struct {
	// Deletion deletes the bucket objects of deleted bodies; it runs with an
	// object store.
	Deletion func(context.Context)
	// Mover moves cold chunk bodies; it runs with CXT_DOCUMENT_MOVER=on.
	Mover func(context.Context)
}

// DocumentBodyWorkers answers the API process's loops for moved bodies: none
// in the bounded workers profile (cxt-worker runs them), for the MCP process,
// or without an object store.
func (runtime *Runtime) DocumentBodyWorkers() DocumentBodyWorkers {
	var workers DocumentBodyWorkers
	if runtime == nil || runtime.Context == nil || runtime.ExternalWorkers() {
		return workers
	}
	for _, binding := range documentBodyBindings(runtime.infrastructure) {
		switch binding.name {
		case documentBodyDeletionLoop:
			workers.Deletion = binding.run
		case documentBodyMoverLoop:
			workers.Mover = binding.run
		}
	}
	return workers
}

// documentBodyBindings are the loops the worker runs for moved bodies; none
// without an object store.
func documentBodyBindings(infrastructure *Infrastructure) []workerBinding {
	if infrastructure == nil || infrastructure.DocumentBodies == nil {
		return nil
	}
	bodies, ok := infrastructure.Store.(documentBodyWorker)
	if !ok {
		return nil
	}
	bindings := []workerBinding{{name: documentBodyDeletionLoop, run: func(ctx context.Context) {
		runDocumentBodyLoop(ctx, func(ctx context.Context) (time.Duration, error) {
			report, err := bodies.DeleteQueuedDocumentBodies(ctx, documentDeletionBatch)
			if report.Deleted+report.Failed > 0 {
				log.Printf("document bodies: deleted %d objects, %d deletions failed and wait, %d kept", report.Deleted, report.Failed, report.Kept)
			}
			if report.Deleted+report.Kept == documentDeletionBatch {
				return 0, err
			}
			return documentDeletionPause, err
		})
	}}}
	if infrastructure.DocumentMover {
		bindings = append(bindings, workerBinding{name: documentBodyMoverLoop, run: func(ctx context.Context) {
			runDocumentBodyLoop(ctx, documentMoverPass(bodies))
		}})
	}
	return bindings
}

// documentMoverPass answers the mover's pass, which keeps its cycle between
// passes: the record of the chunks recent sessions name, refreshed by each
// pass with the sessions updated since, and where the walk of the bodies
// resumes. A pass that fails keeps both and is tried again.
func documentMoverPass(bodies documentBodyWorker) func(context.Context) (time.Duration, error) {
	var recent *store.DocumentRecentChunks
	var next domain.ContentHash
	return func(ctx context.Context) (time.Duration, error) {
		if recent == nil {
			recent, next = store.NewDocumentRecentChunks(), ""
		}
		report, err := bodies.MoveColdDocumentBodies(ctx, store.DocumentMoveOptions{
			ColdBefore: time.Now().Add(-documentMoverColdAge), Limit: documentMoverBatch, After: next, Recent: recent})
		if report.Moved+report.Skipped > 0 {
			log.Printf("document bodies: moved %d chunk bodies (%d bytes), skipped %d; %d recent sessions keep %d chunks", report.Moved, report.MovedBytes, report.Skipped, report.RecentSessions, report.RecentChunks)
		}
		if err != nil {
			return documentBodyFailurePause, err
		}
		if report.More {
			next = report.Next
			return documentMoverBusyPause, nil
		}
		recent = nil
		return documentMoverCyclePause, nil
	}
}

// runDocumentBodyLoop runs pass until ctx ends, pausing for what it answers,
// or longer after an error.
func runDocumentBodyLoop(ctx context.Context, pass func(context.Context) (time.Duration, error)) {
	for ctx.Err() == nil {
		pause, err := pass(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("document bodies: %v", err)
			pause = max(pause, documentBodyFailurePause)
		}
		if pause <= 0 {
			continue
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
	}
}
