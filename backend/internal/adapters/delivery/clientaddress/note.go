package clientaddress

import (
	"fmt"
	"io"
	"strconv"
)

// NoteStart writes the rule in force to the server's log, by the names of its
// settings: a misspelled name changes nothing and would go unnoticed, most of
// all CXT_PRIVATE_PROXY_HOPS, without which every address still reads right.
// A second line warns while the probe is on. Neither holds a secret.
func (r Resolver) NoteStart(w io.Writer, server string) {
	secret, web, private := "unset", "unset", "unset"
	if len(r.webSecrets) > 0 {
		secret = "set"
	}
	if r.webHops > 0 {
		web = strconv.Itoa(r.webHops)
	}
	if r.private != nil {
		private = strconv.Itoa(r.private.count)
	}
	fmt.Fprintf(w, "%s: client addresses: CXT_TRUSTED_PROXY_HOPS=%d CXT_WEB_PROXY_SECRET=%s CXT_WEB_PROXY_HOPS=%s CXT_PRIVATE_PROXY_HOPS=%s\n",
		server, r.hops, secret, web, private)
	if len(r.probe) > 0 {
		fmt.Fprintf(w, "%s: the proxy probe is on; it is meant to be temporary: unset CXT_PROXY_PROBE_TOKEN once the proxies are measured\n", server)
	}
}
