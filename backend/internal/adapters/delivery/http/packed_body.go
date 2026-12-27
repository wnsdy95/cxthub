package http

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
)

// packedBodyLimit is the most a packed body may hold, and the most it may
// take on the wire. It is above every limit of a route, and each route still
// applies its own to what the body holds.
const packedBodyLimit = 8 << 20

// packedBodySlack is how much more a packed body may take on the wire than it
// has unpacked to so far. A body that was packed to be smaller stays far below
// it. One made to keep the server unpacking without giving anything, as empty
// blocks do, ends there, and with it a route's own limit holds for the wire
// too.
const packedBodySlack = 64 << 10

// withPackedBody unpacks a request body sent with Content-Encoding: gzip, so
// that every route reads what it would have read otherwise.
//
// cxt and the website pack a body that a host in front of this server refused
// for its text: the title of a commit or the summary of a session about code
// can hold an example that such a host takes for an attack. They send every
// other body as it is.
func withPackedBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil || !strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		// The original body is closed by net/http, after the answer has gone.
		packed := &packedBody{wire: packedWire{body: http.MaxBytesReader(w, r.Body, packedBodyLimit)}}
		unpacked := r.WithContext(r.Context())
		unpacked.Header = r.Header.Clone()
		unpacked.Header.Del("Content-Encoding")
		unpacked.Header.Del("Content-Length")
		unpacked.ContentLength = -1
		unpacked.Body = http.MaxBytesReader(w, packed, packedBodyLimit)
		next.ServeHTTP(w, unpacked)
	})
}

// packedBody reads what a gzip body holds. It starts at the first read: a
// request that is refused for its credential is never unpacked.
type packedBody struct {
	wire   packedWire
	opened *gzip.Reader
}

// packedWire reads the packed body itself, and counts what it took and what
// that gave.
type packedWire struct {
	body        io.ReadCloser
	taken, gave int64
}

func (w *packedWire) Read(p []byte) (int, error) {
	if w.taken > w.gave+packedBodySlack {
		return 0, &http.MaxBytesError{Limit: packedBodyLimit}
	}
	n, err := w.body.Read(p)
	w.taken += int64(n)
	return n, err
}

func (b *packedBody) Read(p []byte) (int, error) {
	if b.opened == nil {
		opened, err := gzip.NewReader(&b.wire)
		if err != nil {
			return 0, err
		}
		b.opened = opened
	}
	n, err := b.opened.Read(p)
	b.wire.gave += int64(n)
	return n, err
}

func (b *packedBody) Close() error { return b.wire.body.Close() }
