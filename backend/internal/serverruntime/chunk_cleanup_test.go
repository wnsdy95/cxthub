package serverruntime

import (
	"errors"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func TestChunkCleanupFromEnvironmentDefaultsToReport(test *testing.T) {
	for configured, want := range map[string]domain.DocChunkCleanup{
		"": domain.DocChunkCleanupReport, " ": domain.DocChunkCleanupReport,
		"off": domain.DocChunkCleanupOff, "report": domain.DocChunkCleanupReport,
		"delete": domain.DocChunkCleanupDelete, " delete\n": domain.DocChunkCleanupDelete,
	} {
		test.Setenv("CXT_CHUNK_CLEANUP", configured)
		if got, err := ChunkCleanupFromEnvironment(); err != nil || got != want {
			test.Fatalf("CXT_CHUNK_CLEANUP=%q: %q %v, want %q", configured, got, err, want)
		}
	}
	for _, configured := range []string{"Delete", "REPORT", "on", "true", "1", "dry-run", "delete,report"} {
		test.Setenv("CXT_CHUNK_CLEANUP", configured)
		// The message names the setting and its values, not what was set.
		got, err := ChunkCleanupFromEnvironment()
		if got != "" || !errors.Is(err, domain.ErrValidation) || err.Error() != domain.ErrValidation.Error()+": CXT_CHUNK_CLEANUP must be off, report or delete" {
			test.Fatalf("CXT_CHUNK_CLEANUP=%q was not refused clearly: %q %v", configured, got, err)
		}
	}
}
