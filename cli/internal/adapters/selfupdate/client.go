package selfupdate

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// Where releases are read. The repository is fixed in the program: no
// environment variable, file or server changes it.
const (
	DefaultBase     = "https://github.com"
	DefaultRepo     = "wnsdy95/cxthub"
	moduleLatestRef = "/github.com/wnsdy95/cxthub-cli/@latest"
	defaultGoProxy  = "https://proxy.golang.org"
)

// Limits on what is read and how long it may take.
const (
	archiveLimit   = 64 << 20
	requestTimeout = 30 * time.Second
	overallTimeout = 5 * time.Minute
	maxRedirects   = 5
)

// SourceOptions configure a ReleaseSource. Tests give the base of a local
// server and its certificate pool.
type SourceOptions struct {
	// Base is "https://github.com"; Repo is "owner/name".
	Base, Repo string
	// Version is the running cxt's, for the User-Agent.
	Version string
	// RootCAs, when set, replaces the system's certificate pool.
	RootCAs *x509.CertPool
	// GoProxy is the GOPROXY setting, for go install builds.
	GoProxy string
}

// ReleaseSource reads cxt releases from GitHub Releases.
type ReleaseSource struct {
	base, repo, userAgent, goProxy string
	// client follows up to five https redirects; latest follows none.
	client, latest *http.Client
}

// NewReleaseSource creates the client. It uses the proxy the environment
// names, follows only https redirects, and sends no Authorization or Cookie
// header.
func NewReleaseSource(opt SourceOptions) *ReleaseSource {
	if opt.Base == "" {
		opt.Base = DefaultBase
	}
	if opt.Repo == "" {
		opt.Repo = DefaultRepo
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: requestTimeout, KeepAlive: requestTimeout}).DialContext,
		TLSHandshakeTimeout:   requestTimeout,
		ResponseHeaderTimeout: requestTimeout,
		TLSClientConfig:       &tls.Config{RootCAs: opt.RootCAs, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       requestTimeout,
	}
	follow := func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("more than %d redirects", maxRedirects)
		}
		if req.URL.Scheme != "https" {
			return fmt.Errorf("a redirect to %s, which is not https", req.URL.Redacted())
		}
		req.Header.Del("Authorization")
		req.Header.Del("Cookie")
		return nil
	}
	return &ReleaseSource{
		base: strings.TrimRight(opt.Base, "/"), repo: opt.Repo, userAgent: "cxt-update/" + opt.Version, goProxy: opt.GoProxy,
		client: &http.Client{Transport: transport, CheckRedirect: follow},
		latest: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func temporary(step, format string, args ...any) error {
	return domain.UpdateFailed(domain.OutcomeTemporary, step, format, args...)
}

func (s *ReleaseSource) request(ctx context.Context, raw string) (*http.Request, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return nil, fmt.Errorf("%s is not an https URL", raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.userAgent)
	return req, nil
}

// Newest reads the newest release from the redirect of releases/latest. Only
// a redirect to releases/tag/vX.Y.Z names one; a 404 or a redirect to the
// list of releases means there is none, and every other answer, such as a
// login page of a proxy, is a temporary failure.
func (s *ReleaseSource) Newest(ctx context.Context) (domain.ReleaseVersion, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := s.request(ctx, s.base+"/"+s.repo+"/releases/latest")
	if err != nil {
		return domain.ReleaseVersion{}, false, temporary("looking for the newest release", "%v", err)
	}
	resp, err := s.latest.Do(req)
	if err != nil {
		return domain.ReleaseVersion{}, false, temporary("looking for the newest release", "%v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch resp.StatusCode {
	case http.StatusNotFound:
		return domain.ReleaseVersion{}, false, nil
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return domain.ReleaseVersion{}, false, temporary("looking for the newest release", "GitHub answered %s instead of a redirect", resp.Status)
	}
	location, err := resp.Location()
	if err != nil {
		return domain.ReleaseVersion{}, false, temporary("looking for the newest release", "a redirect without a location")
	}
	releases := "/" + s.repo + "/releases"
	path := location.Path
	if path == releases || path == releases+"/" {
		return domain.ReleaseVersion{}, false, nil
	}
	tag, ok := strings.CutPrefix(path, releases+"/tag/")
	if !ok || strings.Contains(tag, "/") {
		return domain.ReleaseVersion{}, false, temporary("looking for the newest release", "a redirect to %s, which is not a release", path)
	}
	version, stable := domain.StableReleaseTag(tag)
	if !stable {
		// A release candidate is never installed by itself.
		return domain.ReleaseVersion{}, false, nil
	}
	return version, true, nil
}

func (s *ReleaseSource) downloadURL(tag, asset string) string {
	return s.base + "/" + s.repo + "/releases/download/" + url.PathEscape(tag) + "/" + url.PathEscape(asset)
}

// fetch reads one asset of tag into w, at most limit bytes. found is false
// for a 404. A web page, which a proxy or captive portal answers with, is a
// temporary failure, and so is a small asset that is too large; an archive
// that is too large fails verification.
func (s *ReleaseSource) fetch(ctx context.Context, tag, asset string, w io.Writer, limit int64, oversize domain.UpdateOutcome) (bool, error) {
	step := "downloading " + asset
	req, err := s.request(ctx, s.downloadURL(tag, asset))
	if err != nil {
		return false, temporary(step, "%v", err)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return false, temporary(step, "%v", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return false, nil
	case resp.StatusCode != http.StatusOK:
		return false, temporary(step, "GitHub answered %s", resp.Status)
	}
	if mediaType := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))); strings.HasPrefix(mediaType, "text/html") {
		return false, temporary(step, "an unexpected answer: a web page, not the release asset (a proxy's page?)")
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		var failure *domain.UpdateFailure
		if errors.As(err, &failure) {
			return false, failure
		}
		return false, temporary(step, "%v", err)
	}
	if n > limit {
		return false, domain.UpdateFailed(oversize, step, "%s is larger than %d bytes", asset, limit)
	}
	return true, nil
}

func (s *ReleaseSource) fetchSmall(ctx context.Context, tag, asset string, limit int64) ([]byte, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var b strings.Builder
	found, err := s.fetch(ctx, tag, asset, &b, limit, domain.OutcomeTemporary)
	if err != nil || !found {
		return nil, found, err
	}
	return []byte(b.String()), true, nil
}

// Statement reads cxt-release.txt of tag and its signatures,
// cxt-release.txt.sig and the optional cxt-release.txt.bridge.sig.
func (s *ReleaseSource) Statement(ctx context.Context, tag string) ([]byte, [][]byte, error) {
	statement, found, err := s.fetchSmall(ctx, tag, domain.ReleaseStatementName, domain.ReleaseStatementLimit)
	if err != nil || !found {
		return nil, nil, err
	}
	var signatures [][]byte
	for _, name := range []string{domain.ReleaseSignatureName, domain.ReleaseBridgeSignatureName} {
		sig, found, err := s.fetchSmall(ctx, tag, name, domain.ReleaseSignatureLimit)
		if err != nil {
			return nil, nil, err
		}
		if found {
			signatures = append(signatures, sig)
		}
	}
	return statement, signatures, nil
}

// Archive copies one archive of tag to w, at most 64 MiB.
func (s *ReleaseSource) Archive(ctx context.Context, tag, asset string, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, overallTimeout)
	defer cancel()
	found, err := s.fetch(ctx, tag, asset, w, archiveLimit, domain.OutcomeVerification)
	if err != nil {
		return err
	}
	if !found {
		return temporary("downloading "+asset, "release %s has no %s", tag, asset)
	}
	return nil
}

// ModuleLatest asks the first https module proxy of GOPROXY (by default
// proxy.golang.org) for the newest version of the CLI's module. GOPROXY=off
// or direct before any https proxy means no check.
func (s *ReleaseSource) ModuleLatest(ctx context.Context) (string, error) {
	proxy := moduleProxy(s.goProxy)
	if proxy == "" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	step := "asking the Go module proxy"
	req, err := s.request(ctx, proxy+moduleLatestRef)
	if err != nil {
		return "", temporary(step, "%v", err)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return "", temporary(step, "%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", temporary(step, "the proxy answered %s", resp.Status)
	}
	var latest struct{ Version string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&latest); err != nil {
		return "", temporary(step, "%v", err)
	}
	return latest.Version, nil
}

// moduleProxy is the first https entry of GOPROXY; empty when off or direct
// comes first.
func moduleProxy(setting string) string {
	if strings.TrimSpace(setting) == "" {
		return defaultGoProxy
	}
	for _, entry := range strings.FieldsFunc(setting, func(r rune) bool { return r == ',' || r == '|' }) {
		entry = strings.TrimSpace(entry)
		switch {
		case entry == "off" || entry == "direct":
			return ""
		case strings.HasPrefix(entry, "https://"):
			return strings.TrimRight(entry, "/")
		}
	}
	return ""
}
