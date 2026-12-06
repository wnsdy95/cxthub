package agenthooks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

const (
	hooksDir  = "agent-hooks"
	claimsDir = "claims"
	// ClaimWindow is how long a claim stands. The hooks Claude Code runs
	// for one event start together, well inside it; the same event with
	// the same input again later than this is acted on again.
	ClaimWindow = 5 * time.Second
	// claimsAge is when a claim file is old enough to delete.
	claimsAge = 24 * time.Hour
)

// Claim says whether this hook is the first to give a summary for this
// input of this event: Claude Code runs both the user-level and the
// project-level entry for one event, with the same input, at the same
// moment. The first to take the claim acts, the others see it and step
// aside. Where the claim cannot be read or written, the hook acts: a second
// summary costs little, a missing one leaves the session without it.
func Claim(ctx context.Context, provider, event string, input []byte) bool {
	dir, err := cxtDir()
	if err != nil {
		return true
	}
	dir = filepath.Join(dir, hooksDir, claimsDir)
	if err := providerfs.EnsureRealDir(dir, 0o700); err != nil {
		return true
	}
	sum := sha256.New()
	_, _ = io.WriteString(sum, provider+"\x00"+event+"\x00")
	_, _ = sum.Write(input)
	name := hex.EncodeToString(sum.Sum(nil))[:32]
	f, err := platform.OpenNoFollow(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true
	}
	defer f.Close()
	wait, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := platform.Lock(wait, f, platform.Exclusive, 5*time.Millisecond); err != nil {
		return true
	}
	defer platform.Unlock(f)
	now := time.Now()
	buf := make([]byte, 32)
	n, _ := f.ReadAt(buf, 0)
	if at, err := strconv.ParseInt(strings.TrimSpace(string(buf[:n])), 10, 64); err == nil {
		if age := now.Sub(time.Unix(0, at)); age >= 0 && age < ClaimWindow {
			return false
		}
	}
	stamp := strconv.FormatInt(now.UnixNano(), 10)
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt([]byte(stamp), 0)
	}
	pruneClaims(dir, name, now)
	return true
}

// pruneClaims deletes claim files nobody has used for a day, a few at a time.
func pruneClaims(dir, keep string, now time.Time) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	names, _ := d.Readdirnames(64)
	_ = d.Close()
	for _, name := range names {
		if name == keep {
			continue
		}
		path := filepath.Join(dir, name)
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > claimsAge {
			_ = os.Remove(path)
		}
	}
}

// NoteRun remembers that the tool ran a cxt hook now, so that cxt doctor
// can tell hooks that are installed but never run (Codex has not been asked
// to approve them yet) from hooks that run.
func NoteRun(provider string) {
	dir, err := cxtDir()
	if err != nil || (provider != "claude" && provider != "codex") {
		return
	}
	dir = filepath.Join(dir, hooksDir)
	if providerfs.EnsureRealDir(dir, 0o700) != nil {
		return
	}
	stampFile(filepath.Join(dir, provider+"-ran"))
}

// NoteAdded remembers that cxt setup added the provider's hooks now.
func NoteAdded(provider string) {
	dir, err := cxtDir()
	if err != nil {
		return
	}
	dir = filepath.Join(dir, hooksDir)
	if providerfs.EnsureRealDir(dir, 0o700) != nil {
		return
	}
	stampFile(filepath.Join(dir, provider+"-added"))
}

func stampFile(path string) {
	now := time.Now()
	if err := os.Chtimes(path, now, now); err == nil {
		return
	}
	if f, err := platform.OpenNoFollow(path, os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_ = f.Close()
	}
}

// stamp returns when the stamp file was last touched; zero when never.
func stamp(name string) time.Time {
	dir, err := cxtDir()
	if err != nil {
		return time.Time{}
	}
	info, err := os.Lstat(filepath.Join(dir, hooksDir, name))
	if err != nil || !info.Mode().IsRegular() {
		return time.Time{}
	}
	return info.ModTime()
}
