package selfupdate

import (
	"bytes"
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// releaseServer is a local GitHub Releases over TLS: releases/latest
// redirects to the tag, and an asset of the tag is served after a redirect,
// the way GitHub sends downloads to its asset host.
type releaseServer struct {
	*httptest.Server
	mu sync.Mutex
	// latest answers releases/latest; nil redirects to tag. override, when
	// set, answers every request.
	latest, override func(w http.ResponseWriter, r *http.Request)
	tag              string
	assets           map[string][]byte
	// requests and headers record what the client sent.
	requests []string
	headers  []http.Header
}

func newReleaseServer(t *testing.T, tag string, assets map[string][]byte) *releaseServer {
	t.Helper()
	rs := &releaseServer{tag: tag, assets: assets}
	rs.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		rs.requests = append(rs.requests, r.URL.Path)
		rs.headers = append(rs.headers, r.Header.Clone())
		latest, override, assets := rs.latest, rs.override, rs.assets
		rs.mu.Unlock()
		if override != nil {
			override(w, r)
			return
		}
		const repo = "/wnsdy95/cxthub/releases"
		switch {
		case r.URL.Path == repo+"/latest":
			if latest != nil {
				latest(w, r)
				return
			}
			http.Redirect(w, r, repo+"/tag/"+rs.tag, http.StatusFound)
		case strings.HasPrefix(r.URL.Path, repo+"/download/"+rs.tag+"/"):
			name := strings.TrimPrefix(r.URL.Path, repo+"/download/"+rs.tag+"/")
			if _, ok := assets[name]; !ok {
				http.NotFound(w, r)
				return
			}
			http.Redirect(w, r, "/assets/"+name, http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/assets/"):
			body, ok := assets[strings.TrimPrefix(r.URL.Path, "/assets/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(rs.Close)
	return rs
}

func (rs *releaseServer) source() *ReleaseSource {
	pool := x509.NewCertPool()
	pool.AddCert(rs.Certificate())
	return NewReleaseSource(SourceOptions{Base: rs.URL, Repo: DefaultRepo, Version: "1.0.0", RootCAs: pool})
}

func TestLatestClassification(t *testing.T) {
	rs := newReleaseServer(t, "v0.3.3", nil)
	src := rs.source()
	ctx := context.Background()
	if v, found, err := src.Newest(ctx); err != nil || !found || v.String() != "0.3.3" {
		t.Fatalf("redirect to the tag: %v %v %v", v, found, err)
	}
	redirect := func(location string, status int) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(status)
		}
	}
	status := func(code int, body string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
		}
	}
	for name, c := range map[string]struct {
		answer  func(http.ResponseWriter, *http.Request)
		found   bool
		version string
		outcome domain.UpdateOutcome
	}{
		"301 to a tag":                 {redirect("/wnsdy95/cxthub/releases/tag/v1.2.3", http.StatusMovedPermanently), true, "1.2.3", ""},
		"307 to an absolute tag URL":   {redirect("https://github.com/wnsdy95/cxthub/releases/tag/v1.2.4", http.StatusTemporaryRedirect), true, "1.2.4", ""},
		"no release: 404":              {status(http.StatusNotFound, "Not Found"), false, "", ""},
		"no release: to the list":      {redirect("/wnsdy95/cxthub/releases", http.StatusFound), false, "", ""},
		"a release candidate":          {redirect("/wnsdy95/cxthub/releases/tag/v1.3.0-rc.1", http.StatusFound), false, "", ""},
		"a login page":                 {status(http.StatusOK, "<html>sign in</html>"), false, "", domain.OutcomeTemporary},
		"403":                          {status(http.StatusForbidden, ""), false, "", domain.OutcomeTemporary},
		"429":                          {status(http.StatusTooManyRequests, ""), false, "", domain.OutcomeTemporary},
		"502":                          {status(http.StatusBadGateway, ""), false, "", domain.OutcomeTemporary},
		"a redirect somewhere else":    {redirect("/login?return_to=/releases", http.StatusFound), false, "", domain.OutcomeTemporary},
		"a redirect to another repo":   {redirect("/someone/else/releases/tag/v9.0.0", http.StatusFound), false, "", domain.OutcomeTemporary},
		"a redirect to a tag sub-page": {redirect("/wnsdy95/cxthub/releases/tag/v1.0.0/x", http.StatusFound), false, "", domain.OutcomeTemporary},
	} {
		rs.mu.Lock()
		rs.latest = c.answer
		rs.mu.Unlock()
		v, found, err := src.Newest(ctx)
		if found != c.found || (c.version != "" && v.String() != c.version) || outcomeOf(err) != c.outcome {
			t.Errorf("%s: %v %v %v", name, v, found, err)
		}
	}
	rs.Close()
	if _, _, err := src.Newest(ctx); outcomeOf(err) != domain.OutcomeTemporary {
		t.Errorf("an unreachable server: %v", err)
	}
}

// Downloads are pinned to the tag, follow only https redirects, and carry
// no credential, whatever the environment holds.
func TestDownloadsArePinnedAndCarryNoCredential(t *testing.T) {
	t.Setenv("CXT_TOKEN", "cxt_should_never_be_sent")
	t.Setenv("GITHUB_TOKEN", "never-sent-either")
	statement := []byte("statement\n")
	rs := newReleaseServer(t, "v0.3.3", map[string][]byte{
		domain.ReleaseStatementName: statement,
		domain.ReleaseSignatureName: []byte("sig"),
		"cxt_linux_amd64.tar.gz":    []byte("archive"),
	})
	src := rs.source()
	ctx := context.Background()
	text, sigs, err := src.Statement(ctx, "v0.3.3", formatOne)
	if err != nil || !bytes.Equal(text, statement) || len(sigs) != 1 {
		t.Fatalf("%q %d %v", text, len(sigs), err)
	}
	var archive bytes.Buffer
	if err := src.Archive(ctx, "v0.3.3", "cxt_linux_amd64.tar.gz", &archive); err != nil || archive.String() != "archive" {
		t.Fatalf("%q %v", archive.String(), err)
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	for i, path := range rs.requests {
		if !strings.HasPrefix(path, "/wnsdy95/cxthub/releases/download/v0.3.3/") && !strings.HasPrefix(path, "/assets/") {
			t.Errorf("request %s is not pinned to the tag", path)
		}
		if strings.Contains(path, "/latest/") {
			t.Errorf("request %s reads latest/download", path)
		}
		h := rs.headers[i]
		if h.Get("Authorization") != "" || h.Get("Cookie") != "" {
			t.Errorf("request %s carries a credential: %v", path, h)
		}
		if ua := h.Get("User-Agent"); ua != "cxt-update/1.0.0" {
			t.Errorf("request %s User-Agent %q", path, ua)
		}
	}
	// The bridge signature is optional; its 404 is not a failure.
	if !contains(rs.requests, "/wnsdy95/cxthub/releases/download/v0.3.3/"+domain.ReleaseBridgeSignatureName) {
		t.Errorf("the bridge signature was not asked for: %v", rs.requests)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// formatOne is what a cxt for macOS or Linux reads.
var formatOne = domain.ReleaseStatementFilesFor("linux_amd64")

// A cxt for Windows reads cxt-release-2.txt and its two signatures, up to
// 64 KiB of statement, and never cxt-release.txt.
func TestStatementOfFormat2(t *testing.T) {
	statement := bytes.Repeat([]byte("x"), domain.ReleaseStatementLimit+1)
	rs := newReleaseServer(t, "v0.4.0", map[string][]byte{
		domain.ReleaseStatementName:         []byte("format 1\n"),
		domain.ReleaseSignatureName:         []byte("sig 1"),
		domain.ReleaseStatementV2Name:       statement,
		domain.ReleaseSignatureV2Name:       []byte("sig 2"),
		domain.ReleaseBridgeSignatureV2Name: []byte("bridge 2"),
	})
	src := rs.source()
	ctx := context.Background()
	text, sigs, err := src.Statement(ctx, "v0.4.0", domain.ReleaseStatementFilesFor("windows_arm64"))
	if err != nil || !bytes.Equal(text, statement) || len(sigs) != 2 || string(sigs[0]) != "sig 2" || string(sigs[1]) != "bridge 2" {
		t.Fatalf("%d bytes, %q, %v", len(text), sigs, err)
	}
	rs.mu.Lock()
	rs.assets[domain.ReleaseStatementV2Name] = bytes.Repeat([]byte("x"), domain.ReleaseStatementV2Limit+1)
	rs.mu.Unlock()
	if _, _, err := src.Statement(ctx, "v0.4.0", domain.ReleaseStatementFilesFor("windows_amd64")); outcomeOf(err) != domain.OutcomeTemporary {
		t.Errorf("an oversize cxt-release-2.txt: %v", err)
	}
}

func TestDownloadRefusals(t *testing.T) {
	rs := newReleaseServer(t, "v0.3.3", map[string][]byte{domain.ReleaseStatementName: bytes.Repeat([]byte("x"), domain.ReleaseStatementLimit+1)})
	src := rs.source()
	ctx := context.Background()
	if _, _, err := src.Statement(ctx, "v0.3.3", formatOne); outcomeOf(err) != domain.OutcomeTemporary {
		t.Errorf("an oversize statement (a proxy's page, say): %v", err)
	}
	// A web page answered with 200 in place of an asset is temporary.
	rs.mu.Lock()
	rs.override = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("cxt-release 1\n"))
	}
	rs.mu.Unlock()
	if _, _, err := src.Statement(ctx, "v0.3.3", formatOne); outcomeOf(err) != domain.OutcomeTemporary || !strings.Contains(err.Error(), "web page") {
		t.Errorf("a web page: %v", err)
	}
	if err := src.Archive(ctx, "v0.3.3", "cxt_linux_amd64.tar.gz", &bytes.Buffer{}); outcomeOf(err) != domain.OutcomeTemporary {
		t.Errorf("a web page for the archive: %v", err)
	}
	rs.mu.Lock()
	rs.override = nil
	rs.mu.Unlock()
	// A release without a statement is unsigned, not a failure.
	rs.mu.Lock()
	rs.assets = map[string][]byte{}
	rs.mu.Unlock()
	if text, sigs, err := src.Statement(ctx, "v0.3.3", formatOne); err != nil || text != nil || sigs != nil {
		t.Errorf("no statement: %q %v %v", text, sigs, err)
	}
	if err := src.Archive(ctx, "v0.3.3", "cxt_linux_amd64.tar.gz", &bytes.Buffer{}); outcomeOf(err) != domain.OutcomeTemporary {
		t.Errorf("a missing archive: %v", err)
	}
	// A redirect to plain http is never followed.
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("archive")) }))
	defer plain.Close()
	rs.mu.Lock()
	rs.override = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/asset", http.StatusFound)
	}
	rs.mu.Unlock()
	if err := src.Archive(ctx, "v0.3.3", "cxt_linux_amd64.tar.gz", &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "not https") {
		t.Errorf("an http hop: %v", err)
	}
	// Nor more than five.
	var hops atomic.Int32
	rs.mu.Lock()
	rs.override = func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		http.Redirect(w, r, "/again", http.StatusFound)
	}
	rs.mu.Unlock()
	if err := src.Archive(ctx, "v0.3.3", "cxt_linux_amd64.tar.gz", &bytes.Buffer{}); err == nil || hops.Load() > maxRedirects+1 {
		t.Errorf("endless redirects: %v after %d", err, hops.Load())
	}
	// The base itself must be https.
	if _, _, err := NewReleaseSource(SourceOptions{Base: plain.URL}).Newest(ctx); outcomeOf(err) != domain.OutcomeTemporary || !strings.Contains(err.Error(), "https") {
		t.Errorf("an http base: %v", err)
	}
}

func TestModuleProxyLatest(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"Version":"v0.3.4","Time":"2026-12-01T00:00:00Z"}`))
	}))
	defer server.Close()
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	src := NewReleaseSource(SourceOptions{RootCAs: pool, GoProxy: "off-but-not-really," + server.URL + ",direct"})
	v, err := src.ModuleLatest(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if err != nil || v != "v0.3.4" || len(asked) != 1 || asked[0] != "/github.com/wnsdy95/cxthub-cli/@latest" {
		t.Fatalf("%q %v %v", v, err, asked)
	}
	for setting, want := range map[string]string{"": defaultGoProxy, "off": "", "direct": "", "direct,https://proxy.example": "",
		"https://proxy.example/,direct": "https://proxy.example", "http://insecure.example,https://proxy.example": "https://proxy.example",
		"https://a.example|https://b.example": "https://a.example"} {
		if got := moduleProxy(setting); got != want {
			t.Errorf("GOPROXY=%q: %q, want %q", setting, got, want)
		}
	}
	if v, err := NewReleaseSource(SourceOptions{GoProxy: "off"}).ModuleLatest(context.Background()); v != "" || err != nil {
		t.Errorf("GOPROXY=off asked: %q %v", v, err)
	}
}

func TestClientUsesTheProxyOfTheEnvironment(t *testing.T) {
	src := NewReleaseSource(SourceOptions{})
	transport, ok := src.client.Transport.(*http.Transport)
	if !ok || transport.Proxy == nil || src.client.Jar != nil || src.latest.Jar != nil {
		t.Fatal("the client does not use the proxy of the environment, or keeps cookies")
	}
}
