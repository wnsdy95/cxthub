package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// A connection the server refuses saves nothing, so the next cxt setup asks
// again: an address another repository took over, a repository only a newer
// cxt connects, any other conflict. A server that cannot be reached still
// keeps the remote, to be registered the next time, and so does one that
// refuses the account.
func TestRemoteRefusedByTheServerIsNotSaved(t *testing.T) {
	const address = "https://cxthub.example/acme/api"
	for name, refusal := range map[string]error{
		"taken":   &backendclient.HTTPError{Status: http.StatusConflict, Code: "repo_address_taken"},
		"update":  &backendclient.HTTPError{Status: http.StatusConflict, Code: "client_update_required"},
		"offline": errors.New("connection refused"),
		"account": &backendclient.HTTPError{Status: http.StatusForbidden, Code: "forbidden", Message: "insufficient role permissions"},
	} {
		t.Run(name, func(t *testing.T) {
			cwd := t.TempDir()
			c := &Container{PrepareRemoteConnection: func(context.Context, string, string, string) (PreparedRemoteConnection, error) {
				return PreparedRemoteConnection{
					URL: address, RepoID: remotecfg.RepoIDFor(address),
					Connect:       func(context.Context) (inbound.ConnectOutput, error) { return inbound.ConnectOutput{}, refusal },
					ValidateLocal: func(context.Context) error { return nil },
				}, nil
			}}
			var err error
			said := captureStdout(t, func() { err = runRemote(context.Background(), c, cwd, []string{"add", "origin", address}) })
			remotes, readErr := remotecfg.Load(cwd)
			if readErr != nil {
				t.Fatal(readErr)
			}
			// An account that may read but not register keeps the remote too:
			// it reads and continues sessions through it. It is told that the
			// server refused, not that the server is out of reach.
			if name == "offline" || name == "account" {
				if err != nil || remotes["origin"] != address {
					t.Fatalf("%s: %v %v", name, remotes, err)
				}
				if unreachable := strings.Contains(said, "Unable to connect to server"); unreachable != (name == "offline") {
					t.Fatalf("%s: setup said:\n%s", name, said)
				}
				return
			}
			if err == nil || len(remotes) != 0 {
				t.Fatalf("a refused connection was saved: %v %v", remotes, err)
			}
		})
	}
}

// The last line of cxt setup does not call a refused account complete.
func TestSetupEndsAsReadingOnlyWhenTheServerRefusesTheAccount(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		if !accountRefused(fmt.Errorf("connect: %w", &backendclient.HTTPError{Status: status})) {
			t.Fatalf("%d is a refusal of the account", status)
		}
	}
	for name, err := range map[string]error{"none": nil, "offline": errors.New("connection refused"), "server error": &backendclient.HTTPError{Status: http.StatusBadGateway}} {
		if accountRefused(err) {
			t.Fatalf("%s is no refusal of the account", name)
		}
	}
	// A firewall in front of the server answers with a page of its own.
	onTheWay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "<!DOCTYPE html><title>Blocked</title>")
	}))
	defer onTheWay.Close()
	client := backendclient.NewBackendClient(func() string { return onTheWay.URL }, func() string { return "synthetic-token" })
	_, err := client.RegisterRepo(context.Background(), domain.Repo{})
	if err == nil || accountRefused(err) {
		t.Fatalf("a refusal on the way is none of the account's: %v", err)
	}
	if failure := ClassifyCommandFailure(fmt.Errorf("connect: %w", err)); failure.Code != domain.RefusedOnTheWay || failure.ExitCode != 1 {
		t.Fatalf("a refusal on the way ends a command as %+v", failure)
	}
	if ending := setupEnding(true); strings.Contains(ending, "Complete") || !strings.Contains(ending, "reading only") {
		t.Fatalf("refused: %s", ending)
	}
	if ending := setupEnding(false); !strings.HasPrefix(ending, "Complete") {
		t.Fatalf("registered: %s", ending)
	}
}

// captureStdout returns what run prints. What the commands of setup print is
// far less than a pipe holds.
func captureStdout(t *testing.T, run func()) string {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = write
	defer func() { os.Stdout = old }()
	run()
	_ = write.Close()
	said, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}
	return string(said)
}
