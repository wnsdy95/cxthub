package gitctx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// SuspectedTold remembers, in one small file for each session beside the
// collector's files, which questions about suspected strings a session was
// told of, so that a prompt says it once. It takes no lock and never fails a
// hook: at worst a session is told again.
type SuspectedTold struct{}

// NewSuspectedTold creates the adapter.
func NewSuspectedTold() SuspectedTold { return SuspectedTold{} }

const (
	suspectedToldDir = "suspected-told-v1"
	suspectedToldAge = 60 * 24 * time.Hour
	suspectedToldMax = 1 << 20
)

func suspectedToldFile(ctx context.Context, cwd, sessionID string) (string, bool) {
	if !domain.ValidAnchoredSessionID(sessionID) {
		return "", false
	}
	dir, err := collectorDir(ctx, cwd)
	return filepath.Join(dir, suspectedToldDir, sessionID), err == nil
}

// New reports whether one of codes was not told to the session. A session
// with no name is told at its start only.
func (SuspectedTold) New(ctx context.Context, cwd, sessionID string, codes []string) bool {
	file, ok := suspectedToldFile(ctx, cwd, sessionID)
	if !ok {
		return false
	}
	told := map[string]bool{}
	if info, err := os.Lstat(file); err == nil && info.Mode().IsRegular() && info.Size() <= suspectedToldMax {
		raw, _ := os.ReadFile(file)
		for _, code := range strings.Fields(string(raw)) {
			told[code] = true
		}
	}
	for _, code := range codes {
		if !told[code] {
			return true
		}
	}
	return false
}

// Tell remembers that the session was told of codes, and forgets the
// sessions that were told nothing for a long time.
func (SuspectedTold) Tell(ctx context.Context, cwd, sessionID string, codes []string) {
	file, ok := suspectedToldFile(ctx, cwd, sessionID)
	if !ok || os.MkdirAll(filepath.Dir(file), 0o700) != nil {
		return
	}
	pending, err := os.CreateTemp(filepath.Dir(file), ".pending-*")
	if err != nil {
		return
	}
	_, err = pending.WriteString(strings.Join(codes, "\n") + "\n")
	if closeErr := pending.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = platform.Rename(pending.Name(), file)
	}
	if err != nil {
		_ = os.Remove(pending.Name())
		return
	}
	entries, _ := os.ReadDir(filepath.Dir(file))
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && !info.IsDir() && time.Since(info.ModTime()) > suspectedToldAge {
			_ = os.Remove(filepath.Join(filepath.Dir(file), entry.Name()))
		}
	}
}
