package selfupdate

import (
	"archive/zip"
	"bytes"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// zipEntry is one entry of a test zip: a file unless mode says otherwise.
type zipEntry struct {
	name    string
	body    []byte
	mode    fs.FileMode
	method  uint16
	flags   uint16
	badCRC  bool
	rawSize int64 // a size in the header other than the body's, when set
}

func makeZip(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	w.RegisterCompressor(99, func(out io.Writer) (io.WriteCloser, error) { return nopWriteCloser{out}, nil })
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: e.method, Flags: e.flags}
		if e.mode != 0 {
			header.SetMode(e.mode)
		}
		if e.badCRC || e.rawSize != 0 || e.flags != 0 {
			// Written raw, so that the header says what the test wants.
			header.Method = zip.Store
			header.CRC32 = crc32.ChecksumIEEE(e.body)
			if e.badCRC {
				header.CRC32 ^= 0xffffffff
			}
			header.CompressedSize64, header.UncompressedSize64 = uint64(len(e.body)), uint64(len(e.body))
			if e.rawSize != 0 {
				header.UncompressedSize64 = uint64(e.rawSize)
			}
			out, err := w.CreateRaw(header)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := out.Write(e.body); err != nil {
				t.Fatal(err)
			}
			continue
		}
		out, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func extractZip(raw []byte) (string, []byte, error) {
	var out bytes.Buffer
	sum, err := extractProgramZip(bytes.NewReader(raw), int64(len(raw)), &out)
	return sum, out.Bytes(), err
}

func TestExtractProgramZipTakesTheOneTopLevelCxtExe(t *testing.T) {
	program := fakeProgram("9.9.9")
	for name, method := range map[string]uint16{"deflate": zip.Deflate, "store": zip.Store} {
		raw := makeZip(t, zipEntry{name: "LICENSE", body: []byte("licence")}, zipEntry{name: "README.md", body: []byte("read me")},
			zipEntry{name: "cxt.exe", body: program, method: method})
		sum, got, err := extractZip(raw)
		if err != nil || sum != sha(program) || !bytes.Equal(got, program) {
			t.Errorf("%s: sum %s, %d bytes, %v", name, sum, len(got), err)
		}
	}
}

func TestExtractProgramZipRefusesWhatWindowsCouldRunAsCxtExe(t *testing.T) {
	program := fakeProgram("9.9.9")
	good := zipEntry{name: "cxt.exe", body: program, method: zip.Deflate}
	for name, entries := range map[string][]zipEntry{
		"another case":             {{name: "CXT.EXE", body: program}},
		"another case and the one": {good, {name: "Cxt.exe", body: program}},
		"in a folder":              {{name: "bin/cxt.exe", body: program}},
		"in a folder, backslash":   {{name: `bin\cxt.exe`, body: program}},
		"a parent":                 {{name: `..\cxt.exe`, body: program}},
		"a parent, slash":          {{name: "../cxt.exe", body: program}},
		"an absolute path":         {{name: "/cxt.exe", body: program}},
		"a trailing dot":           {{name: "cxt.exe.", body: program}},
		"a trailing space":         {{name: "cxt.exe ", body: program}},
		"an alternate data stream": {good, {name: "cxt.exe:Zone.Identifier", body: []byte("[ZoneTransfer]")}},
		"twice":                    {good, good},
		"a symbolic link":          {{name: "cxt.exe", body: []byte("C:/Windows/System32/cmd.exe"), mode: fs.ModeSymlink | 0o777}},
		"a folder":                 {{name: "cxt.exe/", mode: fs.ModeDir | 0o755}},
		"encrypted":                {{name: "cxt.exe", body: program, flags: zipFlagEncrypted}},
		"an unknown method":        {{name: "cxt.exe", body: program, method: 99}},
		"a bad CRC":                {{name: "cxt.exe", body: program, badCRC: true}},
		"a size that lies":         {{name: "cxt.exe", body: program, rawSize: int64(len(program)) + 10}},
		"no cxt.exe":               {{name: "cxt", body: program}, {name: "LICENSE", body: []byte("licence")}},
	} {
		_, _, err := extractZip(makeZip(t, entries...))
		var failure *domain.UpdateFailure
		if !errors.As(err, &failure) || failure.Outcome != domain.OutcomeVerification {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestExtractProgramZipRefusesWhatIsNoZip(t *testing.T) {
	for name, raw := range map[string][]byte{
		"empty":     nil,
		"a tar.gz":  makeArchive(t, tarEntry{name: "cxt", body: fakeProgram("9.9.9")}),
		"truncated": makeZip(t, zipEntry{name: "cxt.exe", body: fakeProgram("9.9.9")})[:40],
	} {
		_, _, err := extractZip(raw)
		var failure *domain.UpdateFailure
		if !errors.As(err, &failure) || failure.Outcome != domain.OutcomeVerification || !strings.Contains(err.Error(), "archive") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNamesWindowsProgram(t *testing.T) {
	for name, want := range map[string]bool{
		"cxt.exe": true, "CXT.EXE": true, "a/b/cxt.exe": true, `a\cxt.exe`: true, "cxt.exe. .": true, "cxt.exe::$DATA": true, "cxt.exe/": true,
		"cxt": false, "cxt.exe.bak": false, "xcxt.exe": false, "cxt.exe/LICENSE": false, "LICENSE": false,
	} {
		if got := namesWindowsProgram(name); got != want {
			t.Errorf("namesWindowsProgram(%q) = %v", name, got)
		}
	}
}

// A full disk while the program is written out of a zip is temporary.
func TestExtractProgramZipOnAFullDiskIsTemporary(t *testing.T) {
	archive := makeZip(t, zipEntry{name: "cxt.exe", body: fakeProgram("9.9.9"), method: zip.Deflate})
	for _, full := range diskFullErrors {
		var sink bytes.Buffer
		_, err := extractProgramZip(bytes.NewReader(archive), int64(len(archive)), failingWriter{full, &sink})
		var f *domain.UpdateFailure
		if !errors.As(err, &f) || f.Outcome != domain.OutcomeTemporary || f.Reason != "the disk is full" {
			t.Fatalf("a full disk (%v) while extracting: %v", full, err)
		}
	}
}
