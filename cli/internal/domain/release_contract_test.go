package domain

// The release statement is a contract with every computer that runs cxt
// 0.3.2. Those computers update themselves with 0.3.2's own code, which
// reads only these names from a release and parses cxt-release.txt with
// 0.3.2's ParseReleaseStatement, exactly as testdata/v0.3.2 keeps it.
// Every later release must keep writing a statement that this parser
// accepts, or no 0.3.2 computer ever installs anything again.
//
// So this file pins format 1 exactly: the asset names, the namespace, the
// limits, the four platforms in their order, the bytes
// FormatReleaseStatement writes, and which texts the parser accepts and
// which it refuses. A test here that fails means a change would strand
// 0.3.2 computers. Do not change the expectations to make it pass; keep
// format 1 as it is, and put anything new in a statement of its own that
// 0.3.2 never reads. release_statement_shell_test.go (build tag monorepo)
// checks the same table against the frozen 0.3.2 parser, and that
// scripts/sign-release.sh writes what it accepts; scripts/compat-v032.sh
// runs the real 0.3.2 program against a release built from this tree.

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The published statement of v0.3.2 and the golden statement of format 1.
var (
	publishedV032Statement = filepath.Join("testdata", "v0.3.2", "cxt-release.txt")
	formatOneGolden        = filepath.Join("testdata", "release-statement-v1.golden")
)

func TestReleaseContractNamesAndPlatforms(t *testing.T) {
	written := string(FormatReleaseStatement(contractStatement()))
	for name, c := range map[string]struct{ got, want any }{
		"statement name":        {ReleaseStatementName, "cxt-release.txt"},
		"signature name":        {ReleaseSignatureName, "cxt-release.txt.sig"},
		"bridge signature name": {ReleaseBridgeSignatureName, "cxt-release.txt.bridge.sig"},
		"signature namespace":   {ReleaseSignatureNamespace, "cxt-release"},
		"statement size limit":  {ReleaseStatementLimit, 16 << 10},
		"signature size limit":  {ReleaseSignatureLimit, 8 << 10},
		"platform count":        {len(ReleasePlatforms), 4},
		// The lines FormatReleaseStatement writes, each ended by a line feed.
		"statement line count":   {strings.Count(written, "\n"), 12},
		"first line of format 1": {strings.SplitN(written, "\n", 2)[0], "cxt-release 1"},
	} {
		if c.got != c.want {
			t.Errorf("%s is %v; 0.3.2 reads %v", name, c.got, c.want)
		}
	}
	if want := []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"}; !slices.Equal(ReleasePlatforms, want) {
		t.Errorf("ReleasePlatforms is %v; 0.3.2 reads exactly %v, in this order", ReleasePlatforms, want)
	}
	for platform, want := range map[string][2]string{
		"darwin_amd64": {"cxt_darwin_amd64.tar.gz", "cxt_darwin_amd64"},
		"darwin_arm64": {"cxt_darwin_arm64.tar.gz", "cxt_darwin_arm64"},
		"linux_amd64":  {"cxt_linux_amd64.tar.gz", "cxt_linux_amd64"},
		"linux_arm64":  {"cxt_linux_arm64.tar.gz", "cxt_linux_arm64"},
	} {
		if got := ReleaseArchiveName(platform); got != want[0] {
			t.Errorf("the archive of %s is %s; 0.3.2 downloads %s", platform, got, want[0])
		}
		if got := releaseBinaryName(platform); got != want[1] {
			t.Errorf("the program of %s is named %s in a statement; 0.3.2 reads %s", platform, got, want[1])
		}
	}
}

// contractStatement is the statement of testdata/release-statement-v1.golden.
func contractStatement() ReleaseStatement {
	st := ReleaseStatement{Version: ReleaseVersion{Major: 0, Minor: 3, Patch: 3, RC: -1}, Tag: "v0.3.3",
		AutoAfter: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC), Archives: map[string]string{}, Binaries: map[string]string{}}
	for i, p := range []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"} {
		st.Archives[p] = strings.Repeat(string("0123"[i]), 32) + strings.Repeat("a", 32)
		st.Binaries[p] = strings.Repeat(string("4567"[i]), 32) + strings.Repeat("b", 32)
	}
	return st
}

func TestReleaseStatementFormatIsGolden(t *testing.T) {
	want, err := os.ReadFile(formatOneGolden)
	if err != nil {
		t.Fatal(err)
	}
	if got := FormatReleaseStatement(contractStatement()); !bytes.Equal(got, want) {
		t.Fatalf("FormatReleaseStatement no longer writes format 1 as 0.3.2 reads it.\ngot:\n%s\nwant (%s):\n%s", got, formatOneGolden, want)
	}
	// The statement the owner's signing script (write_statement of
	// scripts/sign-release.sh, on the owner's computer, not the Release
	// workflow) wrote, signed and uploaded for v0.3.2 is written back byte
	// for byte from what the parser read.
	published, err := os.ReadFile(publishedV032Statement)
	if err != nil {
		t.Fatal(err)
	}
	st, err := ParseReleaseStatement(published)
	if err != nil {
		t.Fatalf("the published statement of v0.3.2 is refused: %v", err)
	}
	if got := FormatReleaseStatement(st); !bytes.Equal(got, published) {
		t.Fatalf("the published statement of v0.3.2 is not written back byte for byte:\n%s", got)
	}
	if st.Tag != "v0.3.2" || st.Binaries["linux_amd64"] != "115d38ab0cdf075db38dec6a4d25c4581d4fe34f6f2e03bf217a2b84213a687c" {
		t.Fatalf("the published statement of v0.3.2 reads as %+v", st)
	}
}

// statementVector is one text and whether 0.3.2's parser accepts it.
type statementVector struct {
	name   string
	text   string
	accept bool
}

// releaseStatementVectors are texts with the verdict of 0.3.2's parser. An
// accepted text must parse to what FormatReleaseStatement wrote it from,
// except where a vector says otherwise (see parsedAsWritten).
func releaseStatementVectors(t *testing.T) []statementVector {
	t.Helper()
	golden, err := os.ReadFile(formatOneGolden)
	if err != nil {
		t.Fatal(err)
	}
	published, err := os.ReadFile(publishedV032Statement)
	if err != nil {
		t.Fatal(err)
	}
	good := string(golden)
	lines := strings.Split(strings.TrimSuffix(good, "\n"), "\n")
	join := func(l []string) string { return strings.Join(l, "\n") + "\n" }
	with := func(i int, line string) string {
		c := slices.Clone(lines)
		c[i] = line
		return join(c)
	}
	inserted := func(i int, extra ...string) string {
		return join(slices.Insert(slices.Clone(lines), i, extra...))
	}
	windowsArchive := "archive " + strings.Repeat("e", 64) + "  cxt_windows_amd64.tar.gz"
	windowsBinary := "binary " + strings.Repeat("f", 64) + "  cxt_windows_amd64"
	rc := contractStatement()
	rc.Version, rc.Tag = ReleaseVersion{Major: 0, Minor: 4, Patch: 0, RC: 1}, "v0.4.0-rc.1"
	large := contractStatement()
	large.Version, large.Tag = ReleaseVersion{Major: 999999999, Minor: 999999999, Patch: 999999999, RC: -1}, "v999999999.999999999.999999999"

	return []statementVector{
		{"the golden statement", good, true},
		{"the published statement of v0.3.2", string(published), true},
		{"archive lines in another order", join(append(append(append([]string(nil), lines[:4]...), lines[7], lines[5], lines[6], lines[4]), lines[8:]...)), true},
		{"binary lines in another order", join(append(append([]string(nil), lines[:8]...), lines[11], lines[10], lines[9], lines[8])), true},
		{"a release candidate", string(FormatReleaseStatement(rc)), true},
		{"the largest version", string(FormatReleaseStatement(large)), true},

		{"empty", "", false},
		{"no final line feed", strings.TrimSuffix(good, "\n"), false},
		{"an empty line at the end", good + "\n", false},
		{"CRLF line endings", strings.ReplaceAll(good, "\n", "\r\n"), false},
		{"a tab", with(1, "version\t0.3.3"), false},
		{"a NUL byte", with(1, "version 0.3.3\x00"), false},
		{"a DEL byte", with(1, "version 0.3.3\x7f"), false},
		{"non-ASCII", with(1, "version 0.3.3\xc2\xa0"), false},
		{"a byte order mark", "\xef\xbb\xbf" + good, false},
		{"format 2's first line", with(0, "cxt-release 2"), false},
		{"a space after the first line", with(0, "cxt-release 1 "), false},
		{"a capital in a keyword", with(1, "Version 0.3.3"), false},
		{"two spaces in a header line", with(1, "version  0.3.3"), false},
		{"a version with v", with(1, "version v0.3.3"), false},
		{"a tag without v", with(2, "tag 0.3.3"), false},
		{"version and tag differ", with(2, "tag v0.3.4"), false},
		{"a snapshot version", with(1, "version 0.3.3-SNAPSHOT-abc1234"), false},
		{"a version with a leading zero", with(1, "version 0.03.3"), false},
		{"auto-after not in UTC", with(3, "auto-after 2026-12-03T09:00:00+02:00"), false},
		{"auto-after not a time", with(3, "auto-after tomorrow"), false},
		{"auto-after with lower-case z", with(3, "auto-after 2026-12-03T09:00:00z"), false},
		{"header lines out of order", join(append([]string{lines[0], lines[2], lines[1]}, lines[3:]...)), false},
		{"upper-case hex", with(4, "archive "+strings.Repeat("A", 64)+"  cxt_darwin_amd64.tar.gz"), false},
		{"a short hash", with(4, "archive "+strings.Repeat("a", 63)+"  cxt_darwin_amd64.tar.gz"), false},
		{"one space before the name", with(4, "archive "+strings.Repeat("a", 64)+" cxt_darwin_amd64.tar.gz"), false},
		{"three spaces before the name", with(4, "archive "+strings.Repeat("a", 64)+"   cxt_darwin_amd64.tar.gz"), false},
		{"a space at the end of a line", with(2, "tag v0.3.3 "), false},
		{"a .zip archive", with(4, "archive "+strings.Repeat("a", 64)+"  cxt_darwin_amd64.zip"), false},
		{"a Windows archive in place of one", with(4, windowsArchive), false},
		{"a Windows archive added", inserted(8, windowsArchive), false},
		{"a Windows platform added", join(append(append(slices.Clone(lines[:8]), windowsArchive), append(slices.Clone(lines[8:]), windowsBinary)...)), false},
		{"a program named cxt.exe", with(8, "binary "+strings.Repeat("4", 64)+"  cxt_darwin_amd64.exe"), false},
		{"a duplicate archive", with(5, lines[4]), false},
		{"a duplicate binary", with(9, lines[8]), false},
		{"a binary named as an archive", with(8, "binary "+strings.Repeat("4", 64)+"  cxt_darwin_amd64.tar.gz"), false},
		{"a binary before the archives", with(4, lines[8]), false},
		{"an unknown line added", join(append(slices.Clone(lines), "note hello")), false},
		{"an unknown line in place of one", with(11, "note hello"), false},
		{"a blank line", inserted(4, ""), false},
		{"a missing platform", join(append(slices.Clone(lines[:7]), lines[8:]...)), false},
		{"larger than the limit", good + strings.Repeat("x", ReleaseStatementLimit), false},
	}
}

func TestReleaseStatementParserKeepsV032Verdicts(t *testing.T) {
	for _, v := range releaseStatementVectors(t) {
		st, err := ParseReleaseStatement([]byte(v.text))
		switch {
		case v.accept && err != nil:
			t.Errorf("%s: refused, but 0.3.2 accepts it: %v", v.name, err)
		case !v.accept && err == nil:
			t.Errorf("%s: accepted, but 0.3.2 refuses it", v.name)
		case v.accept && !parsedAsWritten(st, v.text):
			t.Errorf("%s: parsed as %+v, which writes back differently", v.name, st)
		}
	}
}

// parsedAsWritten reports whether st is the statement text was written from:
// FormatReleaseStatement(st) gives text again once the lines of each group
// are sorted.
func parsedAsWritten(st ReleaseStatement, text string) bool {
	sorted := func(s string) string {
		lines := strings.Split(s, "\n")
		if len(lines) > 4 {
			slices.Sort(lines[4:])
		}
		return strings.Join(lines, "\n")
	}
	return sorted(string(FormatReleaseStatement(st))) == sorted(text)
}
