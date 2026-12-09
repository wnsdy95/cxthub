package serverruntime

import (
	"context"
	"log"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
)

// The worker's loops for moved chunk bodies (CXT_DOCUMENT_STORAGE=s3): the
// deletion of the objects of deleted bodies always, and the mover of cold
// chunk bodies with CXT_DOCUMENT_MOVER=on.
const (
	// documentMoverColdAge is how long a session's stored report has not
	// changed before its chunk bodies move.
	documentMoverColdAge = 30 * 24 * time.Hour
	// documentMoverBatch bounds the bodies one pass moves.
	documentMoverBatch = 500
	documentMoverPause = 10 * time.Minute
	// A full batch is followed by the next one sooner.
	documentMoverBusyPause   = 30 * time.Second
	documentDeletionBatch    = 200
	documentDeletionPause    = time.Minute
	documentBodyFailurePause = 5 * time.Minute
)

type documentBodyWorker interface {
	MoveColdDocumentBodies(context.Context, store.DocumentMoveOptions) (store.DocumentMoveReport, error)
	DeleteQueuedDocumentBodies(context.Context, int) (store.DocumentDeletionReport, error)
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
	bindings := []workerBinding{{name: "document-body-deletion", run: func(ctx context.Context) {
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
		bindings = append(bindings, workerBinding{name: "document-body-mover", run: func(ctx context.Context) {
			runDocumentBodyLoop(ctx, func(ctx context.Context) (time.Duration, error) {
				report, err := bodies.MoveColdDocumentBodies(ctx, store.DocumentMoveOptions{
					ColdBefore: time.Now().Add(-documentMoverColdAge), Limit: documentMoverBatch})
				if report.Moved+report.Skipped > 0 {
					log.Printf("document bodies: moved %d chunk bodies (%d bytes) of %d sessions, skipped %d", report.Moved, report.MovedBytes, len(report.Sessions), report.Skipped)
				}
				if report.More && err == nil {
					return documentMoverBusyPause, nil
				}
				return documentMoverPause, err
			})
		}})
	}
	return bindings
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
