package domain

import (
	"strings"
	"testing"
	"time"
)

func TestParseReleaseVersionAndCompare(t *testing.T) {
	for _, valid := range []string{"0.3.2", "v0.3.2", "10.20.30", "0.4.0-rc.1", "v1.0.0-rc.0"} {
		if _, err := ParseReleaseVersion(valid); err != nil {
			t.Errorf("%q: %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "dev", "0.3", "0.3.2.1", "00.3.2", "0.03.2", "0.3.2-beta.1", "0.3.2-rc", "0.3.2-rc.01", "0.3.2+meta",
		"0.3.3-SNAPSHOT-abc1234", "v0.0.0-20261130000000-0123456789ab", "v0.4.1-0.20261130000000-0123456789ab+dirty", "(devel)", "1234567890.0.0", "-1.0.0"} {
		if _, err := ParseReleaseVersion(invalid); err == nil {
			t.Errorf("%q was accepted", invalid)
		}
	}
	order := []string{"0.3.1", "0.3.2-rc.1", "0.3.2-rc.2", "0.3.2", "0.3.10", "0.4.0-rc.1", "0.4.0", "1.0.0"}
	for i := range order {
		for j := range order {
			a, _ := ParseReleaseVersion(order[i])
			b, _ := ParseReleaseVersion(order[j])
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := a.Compare(b); got != want {
				t.Errorf("%s vs %s: %d, want %d", order[i], order[j], got, want)
			}
		}
	}
	v, _ := ParseReleaseVersion("v0.4.0-rc.3")
	if v.String() != "0.4.0-rc.3" || v.Tag() != "v0.4.0-rc.3" || v.Stable() {
		t.Errorf("%+v: %s %s", v, v, v.Tag())
	}
	if _, ok := StableReleaseTag("v0.4.0-rc.3"); ok {
		t.Error("a release candidate tag counts as stable")
	}
	if _, ok := StableReleaseTag("0.4.0"); ok {
		t.Error("a tag without v counts")
	}
}

// Only X.Y.Z and X.Y.Z-rc.N set by a release build count as a release; a
// snapshot, a pseudo-version and a changed checkout are development builds.
func TestBuildKindOf(t *testing.T) {
	for _, c := range []struct {
		ldflag, module string
		want           BuildKind
		version        string
	}{
		{"0.3.2", "v0.3.2", BuildRelease, "0.3.2"},
		{"0.4.0-rc.1", "", BuildRelease, "0.4.0-rc.1"},
		{"0.3.3-SNAPSHOT-abc1234", "", BuildDev, ""},
		{"v0.3.2", "", BuildDev, ""},
		{"dev", "v0.3.2", BuildGoInstall, "0.3.2"},
		{"dev", "v0.0.0-20261130000000-0123456789ab", BuildDev, ""},
		{"dev", "v0.4.1-0.20261130000000-0123456789ab+dirty", BuildDev, ""},
		{"dev", "v0.3.2+dirty", BuildDev, ""},
		{"dev", "(devel)", BuildDev, ""},
		{"dev", "", BuildDev, ""},
	} {
		kind, version := BuildKindOf(c.ldflag, c.module)
		if kind != c.want || (c.version != "" && version.String() != c.version) {
			t.Errorf("%q %q: %s %s, want %s %s", c.ldflag, c.module, kind, version, c.want, c.version)
		}
	}
}

func testStatement() ReleaseStatement {
	st := ReleaseStatement{Version: ReleaseVersion{Major: 0, Minor: 3, Patch: 3, RC: -1}, Tag: "v0.3.3",
		AutoAfter: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC), Archives: map[string]string{}, Binaries: map[string]string{}}
	for i, p := range ReleasePlatforms {
		st.Archives[p] = strings.Repeat(string("abcd"[i]), 64)
		st.Binaries[p] = strings.Repeat(string("0123"[i]), 64)
	}
	return st
}

func TestReleaseStatementExactForm(t *testing.T) {
	text := string(FormatReleaseStatement(testStatement()))
	want := "cxt-release 1\nversion 0.3.3\ntag v0.3.3\nauto-after 2026-12-03T09:00:00Z\n" +
		"archive " + strings.Repeat("a", 64) + "  cxt_darwin_amd64.tar.gz\n"
	if !strings.HasPrefix(text, want) {
		t.Fatalf("statement:\n%s", text)
	}
	st, err := ParseReleaseStatement([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if st.Version.String() != "0.3.3" || st.Tag != "v0.3.3" || st.Archives["linux_arm64"] != strings.Repeat("d", 64) || st.Binaries["darwin_arm64"] != strings.Repeat("1", 64) {
		t.Fatalf("%+v", st)
	}
	if err := st.MatchesTag("v0.3.3"); err != nil {
		t.Error(err)
	}
	if err := st.MatchesTag("v0.3.4"); err == nil {
		t.Error("the statement of v0.3.3 matched v0.3.4")
	}
	// Platforms may come in any order within their group.
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	lines[4], lines[7] = lines[7], lines[4]
	if _, err := ParseReleaseStatement([]byte(strings.Join(lines, "\n") + "\n")); err != nil {
		t.Errorf("reordered platforms: %v", err)
	}
	// Auto-after is for automatic installs only.
	if st.AutomaticInstallAllowed(st.AutoAfter.Add(-time.Second)) || !st.AutomaticInstallAllowed(st.AutoAfter) {
		t.Error("auto-after is not respected")
	}
}

func TestReleaseStatementRefusals(t *testing.T) {
	good := string(FormatReleaseStatement(testStatement()))
	lines := strings.Split(strings.TrimSuffix(good, "\n"), "\n")
	join := func(l []string) string { return strings.Join(l, "\n") + "\n" }
	with := func(i int, line string) string {
		c := append([]string(nil), lines...)
		c[i] = line
		return join(c)
	}
	for name, text := range map[string]string{
		"empty":                    "",
		"no final line feed":       strings.TrimSuffix(good, "\n"),
		"CRLF":                     strings.ReplaceAll(good, "\n", "\r\n"),
		"a tab":                    with(1, "version\t0.3.3"),
		"non-ASCII":                with(1, "version 0.3.3 "),
		"another format":           with(0, "cxt-release 2"),
		"version with v":           with(1, "version v0.3.3"),
		"version and tag differ":   with(2, "tag v0.3.4"),
		"a snapshot version":       with(1, "version 0.3.3-SNAPSHOT-abc"),
		"auto-after not UTC":       with(3, "auto-after 2026-12-03T09:00:00+02:00"),
		"auto-after not a time":    with(3, "auto-after tomorrow"),
		"upper-case hex":           with(4, "archive "+strings.Repeat("A", 64)+"  cxt_darwin_amd64.tar.gz"),
		"short hash":               with(4, "archive "+strings.Repeat("a", 63)+"  cxt_darwin_amd64.tar.gz"),
		"one space":                with(4, "archive "+strings.Repeat("a", 64)+" cxt_darwin_amd64.tar.gz"),
		"unknown platform":         with(4, "archive "+strings.Repeat("a", 64)+"  cxt_windows_amd64.tar.gz"),
		"duplicate platform":       with(5, lines[4]),
		"duplicate binary":         with(9, lines[8]),
		"binary named as archive":  with(8, "binary "+strings.Repeat("0", 64)+"  cxt_darwin_amd64.tar.gz"),
		"binary before archives":   with(4, lines[8]),
		"unknown line":             join(append(append([]string(nil), lines...), "note hello")),
		"a blank line":             join(append(append([]string(nil), lines[:4]...), append([]string{""}, lines[4:]...)...)),
		"missing platform":         join(append(append([]string(nil), lines[:7]...), lines[8:]...)),
		"header out of order":      join(append([]string{lines[0], lines[2], lines[1]}, lines[3:]...)),
		"larger than the limit":    good + strings.Repeat("x", ReleaseStatementLimit),
		"trailing space on a line": with(2, "tag v0.3.3 "),
	} {
		if _, err := ParseReleaseStatement([]byte(text)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
