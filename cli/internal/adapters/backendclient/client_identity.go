package backendclient

import (
	"net/http"
	"runtime"
	"sync/atomic"
)

// clientVersion is the running cxt's version, sent with every request so
// that a later server can tell clients apart; the server ignores it today.
var clientVersion atomic.Pointer[string]

// SetClientVersion sets the version requests carry; main sets it once.
func SetClientVersion(version string) { clientVersion.Store(&version) }

// setClientHeaders adds User-Agent and X-Cxt-Version.
func setClientHeaders(req *http.Request) {
	version := "dev"
	if v := clientVersion.Load(); v != nil && *v != "" {
		version = *v
	}
	req.Header.Set("User-Agent", "cxt/"+version+" ("+runtime.GOOS+"; "+runtime.GOARCH+")")
	req.Header.Set("X-Cxt-Version", version)
}

// refusalSink is told the error code of every refusal the server answers
// with; nil until main sets it, and never set in an agent hook.
var refusalSink atomic.Pointer[func(code string)]

// SetRefusalSink makes sink hear the code of each refused request.
func SetRefusalSink(sink func(code string)) {
	if sink == nil {
		refusalSink.Store(nil)
		return
	}
	refusalSink.Store(&sink)
}

func noteRefusal(code string) {
	if code == "" {
		return
	}
	if sink := refusalSink.Load(); sink != nil {
		(*sink)(code)
	}
}
