//go:build unix

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// A file this process made is its user's; one that root gives another user
// is not.
func TestIsOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if mine := isOwnerOf(t, path); !mine {
		t.Fatal("a file this process made is not its user's")
	}
	if os.Geteuid() != 0 {
		t.Skip("only root can give a file to another user")
	}
	if err := os.Chown(path, 4242, 4242); err != nil {
		t.Fatal(err)
	}
	if mine := isOwnerOf(t, path); mine {
		t.Fatal("a file of user 4242 is said to be root's")
	}
}

func isOwnerOf(t *testing.T, path string) bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	mine, err := IsOwner(f)
	if err != nil {
		t.Fatal(err)
	}
	return mine
}

func TestIsElevatedIsRoot(t *testing.T) {
	elevated, err := IsElevated()
	if err != nil || elevated != (os.Geteuid() == 0) {
		t.Fatalf("elevated %v, %v, as user %d", elevated, err, os.Geteuid())
	}
}
