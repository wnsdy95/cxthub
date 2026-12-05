package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"syscall"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// The archive goreleaser makes holds cxt beside the licence files; only cxt
// is taken, and only as a regular file of that exact name.
func TestArchiveExtractsOnlyCxt(t *testing.T) {
	program := fakeProgram("9.9.9")
	goreleaser := makeArchive(t, tarEntry{name: "LICENSE", body: []byte("license")}, tarEntry{name: "NOTICE", body: []byte("notice")},
		tarEntry{name: "cxt", body: program}, tarEntry{name: "THIRD_PARTY_NOTICES.md", body: []byte("notices")})
	var out bytes.Buffer
	sum, err := extractProgram(bytes.NewReader(goreleaser), &out)
	if err != nil || sum != sha(program) || !bytes.Equal(out.Bytes(), program) {
		t.Fatalf("%v %s", err, out.String())
	}
	for name, archive := range map[string][]byte{
		"a symbolic link named cxt": makeArchive(t, tarEntry{name: "cxt", typeflag: tar.TypeSymlink, link: "/bin/sh"}),
		"a hard link named cxt":     makeArchive(t, tarEntry{name: "other", body: program}, tarEntry{name: "cxt", typeflag: tar.TypeLink, link: "other"}),
		"../cxt":                    makeArchive(t, tarEntry{name: "../cxt", body: program}),
		"/cxt":                      makeArchive(t, tarEntry{name: "/cxt", body: program}),
		"dir/cxt":                   makeArchive(t, tarEntry{name: "cxt_linux_amd64/cxt", body: program}),
		"cxt twice":                 makeArchive(t, tarEntry{name: "cxt", body: program}, tarEntry{name: "cxt", body: program}),
		"a directory named cxt":     makeArchive(t, tarEntry{name: "cxt", typeflag: tar.TypeDir}),
		"no cxt":                    makeArchive(t, tarEntry{name: "LICENSE", body: []byte("license")}),
		"not gzip":                  []byte("plain text"),
		"not tar":                   gzipOf(t, []byte("not a tar archive at all, but long enough to be read as one block or not")),
	} {
		var sink bytes.Buffer
		if _, err := extractProgram(bytes.NewReader(archive), &sink); outcomeOf(err) != domain.OutcomeVerification {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestArchiveRefusesAnOversizeProgram(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	// Only the header is written: the size alone refuses it.
	if err := tw.WriteHeader(&tar.Header{Name: "cxt", Typeflag: tar.TypeReg, Mode: 0o755, Size: programLimit + 1}); err != nil {
		t.Fatal(err)
	}
	_ = gz.Close()
	if _, err := extractProgram(bytes.NewReader(buf.Bytes()), &bytes.Buffer{}); outcomeOf(err) != domain.OutcomeVerification {
		t.Fatalf("oversize: %v", err)
	}
}

func gzipOf(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write(b)
	_ = gz.Close()
	return buf.Bytes()
}

// A write the permissions allow but the system refuses (a sandbox, a
// read-only mount) and a full disk are temporary: a later run may succeed.
func TestSandboxedWriteAndFullDiskAreTemporary(t *testing.T) {
	for _, errno := range append(append(append([]error{}, writeRefusedErrors...), diskFullErrors...), syscall.EIO) {
		err := writeFailure(&wrapped{errno})
		if outcomeOf(err) != domain.OutcomeTemporary {
			t.Errorf("%v: %v", errno, err)
		}
	}
	archive := makeArchive(t, tarEntry{name: "cxt", body: fakeProgram("9.9.9")})
	for _, full := range diskFullErrors {
		var sink bytes.Buffer
		_, err := extractProgram(bytes.NewReader(archive), failingWriter{full, &sink})
		var f *domain.UpdateFailure
		if !errors.As(err, &f) || f.Outcome != domain.OutcomeTemporary || f.Reason != "the disk is full" {
			t.Fatalf("a full disk (%v) while extracting: %v", full, err)
		}
	}
}

type wrapped struct{ err error }

func (w *wrapped) Error() string { return "write: " + w.err.Error() }
func (w *wrapped) Unwrap() error { return w.err }

type failingWriter struct {
	err  error
	sink *bytes.Buffer
}

func (f failingWriter) Write(p []byte) (int, error) { return 0, f.err }
