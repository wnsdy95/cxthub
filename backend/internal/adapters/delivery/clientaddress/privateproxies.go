package clientaddress

import (
	"fmt"
	"strconv"
	"strings"
)

// privateProxies says which addresses the proxies in front of the server
// have. A platform's own proxies, nearest to the server, connect from private
// addresses; the ones before them, such as a CDN's, from public ones. The
// platform may add or take away one of its own without a word. With one less,
// the count reads an entry that the client wrote; with one more, it reads the
// CDN's address for every client. Either changes how many private addresses
// end X-Forwarded-For, so that a request whose entries differ from count stays
// undetermined, which an IP allowlist refuses.
//
// It does not see a public proxy go: the client's own address takes its place.
type privateProxies struct{ count int }

// stand reports whether proxies, the entries of X-Forwarded-For after the
// client's, are the expected ones: public addresses, then count private ones.
func (p *privateProxies) stand(proxies []string) bool {
	if p == nil {
		return true
	}
	if len(proxies) < p.count {
		return false
	}
	for i, entry := range proxies {
		address := parseAddress(entry)
		if !address.IsValid() || Public(address) != (i < len(proxies)-p.count) {
			return false
		}
	}
	return true
}

// WithPrivateProxies answers the rule that also expects the count proxies
// nearest to the server, and no other, to have a private address, on both
// paths. While a path has no count the number changes nothing there.
func (r Resolver) WithPrivateProxies(count int) (Resolver, error) {
	if count < 0 || count > MaxHops {
		return Resolver{}, fmt.Errorf("CXT_PRIVATE_PROXY_HOPS must be between 0 and %d", MaxHops)
	}
	// The client's own entry is one of the hops and is never private.
	if r.hops != 0 && count >= r.hops {
		return Resolver{}, fmt.Errorf("CXT_PRIVATE_PROXY_HOPS must be less than CXT_TRUSTED_PROXY_HOPS")
	}
	if r.webHops != 0 && count >= r.webHops {
		return Resolver{}, fmt.Errorf("CXT_PRIVATE_PROXY_HOPS must be less than CXT_WEB_PROXY_HOPS")
	}
	r.private = &privateProxies{count: count}
	return r, nil
}

// privateProxiesFromEnv applies CXT_PRIVATE_PROXY_HOPS; unset is not 0.
func (r Resolver) privateProxiesFromEnv(getenv func(string) string) (Resolver, error) {
	raw := strings.TrimSpace(getenv("CXT_PRIVATE_PROXY_HOPS"))
	if raw == "" {
		return r, nil
	}
	count, err := strconv.Atoi(raw)
	if err != nil {
		return Resolver{}, fmt.Errorf("CXT_PRIVATE_PROXY_HOPS must be between 0 and %d", MaxHops)
	}
	return r.WithPrivateProxies(count)
}
