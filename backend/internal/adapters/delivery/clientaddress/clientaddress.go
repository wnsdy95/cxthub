// Package clientaddress determines the address of the client a request came
// from, for enterprise IP allowlists, under one trusted-proxy rule shared by
// the API and the MCP server.
//
// The rule: CXT_TRUSTED_PROXY_HOPS names how many proxies stand in front of
// the server (0, the default, for none: the connecting address is the
// client's). Each proxy appends the address that connected to it to
// X-Forwarded-For, the first one the client's, so with N proxies the client's
// address is the Nth entry from the right of X-Forwarded-For (all its header
// lines joined in order). Entries further left were written by the client and
// are never read: a client cannot choose its address by sending the header.
// The connecting address must be a trusted proxy (CXT_TRUSTED_PROXY_CIDRS,
// private, loopback and shared address space by default); a request that
// connects from anywhere else did not come through the proxies, and its
// connecting address is the client's. A chain shorter than N leaves the
// address undetermined, which an IP allowlist refuses.
//
// A client of the public service always has a public address. A private,
// loopback, link-local or shared address (that of a proxy in front of the
// server, when CXT_TRUSTED_PROXY_HOPS is too low) is not a client's address
// and is answered as undetermined: a server whose rule does not match its
// proxies refuses enterprise repositories rather than seeing every client at
// its proxy's address.
//
// A server that is reached on two paths needs two counts. With
// CXT_WEB_PROXY_SECRET set, a request that carries the secret in
// WebProxyHeader came through the web's proxy and is read under
// CXT_WEB_PROXY_HOPS; every other request is direct and is read under
// CXT_TRUSTED_PROXY_HOPS, the smaller count, so that a client which writes
// its own X-Forwarded-For never has it read. A wrong secret, or the headers
// of Vercel without a secret, leaves the address undetermined.
//
// A count is right only while the proxies are the ones it was measured with.
// CXT_PRIVATE_PROXY_HOPS adds a check of that: how many of the proxies,
// nearest to the server, have a private address (see privateProxies).
package clientaddress

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
)

// MaxHops bounds CXT_TRUSTED_PROXY_HOPS.
const MaxHops = 5

// defaultTrusted are the networks a proxy in front of the server connects
// from by default: the platform's internal network.
var defaultTrusted = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
}

// Resolver applies the rule. The zero value trusts no proxy.
type Resolver struct {
	hops    int
	trusted []netip.Prefix
	// webSecrets are the hashes of the web proxy's secrets, none when the
	// server knows one path only; webHops is the count behind it.
	webSecrets [][sha256.Size]byte
	webHops    int
	// private is the shape the proxies must have, unchecked when it is nil.
	private *privateProxies
	// probe is the hash of the operator's probe token, none when it is off.
	probe [][sha256.Size]byte
}

// New answers a resolver for hops proxies connecting from trusted (the
// default networks when trusted is empty).
func New(hops int, trusted []netip.Prefix) (Resolver, error) {
	if hops < 0 || hops > MaxHops {
		return Resolver{}, fmt.Errorf("CXT_TRUSTED_PROXY_HOPS must be between 0 and %d", MaxHops)
	}
	if len(trusted) == 0 {
		trusted = defaultTrusted
	}
	return Resolver{hops: hops, trusted: append([]netip.Prefix(nil), trusted...)}, nil
}

// FromEnv reads CXT_TRUSTED_PROXY_HOPS, CXT_TRUSTED_PROXY_CIDRS,
// CXT_WEB_PROXY_SECRET, CXT_WEB_PROXY_HOPS, CXT_PRIVATE_PROXY_HOPS and
// CXT_PROXY_PROBE_TOKEN. An invalid value is an error: the server must not
// start with a rule it does not apply.
func FromEnv(getenv func(string) string) (Resolver, error) {
	hops := 0
	if raw := strings.TrimSpace(getenv("CXT_TRUSTED_PROXY_HOPS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return Resolver{}, fmt.Errorf("CXT_TRUSTED_PROXY_HOPS must be between 0 and %d", MaxHops)
		}
		hops = n
	}
	var trusted []netip.Prefix
	for _, raw := range strings.Split(getenv("CXT_TRUSTED_PROXY_CIDRS"), ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return Resolver{}, fmt.Errorf("CXT_TRUSTED_PROXY_CIDRS: %q is not a CIDR network", raw)
		}
		trusted = append(trusted, prefix.Masked())
	}
	resolver, err := New(hops, trusted)
	if err != nil {
		return Resolver{}, err
	}
	if resolver, err = resolver.webProxyFromEnv(getenv); err != nil {
		return Resolver{}, err
	}
	if resolver, err = resolver.privateProxiesFromEnv(getenv); err != nil {
		return Resolver{}, err
	}
	return resolver.probeFromEnv(getenv)
}

// Hops answers how many proxies the rule trusts in front of a request that
// did not come through the web's proxy.
func (r Resolver) Hops() int { return r.hops }

// Resolve answers the client's address, or an invalid address when the rule
// cannot determine it.
func (r Resolver) Resolve(request *http.Request) netip.Addr {
	address := r.resolve(request)
	if !Public(address) {
		return netip.Addr{}
	}
	return address
}

// Public reports an address a client of the public service can have: a
// global unicast address outside the private, shared (100.64.0.0/10) and
// unique local ranges.
func Public(address netip.Addr) bool {
	address = address.Unmap()
	return address.IsValid() && address.Zone() == "" && address.IsGlobalUnicast() && !address.IsPrivate() && !sharedAddressSpace.Contains(address)
}

var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

func (r Resolver) resolve(request *http.Request) netip.Addr {
	peer := parseAddress(request.RemoteAddr)
	came := r.pathOf(request)
	hops := r.hopsOf(came)
	if came != pathDirect && (hops == 0 || !peer.IsValid() || !r.trustedPeer(peer)) {
		return netip.Addr{}
	}
	if hops == 0 || !peer.IsValid() || !r.trustedPeer(peer) {
		return peer
	}
	chain := forwardedFor(request)
	if len(chain) < hops || !r.private.stand(chain[len(chain)-hops+1:]) {
		return netip.Addr{}
	}
	return parseAddress(chain[len(chain)-hops])
}

// hopsOf is the count in force for a path; 0 when there is none.
func (r Resolver) hopsOf(came path) int {
	switch came {
	case pathDirect:
		return r.hops
	case pathWeb:
		return r.webHops
	default:
		return 0
	}
}

// forwardedFor answers the entries of X-Forwarded-For, all its lines joined
// in order.
func forwardedFor(request *http.Request) []string {
	var chain []string
	for _, line := range request.Header.Values("X-Forwarded-For") {
		for _, entry := range strings.Split(line, ",") {
			chain = append(chain, strings.TrimSpace(entry))
		}
	}
	return chain
}

func (r Resolver) trustedPeer(peer netip.Addr) bool {
	for _, prefix := range r.trusted {
		if prefix.Contains(peer) {
			return true
		}
	}
	return false
}

// Middleware puts the client's address in each request's context. It takes
// WebProxyHeader and ProbeHeader off every request, whatever the settings, so
// that nothing after it can log, report or forward them, and answers the
// operator's probe itself.
func (r Resolver) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		client := r.Resolve(request)
		if r.probes(request) {
			r.answerProbe(w, request, client)
			return
		}
		request.Header.Del(WebProxyHeader)
		request.Header.Del(ProbeHeader)
		next.ServeHTTP(w, request.WithContext(inbound.WithClientAddress(request.Context(), client)))
	})
}

// parseAddress reads an address with or without a port ("1.2.3.4",
// "1.2.3.4:5", "2001:db8::1", "[2001:db8::1]:5"). A zone or anything else
// leaves it invalid. An IPv4-mapped IPv6 address is the IPv4 address.
func parseAddress(raw string) netip.Addr {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 64 {
		return netip.Addr{}
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	} else if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		raw = raw[1 : len(raw)-1]
	}
	address, err := netip.ParseAddr(raw)
	if err != nil || address.Zone() != "" {
		return netip.Addr{}
	}
	return address.Unmap()
}
