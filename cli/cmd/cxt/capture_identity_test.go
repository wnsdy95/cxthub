package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/testenv"
)

// storeEarlierRootPreference stores the preference for root documents the way
// an earlier version's cxt config capture.identity cxt-manifest-sha256-v1 did,
// bound to origin and the endpoint the clone reaches it at. cxt itself no
// longer stores one.
func storeEarlierRootPreference(t *testing.T, root, origin string) {
	t.Helper()
	ctx := context.Background()
	canonical, err := remotecfg.CanonicalURL(origin)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := remotecfg.ResolveEndpoint(ctx, root, canonical)
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]any{}
	if raw, err := os.ReadFile(filepath.Join(root, ".cxt", "config")); err == nil {
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
	}
	fields["capture_document"] = map[string]any{"version": 1, "identity": domain.DocumentIdentityRootV1, "repo_id": remotecfg.RepoIDFor(canonical), "remote_url": canonical, "endpoint": binding.Endpoint}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := providerfs.WriteRepoFileDurable(root, ".cxt/config", raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if identity, err := remotecfg.CaptureIdentity(ctx, root); err != nil || identity != domain.DocumentIdentityRootV1 {
		t.Fatalf("the earlier preference does not read as one: %v %v", identity, err)
	}
}

// cxt config capture.identity, from the entry point. cxt sends every
// conversation in the one format the server reads: setting the root identity
// is refused and changes nothing; legacy and default clear a preference an
// earlier version stored; and reading the key says such a preference is
// ignored while it is there. None of it asks a server anything.
func TestCaptureIdentityOnlyClearsAnEarlierPreference(t *testing.T) {
	root := t.TempDir()
	testenv.SetHome(t, t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	mainTestGit(t, root, "init", "--template=", "-q", "-b", "main")
	root, _ = filepath.EvalSymlinks(root)
	t.Chdir(root)
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = capturePushRoundTrip(func(request *http.Request) (*http.Response, error) {
		t.Errorf("asked the server %s %s", request.Method, request.URL.Path)
		return nil, errors.New("no server in this test")
	})
	const origin = "https://cxthub.example/acme/project"
	if err := configFixtureSave(root, remotecfg.Remotes{"origin": origin}); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, ".cxt", "config")
	shown := func() string {
		t.Helper()
		out, err := segmentsTestRunErr(t, "config", "capture.identity")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// A clone that never had the preference.
	if out := shown(); out != "capture.identity = legacy\n" {
		t.Fatalf("a clone without a preference shows:\n%s", out)
	}

	// A clone where an earlier version stored one: it is said to be ignored,
	// and how to clear it.
	storeEarlierRootPreference(t, root, origin)
	if out := shown(); !strings.HasPrefix(out, "capture.identity = legacy\n") || !strings.Contains(out, "an earlier preference for "+string(domain.DocumentIdentityRootV1)+" is still stored in this clone and is ignored") ||
		!strings.Contains(out, "to clear it: cxt config capture.identity legacy") {
		t.Fatalf("a clone with an earlier preference shows:\n%s", out)
	}

	// Setting the root identity, or an identity that does not exist, is
	// refused and leaves the configuration as it was.
	before := mustRead(t, configPath)
	for value, want := range map[string]string{
		string(domain.DocumentIdentityRootV1): "cxt sends every conversation in the one format the server reads, and this setting only clears an earlier preference (cxt config capture.identity legacy)",
		"root":                                "unsupported document identity",
	} {
		if _, err := segmentsTestRunErr(t, "config", "capture.identity", value); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("capture.identity %s: %v", value, err)
		}
		if !bytes.Equal(before, mustRead(t, configPath)) {
			t.Fatalf("capture.identity %s changed the configuration", value)
		}
	}

	// legacy, default and an empty value each clear it, and keep the origin.
	for _, value := range []string{"legacy", "default", ""} {
		storeEarlierRootPreference(t, root, origin)
		out, err := segmentsTestRunErr(t, "config", "capture.identity", value)
		if err != nil || out != "capture.identity = legacy\n" {
			t.Fatalf("capture.identity %s: %v\n%s", value, err, out)
		}
		if strings.Contains(string(mustRead(t, configPath)), "capture_document") {
			t.Fatalf("capture.identity %s kept the earlier preference", value)
		}
		if got, _ := remotecfg.Origin(root); got != origin {
			t.Fatalf("capture.identity %s changed the origin to %q", value, got)
		}
	}
}
