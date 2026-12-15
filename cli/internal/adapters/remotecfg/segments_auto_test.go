package remotecfg

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSegmentsAutoIsOnUnlessTurnedOff(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	// A repository without settings, or whose settings cannot be read, keeps the default.
	if !SegmentsAuto(root) {
		t.Fatal("the default must be on")
	}
	if err := configFixtureSave(root, Remotes{"origin": "http://127.0.0.1:8907/acme/demo"}); err != nil {
		t.Fatal(err)
	}
	if !SegmentsAuto(root) {
		t.Fatal("a repository with settings but no choice keeps the default")
	}
	if err := SetSegmentsAuto(ctx, root, "off"); err != nil || SegmentsAuto(root) {
		t.Fatalf("turned off: %v auto=%v", err, SegmentsAuto(root))
	}
	// Other settings stay as they were.
	if remotes, err := Load(root); err != nil || remotes["origin"] == "" {
		t.Fatalf("remotes after the change: %v %v", remotes, err)
	}
	for _, on := range []string{"on", ""} {
		if err := SetSegmentsAuto(ctx, root, "off"); err != nil {
			t.Fatal(err)
		}
		if err := SetSegmentsAuto(ctx, root, on); err != nil || !SegmentsAuto(root) {
			t.Fatalf("turned on with %q: %v", on, err)
		}
	}
	if err := SetSegmentsAuto(ctx, root, "sometimes"); err == nil || !SegmentsAuto(root) {
		t.Fatalf("an unknown value: %v", err)
	}
}

// The computer's name is sent with session reports only after the user
// turned it on; a repository whose settings cannot be read never sends it.
func TestSegmentsComputerIsOffUnlessTurnedOn(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if SegmentsComputer(root) {
		t.Fatal("the default must be off")
	}
	if err := configFixtureSave(root, Remotes{"origin": "http://127.0.0.1:8907/acme/demo"}); err != nil {
		t.Fatal(err)
	}
	if SegmentsComputer(root) {
		t.Fatal("a repository with settings but no choice keeps the default")
	}
	if err := SetSegmentsComputer(ctx, root, "on"); err != nil || !SegmentsComputer(root) {
		t.Fatalf("turned on: %v computer=%v", err, SegmentsComputer(root))
	}
	if remotes, err := Load(root); err != nil || remotes["origin"] == "" {
		t.Fatalf("remotes after the change: %v %v", remotes, err)
	}
	for _, off := range []string{"off", ""} {
		if err := SetSegmentsComputer(ctx, root, "on"); err != nil {
			t.Fatal(err)
		}
		if err := SetSegmentsComputer(ctx, root, off); err != nil || SegmentsComputer(root) {
			t.Fatalf("turned off with %q: %v", off, err)
		}
	}
	if err := SetSegmentsComputer(ctx, root, "yes"); err == nil || SegmentsComputer(root) {
		t.Fatalf("an unknown value: %v", err)
	}
}

// Another Claude session's words are uploaded unless the user turned them
// off; a repository whose settings cannot be read gets the stub.
func TestSegmentsPeerMessagesAreOnUnlessTurnedOff(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if !SegmentsPeerMessages(root) {
		t.Fatal("the default must be on")
	}
	if err := configFixtureSave(root, Remotes{"origin": "http://127.0.0.1:8907/acme/demo"}); err != nil {
		t.Fatal(err)
	}
	if err := SetSegmentsPeerMessages(ctx, root, "off"); err != nil || SegmentsPeerMessages(root) {
		t.Fatalf("turned off: %v words=%v", err, SegmentsPeerMessages(root))
	}
	if remotes, err := Load(root); err != nil || remotes["origin"] == "" {
		t.Fatalf("remotes after the change: %v %v", remotes, err)
	}
	for _, on := range []string{"on", ""} {
		if err := SetSegmentsPeerMessages(ctx, root, "off"); err != nil {
			t.Fatal(err)
		}
		if err := SetSegmentsPeerMessages(ctx, root, on); err != nil || !SegmentsPeerMessages(root) {
			t.Fatalf("turned on with %q: %v", on, err)
		}
	}
	if err := SetSegmentsPeerMessages(ctx, root, "maybe"); err == nil || !SegmentsPeerMessages(root) {
		t.Fatalf("an unknown value: %v", err)
	}
	broken := t.TempDir()
	if err := os.MkdirAll(filepath.Join(broken, ".cxt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, ".cxt", "config"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if SegmentsPeerMessages(broken) {
		t.Fatal("settings that cannot be read must give the stub")
	}
}
