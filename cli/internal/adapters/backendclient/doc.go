// Package backendclient is the HTTP client cxt uses to call a CXTHub server's
// REST API.
//
// It sends the session reports, conversation documents and summaries that cxt
// uploads, asks for the summaries along a branch and for removals, and runs the
// device login. Each request carries the login token as a bearer token. It uses
// only the Go standard library.
package backendclient
