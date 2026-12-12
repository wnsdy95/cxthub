package gitctx

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Sending replaces the send counter whole while another run reads it. On
// Windows a file that is open cannot be renamed over, so Sending waits for
// the reader (platform.Rename tries again) and then writes the new count;
// elsewhere the rename does not wait. The cli-windows CI job runs this on
// Windows (scripts/ci-windows-packages.txt).
func TestSendingReplacesTheCounterWhileARunReadsIt(t *testing.T) {
	place := sessionLockPlace(t.TempDir())
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "s1"}
	held, err := place.Lock(context.Background(), key, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Unlock()
	if err := held.Sending(); err != nil {
		t.Fatal(err)
	}
	// A run reading the counter holds it open, as os.ReadFile does.
	reader, err := os.Open(filepath.Join(string(place), sessionLockName(key)+".sends"))
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	go func() { time.Sleep(200 * time.Millisecond); released <- reader.Close() }()
	start := time.Now()
	if err := held.Sending(); err != nil {
		t.Fatalf("while a run read the counter: %v", err)
	}
	took := time.Since(start)
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && took < 100*time.Millisecond {
		t.Errorf("Sending took %v, before the reader let go", took)
	}
	if got := held.Sends(); got != 2 {
		t.Fatalf("the counter is %d after two sends, not 2", got)
	}
	t.Logf("Sending took %v while a run read the counter", took)
}
