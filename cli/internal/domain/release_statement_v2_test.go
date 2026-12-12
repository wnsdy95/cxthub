package domain

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// statementV2Head is the first four lines of the format 2 statement of
// v0.4.0.
const statementV2Head = "cxt-release 2\nversion 0.4.0\ntag v0.4.0\nauto-after 2026-12-10T09:00:00Z\n"

var (
	v2Hash1 = strings.Repeat("1", 64)
	v2Hash2 = strings.Repeat("2", 64)
	v2Hash3 = strings.Repeat("a", 64)
	v2Hash4 = strings.Repeat("b", 64)
)

// statementV2Lines is the format 2 statement scripts/sign-release.sh writes
// for v0.4.0, one platform line per platform, with distinct hashes.
func statementV2Lines() string {
	var b strings.Builder
	b.WriteString(statementV2Head)
	for i, p := range []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64", "windows_amd64", "windows_arm64"} {
		b.WriteString("platform " + p + " " + ReleaseArchiveNameV2(p) + " " + strings.Repeat(string(rune('a'+i)), 64) + " " +
			ReleaseProgramNameV2(p) + " " + strings.Repeat(string(rune('0'+i)), 64) + "\n")
	}
	return b.String()
}

// releaseStatementV2Vector is a statement, the platform it is read for, and
// whether the first format 2 reader accepts it; when it does, the archive and
// program sha256 it reads (empty when the release has no build there).
type releaseStatementV2Vector struct {
	name, text, platform string
	accept               bool
	archive, program     string
}

// releaseStatementV2Vectors are the rules of format 2, as the first reader
// applies them. testdata/frozen/release_statement_v2_r1.go.txt gives every
// verdict here (release_statement_v2_shell_test.go).
func releaseStatementV2Vectors() []releaseStatementV2Vector {
	full := statementV2Lines()
	own := "platform windows_amd64 cxt_windows_amd64.zip " + v2Hash1 + " cxt.exe " + v2Hash2 + "\n"
	ok := func(name, text, platform, archive, program string) releaseStatementV2Vector {
		return releaseStatementV2Vector{name: name, text: text, platform: platform, accept: true, archive: archive, program: program}
	}
	no := func(name, text, platform string) releaseStatementV2Vector {
		return releaseStatementV2Vector{name: name, text: text, platform: platform}
	}
	return []releaseStatementV2Vector{
		// What the signing script writes, read on each platform.
		ok("darwin_amd64 of six", full, "darwin_amd64", strings.Repeat("a", 64), strings.Repeat("0", 64)),
		ok("linux_arm64 of six", full, "linux_arm64", strings.Repeat("d", 64), strings.Repeat("3", 64)),
		ok("windows_amd64 of six", full, "windows_amd64", strings.Repeat("e", 64), strings.Repeat("4", 64)),
		ok("windows_arm64 of six", full, "windows_arm64", strings.Repeat("f", 64), strings.Repeat("5", 64)),
		// Tolerant rules.
		ok("only the head: no build here", statementV2Head, "windows_amd64", "", ""),
		ok("no line for this platform", statementV2Head+"platform linux_amd64 cxt_linux_amd64.tar.gz "+v2Hash3+" cxt "+v2Hash4+"\n", "windows_arm64", "", ""),
		ok("own line last, after others", statementV2Head+"platform linux_amd64 cxt_linux_amd64.tar.gz "+v2Hash3+" cxt "+v2Hash4+"\n"+own, "windows_amd64", v2Hash1, v2Hash2),
		ok("an unknown keyword", statementV2Head+"note anything at all here\n"+own+"platform-zstd windows_amd64 x.zst\n", "windows_amd64", v2Hash1, v2Hash2),
		ok("a keyword with digits and hyphens", statementV2Head+"x9-y z\n"+own, "windows_amd64", v2Hash1, v2Hash2),
		ok("another platform's line with more fields", statementV2Head+"platform linux_amd64 a b c d e f g\n"+own, "windows_amd64", v2Hash1, v2Hash2),
		ok("another platform's line with fewer fields", statementV2Head+"platform freebsd_amd64\n"+own, "windows_amd64", v2Hash1, v2Hash2),
		ok("a platform keyword alone", statementV2Head+"platform\n"+own, "windows_amd64", v2Hash1, v2Hash2),
		ok("another platform listed twice", statementV2Head+"platform linux_amd64 x\nplatform linux_amd64 y\n"+own, "windows_amd64", v2Hash1, v2Hash2),
		ok("a keyword like a first line, later", statementV2Head+own+"version 9.9.9\n", "windows_amd64", v2Hash1, v2Hash2),
		ok("a release candidate", "cxt-release 2\nversion 0.4.0-rc.2\ntag v0.4.0-rc.2\nauto-after 2026-12-10T09:00:00Z\n"+own, "windows_amd64", v2Hash1, v2Hash2),
		ok("a tar.gz platform", statementV2Head+"platform linux_amd64 cxt_linux_amd64.tar.gz "+v2Hash3+" cxt "+v2Hash4+"\n", "linux_amd64", v2Hash3, v2Hash4),
		ok("64 KiB exactly", statementV2Head+own+"note "+strings.Repeat("x", ReleaseStatementV2Limit-len(statementV2Head)-len(own)-6)+"\n", "windows_amd64", v2Hash1, v2Hash2),
		// Refused.
		no("empty", "", "windows_amd64"),
		no("larger than 64 KiB", statementV2Head+own+"note "+strings.Repeat("x", ReleaseStatementV2Limit-len(statementV2Head)-len(own)-5)+"\n", "windows_amd64"),
		no("no final line feed", strings.TrimSuffix(statementV2Head+own, "\n"), "windows_amd64"),
		no("CR LF", strings.ReplaceAll(statementV2Head+own, "\n", "\r\n"), "windows_amd64"),
		no("a tab", statementV2Head+"note a\tb\n"+own, "windows_amd64"),
		no("a byte above ASCII", statementV2Head+"note caf\xc3\xa9\n"+own, "windows_amd64"),
		no("a NUL", statementV2Head+"note \x00\n"+own, "windows_amd64"),
		no("an empty line", statementV2Head+"\n"+own, "windows_amd64"),
		no("two spaces in another line", statementV2Head+"note a  b\n"+own, "windows_amd64"),
		no("two spaces in the own line", statementV2Head+strings.Replace(own, " cxt.exe", "  cxt.exe", 1), "windows_amd64"),
		no("a trailing space", statementV2Head+"note a \n"+own, "windows_amd64"),
		no("a leading space", statementV2Head+" note a\n"+own, "windows_amd64"),
		no("three lines", "cxt-release 2\nversion 0.4.0\ntag v0.4.0\n", "windows_amd64"),
		no("format 1's first line", strings.Replace(statementV2Head, "cxt-release 2", "cxt-release 1", 1)+own, "windows_amd64"),
		no("format 3's first line", strings.Replace(statementV2Head, "cxt-release 2", "cxt-release 3", 1)+own, "windows_amd64"),
		no("a v in the version", strings.Replace(statementV2Head, "version 0.4.0", "version v0.4.0", 1)+own, "windows_amd64"),
		no("not a version", strings.Replace(statementV2Head, "version 0.4.0", "version latest", 1)+own, "windows_amd64"),
		no("a tag of another version", strings.Replace(statementV2Head, "tag v0.4.0", "tag v0.4.1", 1)+own, "windows_amd64"),
		no("lines 2 and 3 swapped", "cxt-release 2\ntag v0.4.0\nversion 0.4.0\nauto-after 2026-12-10T09:00:00Z\n"+own, "windows_amd64"),
		no("auto-after not in UTC", strings.Replace(statementV2Head, "09:00:00Z", "09:00:00+09:00", 1)+own, "windows_amd64"),
		no("auto-after not a time", strings.Replace(statementV2Head, "2026-12-10T09:00:00Z", "tomorrow", 1)+own, "windows_amd64"),
		no("an upper-case keyword", statementV2Head+"Note a\n"+own, "windows_amd64"),
		no("a keyword starting with a digit", statementV2Head+"9note a\n"+own, "windows_amd64"),
		no("a keyword with an underscore", statementV2Head+"some_note a\n"+own, "windows_amd64"),
		no("a required feature", statementV2Head+"require zstd\n"+own, "windows_amd64"),
		no("a require line without a feature", statementV2Head+"require\n"+own, "windows_amd64"),
		no("a require line with two words", statementV2Head+"require zstd now\n"+own, "windows_amd64"),
		no("own line twice", statementV2Head+own+own, "windows_amd64"),
		no("own line with five fields", statementV2Head+"platform windows_amd64 cxt_windows_amd64.zip "+v2Hash1+" cxt.exe\n", "windows_amd64"),
		no("own line with seven fields", statementV2Head+strings.TrimSuffix(own, "\n")+" more\n", "windows_amd64"),
		no("own line with only the platform", statementV2Head+"platform windows_amd64\n", "windows_amd64"),
		no("own line naming a tar.gz", statementV2Head+strings.Replace(own, ".zip", ".tar.gz", 1), "windows_amd64"),
		no("own line naming another platform's zip", statementV2Head+strings.Replace(own, "cxt_windows_amd64.zip", "cxt_windows_arm64.zip", 1), "windows_amd64"),
		no("own line naming cxt for the program", statementV2Head+strings.Replace(own, " cxt.exe ", " cxt ", 1), "windows_amd64"),
		no("own line naming CXT.EXE", statementV2Head+strings.Replace(own, " cxt.exe ", " CXT.EXE ", 1), "windows_amd64"),
		no("own line with an upper-case hash", statementV2Head+strings.Replace(own, v2Hash1, strings.Repeat("A", 64), 1), "windows_amd64"),
		no("own line with a short hash", statementV2Head+strings.Replace(own, v2Hash2, strings.Repeat("2", 63), 1), "windows_amd64"),
		no("a tar.gz platform's line naming a zip", statementV2Head+"platform linux_amd64 cxt_linux_amd64.zip "+v2Hash3+" cxt "+v2Hash4+"\n", "linux_amd64"),
	}
}

func TestReleaseStatementV2Rules(t *testing.T) {
	for _, v := range releaseStatementV2Vectors() {
		st, err := ParseReleaseStatementV2([]byte(v.text), v.platform)
		if (err == nil) != v.accept {
			t.Errorf("%s: accept=%v, got %v", v.name, v.accept, err)
			continue
		}
		if err != nil {
			continue
		}
		if st.ArchiveSHA256 != v.archive || st.ProgramSHA256 != v.program || st.HasBuild() != (v.archive != "") || st.Platform != v.platform {
			t.Errorf("%s: read %+v", v.name, st)
		}
		if st.HasBuild() && (st.Archive != ReleaseArchiveNameV2(v.platform) || st.Program != ReleaseProgramNameV2(v.platform)) {
			t.Errorf("%s: names %s and %s", v.name, st.Archive, st.Program)
		}
	}
}

func TestReleaseStatementV2ReadsTheHead(t *testing.T) {
	st, err := ParseReleaseStatementV2([]byte(statementV2Lines()), "windows_arm64")
	if err != nil {
		t.Fatal(err)
	}
	if st.Version.String() != "0.4.0" || st.Tag != "v0.4.0" || !st.AutoAfter.Equal(time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("%+v", st)
	}
	if err := st.MatchesTag("v0.4.0"); err != nil {
		t.Error(err)
	}
	if err := st.MatchesTag("v0.4.1"); err == nil {
		t.Error("the statement of v0.4.0 matches v0.4.1")
	}
	if st.AutomaticInstallAllowed(st.AutoAfter.Add(-time.Second)) || !st.AutomaticInstallAllowed(st.AutoAfter) {
		t.Error("AutomaticInstallAllowed is not 'from auto-after on'")
	}
}

// A missing line for this platform is no failure of the statement: the
// release has no build here.
func TestReleaseStatementV2WithoutOwnLine(t *testing.T) {
	text := statementV2Head + "platform linux_amd64 cxt_linux_amd64.tar.gz " + v2Hash3 + " cxt " + v2Hash4 + "\n"
	st, err := ParseReleaseStatementV2([]byte(text), "windows_arm64")
	if err != nil || st.HasBuild() || st.Archive != "" || st.ProgramSHA256 != "" || st.Version.String() != "0.4.0" {
		t.Fatalf("%+v %v", st, err)
	}
}

// The first line keeps the formats apart: each parser refuses the other's
// statement, so a statement uploaded under the other name is refused, and
// neither falls back to the other.
func TestFormatsRefuseEachOther(t *testing.T) {
	v1 := FormatReleaseStatement(testStatement())
	for _, platform := range []string{"darwin_arm64", "linux_amd64", "windows_amd64"} {
		if _, err := ParseReleaseStatementV2(v1, platform); err == nil || !strings.Contains(err.Error(), `the first line is not "cxt-release 2"`) {
			t.Errorf("format 2 read format 1 for %s: %v", platform, err)
		}
	}
	// Format 1 counts the lines first; with format 1's number of lines, it
	// refuses format 2 for its first line.
	if _, err := ParseReleaseStatement([]byte(statementV2Lines())); err == nil {
		t.Error("format 1 read format 2")
	}
	four := statementV2Head + strings.Repeat("platform linux_amd64 cxt_linux_amd64.tar.gz "+v2Hash3+" cxt "+v2Hash4+"\n", 2*len(ReleasePlatforms))
	if _, err := ParseReleaseStatement([]byte(four)); err == nil || !strings.Contains(err.Error(), `the first line is not "cxt-release 1"`) {
		t.Errorf("format 1 read a format 2 text of its length: %v", err)
	}
}

func TestReleaseStatementFilesFor(t *testing.T) {
	for _, c := range []struct {
		platform  string
		format    int
		statement string
		sigs      string
		limit     int
	}{
		{"darwin_amd64", 1, "cxt-release.txt", "cxt-release.txt.sig cxt-release.txt.bridge.sig", 16 << 10},
		{"darwin_arm64", 1, "cxt-release.txt", "cxt-release.txt.sig cxt-release.txt.bridge.sig", 16 << 10},
		{"linux_amd64", 1, "cxt-release.txt", "cxt-release.txt.sig cxt-release.txt.bridge.sig", 16 << 10},
		{"linux_arm64", 1, "cxt-release.txt", "cxt-release.txt.sig cxt-release.txt.bridge.sig", 16 << 10},
		{"linux_386", 1, "cxt-release.txt", "cxt-release.txt.sig cxt-release.txt.bridge.sig", 16 << 10},
		{"windows_amd64", 2, "cxt-release-2.txt", "cxt-release-2.txt.sig cxt-release-2.txt.bridge.sig", 64 << 10},
		{"windows_arm64", 2, "cxt-release-2.txt", "cxt-release-2.txt.sig cxt-release-2.txt.bridge.sig", 64 << 10},
		{"freebsd_amd64", 2, "cxt-release-2.txt", "cxt-release-2.txt.sig cxt-release-2.txt.bridge.sig", 64 << 10},
	} {
		f := ReleaseStatementFilesFor(c.platform)
		if f.Format != c.format || f.Statement != c.statement || strings.Join(f.Signatures, " ") != c.sigs || f.Limit != c.limit {
			t.Errorf("%s: %+v", c.platform, f)
		}
	}
}

func TestReleaseNamesV2(t *testing.T) {
	for platform, want := range map[string]string{
		"darwin_arm64":  "cxt_darwin_arm64.tar.gz cxt",
		"linux_amd64":   "cxt_linux_amd64.tar.gz cxt",
		"windows_amd64": "cxt_windows_amd64.zip cxt.exe",
		"windows_arm64": "cxt_windows_arm64.zip cxt.exe",
	} {
		if got := ReleaseArchiveNameV2(platform) + " " + ReleaseProgramNameV2(platform); got != want {
			t.Errorf("%s: %s", platform, got)
		}
		// Format 1 names stay those of the contract.
		if strings.HasPrefix(platform, "windows_") {
			continue
		}
		if ReleaseArchiveNameV2(platform) != ReleaseArchiveName(platform) {
			t.Errorf("%s: format 2 names another archive than format 1", platform)
		}
	}
}

// publishedV035Statement2 is cxt-release-2.txt as release v0.3.5 published
// it, the first release with Windows programs.
var publishedV035Statement2 = filepath.Join("testdata", "v0.3.5", "cxt-release-2.txt")

// The format 2 statement v0.3.5 published reads for each of its six
// platforms.
func TestPublishedV035Statement2Reads(t *testing.T) {
	published, err := os.ReadFile(publishedV035Statement2)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64", "windows_amd64", "windows_arm64"} {
		st, err := ParseReleaseStatementV2(published, p)
		if err != nil || !st.HasBuild() || st.Tag != "v0.3.5" {
			t.Errorf("%s: %+v %v", p, st, err)
		}
	}
	st, _ := ParseReleaseStatementV2(published, "windows_amd64")
	if st.Archive != "cxt_windows_amd64.zip" || st.ProgramSHA256 != "95ae6d5ab096cac23c31c88e7921edf22cfd83f8863f05235398a934dca54c18" {
		t.Errorf("windows_amd64: %+v", st)
	}
	st, _ = ParseReleaseStatementV2(published, "linux_arm64")
	if st.ArchiveSHA256 != "59edd866b874306e5b7283b8ce0cf06baca935cad0e561f5d8c7a321f500c5fb" {
		t.Errorf("linux_arm64: %+v", st)
	}
	if _, err := ParseReleaseStatement(published); err == nil {
		t.Error("format 1 reads v0.3.5's cxt-release-2.txt")
	}
}

// A require line this reader does not know is told apart from a malformed
// statement: the release is for a newer cxt.
func TestReleaseStatementV2NeedsNewerCxt(t *testing.T) {
	own := "platform windows_amd64 cxt_windows_amd64.zip " + v2Hash1 + " cxt.exe " + v2Hash2 + "\n"
	_, err := ParseReleaseStatementV2([]byte(statementV2Head+"require zstd\n"+own), "windows_amd64")
	if !errors.Is(err, ErrReleaseNeedsNewerCxt) || !strings.Contains(err.Error(), `requires "zstd"`) {
		t.Fatalf("require zstd: %v", err)
	}
	for _, v := range releaseStatementV2Vectors() {
		if _, err := ParseReleaseStatementV2([]byte(v.text), v.platform); errors.Is(err, ErrReleaseNeedsNewerCxt) != (v.name == "a required feature") {
			t.Errorf("%s: %v", v.name, err)
		}
	}
}
