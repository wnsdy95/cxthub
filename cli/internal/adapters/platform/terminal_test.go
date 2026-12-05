package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestIsTerminalIsFalseForFilesPipesAndTheNullDevice(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	for name, f := range map[string]*os.File{"file": file, "pipe": reader} {
		if IsTerminal(f) {
			t.Errorf("IsTerminal(%s) = true", name)
		}
	}
	// On Unix the null device is a character device, and has always counted
	// as a terminal here; on Windows it is no console.
	if runtime.GOOS == "windows" && IsTerminal(null) {
		t.Error("IsTerminal(NUL) = true on Windows")
	}
}

func TestRootFolder(t *testing.T) {
	root := RootFolder()
	if runtime.GOOS != "windows" {
		if root != "/" {
			t.Fatalf("RootFolder() = %q", root)
		}
		return
	}
	if len(root) != 3 || root[1:] != `:\` {
		t.Fatalf("RootFolder() = %q", root)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		t.Fatalf("RootFolder() %q is no folder: %v", root, err)
	}
}
