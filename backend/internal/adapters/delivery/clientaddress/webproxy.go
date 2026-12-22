package clientaddress

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// WebProxyHeader is the header in which the web's proxy (the rewrites of
// frontend/web/vercel.mjs) proves that a request came through it.
const WebProxyHeader = "X-CXT-Web-Proxy"

// maxWebProxySecrets is how many secrets are valid at the same time: the
// one in use and, during a rotation, the one that replaces it.
const maxWebProxySecrets = 2

// path is the way a request came to the server.
type path string

const (
	// pathDirect: the client called the server's own name.
	pathDirect path = "direct"
	// pathWeb: the request carries the secret of the web's proxy.
	pathWeb path = "web"
	// pathUnproven: the request claims or shows signs of the web's proxy
	// without proof. Its address stays undetermined.
	pathUnproven path = "unproven"
)

// WithWebProxy answers the rule for a server that is reached both directly
// (through r's own number of proxies) and through the web's proxy, which
// sends one of secrets in WebProxyHeader and stands behind hops proxies in
// all, itself included. With hops 0 the number is not known yet, and the
// address of a request through the web's proxy stays undetermined.
func (r Resolver) WithWebProxy(secrets []string, hops int) (Resolver, error) {
	if len(secrets) == 0 || len(secrets) > maxWebProxySecrets {
		return Resolver{}, fmt.Errorf("CXT_WEB_PROXY_SECRET must hold one secret, or two separated by a comma")
	}
	hashes := make([][sha256.Size]byte, 0, len(secrets))
	for _, secret := range secrets {
		if !validSecret(secret) {
			return Resolver{}, fmt.Errorf("CXT_WEB_PROXY_SECRET: %s", secretForm)
		}
		hashes = append(hashes, sha256.Sum256([]byte(secret)))
	}
	if len(hashes) == 2 && hashes[0] == hashes[1] {
		return Resolver{}, fmt.Errorf("CXT_WEB_PROXY_SECRET holds the same secret twice")
	}
	if hops < 0 || hops > MaxHops {
		return Resolver{}, fmt.Errorf("CXT_WEB_PROXY_HOPS must be between 1 and %d", MaxHops)
	}
	// The web's proxy stands in front of everything a direct request passes.
	if hops != 0 && hops <= r.hops {
		return Resolver{}, fmt.Errorf("CXT_WEB_PROXY_HOPS must be greater than CXT_TRUSTED_PROXY_HOPS")
	}
	r.webSecrets, r.webHops = hashes, hops
	return r, nil
}

// webProxyFromEnv applies CXT_WEB_PROXY_SECRET and CXT_WEB_PROXY_HOPS.
func (r Resolver) webProxyFromEnv(getenv func(string) string) (Resolver, error) {
	rawSecrets, rawHops := strings.TrimSpace(getenv("CXT_WEB_PROXY_SECRET")), strings.TrimSpace(getenv("CXT_WEB_PROXY_HOPS"))
	if rawSecrets == "" {
		if rawHops != "" {
			return Resolver{}, fmt.Errorf("CXT_WEB_PROXY_HOPS needs CXT_WEB_PROXY_SECRET")
		}
		return r, nil
	}
	hops := 0
	if rawHops != "" {
		n, err := strconv.Atoi(rawHops)
		if err != nil || n < 1 {
			return Resolver{}, fmt.Errorf("CXT_WEB_PROXY_HOPS must be between 1 and %d", MaxHops)
		}
		hops = n
	}
	var secrets []string
	for _, secret := range strings.Split(rawSecrets, ",") {
		secrets = append(secrets, strings.TrimSpace(secret))
	}
	return r.WithWebProxy(secrets, hops)
}

// pathOf tells how a request came. Only a valid secret makes it the web's:
// everything else a client can write leads to the smaller, direct count or
// to no address at all, never to an entry the client wrote.
func (r Resolver) pathOf(request *http.Request) path {
	if len(r.webSecrets) == 0 {
		return pathDirect
	}
	switch values := request.Header.Values(WebProxyHeader); {
	case len(values) == 1 && matchesAny(values[0], r.webSecrets):
		return pathWeb
	case len(values) > 0:
		return pathUnproven
	}
	// Vercel's own headers without the secret: a deployment of the web that
	// does not send it. Under the direct count its address would be
	// Vercel's, which every visitor of the web shares.
	if hasVercelHeader(request) {
		return pathUnproven
	}
	return pathDirect
}

func hasVercelHeader(request *http.Request) bool {
	for name := range request.Header {
		if strings.HasPrefix(name, "X-Vercel-") {
			return true
		}
	}
	return false
}

// secretForm says what validSecret accepts. No message repeats a secret.
const secretForm = "a secret is 32 to 256 letters, digits, hyphens or underscores"

func validSecret(secret string) bool {
	if len(secret) < 32 || len(secret) > 256 {
		return false
	}
	for _, c := range []byte(secret) {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// matchesAny compares in constant time, whatever the lengths, and looks at
// every hash.
func matchesAny(value string, hashes [][sha256.Size]byte) bool {
	got, match := sha256.Sum256([]byte(value)), 0
	for _, hash := range hashes {
		match |= subtle.ConstantTimeCompare(got[:], hash[:])
	}
	return match == 1
}
