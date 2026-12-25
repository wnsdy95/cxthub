package clientaddress

import (
	"net/http"
	"testing"
)

// The hosted service, as measured: a CDN with a public address in front of
// both services, and one private proxy of the platform behind it in front of
// one of them. The web's proxy stands before the CDN.
func TestPrivateProxiesMustBeTheMeasuredOnes(t *testing.T) {
	const peer, me, web, cdn, inner = "10.0.0.2:443", "203.0.113.5", "198.51.100.20", "198.51.100.7", "10.1.2.3"
	const forged = "192.0.2.1"
	web2 := func(forwarded string) *http.Request {
		return with(request(peer, forwarded), WebProxyHeader, webSecret)
	}
	settings := func(direct, web, private string) map[string]string {
		out := map[string]string{"CXT_TRUSTED_PROXY_HOPS": direct, "CXT_WEB_PROXY_HOPS": web, "CXT_WEB_PROXY_SECRET": webSecret}
		if private != "" {
			out["CXT_PRIVATE_PROXY_HOPS"] = private
		}
		return out
	}
	one, none := fromEnv(t, settings("3", "4", "1")), fromEnv(t, settings("2", "3", "0"))
	for name, c := range map[string]struct {
		rule    Resolver
		request *http.Request
		want    string
	}{
		"one, direct":                      {one, request(peer, forged+", "+me+", "+cdn+", "+inner), me},
		"one, through the web":             {one, web2(forged + ", " + me + ", " + web + ", " + cdn + ", " + inner), me},
		"none, direct":                     {none, request(peer, forged+", "+me+", "+cdn), me},
		"none, through the web":            {none, web2(forged + ", " + me + ", " + web + ", " + cdn), me},
		"none, a private entry forged":     {none, request(peer, inner+", "+me+", "+cdn), me},
		"one, the inner proxy went":        {one, request(peer, forged+", "+me+", "+cdn), ""},
		"one, it went, web":                {one, web2(forged + ", " + me + ", " + web + ", " + cdn), ""},
		"one, it went, private forged":     {one, request(peer, inner+", "+me+", "+cdn), ""},
		"one, a second inner proxy":        {one, request(peer, me+", "+cdn+", "+inner+", "+inner), ""},
		"none, an inner proxy came":        {none, request(peer, me+", "+cdn+", "+inner), ""},
		"none, an inner proxy came, web":   {none, web2(me + ", " + web + ", " + cdn + ", " + inner), ""},
		"one, an entry that is no address": {one, request(peer, me+", unknown, "+inner), ""},
		"one, a shorter chain":             {one, request(peer, cdn+", "+inner), ""},
		"one, the client's own is private": {one, request(peer, forged+", 192.168.1.5, "+cdn+", "+inner), ""},
		"one, a peer that is no proxy":     {one, request("192.0.2.9:443", me+", "+cdn), "192.0.2.9"},
	} {
		if got := text(c.rule.Resolve(c.request)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// Without the setting nothing is checked: the case it is for.
	if got := text(fromEnv(t, settings("3", "4", "")).Resolve(request(peer, forged+", "+me+", "+cdn))); got != forged {
		t.Errorf("unset: %q", got)
	}
}

func TestPrivateProxySettingIsChecked(t *testing.T) {
	counts := map[string]string{"CXT_TRUSTED_PROXY_HOPS": "2", "CXT_WEB_PROXY_HOPS": "3", "CXT_WEB_PROXY_SECRET": webSecret}
	for private, ok := range map[string]bool{"": true, " 0 ": true, "1": true, "2": false, "3": false, "6": false, "-1": false, "one": false} {
		counts["CXT_PRIVATE_PROXY_HOPS"] = private
		if _, err := FromEnv(func(k string) string { return counts[k] }); (err == nil) != ok {
			t.Errorf("%q: %v", private, err)
		}
	}
	// An operator unsets the counts before the proxies change. The server
	// must start then with the number still set.
	for _, web := range []string{"", "4"} {
		rule := fromEnv(t, map[string]string{"CXT_PRIVATE_PROXY_HOPS": "1", "CXT_WEB_PROXY_HOPS": web, "CXT_WEB_PROXY_SECRET": webSecret})
		if got := rule.Resolve(request("10.0.0.2:443", "203.0.113.5, 198.51.100.7, 10.1.2.3")); got.IsValid() {
			t.Errorf("without a direct count a request resolved to %v", got)
		}
		if got := rule.Resolve(request("203.0.113.9:443")); got.String() != "203.0.113.9" {
			t.Errorf("a client that connects directly: %v", got)
		}
	}
}
