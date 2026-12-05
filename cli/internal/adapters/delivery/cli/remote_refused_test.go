package cli

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/backendclient"
	"github.com/wnsdy95/cxthub-cli/internal/adapters/remotecfg"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// A connection the server refuses saves nothing, so the next cxt setup asks
// again: an address another repository took over, a repository only a newer
// cxt connects, any other conflict. A server that cannot be reached still
// keeps the remote, to be registered the next time.
func TestRemoteRefusedByTheServerIsNotSaved(t *testing.T) {
	const address = "https://cxthub.example/acme/api"
	for name, refusal := range map[string]error{
		"taken":   &backendclient.HTTPError{Status: http.StatusConflict, Code: "repo_address_taken"},
		"update":  &backendclient.HTTPError{Status: http.StatusConflict, Code: "client_update_required"},
		"offline": errors.New("connection refused"),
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
			err := runRemote(context.Background(), c, cwd, []string{"add", "origin", address})
			remotes, readErr := remotecfg.Load(cwd)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if name == "offline" {
				if err != nil || remotes["origin"] != address {
					t.Fatalf("an unreachable server: %v %v", remotes, err)
				}
				return
			}
			if err == nil || len(remotes) != 0 {
				t.Fatalf("a refused connection was saved: %v %v", remotes, err)
			}
		})
	}
}
