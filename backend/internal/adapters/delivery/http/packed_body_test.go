package http

import (
	"bytes"
	"compress/gzip"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func gzipped(t *testing.T, text string) []byte {
	t.Helper()
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if _, err := io.WriteString(writer, text); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return packed.Bytes()
}

func putPacked(handler http.Handler, path, encoding string, body []byte, authed bool) *httptest.ResponseRecorder {
	return sendPacked(handler, http.MethodPut, path, encoding, body, authed)
}

func sendPacked(handler http.Handler, method, path, encoding string, body []byte, authed bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Content-Encoding", encoding)
	if authed {
		request.Header.Set("Authorization", "Bearer token")
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

// A body that a host in front of the server refused for its text comes again
// packed, and is stored as what it holds.
func TestAPackedBodyIsReadAsWhatItHolds(t *testing.T) {
	const valid = `{"rule_version":1,"scope":"working-folder","records":0,"machine":"${env:HOME}"}`
	for _, test := range []struct {
		name     string
		encoding string
		body     []byte
		authed   bool
		status   int
	}{
		{"packed", "gzip", gzipped(t, valid), true, 200},
		{"another letter case", " GZIP ", gzipped(t, valid), true, 200},
		{"not packed", "gzip", []byte(valid), true, 400},
		{"cut off", "gzip", gzipped(t, valid)[:20], true, 400},
		{"an encoding the server does not know", "br", gzipped(t, valid), true, 400},
		{"more than the route takes", "gzip", gzipped(t, `{"machine":"`+strings.Repeat("m", domain.AnchoredSessionBodyLimit)+`"}`), true, 413},
		{"more than a packed body may hold", "gzip", gzipped(t, strings.Repeat(" ", packedBodyLimit+1)), true, 413},
		{"no credential", "gzip", gzipped(t, valid), false, 401},
	} {
		t.Run(test.name, func(t *testing.T) {
			backend, handler, base := anchoredSessionHTTPFixture(t, domain.RoleMember)
			response := putPacked(handler, base+"/anchored-sessions/claude/session-1", test.encoding, test.body, test.authed)
			if response.Code != test.status {
				t.Fatalf("status %d, expected %d: %s", response.Code, test.status, response.Body.String())
			}
			if stored := backend.calls == 1; stored != (test.status == 200) {
				t.Fatalf("%d calls reached the service", backend.calls)
			}
			if test.status == 200 && backend.body.Machine != "${env:HOME}" {
				t.Fatalf("what reached the service: %+v", backend.body)
			}
		})
	}
}

// A body that packs well must not take the server's memory, also on a route
// that sets no limit of its own, and one that holds nothing must not be read
// for ever.
func TestAPackedBodyIsLimitedOnBothSides(t *testing.T) {
	var read int64
	var readErr error
	handler := withPackedBody(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Encoding") != "" || r.ContentLength != -1 {
			t.Errorf("the route sees a packed body: %q, %d bytes", r.Header.Get("Content-Encoding"), r.ContentLength)
		}
		read, readErr = io.Copy(io.Discard, r.Body)
	}))
	send := func(body io.Reader) {
		request := httptest.NewRequest(http.MethodPost, "/", body)
		request.Header.Set("Content-Encoding", "gzip")
		handler.ServeHTTP(httptest.NewRecorder(), request)
	}
	send(bytes.NewReader(gzipped(t, strings.Repeat("a", 4*packedBodyLimit))))
	if read != packedBodyLimit || readErr == nil {
		t.Fatalf("read %d bytes: %v", read, readErr)
	}
	nothing := &emptyBlocks{head: gzipped(t, "")[:10]}
	send(nothing)
	if read != 0 || readErr == nil || nothing.sent > 2*packedBodySlack {
		t.Fatalf("read %d bytes out of %d: %v", read, nothing.sent, readErr)
	}
	// A body that packing cannot make smaller is read whole.
	noise := make([]byte, 5<<20)
	random := rand.NewChaCha8([32]byte{1})
	_, _ = random.Read(noise)
	send(bytes.NewReader(gzipped(t, string(noise))))
	if read != int64(len(noise)) || readErr != nil {
		t.Fatalf("read %d of %d bytes: %v", read, len(noise), readErr)
	}
}

// net/http closes the body after the answer has gone. Closed before that, the
// body of a client that waits for the answer before it sends one (Expect:
// 100-continue) would hold back a refusal until the client gives up.
func TestAPackedBodyIsLeftOpenForTheServerToClose(t *testing.T) {
	body := &closedBody{Reader: bytes.NewReader(gzipped(t, "{}"))}
	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.Body = body
	request.Header.Set("Content-Encoding", "gzip")
	withPackedBody(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })).ServeHTTP(httptest.NewRecorder(), request)
	if body.closed {
		t.Fatal("the handler closed the body")
	}
}

type closedBody struct {
	io.Reader
	closed bool
}

func (b *closedBody) Close() error { b.closed = true; return nil }

// A route that sets no limit of its own says that a packed body was too large,
// as the routes with a limit do.
func TestAPackedBodyOverTheCommonLimitIsTooLarge(t *testing.T) {
	_, handler, base := anchoredSessionHTTPFixture(t, domain.RoleMember)
	response := sendPacked(handler, http.MethodPost, base+"/push/negotiate", "gzip", gzipped(t, `{"hashes":["`+strings.Repeat("a", packedBodyLimit)+`"]}`), true)
	if response.Code != http.StatusRequestEntityTooLarge || !strings.Contains(response.Body.String(), "payload_too_large") {
		t.Fatalf("status %d: %.200s", response.Code, response.Body.String())
	}
}

// emptyBlocks is a gzip stream without an end that holds nothing: its header
// and then stored blocks of no bytes.
type emptyBlocks struct {
	head []byte
	at   int
	sent int
}

func (e *emptyBlocks) Read(p []byte) (int, error) {
	for index := range p {
		if e.sent < len(e.head) {
			p[index] = e.head[e.sent]
		} else {
			p[index] = []byte{0, 0, 0, 0xff, 0xff}[e.at%5]
			e.at++
		}
		e.sent++
	}
	return len(p), nil
}
