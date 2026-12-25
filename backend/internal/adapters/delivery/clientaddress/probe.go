package clientaddress

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
)

// ProbeHeader is the header in which the operator sends the probe token
// (CXT_PROXY_PROBE_TOKEN) to measure the proxies in front of a server.
const ProbeHeader = "X-CXT-Proxy-Probe"

// maxProbeEntries bounds the entries an answer lists, counted from the right.
const maxProbeEntries = 20

// probeAnswer describes the probing request itself and no other. It is read
// by the operator; the server trusts nothing in it.
type probeAnswer struct {
	// Path is direct, web or unproven (see path).
	Path path `json:"path"`
	// VercelHeaders reports headers named X-Vercel-*.
	VercelHeaders bool `json:"vercel_headers"`
	// TrustedPeer reports that the connecting address is a trusted proxy's.
	TrustedPeer bool `json:"trusted_peer"`
	// ForwardedFor lists X-Forwarded-For from the right. The number of an
	// entry is the count of proxies under which the server would read it.
	ForwardedFor []probeEntry `json:"forwarded_for"`
	// Hops is the count in force for this path, and ClientAddress what the
	// server reads under it: empty when it is undetermined.
	Hops          int    `json:"hops"`
	ClientAddress string `json:"client_address"`
}

type probeEntry struct {
	Hops int `json:"hops"`
	// Address is empty for an entry that is not an IP address.
	Address string `json:"address"`
	// Private marks an address that no client of the public service has.
	Private bool `json:"private"`
}

// WithProbe answers the rule that also answers requests carrying token.
func (r Resolver) WithProbe(token string) (Resolver, error) {
	if !validSecret(token) {
		return Resolver{}, fmt.Errorf("CXT_PROXY_PROBE_TOKEN: %s", secretForm)
	}
	hash := sha256.Sum256([]byte(token))
	for _, secret := range r.webSecrets {
		if secret == hash {
			return Resolver{}, fmt.Errorf("CXT_PROXY_PROBE_TOKEN must differ from CXT_WEB_PROXY_SECRET")
		}
	}
	r.probe = [][sha256.Size]byte{hash}
	return r, nil
}

// NoteProbe writes one line for the server's log while the probe is on, so
// that the operator does not forget it. It never names the token.
func (r Resolver) NoteProbe(w io.Writer, server string) {
	if len(r.probe) > 0 {
		fmt.Fprintf(w, "%s: the proxy probe is on; it is meant to be temporary: unset CXT_PROXY_PROBE_TOKEN once the proxies are measured\n", server)
	}
}

func (r Resolver) probeFromEnv(getenv func(string) string) (Resolver, error) {
	token := strings.TrimSpace(getenv("CXT_PROXY_PROBE_TOKEN"))
	if token == "" {
		return r, nil
	}
	return r.WithProbe(token)
}

func (r Resolver) probes(request *http.Request) bool {
	values := request.Header.Values(ProbeHeader)
	return len(r.probe) > 0 && len(values) == 1 && matchesAny(values[0], r.probe)
}

func (r Resolver) answerProbe(w http.ResponseWriter, request *http.Request, client netip.Addr) {
	came := r.pathOf(request)
	out := probeAnswer{Path: came, VercelHeaders: hasVercelHeader(request), ForwardedFor: []probeEntry{}, Hops: r.hopsOf(came)}
	if peer := parseAddress(request.RemoteAddr); peer.IsValid() {
		out.TrustedPeer = r.trustedPeer(peer)
	}
	chain := forwardedFor(request)
	for n := 1; n <= len(chain) && n <= maxProbeEntries; n++ {
		address := parseAddress(chain[len(chain)-n])
		out.ForwardedFor = append(out.ForwardedFor, probeEntry{Hops: n, Address: text(address), Private: address.IsValid() && !Public(address)})
	}
	out.ClientAddress = text(client)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

func text(address netip.Addr) string {
	if !address.IsValid() {
		return ""
	}
	return address.String()
}
