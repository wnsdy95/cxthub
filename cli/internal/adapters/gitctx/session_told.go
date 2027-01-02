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

// SessionTold remembers, in one small file for each session beside the
// collector's files, what a session was told of, so that a prompt says it
// once. It takes no lock and never fails a hook: at worst a session is told
// again.
type SessionTold struct{ dir string }

// NewSuspectedTold remembers the questions about suspected strings.
func NewSuspectedTold() SessionTold { return SessionTold{"suspected-told-v1"} }

// NewFailingTold remembers since when the uploads failed.
func NewFailingTold() SessionTold { return SessionTold{"failing-told-v1"} }

const (
	sessionToldAge = 60 * 24 * time.Hour
	sessionToldMax = 1 << 20
)

func (t SessionTold) file(ctx context.Context, cwd, sessionID string) (string, bool) {
	if !domain.ValidAnchoredSessionID(sessionID) {
		return "", false
	}
	dir, err := collectorDir(ctx, cwd)
	return filepath.Join(dir, t.dir, sessionID), err == nil
}

// New reports whether one of codes was not told to the session. A session
// with no name is told at its start only.
func (t SessionTold) New(ctx context.Context, cwd, sessionID string, codes []string) bool {
	file, ok := t.file(ctx, cwd, sessionID)
	if !ok {
		return false
	}
	told := map[string]bool{}
	if info, err := os.Lstat(file); err == nil && info.Mode().IsRegular() && info.Size() <= sessionToldMax {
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
func (t SessionTold) Tell(ctx context.Context, cwd, sessionID string, codes []string) {
	file, ok := t.file(ctx, cwd, sessionID)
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
		if info, err := entry.Info(); err == nil && !info.IsDir() && time.Since(info.ModTime()) > sessionToldAge {
			_ = os.Remove(filepath.Join(filepath.Dir(file), entry.Name()))
		}
	}
}
