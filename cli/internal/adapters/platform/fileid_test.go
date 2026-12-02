package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func fileIDOf(t *testing.T, path string) FileIdentity {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	id, err := FileID(f)
	if err != nil {
		t.Fatal(err)
	}
	if id == (FileIdentity{}) {
		t.Fatalf("%s has an empty identity", path)
	}
	return id
}

// Two opens of one file, and a hard link to it, have its identity; another
// file, and a file renamed into its place, have another.
func TestFileIDTellsFilesApart(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, name := range []string{a, b} {
		if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	first := fileIDOf(t, a)
	if again := fileIDOf(t, a); again != first {
		t.Fatalf("one file has two identities: %+v and %+v", first, again)
	}
	if other := fileIDOf(t, b); other == first {
		t.Fatalf("two files have one identity: %+v", other)
	}
	link := filepath.Join(dir, "link")
	if err := os.Link(a, link); err != nil {
		t.Fatal(err)
	}
	if linked := fileIDOf(t, link); linked != first {
		t.Fatalf("a hard link has another identity: %+v and %+v", first, linked)
	}
	if err := os.Rename(b, a); err != nil {
		t.Fatal(err)
	}
	if replaced := fileIDOf(t, a); replaced == first {
		t.Fatalf("a file renamed into the place of another has its identity: %+v", replaced)
	}
}
