package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/app"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/testenv"
)

// e2eStandIn starts a running stand-in as dir\cxt.exe where the system can
// run the test binary as one (Windows, in swap_windows_test.go); nil
// elsewhere.
var e2eStandIn func(t *testing.T, dir string) (string, Identity)

// TestWindowsUpdateAndUndoEndToEnd is cxt update and cxt update --undo of a
// Windows cxt over a local TLS server that stands in for GitHub Releases: the
// newest release from the redirect, the format 2 statement and its signature
// by a key the test made, the zip and the cxt.exe in it, the swap and the
// kept previous program; then the undo. It runs on every system, where the
// replacing is that of the system; on Windows the program replaced is a
// running stand-in, as a cxt that runs a hook while it updates.
func TestWindowsUpdateAndUndoEndToEnd(t *testing.T) {
	oldProblem := systemProblem
	t.Cleanup(func() { systemProblem = oldProblem })
	systemProblem = func() string { return "" } // a runner of GitHub Actions is elevated

	key := newTestKey(t)
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	newProgram := fakeProgram("9.9.9")
	archive := makeZip(t, zipEntry{name: "LICENSE", body: []byte("licence")}, zipEntry{name: "cxt.exe", body: newProgram, method: zip.Deflate})
	statement := []byte(fmt.Sprintf("cxt-release 2\nversion 9.9.9\ntag v9.9.9\nauto-after %s\n"+
		"platform linux_amd64 cxt_linux_amd64.tar.gz %s cxt %s\n"+
		"platform windows_amd64 %s %s %s %s\n",
		now.Add(-time.Hour).Format(time.RFC3339), sha([]byte("other")), sha([]byte("other")),
		domain.ReleaseArchiveNameV2("windows_amd64"), sha(archive), domain.ReleaseProgramNameV2("windows_amd64"), sha(newProgram)))
	if _, err := domain.ParseReleaseStatementV2(statement, "windows_amd64"); err != nil {
		t.Fatalf("the test's statement does not parse: %v", err)
	}
	server := newReleaseServer(t, "v9.9.9", map[string][]byte{
		domain.ReleaseStatementV2Name: statement,
		domain.ReleaseSignatureV2Name: key.sign(t, statement, defaultSig()),
		"cxt_windows_amd64.zip":       archive,
	})

	// The program to replace: a running stand-in on Windows, a file
	// elsewhere.
	bin, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var target string
	var self Identity
	if e2eStandIn != nil {
		target, self = e2eStandIn(t, bin)
	} else {
		target = filepath.Join(bin, "cxt.exe")
		self = writeProgram(t, target, fakeProgram("1.0.0"))
	}
	before, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	testenv.SetHome(t, home)
	store := NewStore(StoreOptions{Home: home, SystemFile: filepath.Join(home, "no-system-switch"), Getenv: func(string) string { return "" }, Root: boolPtr(false)})
	var tried []string
	installer := NewInstaller(InstallerOptions{Self: self, Version: "1.0.0", StateDir: store.Dir(), Executable: func() (string, error) { return target, nil },
		GOOS: "windows", GOARCH: "amd64", Translated: func() bool { return false }, Root: boolPtr(false), Getenv: func(string) string { return "" },
		Smoke: func(_ context.Context, program, _ string, _ bool) error {
			tried = append(tried, filepath.Base(program))
			return nil
		}})
	running, _ := domain.ParseReleaseVersion("1.0.0")
	svc := app.NewSelfUpdateService(domain.BuildRelease, running, server.source(), verifierFor(t, key), installer, store,
		func() time.Time { return now }, func() time.Duration { return 0 })
	ctx := context.Background()

	// cxt update.
	report, err := svc.Install(ctx)
	if err != nil || report.Outcome != domain.OutcomeInstalled || report.Newest != "9.9.9" || report.Path != target {
		t.Fatalf("cxt update: %+v %v", report, err)
	}
	if raw, _ := os.ReadFile(target); !bytes.Equal(raw, newProgram) {
		t.Fatalf("cxt.exe is not the new program")
	}
	// Only the format 2 statement and the Windows zip were read.
	server.mu.Lock()
	requests := slices.Clone(server.requests)
	server.mu.Unlock()
	for _, want := range []string{"/" + domain.ReleaseStatementV2Name, "/cxt_windows_amd64.zip"} {
		if !slices.ContainsFunc(requests, func(r string) bool { return filepath.Base(r) == want[1:] }) {
			t.Errorf("%s was not read: %v", want, requests)
		}
	}
	for _, r := range requests {
		if base := filepath.Base(r); base == domain.ReleaseStatementName || base == "cxt_windows_amd64.tar.gz" {
			t.Errorf("%s was read: %v", base, requests)
		}
	}
	// The candidate is tried in place (as .cxt-next-<r>.exe on Windows),
	// then at the path.
	prefix, suffix, _ := strings.Cut(candidatePattern, "*")
	if len(tried) != 2 || !strings.HasPrefix(tried[0], prefix) || !strings.HasSuffix(tried[0], suffix) || tried[1] != filepath.Base(target) {
		t.Errorf("tried %v", tried)
	}
	state := store.Load()
	if state.Installed == nil || state.Installed.To != "9.9.9" || state.Installed.SHA256 != sha(newProgram) || state.Previous == nil || state.Previous.SHA256 != sha(before) {
		t.Fatalf("state %+v", state)
	}
	if raw, err := os.ReadFile(filepath.Join(store.Dir(), "previous", "cxt")); err != nil || !bytes.Equal(raw, before) {
		t.Fatalf("the kept previous program: %v", err)
	}

	// cxt update --undo.
	undo, err := svc.Undo(ctx)
	if err != nil || undo.Outcome != domain.OutcomeRolledBack || undo.Previous != "1.0.0" {
		t.Fatalf("cxt update --undo: %+v %v", undo, err)
	}
	if raw, _ := os.ReadFile(target); !bytes.Equal(raw, before) {
		t.Fatal("cxt.exe is not the previous program after the undo")
	}
	if state := store.Load(); state.Skip != "9.9.9" || state.Installed != nil {
		t.Errorf("state after the undo %+v", state)
	}
}
