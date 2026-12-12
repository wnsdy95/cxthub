package clientaddress

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

func request(remote string, forwarded ...string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = remote
	for _, value := range forwarded {
		r.Header.Add("X-Forwarded-For", value)
	}
	return r
}

func TestResolveWithoutProxiesIgnoresForwardedFor(t *testing.T) {
	var direct Resolver
	for remote, want := range map[string]string{
		"203.0.113.5:4000":          "203.0.113.5",
		"[2001:db8::1]:4000":        "2001:db8::1",
		"[::ffff:203.0.113.5]:4000": "203.0.113.5",
		"203.0.113.5":               "203.0.113.5",
	} {
		if got := direct.Resolve(request(remote, "198.51.100.1")); got.String() != want {
			t.Errorf("%s: %v, want %s", remote, got, want)
		}
	}
	// A proxy's address is never a client's: a rule with too few hops
	// leaves the address undetermined instead of seeing everyone at it.
	for _, remote := range []string{"", "[fe80::1%eth0]:4000", "not-an-address:1", "10.0.0.2:443", "127.0.0.1:443", "[::1]:443", "100.64.0.1:443", "[fd00::2]:443", "169.254.1.1:443", "[::ffff:10.0.0.2]:443"} {
		if got := direct.Resolve(request(remote)); got.IsValid() {
			t.Errorf("%q resolved to %v", remote, got)
		}
	}
}

func TestResolveBehindProxiesReadsOnlyTheirEntries(t *testing.T) {
	two, err := New(2, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		remote    string
		forwarded []string
		want      string
	}{
		"the edge's entry":                     {"10.0.0.2:443", []string{"203.0.113.5, 100.64.0.1"}, "203.0.113.5"},
		"one header line each":                 {"10.0.0.2:443", []string{"203.0.113.5", "100.64.0.1"}, "203.0.113.5"},
		"a client's own entries ignored":       {"10.0.0.2:443", []string{"198.51.100.9, 203.0.113.5, 100.64.0.1"}, "203.0.113.5"},
		"a forged entry in the client's place": {"10.0.0.2:443", []string{"203.0.113.5, 192.0.2.1, 100.64.0.1"}, "192.0.2.1"},
		"an IPv6 entry with a port":            {"[fd00::2]:443", []string{"[2001:db8::7]:5000, 100.64.0.1"}, "2001:db8::7"},
		"a mapped entry":                       {"10.0.0.2:443", []string{"::ffff:203.0.113.5, 100.64.0.1"}, "203.0.113.5"},
		"a peer that is not a proxy":           {"192.0.2.1:443", []string{"203.0.113.5, 100.64.0.1"}, "192.0.2.1"},
	} {
		got := two.Resolve(request(c.remote, c.forwarded...))
		if c.want == "" && got.IsValid() || c.want != "" && got.String() != c.want {
			t.Errorf("%s: %v, want %q", name, got, c.want)
		}
	}
	for name, c := range map[string]struct {
		remote    string
		forwarded []string
	}{
		"no header":         {"10.0.0.2:443", nil},
		"a shorter chain":   {"10.0.0.2:443", []string{"203.0.113.5"}},
		"a name, not an IP": {"10.0.0.2:443", []string{"office.example, 100.64.0.1"}},
		"a zone":            {"10.0.0.2:443", []string{"fe80::1%eth0, 100.64.0.1"}},
		"an empty entry":    {"10.0.0.2:443", []string{", 100.64.0.1"}},
	} {
		if got := two.Resolve(request(c.remote, c.forwarded...)); got.IsValid() {
			t.Errorf("%s resolved to %v", name, got)
		}
	}
	// Named trusted networks replace the defaults.
	custom, err := New(1, []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")})
	if err != nil {
		t.Fatal(err)
	}
	if got := custom.Resolve(request("10.0.0.2:443", "203.0.113.5")); got.IsValid() {
		t.Errorf("a private peer outside the named networks was trusted: %v", got)
	}
	if got := custom.Resolve(request("198.51.100.4:443", "203.0.113.5")); got.String() != "203.0.113.5" {
		t.Errorf("a named proxy was not trusted: %v", got)
	}
}

func TestFromEnv(t *testing.T) {
	env := func(values map[string]string) func(string) string { return func(k string) string { return values[k] } }
	r, err := FromEnv(env(nil))
	if err != nil || r.Hops() != 0 {
		t.Fatal(r, err)
	}
	r, err = FromEnv(env(map[string]string{"CXT_TRUSTED_PROXY_HOPS": "2", "CXT_TRUSTED_PROXY_CIDRS": "10.0.0.0/8, fd00::/8"}))
	if err != nil || r.Hops() != 2 || len(r.trusted) != 2 {
		t.Fatal(r, err)
	}
	for _, bad := range []map[string]string{{"CXT_TRUSTED_PROXY_HOPS": "-1"}, {"CXT_TRUSTED_PROXY_HOPS": "6"}, {"CXT_TRUSTED_PROXY_HOPS": "two"}, {"CXT_TRUSTED_PROXY_CIDRS": "10.0.0.1"}} {
		if _, err := FromEnv(env(bad)); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestMiddlewareCarriesTheAddress(t *testing.T) {
	var got netip.Addr
	var set bool
	handler := Resolver{}.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got, set = inbound.ClientAddress(r.Context()) }))
	handler.ServeHTTP(httptest.NewRecorder(), request("203.0.113.5:1", "198.51.100.1"))
	if !set || got.String() != "203.0.113.5" {
		t.Fatal(got, set)
	}
}
