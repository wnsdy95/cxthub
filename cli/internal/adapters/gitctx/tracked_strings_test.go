package gitctx

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func trackedRepository(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "core.autocrlf=false", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-q", "--allow-empty", "-m", "files")
	return root
}

func TestTrackedStringsFindsWhatTextFilesOfHeadHold(t *testing.T) {
	root := trackedRepository(t, map[string]string{
		"a.txt":             "first alpha-value-1 and\nlast line holds beta-value-2",
		"dir/[odd] *.txt":   "gamma-value-3\n",
		"dir/copy.txt":      "gamma-value-3\n",
		"image.bin":         "\x00\x01 delta-value-4 \x00",
		".gitattributes":    "opaque.txt -diff\n",
		"opaque.txt":        "epsilon-value-5\n",
		"nested.txt":        "zeta-value-6-and-its-longer-form\n",
		"short.txt":         "has q7 in it\n",
		"deep/er/empty.txt": "",
	})
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("eta-value-7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	values := []string{"alpha-value-1", "beta-value-2", "gamma-value-3", "delta-value-4", "epsilon-value-5", "zeta-value-6",
		"zeta-value-6-and-its-longer-form", "eta-value-7", "theta-value-8", "two\nlines"}
	want := map[string]bool{"alpha-value-1": true, "beta-value-2": true, "gamma-value-3": true, "zeta-value-6": true, "zeta-value-6-and-its-longer-form": true}
	asked := append([]string{}, values...)
	got, err := TrackedStrings(context.Background(), root, asked)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %v, want %v", got, err, want)
	}
	if !reflect.DeepEqual(asked, values) {
		t.Fatalf("the values asked about were changed: %v", asked)
	}
	// Values too short to be looked for first are asked of Git.
	want = maps.Clone(want)
	want["q7"] = true
	got, err = TrackedStrings(context.Background(), root, append(asked, "q7", "q8"))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("with short values: %v %v, want %v", got, err, want)
	}
}

// More files hold the values than a command line names.
func TestTrackedStringsInManyFiles(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 300; i++ {
		files[fmt.Sprintf("%s/%03d.txt", strings.Repeat("folder", 12), i)] = fmt.Sprintf("common-value and own-value-%03d\n", i)
	}
	root := trackedRepository(t, files)
	got, err := TrackedStrings(context.Background(), root, []string{"common-value", "own-value-299", "own-value-300"})
	if want := map[string]bool{"common-value": true, "own-value-299": true}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %v", got, err)
	}
}

func TestTrackedStringsWithoutACommit(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, err := TrackedStrings(context.Background(), root, []string{"some-value"}); err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestTrackedSearchFindsEveryStringATextHolds(t *testing.T) {
	random := rand.New(rand.NewSource(11))
	text := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = "ab\n\x00\xff"[random.Intn(5)]
		}
		return string(b)
	}
	held := 0
	for range 5000 {
		var values []string
		for range 1 + random.Intn(12) {
			values = append(values, text(trackedGram+random.Intn(4)))
		}
		in := text(random.Intn(200))
		found, want := map[string]bool{}, map[string]bool{}
		newTrackedSearch(values).find([]byte(in), func(value string) { found[value] = true })
		for _, value := range values {
			if bytes.Contains([]byte(in), []byte(value)) {
				want[value] = true
			}
		}
		if held += len(want); !reflect.DeepEqual(found, want) {
			t.Fatalf("%q in %q: %v, want %v", values, in, found, want)
		}
	}
	if held == 0 {
		t.Fatal("no text held a string")
	}
}
