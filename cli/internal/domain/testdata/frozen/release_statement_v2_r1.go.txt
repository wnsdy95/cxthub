package domain

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Format 2 release statement: cxt-release-2.txt, next to cxt-release.txt in
// every release since 0.3.5. It lists every platform a release builds,
// Windows included, so a cxt for a platform that format 1 does not list
// reads this one. Its signatures are in the same namespace and by the same
// keys as format 1's.
//
// Its text is printable ASCII with LF line endings, and ends with a line
// feed. Fields are separated by exactly one space, and no field is empty.
// The first four lines are those of format 1, but for the first:
//
//	cxt-release 2
//	version 0.4.0
//	tag v0.4.0
//	auto-after 2026-12-10T09:00:00Z
//	platform windows_amd64 cxt_windows_amd64.zip <64 hex> cxt.exe <64 hex>
//
// Each later line starts with a keyword, [a-z][a-z0-9-]*, and the lines may
// come in any order. A reader checks the platform line of its own platform
// strictly and skips the platform lines of other platforms, beyond their
// first two words, and every keyword it does not know, so that a release can
// add a platform or a keyword without stranding a reader. Only `require
// <feature>` stops a reader that does not know the feature; this reader knows
// none.
//
// These rules are frozen: every statement scripts/sign-release.sh writes must
// parse with the first reader, testdata/frozen/release_statement_v2_r1.go.txt.
const (
	ReleaseStatementV2Name       = "cxt-release-2.txt"
	ReleaseSignatureV2Name       = "cxt-release-2.txt.sig"
	ReleaseBridgeSignatureV2Name = "cxt-release-2.txt.bridge.sig"
	// ReleaseStatementV2Limit bounds what is read of a format 2 statement.
	ReleaseStatementV2Limit = 64 << 10
)

// releaseStatementV2Features are the features of `require` lines this
// reader knows. A release that requires one strands every reader that does
// not, so a new one falls under the bridge rule like a change of key.
var releaseStatementV2Features = map[string]bool{}

// ErrReleaseNeedsNewerCxt is wrapped by the error of a statement that
// requires a feature this reader does not know. Its signature verified, so
// it is no alarm: the release is for a newer cxt, installed by hand.
var ErrReleaseNeedsNewerCxt = errors.New("a newer cxt is needed")

// ReleaseArchiveNameV2 is the archive of one platform in a format 2
// statement: cxt_<os>_<arch>.zip for Windows, cxt_<os>_<arch>.tar.gz else.
func ReleaseArchiveNameV2(platform string) string {
	if strings.HasPrefix(platform, "windows_") {
		return "cxt_" + platform + ".zip"
	}
	return "cxt_" + platform + ".tar.gz"
}

// ReleaseProgramNameV2 is the program inside the archive of one platform:
// cxt.exe for Windows, cxt else.
func ReleaseProgramNameV2(platform string) string {
	if strings.HasPrefix(platform, "windows_") {
		return "cxt.exe"
	}
	return "cxt"
}

// ReleaseStatementV2 is what a format 2 statement says to one platform: the
// release's version, tag and auto-after, and the line of that platform. The
// line's fields are empty when the release has no build for the platform.
type ReleaseStatementV2 struct {
	Version   ReleaseVersion
	Tag       string
	AutoAfter time.Time
	// Platform is the platform the statement was read for.
	Platform string
	// Archive and Program are the names of its line, and ArchiveSHA256 and
	// ProgramSHA256 their lower-case hex sha256.
	Archive, ArchiveSHA256 string
	Program, ProgramSHA256 string
}

// HasBuild reports whether the release has a build for the platform.
func (s ReleaseStatementV2) HasBuild() bool { return s.Archive != "" }

// MatchesTag checks that the statement is the one of the release tag names.
func (s ReleaseStatementV2) MatchesTag(tag string) error {
	if s.Tag != tag {
		return fmt.Errorf("the release statement is for %s, not for %s", s.Tag, tag)
	}
	return nil
}

// AutomaticInstallAllowed reports whether computers may install the release
// by themselves at now.
func (s ReleaseStatementV2) AutomaticInstallAllowed(now time.Time) bool {
	return !now.Before(s.AutoAfter)
}

// ParseReleaseStatementV2 reads a format 2 release statement for platform
// (<os>_<arch>) and checks its form. A statement without a line for platform
// is no error: HasBuild is then false.
func ParseReleaseStatementV2(text []byte, platform string) (ReleaseStatementV2, error) {
	fail := func(format string, args ...any) (ReleaseStatementV2, error) {
		return ReleaseStatementV2{}, fmt.Errorf("release statement: "+format, args...)
	}
	if len(text) == 0 || len(text) > ReleaseStatementV2Limit {
		return fail("empty or larger than %d bytes", ReleaseStatementV2Limit)
	}
	if text[len(text)-1] != '\n' {
		return fail("the last line does not end with a line feed")
	}
	for _, b := range text {
		if (b < 0x20 && b != '\n') || b > 0x7e {
			return fail("contains a byte that is not printable ASCII")
		}
	}
	lines := strings.Split(string(bytes.TrimSuffix(text, []byte("\n"))), "\n")
	if lines[0] != "cxt-release 2" {
		return fail("the first line is not %q", "cxt-release 2")
	}
	for i, line := range lines {
		if line == "" || strings.HasPrefix(line, " ") || strings.HasSuffix(line, " ") || strings.Contains(line, "  ") {
			return fail("line %d has an empty field", i+1)
		}
	}
	if len(lines) < 4 {
		return fail("has %d lines, not at least 4", len(lines))
	}
	field := func(line, key string) (string, bool) {
		value, ok := strings.CutPrefix(line, key+" ")
		return value, ok && !strings.Contains(value, " ")
	}
	st := ReleaseStatementV2{Platform: platform}
	versionText, ok := field(lines[1], "version")
	if !ok {
		return fail("the second line is not a version line")
	}
	version, err := ParseReleaseVersion(versionText)
	if err != nil || strings.HasPrefix(versionText, "v") {
		return fail("version %q is not X.Y.Z or X.Y.Z-rc.N", versionText)
	}
	st.Version = version
	if st.Tag, ok = field(lines[2], "tag"); !ok {
		return fail("the third line is not a tag line")
	}
	if st.Tag != version.Tag() {
		return fail("tag %s does not name version %s", st.Tag, version)
	}
	autoAfter, ok := field(lines[3], "auto-after")
	if !ok {
		return fail("the fourth line is not an auto-after line")
	}
	if st.AutoAfter, err = time.Parse(time.RFC3339, autoAfter); err != nil || !strings.HasSuffix(autoAfter, "Z") {
		return fail("auto-after %q is not an RFC 3339 time in UTC", autoAfter)
	}
	for i, line := range lines[4:] {
		n := i + 5
		fields := strings.Split(line, " ")
		if !releaseStatementV2Keyword(fields[0]) {
			return fail("line %d does not start with a keyword", n)
		}
		switch fields[0] {
		case "require":
			if len(fields) != 2 {
				return fail("line %d names no feature", n)
			}
			if !releaseStatementV2Features[fields[1]] {
				return fail("it requires %q, which this cxt does not know: %w", fields[1], ErrReleaseNeedsNewerCxt)
			}
		case "platform":
			if len(fields) < 2 || fields[1] != platform {
				continue
			}
			if st.Archive != "" {
				return fail("line %d lists %s a second time", n, platform)
			}
			if len(fields) != 6 || fields[2] != ReleaseArchiveNameV2(platform) || !lowerHexSHA256(fields[3]) ||
				fields[4] != ReleaseProgramNameV2(platform) || !lowerHexSHA256(fields[5]) {
				return fail("line %d is not a platform line for %s", n, platform)
			}
			st.Archive, st.ArchiveSHA256, st.Program, st.ProgramSHA256 = fields[2], fields[3], fields[4], fields[5]
		}
	}
	return st, nil
}

// releaseStatementV2Keyword reports whether word is a keyword:
// [a-z][a-z0-9-]*.
func releaseStatementV2Keyword(word string) bool {
	if word == "" || word[0] < 'a' || word[0] > 'z' {
		return false
	}
	for _, r := range word {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}
