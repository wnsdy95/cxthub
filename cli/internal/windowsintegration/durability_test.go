//go:build windowsintegration

package windowsintegration

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/platform"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/storage"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Integration test 4 of the Windows design: a lock another process holds is
// busy here, and free once that process closes it or ends.
func TestWindowsIntegrationLockBetweenProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update.lock")
	tryHere := func() bool {
		t.Helper()
		f, err := platform.OpenNoFollow(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		busy, err := platform.TryLock(f, platform.Exclusive)
		if err != nil {
			t.Fatal(err)
		}
		if !busy {
			if err := platform.Unlock(f); err != nil {
				t.Fatal(err)
			}
		}
		return !busy
	}

	other := startHelper(t)
	other.do("lock " + path)
	if tryHere() {
		t.Fatal("a lock another process holds was taken here")
	}
	other.do("close")
	if !tryHere() {
		t.Fatal("a lock the other process closed is still busy")
	}

	// A process that ends holding the lock releases it.
	crashing := startHelper(t)
	crashing.do("lock " + path)
	if tryHere() {
		t.Fatal("a lock another process holds was taken here")
	}
	crashing.kill()
	deadline := time.Now().Add(5 * time.Second)
	for !tryHere() {
		if time.Now().After(deadline) {
			t.Fatal("the lock of a process that ended is still busy")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Integration test 4: platform.Rename replaces a file that another process
// holds open for a moment without sharing it for deletion, as an antivirus
// scanner or another cxt reading it would. os.Rename fails meanwhile on
// Windows; on Unix nothing keeps a rename from happening.
func TestWindowsIntegrationRenameWhileAReaderHoldsTheFile(t *testing.T) {
	dir := t.TempDir()
	target, next := filepath.Join(dir, "update.json"), filepath.Join(dir, "update.json.tmp")
	for _, file := range []string{target, next} {
		if err := os.WriteFile(file, []byte(filepath.Base(file)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reader := startHelper(t)
	reader.do("hold " + target)
	if runtime.GOOS == "windows" {
		if err := os.Rename(next, target); err == nil {
			t.Fatal("os.Rename replaced a file another process holds; platform.Rename's retry would not be needed")
		}
	}
	released := make(chan error, 1)
	go func() {
		defer close(released)
		time.Sleep(300 * time.Millisecond)
		released <- reader.send("close")
	}()
	renameErr := platform.Rename(next, target)
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if renameErr != nil {
		t.Fatalf("platform.Rename while the reader held the file for 300 ms: %v", renameErr)
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "update.json.tmp" {
		t.Fatalf("the file after the rename: %q %v", raw, err)
	}
}

// Integration test 4: a file cxt holds open with platform.OpenShared can be
// renamed by another process, as an agent renames its session record, and
// cxt still reads what it opened.
func TestWindowsIntegrationOpenSharedLetsAnotherProcessRename(t *testing.T) {
	dir := t.TempDir()
	path, moved := filepath.Join(dir, "session.jsonl"), filepath.Join(dir, "moved.jsonl")
	if err := os.WriteFile(path, []byte("line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := platform.OpenShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	agent := startHelper(t)
	agent.do("rename " + path + " " + moved)
	buf := make([]byte, 16)
	if n, err := f.Read(buf); err != nil || string(buf[:n]) != "line\n" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}
	// What cxt reads through providerfs is opened the same way.
	if err := os.WriteFile(path, []byte("again\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := providerfs.OpenRegularFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	agent.do("rename " + path + " " + filepath.Join(dir, "moved-again.jsonl"))
}

// Integration test 5: folder sync and atomic writes on this system's file
// system, and the writes of .cxt/config and the local store, which sync
// their folders.
func TestWindowsIntegrationDurableWrites(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := platform.SyncDir(root); err != nil {
		t.Fatalf("SyncDir: %v", err)
	}
	// Replacing a file, also one that is open for reading meanwhile.
	path := filepath.Join(root, "state.json")
	for _, body := range []string{"first\n", "second\n"} {
		if err := providerfs.WriteRegularFileAtomic(path, []byte(body), 0o600); err != nil {
			t.Fatalf("WriteRegularFileAtomic: %v", err)
		}
	}
	// A reader that holds the file for a moment, as another cxt reading
	// update.json would. Windows refuses to rename over a file that is open,
	// even one opened with FILE_SHARE_DELETE as OpenRegularFile opens it
	// (seen on windows-latest), so the write waits for the reader through
	// platform.Rename's retry.
	open, err := providerfs.OpenRegularFile(path)
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = open.Close()
		close(closed)
	}()
	if err := providerfs.WriteRegularFileAtomic(path, []byte("third\n"), 0o600); err != nil {
		t.Fatalf("WriteRegularFileAtomic while a reader held the file for 300 ms: %v", err)
	}
	<-closed
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "third\n" {
		t.Fatalf("the replaced file: %q %v", raw, err)
	}
	if err := providerfs.WriteRepoFileDurable(root, filepath.Join("a", "b", "journal.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("WriteRepoFileDurable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a", "b", "journal.json")); err != nil {
		t.Fatal(err)
	}

	// .cxt/config.
	repo := filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	observed, err := remotecfg.Observe(ctx, repo)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if err := remotecfg.Add(ctx, observed, "origin", "https://cxthub.example/acme/demo", nil); err != nil {
		t.Fatalf("writing .cxt/config: %v", err)
	}
	if remotes, err := remotecfg.Load(repo); err != nil || remotes["origin"] == "" {
		t.Fatalf(".cxt/config read back: %v %v", remotes, err)
	}

	// The local store.
	store := storage.NewFileStore(repo)
	bundle := domain.SettingsBundle{Kind: "claude", UpdatedAt: time.Now(),
		Files: []domain.SettingsFile{{Path: "settings.json", ContentB64: base64.StdEncoding.EncodeToString([]byte("{}\n"))}}}
	hash, err := store.PutSettingsObject(ctx, bundle)
	if err != nil {
		t.Fatalf("a store write: %v", err)
	}
	if got, err := store.GetSettingsObject(ctx, hash); err != nil || len(got.Files) != 1 {
		t.Fatalf("the store read back: %+v %v", got, err)
	}
}
