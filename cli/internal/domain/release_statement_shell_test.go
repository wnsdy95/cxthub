//go:build monorepo

package domain

// These tests run 0.3.2's own statement parser, a frozen copy of the
// tagged code in testdata/v0.3.2, built here into a small program: on the
// contract's table of texts, and on the statement that
// scripts/sign-release.sh writes. A statement the owner's script writes
// that 0.3.2 refuses would strand every 0.3.2 computer.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// v032Commit is the commit tag v0.3.2 names: the code 0.3.2 computers run.
const v032Commit = "b0f41df3fa4b81c493a127a7801aa55976b5cafc"

// frozenV032Files are the files of 0.3.2's parser, as they are at v032Commit
// under cli/internal/domain/, kept in testdata/v0.3.2 with .txt appended.
var frozenV032Files = []string{"release_statement.go", "release_version.go"}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(dir, "..", "..", ".."))
}

// The frozen copy is the tagged code byte for byte. Without the commit (a
// shallow clone), there is nothing to compare with; scripts/compat-v032.sh,
// which needs the tag anyway, makes the same comparison and fails instead.
func TestFrozenV032ParserIsTheTaggedCode(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := repositoryRoot(t)
	if err := exec.Command("git", "-C", root, "cat-file", "-e", v032Commit+"^{commit}").Run(); err != nil {
		t.Skipf("commit %s (v0.3.2) is not in this clone; fetch it with: git fetch origin tag v0.3.2", v032Commit)
	}
	for _, name := range frozenV032Files {
		tagged, err := exec.Command("git", "-C", root, "show", v032Commit+":cli/internal/domain/"+name).Output()
		if err != nil {
			t.Fatalf("git show %s: %v", name, err)
		}
		frozen, err := os.ReadFile(filepath.Join("testdata", "v0.3.2", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(frozen, tagged) {
			t.Errorf("testdata/v0.3.2/%s.txt is not %s of v0.3.2; it must stay a copy of the code 0.3.2 computers run", name, name)
		}
	}
}

// frozenParserMain prints, for each file it is given, whether 0.3.2's parser
// accepts it and what it read; with -constants, the names and platforms.
const frozenParserMain = `package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"frozenv032/domain"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-constants" {
		fmt.Println(domain.ReleaseStatementName, domain.ReleaseSignatureName, domain.ReleaseBridgeSignatureName,
			domain.ReleaseSignatureNamespace, domain.ReleaseStatementLimit, domain.ReleaseSignatureLimit)
		for _, p := range domain.ReleasePlatforms {
			fmt.Println(p, domain.ReleaseArchiveName(p))
		}
		return
	}
	for _, path := range os.Args[1:] {
		text, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		st, err := domain.ParseReleaseStatement(text)
		if err != nil {
			fmt.Printf("%s\trefused\t%v\n", filepath.Base(path), err)
			continue
		}
		fmt.Printf("%s\taccepted\t%s %s %s", filepath.Base(path), st.Version, st.Tag, st.AutoAfter.UTC().Format(time.RFC3339Nano))
		for _, p := range domain.ReleasePlatforms {
			fmt.Printf(" %s=%s/%s", p, st.Archives[p], st.Binaries[p])
		}
		fmt.Println()
	}
}
`

// frozenParser builds 0.3.2's parser, from testdata/v0.3.2, into a program
// in a temporary folder of the test.
func frozenParser(t *testing.T) string {
	t.Helper()
	// Any go from 1.22 on builds it; GOTOOLCHAIN=local keeps it from
	// fetching another.
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("no go command on PATH to build the frozen 0.3.2 parser with: %v", err)
	}
	dir := t.TempDir()
	files := map[string]string{"go.mod": "module frozenv032\n\ngo 1.22\n", "main.go": frozenParserMain}
	for _, name := range frozenV032Files {
		b, err := os.ReadFile(filepath.Join("testdata", "v0.3.2", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Join("domain", name)] = string(b)
	}
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "frozen-parser")
	cmd := exec.Command(goBin, "build", "-o", out, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the frozen 0.3.2 parser: %v\n%s", err, output)
	}
	return out
}

// frozenVerdicts runs 0.3.2's parser on each text and returns its answer
// line for each, without the file name.
func frozenVerdicts(t *testing.T, parser string, texts []string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, text := range texts {
		path := filepath.Join(dir, fmt.Sprintf("%03d", i))
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	out, err := exec.Command(parser, paths...).Output()
	if err != nil {
		t.Fatalf("the frozen 0.3.2 parser: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != len(texts) {
		t.Fatalf("the frozen 0.3.2 parser answered %d times for %d texts:\n%s", len(lines), len(texts), out)
	}
	for i, line := range lines {
		_, verdict, _ := strings.Cut(line, "\t")
		lines[i] = verdict
	}
	return lines
}

// frozenAnswer is the line frozenParserMain prints for a statement it accepts.
func frozenAnswer(st ReleaseStatement) string {
	var b strings.Builder
	fmt.Fprintf(&b, "accepted\t%s %s %s", st.Version, st.Tag, st.AutoAfter.UTC().Format(time.RFC3339Nano))
	for _, p := range ReleasePlatforms {
		fmt.Fprintf(&b, " %s=%s/%s", p, st.Archives[p], st.Binaries[p])
	}
	return b.String()
}

// The contract's table is 0.3.2's verdicts: the frozen parser gives each
// one, and reads each accepted text as this tree's parser does.
func TestV032ParserGivesTheContractVerdicts(t *testing.T) {
	parser := frozenParser(t)
	out, err := exec.Command(parser, "-constants").Output()
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	fmt.Fprintln(&want, ReleaseStatementName, ReleaseSignatureName, ReleaseBridgeSignatureName, ReleaseSignatureNamespace, ReleaseStatementLimit, ReleaseSignatureLimit)
	for _, p := range ReleasePlatforms {
		fmt.Fprintln(&want, p, ReleaseArchiveName(p))
	}
	if string(out) != want.String() {
		t.Errorf("0.3.2 reads these names and platforms:\n%s\nthis tree has:\n%s", out, want.String())
	}

	vectors := releaseStatementVectors(t)
	texts := make([]string, len(vectors))
	for i, v := range vectors {
		texts[i] = v.text
	}
	for i, verdict := range frozenVerdicts(t, parser, texts) {
		v := vectors[i]
		accepted := strings.HasPrefix(verdict, "accepted\t")
		if accepted != v.accept {
			t.Errorf("%s: the table says accept=%v, but 0.3.2 answers %q", v.name, v.accept, verdict)
			continue
		}
		if accepted {
			st, err := ParseReleaseStatement([]byte(v.text))
			if err != nil {
				t.Errorf("%s: %v", v.name, err)
			} else if got := frozenAnswer(st); got != verdict {
				t.Errorf("%s: 0.3.2 reads\n%s\nthis tree reads\n%s", v.name, verdict, got)
			}
		}
	}
}

// The statement scripts/sign-release.sh writes is the one
// FormatReleaseStatement writes, and 0.3.2's parser accepts it.
func TestSignReleaseWritesWhatV032Accepts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("scripts/sign-release.sh runs on the owner's macOS or Linux computer")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	script := filepath.Join(repositoryRoot(t), "scripts", "sign-release.sh")
	parser := frozenParser(t)
	assets, local, out := t.TempDir(), t.TempDir(), t.TempDir()
	digest := func(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

	for _, c := range []struct {
		version, tag, autoAfter string
	}{
		{"0.3.3", "v0.3.3", "2026-12-03T09:00:00Z"},
		{"0.4.0-rc.1", "v0.4.0-rc.1", "2027-01-31T23:59:59Z"},
		{"12.345.6789", "v12.345.6789", "2030-02-28T00:00:00Z"},
	} {
		version, err := ParseReleaseVersion(c.version)
		if err != nil {
			t.Fatal(err)
		}
		autoAfter, err := time.Parse(time.RFC3339, c.autoAfter)
		if err != nil {
			t.Fatal(err)
		}
		want := ReleaseStatement{Version: version, Tag: c.tag, AutoAfter: autoAfter, Archives: map[string]string{}, Binaries: map[string]string{}}
		for _, p := range ReleasePlatforms {
			archive, program := []byte("archive of "+p+" for "+c.tag), []byte("program of "+p+" for "+c.tag)
			if err := os.WriteFile(filepath.Join(assets, ReleaseArchiveName(p)), archive, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(local, p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(local, p, "cxt"), program, 0o755); err != nil {
				t.Fatal(err)
			}
			want.Archives[p], want.Binaries[p] = digest(archive), digest(program)
		}
		statement := filepath.Join(out, c.tag+".txt")
		cmd := exec.Command(bash, "-c", `source "$1" && shift && write_statement "$@"`, "bash", script,
			c.version, c.tag, c.autoAfter, assets, local, statement)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("write_statement for %s: %v\n%s", c.tag, err, output)
		}
		written, err := os.ReadFile(statement)
		if err != nil {
			t.Fatal(err)
		}
		if formatted := FormatReleaseStatement(want); !bytes.Equal(written, formatted) {
			t.Fatalf("scripts/sign-release.sh wrote for %s:\n%s\nFormatReleaseStatement writes:\n%s", c.tag, written, formatted)
		}
		if verdict := frozenVerdicts(t, parser, []string{string(written)})[0]; verdict != frozenAnswer(want) {
			t.Fatalf("0.3.2 answers %q for the statement scripts/sign-release.sh wrote for %s:\n%s", verdict, c.tag, written)
		}
	}
}
