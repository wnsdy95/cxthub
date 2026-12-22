package capture

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// SuspectedFiles keeps what cxt remembers of suspected strings beside Git's
// own files, shared by the worktrees of a clone and never in a working tree.
type SuspectedFiles struct {
	mu   sync.Mutex
	dirs map[string]string
}

// NewSuspectedFiles creates the adapter.
func NewSuspectedFiles() *SuspectedFiles { return &SuspectedFiles{dirs: map[string]string{}} }

const (
	suspectedStateFile  = "suspected-v1.json"
	suspectedBrokenFile = "suspected-v1.broken.json"
	suspectedLockFile   = "suspected.lock"
	// suspectedLockWait is how long a change waits for another cxt to end
	// its own, which takes milliseconds.
	suspectedLockWait = 3 * time.Second
)

// dir is the folder of the state, asked of Git once for each repository.
func (f *SuspectedFiles) dir(repoRoot string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if dir, ok := f.dirs[repoRoot]; ok {
		return dir, nil
	}
	common, err := gitctx.CommonDir(context.Background(), repoRoot)
	if err != nil {
		return "", err
	}
	f.dirs[repoRoot] = filepath.Join(common, "cxt")
	return f.dirs[repoRoot], nil
}

// Load reads the state (SuspectedStore).
func (f *SuspectedFiles) Load(repoRoot string) (domain.SuspectedState, SuspectedStateFound, error) {
	dir, err := f.dir(repoRoot)
	if err != nil {
		// Outside a Git repository there is no state, and nothing to upload.
		return domain.SuspectedState{}, SuspectedStateMissing, nil
	}
	return loadSuspected(dir)
}

func loadSuspected(dir string) (domain.SuspectedState, SuspectedStateFound, error) {
	// Read without the lock: another cxt may be replacing it.
	raw, err := platform.ReadFile(filepath.Join(dir, suspectedStateFile))
	if errors.Is(err, os.ErrNotExist) {
		return domain.SuspectedState{}, SuspectedStateMissing, nil
	}
	if err != nil {
		return domain.SuspectedState{}, SuspectedStateMissing, err
	}
	var state domain.SuspectedState
	if json.Unmarshal(raw, &state) != nil || state.Version < 1 {
		return domain.SuspectedState{}, SuspectedStateBroken, nil
	}
	if state.Version > domain.SuspectedStateVersion {
		return domain.SuspectedState{}, SuspectedStateMissing, fmt.Errorf("%s was written by a newer cxt", suspectedStateFile)
	}
	if state.Of("") == "" {
		return domain.SuspectedState{}, SuspectedStateBroken, nil
	}
	return state, SuspectedStateRead, nil
}

// Update changes the state under a lock (SuspectedStore).
func (f *SuspectedFiles) Update(repoRoot string, change func(*domain.SuspectedState) error) error {
	dir, err := f.dir(repoRoot)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := platform.OpenNoFollow(filepath.Join(dir, suspectedLockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), suspectedLockWait)
	defer cancel()
	if err := platform.Lock(ctx, lock, platform.Exclusive, 20*time.Millisecond); err != nil {
		return fmt.Errorf("another cxt holds %s: %w", suspectedLockFile, err)
	}
	defer platform.Unlock(lock)
	state, found, err := loadSuspected(dir)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, suspectedStateFile)
	if found != SuspectedStateRead {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return err
		}
		state = domain.SuspectedState{Version: domain.SuspectedStateVersion, Key: hex.EncodeToString(key), Asking: found == SuspectedStateBroken}
	}
	if err := change(&state); err != nil {
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if found == SuspectedStateBroken {
		if err := platform.Rename(path, filepath.Join(dir, suspectedBrokenFile)); err != nil {
			return err
		}
	}
	temp, err := os.CreateTemp(dir, "."+suspectedStateFile+".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return platform.Rename(temp.Name(), path)
}

// Tracked answers which values a tracked file holds (TrackedStrings).
func (f *SuspectedFiles) Tracked(ctx context.Context, repoRoot string, values []string) (map[string]bool, error) {
	return gitctx.TrackedStrings(ctx, repoRoot, append([]string(nil), values...))
}

var _ SuspectedStore = (*SuspectedFiles)(nil)
