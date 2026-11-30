package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// ReleaseVersion is the version of a cxt release: X.Y.Z, or X.Y.Z-rc.N for a
// release candidate. These are the only two forms a release tag takes;
// snapshots, pseudo-versions and build metadata are not releases.
type ReleaseVersion struct {
	Major, Minor, Patch int
	// RC is the number of a release candidate, and -1 for a release.
	RC int
}

// ParseReleaseVersion reads X.Y.Z or X.Y.Z-rc.N, with or without a leading
// "v". A number has no leading zero and at most nine digits.
func ParseReleaseVersion(s string) (ReleaseVersion, error) {
	text := strings.TrimPrefix(s, "v")
	core, rc, hasRC := strings.Cut(text, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return ReleaseVersion{}, fmt.Errorf("%q is not a release version (X.Y.Z or X.Y.Z-rc.N)", s)
	}
	var numbers [3]int
	for i, part := range parts {
		n, ok := releaseNumber(part)
		if !ok {
			return ReleaseVersion{}, fmt.Errorf("%q is not a release version (X.Y.Z or X.Y.Z-rc.N)", s)
		}
		numbers[i] = n
	}
	v := ReleaseVersion{Major: numbers[0], Minor: numbers[1], Patch: numbers[2], RC: -1}
	if hasRC {
		digits, ok := strings.CutPrefix(rc, "rc.")
		n, valid := releaseNumber(digits)
		if !ok || !valid {
			return ReleaseVersion{}, fmt.Errorf("%q is not a release version (X.Y.Z or X.Y.Z-rc.N)", s)
		}
		v.RC = n
	}
	return v, nil
}

func releaseNumber(s string) (int, bool) {
	if s == "" || len(s) > 9 || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// Stable reports whether the version is a release, not a release candidate.
func (v ReleaseVersion) Stable() bool { return v.RC < 0 }

// Compare returns -1, 0 or 1 as v is older than, the same as or newer than
// o. A release candidate is older than its release.
func (v ReleaseVersion) Compare(o ReleaseVersion) int {
	for _, d := range [][2]int{{v.Major, o.Major}, {v.Minor, o.Minor}, {v.Patch, o.Patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	switch {
	case v.RC == o.RC:
		return 0
	case v.RC < 0:
		return 1
	case o.RC < 0:
		return -1
	case v.RC < o.RC:
		return -1
	}
	return 1
}

// String is the version as `cxt version` prints it: "0.3.2" or "0.4.0-rc.1".
func (v ReleaseVersion) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.RC >= 0 {
		s += fmt.Sprintf("-rc.%d", v.RC)
	}
	return s
}

// Tag is the Git tag of the release: "v0.3.2".
func (v ReleaseVersion) Tag() string { return "v" + v.String() }

// StableReleaseTag reports whether tag is exactly vX.Y.Z.
func StableReleaseTag(tag string) (ReleaseVersion, bool) {
	if !strings.HasPrefix(tag, "v") {
		return ReleaseVersion{}, false
	}
	v, err := ParseReleaseVersion(tag)
	if err != nil || !v.Stable() {
		return ReleaseVersion{}, false
	}
	return v, true
}
