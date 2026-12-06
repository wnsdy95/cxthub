package agenthooks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"
)

// setUpMarked says a folder is set up when it holds the file "set-up".
func setUpMarked(path string) bool {
	_, err := os.Stat(filepath.Join(path, "set-up"))
	return err == nil
}

func markedFolder(t *testing.T, parent string, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{parent}, parts...)...)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "set-up"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return Canonical(path)
}

func TestTheRepositoryListUnderConcurrentSetups(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	projects := t.TempDir()
	const n = 24
	paths := make([]string, n)
	for i := range paths {
		paths[i] = markedFolder(t, projects, fmt.Sprintf("repo-%02d", i))
	}
	var wg sync.WaitGroup
	errs := make(chan error, n*2)
	for i := range paths {
		for j := 0; j < 2; j++ {
			wg.Add(1)
			go func(path string) {
				defer wg.Done()
				errs <- AddRepository(context.Background(), path, setUpMarked)
			}(paths[i])
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	listed := Repositories(nil)
	if len(listed) != n {
		t.Fatalf("listed %d of %d: %v", len(listed), n, listed)
	}
	seen := map[string]bool{}
	for _, path := range listed {
		seen[path] = true
	}
	for _, path := range paths {
		if !seen[path] {
			t.Fatalf("%s lost", path)
		}
	}
	file := filepath.Join(home, ".cxt", "repositories.json")
	if info, err := os.Stat(file); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("file: %v %v", info, err)
	}
	// A path that is no longer set up is dropped at the next addition, and
	// is not returned meanwhile.
	if err := os.Remove(filepath.Join(paths[3], "set-up")); err != nil {
		t.Fatal(err)
	}
	if got := Repositories(setUpMarked); len(got) != n-1 {
		t.Fatalf("still set up: %d", len(got))
	}
	if err := AddRepository(context.Background(), paths[0], setUpMarked); err != nil {
		t.Fatal(err)
	}
	listed = Repositories(nil)
	if len(listed) != n-1 || listed[len(listed)-1] != paths[0] {
		t.Fatalf("after dropping: %v", listed)
	}
	for _, path := range listed {
		if path == paths[3] {
			t.Fatal("the stale path stayed")
		}
	}
}

func TestTargetsAreTheRepositoriesUnderAFolderAndTheOneHoldingIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	a := markedFolder(t, root, "code", "a")
	b := markedFolder(t, root, "code", "group", "b")
	other := markedFolder(t, root, "elsewhere", "c")
	for _, path := range []string{b, other, a} {
		if err := AddRepository(context.Background(), path, setUpMarked); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	code := filepath.Join(root, "code")
	if got := Targets(ctx, code, 8, setUpMarked); !reflect.DeepEqual(got, []string{a, b}) {
		t.Fatalf("under code: %v", got)
	}
	if got := Targets(ctx, code, 1, setUpMarked); !reflect.DeepEqual(got, []string{a}) {
		t.Fatalf("limited: %v", got)
	}
	inside := filepath.Join(a, "src", "deep")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Targets(ctx, inside, 8, setUpMarked); !reflect.DeepEqual(got, []string{a}) {
		t.Fatalf("inside a: %v", got)
	}
	if got := Targets(ctx, filepath.Join(root, "codex"), 8, setUpMarked); len(got) != 0 {
		t.Fatalf("a sibling with a common prefix: %v", got)
	}
	done, cancel := context.WithTimeout(ctx, -time.Second)
	defer cancel()
	if got := Targets(done, code, 8, setUpMarked); len(got) != 0 {
		t.Fatalf("after the deadline: %v", got)
	}
}

func TestClaimLetsTheFirstAct(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx := context.Background()
	input := []byte(`{"session_id":"s","cwd":"/x"}`)
	if !Claim(ctx, "claude", "Stop", input) {
		t.Fatal("the first did not get the claim")
	}
	if Claim(ctx, "claude", "Stop", input) {
		t.Fatal("the second got the claim")
	}
	if !Claim(ctx, "claude", "SessionEnd", input) || !Claim(ctx, "claude", "Stop", []byte(`{"session_id":"t"}`)) || !Claim(ctx, "codex", "Stop", input) {
		t.Fatal("another event, input or tool was refused")
	}
	// Concurrent hooks: exactly one acts.
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := 0
	other := []byte(`{"session_id":"u"}`)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if Claim(ctx, "claude", "UserPromptSubmit", other) {
				mu.Lock()
				got++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if got != 1 {
		t.Fatalf("%d acted", got)
	}
	// After the window the same input is acted on again.
	dir := filepath.Join(home, ".cxt", "agent-hooks", "claims")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		old := fmt.Sprint(time.Now().Add(-2 * ClaimWindow).UnixNano())
		if err := os.WriteFile(filepath.Join(dir, entry.Name()), []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !Claim(ctx, "claude", "Stop", input) {
		t.Fatal("an old claim still stood")
	}
}
