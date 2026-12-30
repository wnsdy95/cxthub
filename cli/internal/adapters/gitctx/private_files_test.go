package gitctx

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The small files cxt keeps beside a repository are replaced whole, are for
// this user only, and leave no unfinished file behind, also when the file
// cannot be put in its place.
func TestPrivateFilesAreReplacedWholeForThisUserOnly(t *testing.T) {
	ctx := context.Background()
	repo := branchIDTestRepo(t)
	key := domain.SessionUploadKey{Provider: domain.ProviderClaude, SessionID: "s1"}
	place := sessionLockPlace(t.TempDir())
	held, err := place.Lock(ctx, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Unlock()
	collector, err := collectorDir(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	given, err := branchSummaryGivenFile(ctx, repo, domain.ProviderClaude, "s1")
	if err != nil {
		t.Fatal(err)
	}
	for _, kept := range []struct {
		name, path string
		write      func(round string) error
	}{
		{"collector state", filepath.Join(collector, collectorStateFile), func(round string) error {
			return (&CollectorFiles{}).SaveCollectorState(ctx, repo, domain.CollectorState{Version: domain.CollectorStateVersion})
		}},
		{"send counter", filepath.Join(string(place), sessionLockName(key)+".sends"), func(string) error { return held.Sending() }},
		{"given branch", given, func(round string) error {
			return (&BranchSummaryGiven{}).SetGivenBranch(ctx, repo, domain.ProviderClaude, "s1", domain.BranchGiven{Branch: "branch-" + round})
		}},
	} {
		t.Run(kept.name, func(t *testing.T) {
			unfinished := func() (names []string) {
				entries, err := os.ReadDir(filepath.Dir(kept.path))
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), ".") {
						names = append(names, entry.Name())
					}
				}
				return names
			}
			for _, round := range []string{"one", "two"} {
				if err := kept.write(round); err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(kept.path)
				if err != nil || info.Size() == 0 {
					t.Fatalf("after round %s: %v %v", round, info, err)
				}
				if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
					t.Errorf("the file has mode %v, not 0600", info.Mode().Perm())
				}
			}
			if left := unfinished(); len(left) != 0 {
				t.Errorf("unfinished files after a write: %q", left)
			}
			// A folder with something in it in the file's place: nothing can
			// be renamed over it.
			if err := os.Remove(kept.path); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(kept.path, "x"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := kept.write("three"); err == nil {
				t.Error("a file that cannot be put in its place is no error")
			}
			if left := unfinished(); len(left) != 0 {
				t.Errorf("unfinished files after a failed write: %q", left)
			}
		})
	}
}
