//go:build postgres

package serverruntime

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/gitevidence"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/webhookdelivery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// chunkCleanupStarted runs the chunk-maintenance binding until it has said at
// start which mode it got, and returns that line.
func chunkCleanupStarted(test *testing.T, bindings []workerBinding) string {
	test.Helper()
	var run func(context.Context)
	for _, binding := range bindings {
		if binding.name == "chunk-maintenance" {
			if run != nil {
				test.Fatal("two chunk-maintenance bindings")
			}
			run = binding.run
		}
	}
	if run == nil {
		test.Fatal("no chunk-maintenance binding")
	}
	var logs bytes.Buffer
	previous, flags := log.Writer(), log.Flags()
	log.SetOutput(&logs)
	log.SetFlags(0)
	defer func() { log.SetOutput(previous); log.SetFlags(flags) }()
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	run(stopped)
	return logs.String()
}

// The worker process's root hands the chunk cleanup the mode its sources carry
// (CXT_CHUNK_CLEANUP in cxt-worker), and the worker says at start which mode
// it got. The zero value is report. A root that handed the worker any other
// mode, such as delete when nothing is set, fails here.
func TestWave48PGFullRootHandsTheChunkCleanupItsMode(test *testing.T) {
	fixture := newWave48PGFixture(test)
	lines := map[domain.DocChunkCleanup]string{
		domain.DocChunkCleanupReport: "chunk cleanup reports only (CXT_CHUNK_CLEANUP=report): ",
		domain.DocChunkCleanupDelete: "chunk cleanup deletes (CXT_CHUNK_CLEANUP=delete): ",
		domain.DocChunkCleanupOff:    "chunk cleanup is off (CXT_CHUNK_CLEANUP=off): ",
	}
	expect := func(test *testing.T, output string, want domain.DocChunkCleanup) {
		test.Helper()
		if !strings.HasPrefix(output, lines[want]) || strings.Count(output, "\n") != 1 {
			test.Fatalf("chunk cleanup started with %q, want the %s line", output, want)
		}
	}
	for configured, want := range map[domain.DocChunkCleanup]domain.DocChunkCleanup{
		"":                           domain.DocChunkCleanupReport,
		domain.DocChunkCleanupReport: domain.DocChunkCleanupReport,
		domain.DocChunkCleanupDelete: domain.DocChunkCleanupDelete,
		domain.DocChunkCleanupOff:    domain.DocChunkCleanupOff,
	} {
		bindings, err := newApplicationWorkers(fixture.storage, ApplicationWorkerConfig{
			GitReader: gitevidence.NewGitHub(), NotificationSender: webhookdelivery.New(), ChunkCleanup: configured,
		})
		if err != nil {
			test.Fatal("application workers", configured, err)
		}
		expect(test, chunkCleanupStarted(test, bindings), want)
	}
	if _, err := newApplicationWorkers(fixture.storage, ApplicationWorkerConfig{
		GitReader: gitevidence.NewGitHub(), NotificationSender: webhookdelivery.New(), ChunkCleanup: "Delete",
	}); err == nil {
		test.Fatal("application workers accepted a chunk cleanup mode that is not one")
	}

	// The public root passes what its sources return on to those workers.
	worker, err := OpenWorker(context.Background(), func(store.Store) (ApplicationWorkerConfig, error) {
		return ApplicationWorkerConfig{
			GitReader: gitevidence.NewGitHub(), NotificationSender: webhookdelivery.New(), ChunkCleanup: domain.DocChunkCleanupDelete,
		}, nil
	})
	if err != nil {
		test.Fatal("full worker root", err)
	}
	test.Cleanup(func() { _ = worker.Close() })
	expect(test, chunkCleanupStarted(test, worker.bindings()), domain.DocChunkCleanupDelete)
}
