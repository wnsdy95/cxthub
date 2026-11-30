package main

import (
	"runtime/debug"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// A release build prints the version goreleaser set; a binary from go install
// prints the module version Go recorded, a tag or a pseudo-version.
func TestVersionOf(t *testing.T) {
	built := func(version string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "github.com/wnsdy95/cxthub-cli", Version: version}}
	}
	for _, c := range []struct {
		name   string
		ldflag string
		info   *debug.BuildInfo
		ok     bool
		want   string
	}{
		{"release build", "0.4.0", built("v0.4.0"), true, "0.4.0"},
		{"go install of a tag", "dev", built("v0.4.0"), true, "v0.4.0"},
		{"go install of a commit", "dev", built("v0.0.0-20261130000000-0123456789ab"), true, "v0.0.0-20261130000000-0123456789ab"},
		{"go build of a changed checkout", "dev", built("v0.4.1-0.20261130000000-0123456789ab+dirty"), true, "v0.4.1-0.20261130000000-0123456789ab+dirty"},
		{"go build without version control", "dev", built("(devel)"), true, "dev"},
		{"no module version", "dev", built(""), true, "dev"},
		{"no build information", "dev", nil, false, "dev"},
	} {
		if got := versionOf(c.ldflag, c.info, c.ok); got != c.want {
			t.Errorf("%s: versionOf = %q, want %q", c.name, got, c.want)
		}
	}
}

// The collector tells the server the version `cxt version` prints, also for
// a go install build, and the test binary is a development build.
func TestCollectorReportsModuleVersion(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	printed, kind, _ := buildVersions()
	if printed != versionOf(version, info, ok) {
		t.Fatalf("buildVersions prints %q, cxt version %q", printed, versionOf(version, info, ok))
	}
	if kind != domain.BuildDev {
		t.Fatalf("the test binary is a %s build", kind)
	}
}
