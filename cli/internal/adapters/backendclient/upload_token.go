package backendclient

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/authcfg"
)

// UploadTokenHeader carries an upload token, never Authorization.
const UploadTokenHeader = "Cxt-Upload-Token"

// uploadTokenRoutes are the requests an upload token goes with: the ones the
// automatic collector uploads with, and the address lookup of cxt setup. They
// are the server's own allowlist (backend/internal/adapters/delivery/http/
// upload_token.go), relative to the API base. Any other request goes without
// it, as it would without a login.
var uploadTokenRoutes = func() *http.ServeMux {
	mux := http.NewServeMux()
	for _, pattern := range []string{
		"PUT /repos/{repoID}/anchored-sessions/{provider}/{sessionID}",
		"PUT /repos/{repoID}/anchored-sessions/{provider}/{sessionID}/summaries/{sha}",
		"PUT /repos/{repoID}/anchored-sessions/{provider}/{sessionID}/usage",
		"GET /repos/{repoID}/anchored-sessions",
		"GET /repos/{repoID}/anchored-sessions/{provider}/{sessionID}",
		"GET /repos/{repoID}/anchored-removals",
		"PUT /repos/{repoID}/branch-ids",
		"PUT /repos/{repoID}/worktrees",
		"PUT /repos/{repoID}/collector",
		"POST /repos/{repoID}/remote-git/refresh",
		"POST /repos/{repoID}/push/negotiate",
		"POST /repos/{repoID}/push/chunks",
		"POST /repos/{repoID}/push/objects",
		"POST /repos/{repoID}/push/doc-jobs",
		"GET /repos/{repoID}/push/doc-jobs/{jobID}",
		"GET /repository-connections",
	} {
		mux.HandleFunc(pattern, func(http.ResponseWriter, *http.Request) {})
	}
	return mux
}()

// uploadTokenRoute reports whether a request of the client goes with an
// upload token.
func uploadTokenRoute(method, path string) bool {
	path, _, _ = strings.Cut(path, "?")
	req, err := http.NewRequest(method, "http://api"+path, nil)
	if err != nil {
		return false
	}
	_, pattern := uploadTokenRoutes.Handler(req)
	return pattern != ""
}

// uploadTokenDestination reports whether an upload token may go to the
// server: over HTTPS, or plain HTTP to this computer.
func uploadTokenDestination(endpoint string) bool {
	server, err := url.Parse(endpoint)
	if err != nil || server.Hostname() == "" || server.User != nil {
		return false
	}
	address := net.ParseIP(server.Hostname())
	loopback := strings.EqualFold(server.Hostname(), "localhost") || address != nil && address.IsLoopback()
	return strings.EqualFold(server.Scheme, "https") || strings.EqualFold(server.Scheme, "http") && loopback
}

var uploadTokenAnswered sync.Once

// noteUploadTokenAnswer forgets an earlier refusal of the upload token once
// the server takes it, so that a later refusal is said again.
func noteUploadTokenAnswer(status int) {
	if status < 300 {
		uploadTokenAnswered.Do(authcfg.ClearUploadTokenRefused)
	}
}

// noteUploadTokenRefused says, once until the token works again, that the
// server refused the upload token, and what to do.
func noteUploadTokenRefused(why authcfg.UploadTokenRefusal) {
	if authcfg.NoteUploadTokenRefused(time.Now(), why) {
		kind, _ := authcfg.UploadIdentity(false)
		fmt.Fprintln(os.Stderr, "cxt: "+authcfg.UploadTokenHelp(kind, why))
	}
}
