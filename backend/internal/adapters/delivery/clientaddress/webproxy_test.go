package clientaddress

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

var (
	webSecret  = strings.Repeat("w", 32)
	nextSecret = strings.Repeat("n", 32)
	probeToken = strings.Repeat("p", 32)
)

func fromEnv(t *testing.T, values map[string]string) Resolver {
	t.Helper()
	r, err := FromEnv(func(k string) string { return values[k] })
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func with(r *http.Request, headers ...string) *http.Request {
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	return r
}

// Two proxies stand in front of a direct request and three in front of one
// through the web. The web's own proxy (198.51.100.20) has a public address.
func TestTwoPathsHaveTheirOwnCounts(t *testing.T) {
	const peer = "10.0.0.2:443"
	settings := map[string]string{"CXT_TRUSTED_PROXY_HOPS": "2", "CXT_WEB_PROXY_HOPS": "3", "CXT_WEB_PROXY_SECRET": webSecret}
	rule := fromEnv(t, settings)
	for name, c := range map[string]struct {
		request *http.Request
		want    string
	}{
		"direct":                                {request(peer, "203.0.113.5, 100.64.0.1"), "203.0.113.5"},
		"direct, with entries the client wrote": {request(peer, "198.51.100.9, 192.0.2.7, 203.0.113.5, 100.64.0.1"), "203.0.113.5"},
		"through the web":                       {with(request(peer, "203.0.113.5, 198.51.100.20, 100.64.0.1"), WebProxyHeader, webSecret), "203.0.113.5"},
		"through the web, with an entry the client wrote": {with(request(peer, "198.51.100.9, 203.0.113.5, 198.51.100.20, 100.64.0.1"), WebProxyHeader, webSecret), "203.0.113.5"},
		"through the web, with Vercel's headers":          {with(request(peer, "203.0.113.5, 198.51.100.20, 100.64.0.1"), WebProxyHeader, webSecret, "X-Vercel-Id", "x"), "203.0.113.5"},

		// A client that forges the header never has the entry it wrote read.
		"direct, forged header":              {with(request(peer, "198.51.100.9, 203.0.113.5, 100.64.0.1"), WebProxyHeader, strings.Repeat("x", 32)), ""},
		"direct, empty header":               {with(request(peer, "198.51.100.9, 203.0.113.5, 100.64.0.1"), WebProxyHeader, ""), ""},
		"direct, prefix of the secret":       {with(request(peer, "198.51.100.9, 203.0.113.5, 100.64.0.1"), WebProxyHeader, webSecret[:31]), ""},
		"through the web, forged copy kept":  {with(request(peer, "203.0.113.5, 198.51.100.20, 100.64.0.1"), WebProxyHeader, "forged", WebProxyHeader, webSecret), ""},
		"through the web, copies joined":     {with(request(peer, "203.0.113.5, 198.51.100.20, 100.64.0.1"), WebProxyHeader, "forged, "+webSecret), ""},
		"through a web that sends no secret": {with(request(peer, "203.0.113.5, 198.51.100.20, 100.64.0.1"), "X-Vercel-Id", "x"), ""},

		"a valid secret, a shorter chain":         {with(request(peer, "203.0.113.5, 100.64.0.1"), WebProxyHeader, webSecret), ""},
		"a valid secret, a peer that is no proxy": {with(request("198.51.100.20:443", "203.0.113.5"), WebProxyHeader, webSecret), ""},
	} {
		if got := text(rule.Resolve(c.request)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// Until the web's count is known its requests are undetermined; the
	// direct path does not wait for it.
	delete(settings, "CXT_WEB_PROXY_HOPS")
	measuring := fromEnv(t, settings)
	if got := measuring.Resolve(with(request(peer, "203.0.113.5, 198.51.100.20, 100.64.0.1"), WebProxyHeader, webSecret)); got.IsValid() {
		t.Errorf("a web request without a count resolved to %v", got)
	}
	if got := measuring.Resolve(request(peer, "203.0.113.5, 100.64.0.1")); got.String() != "203.0.113.5" {
		t.Errorf("a direct request while measuring: %v", got)
	}
}

func TestWebSecretRotation(t *testing.T) {
	web := func(secret string) *http.Request {
		return with(request("10.0.0.2:443", "203.0.113.5, 198.51.100.20, 100.64.0.1"), WebProxyHeader, secret)
	}
	for name, c := range map[string]struct {
		setting  string
		old, new bool
	}{
		"before": {webSecret, true, false},
		"during": {webSecret + ", " + nextSecret, true, true},
		"after":  {nextSecret, false, true},
	} {
		rule := fromEnv(t, map[string]string{"CXT_TRUSTED_PROXY_HOPS": "2", "CXT_WEB_PROXY_HOPS": "3", "CXT_WEB_PROXY_SECRET": c.setting})
		if got := rule.Resolve(web(webSecret)).IsValid(); got != c.old {
			t.Errorf("%s: the old secret works: %v", name, got)
		}
		if got := rule.Resolve(web(nextSecret)).IsValid(); got != c.new {
			t.Errorf("%s: the new secret works: %v", name, got)
		}
	}
}

// Without CXT_WEB_PROXY_SECRET one count holds for every request, whatever
// headers it has.
func TestWithoutAWebSecretNothingChanges(t *testing.T) {
	for _, hops := range []string{"", "0", "1", "2", "3"} {
		rule := fromEnv(t, map[string]string{"CXT_TRUSTED_PROXY_HOPS": hops})
		for _, remote := range []string{"10.0.0.2:443", "203.0.113.8:443"} {
			plain := rule.Resolve(request(remote, "203.0.113.5, 198.51.100.20, 100.64.0.1"))
			if got := rule.Resolve(with(request(remote, "203.0.113.5, 198.51.100.20, 100.64.0.1"), WebProxyHeader, webSecret, "X-Vercel-Id", "x")); got != plain {
				t.Errorf("hops %q from %s: %v, want %v", hops, remote, got, plain)
			}
		}
	}
	if got := fromEnv(t, nil).Resolve(request("10.0.0.2:443", "203.0.113.5")); got.IsValid() {
		t.Errorf("without settings a request behind a proxy resolved to %v", got)
	}
}

func TestWebProxySettingsAreChecked(t *testing.T) {
	for name, values := range map[string]map[string]string{
		"a short secret":             {"CXT_WEB_PROXY_SECRET": webSecret[:31]},
		"a long secret":              {"CXT_WEB_PROXY_SECRET": strings.Repeat("w", 257)},
		"a secret with a space":      {"CXT_WEB_PROXY_SECRET": webSecret + " x"},
		"an empty second secret":     {"CXT_WEB_PROXY_SECRET": webSecret + ","},
		"three secrets":              {"CXT_WEB_PROXY_SECRET": webSecret + "," + nextSecret + "," + probeToken},
		"the same secret twice":      {"CXT_WEB_PROXY_SECRET": webSecret + "," + webSecret},
		"a count without a secret":   {"CXT_WEB_PROXY_HOPS": "3"},
		"a count that is no number":  {"CXT_WEB_PROXY_SECRET": webSecret, "CXT_WEB_PROXY_HOPS": "three"},
		"a count of none":            {"CXT_WEB_PROXY_SECRET": webSecret, "CXT_WEB_PROXY_HOPS": "0"},
		"a count too high":           {"CXT_WEB_PROXY_SECRET": webSecret, "CXT_WEB_PROXY_HOPS": "6"},
		"a count not above direct's": {"CXT_WEB_PROXY_SECRET": webSecret, "CXT_WEB_PROXY_HOPS": "2", "CXT_TRUSTED_PROXY_HOPS": "2"},
		"a short probe token":        {"CXT_PROXY_PROBE_TOKEN": probeToken[:31]},
		"the secret as probe token":  {"CXT_PROXY_PROBE_TOKEN": webSecret, "CXT_WEB_PROXY_SECRET": webSecret},
	} {
		_, err := FromEnv(func(k string) string { return values[k] })
		if err == nil {
			t.Errorf("%s accepted", name)
			continue
		}
		for _, secret := range []string{webSecret[:31], nextSecret, probeToken[:31]} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: the error repeats a secret", name)
			}
		}
	}
}

func TestMiddlewareTakesTheHeadersOff(t *testing.T) {
	for name, rule := range map[string]Resolver{
		"unset": {},
		"set":   fromEnv(t, map[string]string{"CXT_WEB_PROXY_SECRET": webSecret, "CXT_PROXY_PROBE_TOKEN": probeToken}),
	} {
		reached := false
		r := with(request("10.0.0.2:443"), WebProxyHeader, webSecret, WebProxyHeader, "x", ProbeHeader, "not the token")
		rule.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			reached = true
			if len(r.Header.Values(WebProxyHeader))+len(r.Header.Values(ProbeHeader)) != 0 {
				t.Errorf("%s: a handler sees %v", name, r.Header)
			}
			if _, set := inbound.ClientAddress(r.Context()); !set {
				t.Errorf("%s: no client address in the context", name)
			}
		})).ServeHTTP(httptest.NewRecorder(), r)
		if !reached {
			t.Errorf("%s: a request without the probe token was not passed on", name)
		}
	}
}

func TestTheRuleIsNotedAtStart(t *testing.T) {
	const probeLine = "cxtd: the proxy probe is on; it is meant to be temporary: unset CXT_PROXY_PROBE_TOKEN once the proxies are measured\n"
	for name, c := range map[string]struct {
		env  map[string]string
		want string
	}{
		"nothing is set": {nil,
			"cxtd: client addresses: CXT_TRUSTED_PROXY_HOPS=0 CXT_WEB_PROXY_SECRET=unset CXT_WEB_PROXY_HOPS=unset CXT_PRIVATE_PROXY_HOPS=unset\n"},
		"everything is set": {map[string]string{"CXT_TRUSTED_PROXY_HOPS": "2", "CXT_WEB_PROXY_SECRET": webSecret, "CXT_WEB_PROXY_HOPS": "3", "CXT_PRIVATE_PROXY_HOPS": "0"},
			"cxtd: client addresses: CXT_TRUSTED_PROXY_HOPS=2 CXT_WEB_PROXY_SECRET=set CXT_WEB_PROXY_HOPS=3 CXT_PRIVATE_PROXY_HOPS=0\n"},
		"a misspelled name": {map[string]string{"CXT_TRUSTED_PROXY_HOPS": "2", "CXT_PRIVATE_PROXY_HOP": "1"},
			"cxtd: client addresses: CXT_TRUSTED_PROXY_HOPS=2 CXT_WEB_PROXY_SECRET=unset CXT_WEB_PROXY_HOPS=unset CXT_PRIVATE_PROXY_HOPS=unset\n"},
		"the probe is on": {map[string]string{"CXT_WEB_PROXY_SECRET": webSecret, "CXT_PROXY_PROBE_TOKEN": probeToken},
			"cxtd: client addresses: CXT_TRUSTED_PROXY_HOPS=0 CXT_WEB_PROXY_SECRET=set CXT_WEB_PROXY_HOPS=unset CXT_PRIVATE_PROXY_HOPS=unset\n" + probeLine},
	} {
		var log strings.Builder
		fromEnv(t, c.env).NoteStart(&log, "cxtd")
		if log.String() != c.want {
			t.Errorf("%s: %q", name, log.String())
		}
	}
}

func TestProbeDescribesItsOwnRequest(t *testing.T) {
	rule := fromEnv(t, map[string]string{"CXT_TRUSTED_PROXY_HOPS": "2", "CXT_WEB_PROXY_SECRET": webSecret, "CXT_PROXY_PROBE_TOKEN": probeToken})
	probe := func(r *http.Request) (probeAnswer, string) {
		t.Helper()
		res := httptest.NewRecorder()
		rule.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a probe reached a handler") })).ServeHTTP(res, with(r, ProbeHeader, probeToken))
		var out probeAnswer
		if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil || res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %v %s", res.Code, err, res.Body)
		}
		return out, res.Body.String()
	}
	got, _ := probe(request("10.0.0.2:443", "192.0.2.1", "203.0.113.5, 100.64.0.1"))
	want := probeAnswer{Path: pathDirect, TrustedPeer: true, Hops: 2, ClientAddress: "203.0.113.5",
		ForwardedFor: []probeEntry{{1, "100.64.0.1", true}, {2, "203.0.113.5", false}, {3, "192.0.2.1", false}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("direct: %+v", got)
	}
	got, body := probe(with(request("10.0.0.2:443", "<script>, 203.0.113.5, 198.51.100.20, 100.64.0.1"), WebProxyHeader, webSecret, "X-Vercel-Id", "x"))
	want = probeAnswer{Path: pathWeb, VercelHeaders: true, TrustedPeer: true,
		ForwardedFor: []probeEntry{{1, "100.64.0.1", true}, {2, "198.51.100.20", false}, {3, "203.0.113.5", false}, {4, "", false}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("web, not counted yet: %+v", got)
	}
	if strings.Contains(body, "script") || strings.Contains(body, webSecret) || strings.Contains(body, probeToken) {
		t.Errorf("the answer repeats what it was sent: %s", body)
	}
	if got, _ = probe(with(request("203.0.113.8:443"), WebProxyHeader, "wrong")); got.Path != pathUnproven || got.TrustedPeer || got.ClientAddress != "" || len(got.ForwardedFor) != 0 {
		t.Errorf("unproven: %+v", got)
	}
	if got, _ = probe(request("10.0.0.2:443", strings.Repeat("203.0.113.5,", 50))); len(got.ForwardedFor) != maxProbeEntries {
		t.Errorf("%d entries listed", len(got.ForwardedFor))
	}
	// Off, or with two copies of the header, the request is an ordinary one.
	for name, c := range map[string]struct {
		rule    Resolver
		request *http.Request
	}{
		"off":        {Resolver{}, with(request("10.0.0.2:443"), ProbeHeader, probeToken)},
		"off, empty": {Resolver{}, with(request("10.0.0.2:443"), ProbeHeader, "")},
		"two copies": {rule, with(request("10.0.0.2:443"), ProbeHeader, probeToken, ProbeHeader, probeToken)},
	} {
		reached := false
		c.rule.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })).ServeHTTP(httptest.NewRecorder(), c.request)
		if !reached {
			t.Errorf("%s: answered as a probe", name)
		}
	}
}
