package cli

import (
	"context"
	"fmt"
	"os"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/gitctx"
	"github.com/wnsdy95/cxthub-cli/internal/ports/inbound"
)

// runSecrets is cxt secrets.
func runSecrets(ctx context.Context, c *Container, cwd string, parsed parsedCommand) error {
	// Share .cxtsecrets with end-to-end encryption: push encrypts the local file for the server;
	// pull decrypts server ciphertext into local .cxtsecrets. The passphrase never reaches the server.
	sub := parsed.first()
	if sub == "suspected" {
		// These read the records on this computer and need no server,
		// login or passphrase.
		if !parsed.has("--count") {
			return runSecretsSuspected(ctx, c, cwd, parsed)
		}
		var counter inbound.SuspectedCounter
		if c != nil {
			counter = c.SuspectedCount
		}
		return RunSecretsSuspectedCount(ctx, counter, cwd, parsed.has("--json"), os.Stdout)
	}
	if sub == "add" {
		return runSecretsAdd(ctx, c, cwd, parsed.flags["--suspected"], terminalOf(os.Stdin, os.Stdout))
	}
	if sub != "push" && sub != "pull" {
		return fmt.Errorf("usage: cxt secrets push|pull [-p <team passphrase>] [--remember] [--rotate] [--force (pull only)]")
	}
	if c.WithSecretsLock == nil {
		return fmt.Errorf("secrets lock unavailable")
	}
	if err := requireRemote(cwd); err != nil {
		return err
	}
	roots, err := gitctx.ResolveRepositoryRoots(ctx, cwd)
	if err != nil {
		return err
	}
	cwd = roots.WorktreeRoot
	conn, err := c.Connection.Connect(ctx, cwd)
	if err != nil {
		return err
	}
	repoID := string(conn.Repo.ID)
	// Passphrase precedence: -p > CXT_SECRETS_PASSPHRASE > ~/.cxt/credentials.json.
	// On success, --remember stores it for this repository (credential store, secrets_cred.go).
	pass := parsed.flags["-p"]
	if pass == "" {
		pass = os.Getenv("CXT_SECRETS_PASSPHRASE")
	}
	fromStore := false
	if pass == "" {
		if pass = loadStoredPassphrase(repoID); pass != "" {
			fromStore = true
		}
	}
	if pass == "" {
		return fmt.Errorf("passphrase required: -p <passphrase> (after --remember stores it in ~/.cxt/credentials.json, -p may be omitted; the passphrase is never sent to the server)")
	}
	remember := func() {
		if fromStore || !parsed.has("--remember") {
			return
		}
		if err := storePassphrase(repoID, pass); err == nil {
			fmt.Println("✓ passphrase saved (~/.cxt/credentials.json, 0600) — future commands may omit -p")
		}
	}
	remote, ok := c.Settings.(secretsRemote)
	if !ok {
		return fmt.Errorf("secrets client unavailable")
	}
	if err := syncSecrets(ctx, c.WithSecretsLock, remote, cwd, repoID, sub, pass, parsed.has("--rotate"), parsed.has("--force")); err != nil {
		return err
	}
	remember()
	return nil
}
