package domain

import (
	"bytes"
	"fmt"
	"strings"
	"time"
)

// Release asset names. The owner signs cxt-release.txt on the owner's own
// computer; a release may also carry a second signature by the offline
// backup key, which bridges a change of key.
const (
	ReleaseStatementName       = "cxt-release.txt"
	ReleaseSignatureName       = "cxt-release.txt.sig"
	ReleaseBridgeSignatureName = "cxt-release.txt.bridge.sig"
	// ReleaseSignatureNamespace is the namespace of `ssh-keygen -Y sign -n`.
	ReleaseSignatureNamespace = "cxt-release"
	// ReleaseStatementLimit and ReleaseSignatureLimit bound what is read.
	ReleaseStatementLimit = 16 << 10
	ReleaseSignatureLimit = 8 << 10
)

// ReleasePlatforms are the platforms every release is built for, as
// <os>_<arch>.
var ReleasePlatforms = []string{"darwin_amd64", "darwin_arm64", "linux_amd64", "linux_arm64"}

// ReleaseArchiveName is the archive of one platform: cxt_<os>_<arch>.tar.gz.
func ReleaseArchiveName(platform string) string { return "cxt_" + platform + ".tar.gz" }

// releaseBinaryName names the program of one platform in a statement.
func releaseBinaryName(platform string) string { return "cxt_" + platform }

// ReleaseStatement is what the owner signs for a release: its version and
// tag, when computers may install it by themselves, and the sha256 of each
// platform's archive and of the program inside it.
//
// Its text is ASCII with LF line endings, exactly in this order:
//
//	cxt-release 1
//	version 0.3.3
//	tag v0.3.3
//	auto-after 2026-12-03T09:00:00Z
//	archive <64 hex>  cxt_darwin_amd64.tar.gz   (one line per platform)
//	binary <64 hex>  cxt_darwin_amd64           (one line per platform)
//
// The archive lines come before the binary lines; within each group the
// platforms may come in any order. Unknown lines, duplicates and missing
// platforms are refused.
type ReleaseStatement struct {
	Version   ReleaseVersion
	Tag       string
	AutoAfter time.Time
	// Archives and Binaries map a platform to a lower-case hex sha256.
	Archives map[string]string
	Binaries map[string]string
}

// ParseReleaseStatement reads a release statement and checks its form.
func ParseReleaseStatement(text []byte) (ReleaseStatement, error) {
	fail := func(format string, args ...any) (ReleaseStatement, error) {
		return ReleaseStatement{}, fmt.Errorf("release statement: "+format, args...)
	}
	if len(text) == 0 || len(text) > ReleaseStatementLimit {
		return fail("empty or larger than %d bytes", ReleaseStatementLimit)
	}
	if text[len(text)-1] != '\n' {
		return fail("the last line does not end with a line feed")
	}
	for _, b := range text {
		if b == '\r' || b == '\t' || (b < 0x20 && b != '\n') || b > 0x7e {
			return fail("contains a byte that is not printable ASCII")
		}
	}
	lines := strings.Split(string(bytes.TrimSuffix(text, []byte("\n"))), "\n")
	want := 4 + 2*len(ReleasePlatforms)
	if len(lines) != want {
		return fail("has %d lines, not %d", len(lines), want)
	}
	if lines[0] != "cxt-release 1" {
		return fail("the first line is not %q", "cxt-release 1")
	}
	field := func(line, key string) (string, bool) {
		value, ok := strings.CutPrefix(line, key+" ")
		return value, ok && value != "" && !strings.Contains(value, " ")
	}
	var st ReleaseStatement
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
	st.Archives, st.Binaries = map[string]string{}, map[string]string{}
	known := map[string]bool{}
	for _, p := range ReleasePlatforms {
		known[p] = true
	}
	for i, line := range lines[4:] {
		kind, rest, _ := strings.Cut(line, " ")
		digest, name, found := strings.Cut(rest, "  ")
		wantKind := "archive"
		if i >= len(ReleasePlatforms) {
			wantKind = "binary"
		}
		if !found || kind != wantKind || !lowerHexSHA256(digest) {
			return fail("line %d is not an %s line", i+5, wantKind)
		}
		target, suffix := st.Archives, ".tar.gz"
		if kind == "binary" {
			target, suffix = st.Binaries, ""
		}
		platform, hasPrefix := strings.CutPrefix(name, "cxt_")
		platform, hasSuffix := strings.CutSuffix(platform, suffix)
		if !hasPrefix || !hasSuffix || !known[platform] {
			return fail("line %d names %q, which is not a release platform", i+5, name)
		}
		if _, dup := target[platform]; dup {
			return fail("line %d names %s a second time", i+5, name)
		}
		target[platform] = digest
	}
	return st, nil
}

// MatchesTag checks that the statement is the one of the release tag names.
func (s ReleaseStatement) MatchesTag(tag string) error {
	if s.Tag != tag {
		return fmt.Errorf("the release statement is for %s, not for %s", s.Tag, tag)
	}
	return nil
}

// AutomaticInstallAllowed reports whether computers may install the release
// by themselves at now. `cxt update` does not ask.
func (s ReleaseStatement) AutomaticInstallAllowed(now time.Time) bool {
	return !now.Before(s.AutoAfter)
}

// FormatReleaseStatement writes the statement in its exact form. The owner's
// signing script writes the same text; tests use this to build one.
func FormatReleaseStatement(s ReleaseStatement) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "cxt-release 1\nversion %s\ntag %s\nauto-after %s\n", s.Version, s.Tag, s.AutoAfter.UTC().Format(time.RFC3339))
	for _, p := range ReleasePlatforms {
		fmt.Fprintf(&b, "archive %s  %s\n", s.Archives[p], ReleaseArchiveName(p))
	}
	for _, p := range ReleasePlatforms {
		fmt.Fprintf(&b, "binary %s  %s\n", s.Binaries[p], releaseBinaryName(p))
	}
	return []byte(b.String())
}

func lowerHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
