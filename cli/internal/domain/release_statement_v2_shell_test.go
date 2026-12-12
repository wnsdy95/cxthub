//go:build monorepo

package domain

// These tests run the first format 2 reader, a frozen copy of the parser as
// the first release with one shipped it, built here into a small program:
// on the table of format 2 rules, and on every statement
// scripts/sign-release.sh writes. A statement the owner's script writes that
// the first reader refuses would strand every computer that runs it (design
// invariant I6).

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

// frozenV2R1 is the first format 2 reader, release_statement_v2.go as the
// first release with it shipped it. It is compiled with the frozen 0.3.2
// files it uses (ParseReleaseVersion and lowerHexSHA256), which are this
// tree's byte for byte (TestFrozenV032ParserIsTheTaggedCode and the release
// contract).
const frozenV2R1 = "testdata/frozen/release_statement_v2_r1.go.txt"

// frozenV2R1SHA256 pins the frozen copy: it is never edited, also not to fix
// it. A reader that cannot read what the signing script writes is fixed in
// the script.
const frozenV2R1SHA256 = "60ff77d8e6abd1066bca511991d22951a4f76f59929029ff8fdb34acb2658220"

// firstFormat2ReaderTag is the first release tag whose tree has
// release_statement_v2.go. While it is empty, no computer runs a format 2
// reader yet, and what this tree would ship is the frozen first reader byte
// for byte: the reader itself, and the files of this tree it is compiled
// with, which the frozen copy is built with from testdata/v0.3.2.
//
// Once that release is tagged, set this to its tag. The frozen files are
// then compared with that tag's (as TestFrozenV032ParserIsTheTaggedCode
// compares 0.3.2's), and this tree's reader may change, as long as it reads
// what the signing script writes. scripts/sign-release.sh refuses to sign
// that first tag unless its reader is the frozen copy.
const firstFormat2ReaderTag = ""

// frozenV2Files are the files the frozen first reader is built from, each
// with the file of cli/internal/domain it must be.
var frozenV2Files = map[string]string{
	frozenV2R1: "release_statement_v2.go",
	filepath.Join("testdata", "v0.3.2", "release_statement.go.txt"): "release_statement.go",
	filepath.Join("testdata", "v0.3.2", "release_version.go.txt"):   "release_version.go",
}

func TestFrozenV2ParserIsWhatShips(t *testing.T) {
	for frozenPath, name := range frozenV2Files {
		frozen, err := os.ReadFile(frozenPath)
		if err != nil {
			t.Fatal(err)
		}
		var shipped []byte
		if firstFormat2ReaderTag == "" {
			if shipped, err = os.ReadFile(name); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := exec.LookPath("git"); err != nil {
				t.Skip("git is not installed")
			}
			root := repositoryRoot(t)
			if err := exec.Command("git", "-C", root, "cat-file", "-e", firstFormat2ReaderTag+"^{commit}").Run(); err != nil {
				t.Skipf("tag %s is not in this clone; fetch it with: git fetch origin tag %s", firstFormat2ReaderTag, firstFormat2ReaderTag)
			}
			if shipped, err = exec.Command("git", "-C", root, "show", firstFormat2ReaderTag+":cli/internal/domain/"+name).Output(); err != nil {
				t.Fatalf("git show %s: %v", name, err)
			}
		}
		if !bytes.Equal(frozen, shipped) {
			where := "this tree's " + name
			if firstFormat2ReaderTag != "" {
				where = name + " of " + firstFormat2ReaderTag
			}
			t.Errorf("%s is not %s: the frozen first format 2 reader must be the code the first release with it ships (firstFormat2ReaderTag)", frozenPath, where)
		}
	}
}

func TestFrozenV2ParserIsUnchanged(t *testing.T) {
	b, err := os.ReadFile(frozenV2R1)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); got != frozenV2R1SHA256 {
		t.Fatalf("%s has sha256 %s, not %s: it is the first format 2 reader, which computers run, and is never changed", frozenV2R1, got, frozenV2R1SHA256)
	}
}

// frozenV2Main prints, for each file and platform it is given (as
// FILE=PLATFORM), whether the first format 2 reader accepts the file read for
// that platform, and what it read.
const frozenV2Main = `package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"frozenv2r1/domain"
)

func main() {
	for _, arg := range os.Args[1:] {
		path, platform, _ := strings.Cut(arg, "=")
		text, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		st, err := domain.ParseReleaseStatementV2(text, platform)
		if err != nil {
			fmt.Printf("%s\trefused\t%v\n", filepath.Base(path), err)
			continue
		}
		fmt.Printf("%s\taccepted\t%s %s %s %s %v %s %s %s %s\n", filepath.Base(path), st.Version, st.Tag, st.AutoAfter.UTC().Format(time.RFC3339Nano),
			st.Platform, st.HasBuild(), st.Archive, st.ArchiveSHA256, st.Program, st.ProgramSHA256)
	}
}
`

// frozenV2Parser builds the first format 2 reader into a program in a
// temporary folder of the test.
func frozenV2Parser(t *testing.T) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("no go command on PATH to build the frozen format 2 reader with: %v", err)
	}
	dir := t.TempDir()
	files := map[string]string{"go.mod": "module frozenv2r1\n\ngo 1.22\n", "main.go": frozenV2Main}
	for name, from := range map[string]string{
		"release_statement_v2.go": frozenV2R1,
		"release_statement.go":    filepath.Join("testdata", "v0.3.2", "release_statement.go.txt"),
		"release_version.go":      filepath.Join("testdata", "v0.3.2", "release_version.go.txt"),
	} {
		b, err := os.ReadFile(from)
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
	out := filepath.Join(dir, "frozen-v2-parser")
	cmd := exec.Command(goBin, "build", "-o", out, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the frozen format 2 reader: %v\n%s", err, output)
	}
	return out
}

// frozenV2Verdicts runs the first format 2 reader on each text, read for the
// platform at the same index, and returns its answer line for each, without
// the file name.
func frozenV2Verdicts(t *testing.T, parser string, texts, platforms []string) []string {
	t.Helper()
	dir := t.TempDir()
	var args []string
	for i, text := range texts {
		path := filepath.Join(dir, fmt.Sprintf("%03d", i))
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, path+"="+platforms[i])
	}
	out, err := exec.Command(parser, args...).Output()
	if err != nil {
		t.Fatalf("the frozen format 2 reader: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != len(texts) {
		t.Fatalf("the frozen format 2 reader answered %d times for %d texts:\n%s", len(lines), len(texts), out)
	}
	for i, line := range lines {
		_, verdict, _ := strings.Cut(line, "\t")
		lines[i] = verdict
	}
	return lines
}

// frozenV2Answer is the line frozenV2Main prints for a statement it accepts.
func frozenV2Answer(st ReleaseStatementV2) string {
	return fmt.Sprintf("accepted\t%s %s %s %s %v %s %s %s %s", st.Version, st.Tag, st.AutoAfter.UTC().Format(time.RFC3339Nano),
		st.Platform, st.HasBuild(), st.Archive, st.ArchiveSHA256, st.Program, st.ProgramSHA256)
}

// The table of format 2 rules is the first reader's verdicts: the frozen
// copy gives each one, and reads each accepted text as this tree's parser
// does.
func TestFrozenV2ParserGivesTheTableVerdicts(t *testing.T) {
	parser := frozenV2Parser(t)
	vectors := releaseStatementV2Vectors()
	published, err := os.ReadFile(publishedV035Statement2)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"darwin_arm64", "linux_amd64", "windows_amd64", "windows_arm64"} {
		st, err := ParseReleaseStatementV2(published, p)
		if err != nil {
			t.Fatal(err)
		}
		vectors = append(vectors, releaseStatementV2Vector{name: "v0.3.5 as published, " + p, text: string(published), platform: p,
			accept: true, archive: st.ArchiveSHA256, program: st.ProgramSHA256})
	}
	texts, platforms := make([]string, len(vectors)), make([]string, len(vectors))
	for i, v := range vectors {
		texts[i], platforms[i] = v.text, v.platform
	}
	for i, verdict := range frozenV2Verdicts(t, parser, texts, platforms) {
		v := vectors[i]
		accepted := strings.HasPrefix(verdict, "accepted\t")
		if accepted != v.accept {
			t.Errorf("%s: the table says accept=%v, but the first reader answers %q", v.name, v.accept, verdict)
			continue
		}
		if accepted {
			st, err := ParseReleaseStatementV2([]byte(v.text), v.platform)
			if err != nil {
				t.Errorf("%s: %v", v.name, err)
			} else if got := frozenV2Answer(st); got != verdict {
				t.Errorf("%s: the first reader reads\n%s\nthis tree reads\n%s", v.name, verdict, got)
			}
		}
	}
}

// Every statement scripts/sign-release.sh writes in format 2, for a release
// with or without Windows, is read by the first format 2 reader and by this
// tree's, for every platform it lists, with the sha256s of that platform's
// archive and program; and a platform it does not list has no build.
func TestSignReleaseWritesWhatTheFirstFormat2ReaderAccepts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("scripts/sign-release.sh runs on the owner's macOS or Linux computer")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	script := filepath.Join(repositoryRoot(t), "scripts", "sign-release.sh")
	parser := frozenV2Parser(t)
	digest := func(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
	four := []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"}
	six := append(append([]string{}, four...), "windows_amd64", "windows_arm64")

	for _, c := range []struct {
		version, tag, autoAfter string
		platforms               []string
	}{
		{"0.4.0", "v0.4.0", "2026-12-10T09:00:00Z", six},
		{"0.4.1-rc.1", "v0.4.1-rc.1", "2027-01-31T23:59:59Z", six},
		{"12.345.6789", "v12.345.6789", "2030-02-28T00:00:00Z", six},
		{"0.3.11", "v0.3.11", "2026-12-02T09:00:00Z", four},
	} {
		assets, local, out := t.TempDir(), t.TempDir(), t.TempDir()
		archives, programs := map[string]string{}, map[string]string{}
		for _, p := range c.platforms {
			archive, program := []byte("archive of "+p+" for "+c.tag), []byte("program of "+p+" for "+c.tag)
			if err := os.WriteFile(filepath.Join(assets, ReleaseArchiveNameV2(p)), archive, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(local, p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(local, p, ReleaseProgramNameV2(p)), program, 0o755); err != nil {
				t.Fatal(err)
			}
			archives[p], programs[p] = digest(archive), digest(program)
		}
		statement := filepath.Join(out, c.tag+".txt")
		cmd := exec.Command(bash, "-c", `source "$1" && ALL_PLATFORMS=($2) && shift 2 && write_statement_v2 "$@"`, "bash", script,
			strings.Join(c.platforms, " "), c.version, c.tag, c.autoAfter, assets, local, statement)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("write_statement_v2 for %s: %v\n%s", c.tag, err, output)
		}
		written, err := os.ReadFile(statement)
		if err != nil {
			t.Fatal(err)
		}
		readFor := append(append([]string{}, six...), "freebsd_amd64")
		texts := make([]string, len(readFor))
		for i := range readFor {
			texts[i] = string(written)
		}
		verdicts := frozenV2Verdicts(t, parser, texts, readFor)
		autoAfter, err := time.Parse(time.RFC3339, c.autoAfter)
		if err != nil {
			t.Fatal(err)
		}
		version, err := ParseReleaseVersion(c.version)
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range readFor {
			want := ReleaseStatementV2{Version: version, Tag: c.tag, AutoAfter: autoAfter, Platform: p}
			if _, listed := archives[p]; listed {
				want.Archive, want.ArchiveSHA256 = ReleaseArchiveNameV2(p), archives[p]
				want.Program, want.ProgramSHA256 = ReleaseProgramNameV2(p), programs[p]
			}
			if verdicts[i] != frozenV2Answer(want) {
				t.Errorf("the first format 2 reader answers %q for %s in the statement scripts/sign-release.sh wrote for %s:\n%s", verdicts[i], p, c.tag, written)
			}
			st, err := ParseReleaseStatementV2(written, p)
			if err != nil || frozenV2Answer(st) != frozenV2Answer(want) {
				t.Errorf("this tree reads %s in the statement for %s as %+v, %v", p, c.tag, st, err)
			}
		}
	}
}
