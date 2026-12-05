package hostcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/githooks"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

func TestOneDriveFolderHoldsTheRepositoryOnlyWhenInsideIt(t *testing.T) {
	base := t.TempDir()
	drive := filepath.Join(base, "OneDrive - Contoso")
	env := map[string]string{"OneDriveCommercial": drive}
	get := func(name string) string { return env[name] }
	if got := oneDriveFolder(filepath.Join(drive, "src", "repo"), get); got != drive {
		t.Fatalf("oneDriveFolder(inside) = %q", got)
	}
	if got := oneDriveFolder(filepath.Join(base, "OneDrive - Contoso2", "repo"), get); got != "" {
		t.Fatalf("oneDriveFolder(sibling) = %q", got)
	}
	if got := oneDriveFolder(filepath.Join(base, "repo"), func(string) string { return "" }); got != "" {
		t.Fatalf("oneDriveFolder(no OneDrive) = %q", got)
	}
}

func TestHooksFactsFindATrackedHooksFolderAndCRLFScripts(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	var plain domain.HostFacts
	hooksFacts(repo, &plain)
	if plain.HooksInWorktree != "" || len(plain.CRLFHooks) != 0 {
		t.Fatalf("the Git directory's own hooks counted: %+v", plain)
	}
	run("config", "core.hooksPath", "tools/hooks")
	if err := os.MkdirAll(filepath.Join(repo, "tools", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	crlf := "#!/bin/sh\r\n" + githooks.Marker + "4 (managed by cxt)\r\nexit 0\r\n"
	if err := os.WriteFile(filepath.Join(repo, "tools", "hooks", "pre-push"), []byte(crlf), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "tools", "hooks", "post-commit"), []byte("#!/bin/sh\r\necho a user's hook\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var tracked domain.HostFacts
	hooksFacts(repo, &tracked)
	if tracked.HooksInWorktree != "tools/hooks" || len(tracked.CRLFHooks) != 1 || tracked.CRLFHooks[0] != "pre-push" {
		t.Fatalf("tracked hooks = %+v", tracked)
	}
}

func TestFactsAreReadOnlyWhereTheyApply(t *testing.T) {
	if runtime.GOOS == "windows" {
		facts := Facts(t.TempDir())
		if facts == nil || facts.SQLiteInstall != "winget install SQLite.SQLite" {
			t.Fatalf("Facts on Windows = %+v", facts)
		}
		return
	}
	if facts := Facts(t.TempDir()); facts != nil {
		t.Fatalf("Facts outside WSL = %+v", facts)
	}
}
