// Command cxtd is the central cxt server binary (module boundary: Go, container).
//
// 'serve' starts the HTTP REST server; 'repack' performs offline-compatible FS
// object maintenance. Frontend static assets are not served (CDN/Vercel).
//
// Store: a loopback-bound development build may use FSStore. Every externally
// bound server requires the PostgreSQL build and CXT_POSTGRES_DSN; production
// can additionally set CXT_REQUIRE_POSTGRES=1 as a fail-closed assertion.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/delivery/clientaddress"
	delivery "github.com/wnsdy95/cxthub/backend/internal/adapters/delivery/http"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/federation"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/gitevidence"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/webhookdelivery"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/app/systemmaintenance"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
	"github.com/wnsdy95/cxthub/backend/internal/serverruntime"
	"github.com/wnsdy95/cxthub/backend/internal/telemetry"
)

// isLoopback determines if the bind address is limited to loopback (127.0.0.1/localhost/::1).
// Omitting the host (e.g., ":8907") means binding to all interfaces, so it returns false.
func isLoopback(addr string) bool { return serverruntime.IsLoopback(addr) }

func postgresRequired(addr, configured string) bool {
	return envBool(configured) || !isLoopback(addr)
}

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "index" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		if err := buildReadIndexes(ctx, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "cxtd index:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) >= 2 && os.Args[1] == "repack" {
		// Maintenance: repack legacy FS-store conversation documents into
		// their chunk CAS form (lossless and idempotent).
		// It is safe alongside a live server because replacement is atomic and newly created chunks receive a sweep grace period.
		// PostgreSQL has no repack command: the chunk maintenance worker started
		// by serve reports orphan document chunks there and, with
		// CXT_CHUNK_CLEANUP=delete, removes them.
		dataDir := flagOr(os.Args[2:], "--data", os.Getenv("CXT_DATA"), "./cxt-data")
		fs, err := store.OpenFSStore(dataDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "cxtd repack:", err)
			os.Exit(1)
		}
		n, saved, err := fs.RepackDocs()
		if err != nil {
			fmt.Fprintln(os.Stderr, "cxtd repack:", err)
			os.Exit(1)
		}
		fmt.Printf("repacked %d object(s), reclaimed %.1f MB\n", n, float64(saved)/1e6)
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: cxtd serve [--addr :8080] [--data ./cxt-data] | cxtd repack [--data ./cxt-data] | cxtd index [--data ./cxt-data] [--migrations ./schemas/db/migrations]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// Error tracking is started by serve, once the environment file is read; all three calls do nothing
	// unless SENTRY_DSN is set.
	defer telemetry.Guard()
	err := serve(ctx, os.Args[2:])
	telemetry.CaptureException(err)
	telemetry.Flush()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cxtd:", err)
		os.Exit(1)
	}
}

// serve wires up the adapter and starts a REST server with graceful shutdown.
func serve(ctx context.Context, args []string) error {
	if err := loadServerEnv(); err != nil {
		return err
	}
	telemetry.Init("cxtd")
	chunkCleanup, err := serverruntime.ChunkCleanupFromEnvironment()
	if err != nil {
		return err
	}
	addr := flagOr(args, "--addr", os.Getenv("CXT_ADDR"), ":8080")
	dataDir := flagOr(args, "--data", os.Getenv("CXT_DATA"), "./cxt-data")
	runtime, err := serverruntime.Open(ctx, addr, dataDir, postgresRequired(addr, os.Getenv("CXT_REQUIRE_POSTGRES")))
	if err != nil {
		return err
	}
	lifecycle := newAPILifecycle(runtime.ProcessContext(ctx), runtime.Close)
	defer lifecycle.close()
	ctx = lifecycle.ctx
	st, svc, idSvc, publicURL := runtime.Store, runtime.Context, runtime.Identity, runtime.PublicURL
	if err := requireAuditSinkRights(ctx, st); err != nil {
		return err
	}
	clientAddresses, err := clientaddress.FromEnv(os.Getenv)
	if err != nil {
		return err
	}
	clientAddresses.NoteStart(os.Stderr, "cxtd")
	if err := requireIPPolicyRights(ctx, idSvc); err != nil {
		return err
	}
	idSvc.WithIPDenialAudit()
	if err := requireSCIMRights(ctx, st); err != nil {
		return err
	}
	if err := requireIdentityGroupRights(ctx, st); err != nil {
		return err
	}
	if err := requireDeletionRights(ctx, st); err != nil {
		return err
	}
	if err := requireEmailRights(ctx, st); err != nil {
		return err
	}
	if err := requireBillingPauseRights(ctx, st); err != nil {
		return err
	}
	if err := requireBillingTrialRights(ctx, st); err != nil {
		return err
	}
	if err := requireRestShareRights(ctx, svc); err != nil {
		return err
	}
	idSvc.WithSCIM(publicURL)
	vault, err := federation.ConfiguredVault(os.Getenv("CXT_IDENTITY_ENCRYPTION_KEY"), os.Getenv("CXT_IDENTITY_ENCRYPTION_KEYRING"))
	if err != nil {
		return fmt.Errorf("invalid identity encryption key configuration")
	}
	if vault != nil {
		idSvc.WithOIDC(federation.NewOIDC(), vault, publicURL)
		idSvc.WithSAML(federation.NewSAML(), vault, publicURL)
		idSvc.WithAuditSink(vault, webhookdelivery.NewAuditSinkSender())
	}
	githubConnections, githubClient, err := configureGitHub(idSvc, svc, st, publicURL)
	if err != nil {
		return err
	}

	// Without a GitHub App the server reads public repositories without a
	// credential. With one, it reads a repository only through the
	// installation that was told to read it.
	gitReader := gitevidence.NewGitHub()
	if githubConnections != nil {
		gitReader = gitevidence.NewAuthenticated(func(ctx context.Context, path string) (string, string, string, error) {
			id, resolved, e := githubConnections.EvidenceInstallation(ctx, path)
			if e != nil {
				return "", "", "", e
			}
			token, e := githubClient.InstallationToken(ctx, id)
			return token, fmt.Sprintf("installation:%d", id), resolved, e
		})
	}

	if err := runtime.ConfigureDocumentQueries(); err != nil {
		return err
	}
	if err := runtime.ConfigureRepositoryAssetCommands(); err != nil {
		return err
	}
	if err := runtime.ConfigureDocumentPublicationCommands(); err != nil {
		return err
	}
	api := delivery.NewServer(svc, idSvc)
	if err := api.SetDocumentPublicationCommands(runtime.DocumentPublications); err != nil {
		return err
	}
	if err := api.SetRepositoryAssetCommands(runtime.RepositoryAssets); err != nil {
		return err
	}
	if err := api.SetDocumentQueries(runtime.DocumentQueries, runtime.DocumentQueryProfile); err != nil {
		return err
	}
	api.SetDeviceVerificationOrigin(publicURL)
	api.SetClientAddressResolver(clientAddresses)
	if githubConnections != nil {
		returnURL, _ := githubReturnURL(publicURL) // validated during configuration
		api.SetGitHubConnections(githubConnections, os.Getenv("CXT_GITHUB_APP_WEBHOOK_SECRET"), returnURL)
	}

	if err := configureInvitationEmail(idSvc, addr, publicURL); err != nil {
		return err
	}
	if err := configureEmailEvents(idSvc); err != nil {
		return err
	}
	// Billing runs where its PayPal configuration is: in this process, with
	// or without external workers.
	billingService := configureBilling(st, publicURL)
	if billingService != nil {
		api.SetBilling(billingService)
		idSvc.SetEnterpriseSettingsPolicy(billingService)
		idSvc.SetRepositoryStoragePolicy(billingService)
		svc.SetRepositoryStoragePolicy(billingService)
		idSvc.SetSpaceDeletionBilling(billingService)
		billingService.SetPauseNotices(idSvc)
		billingService.SetTrialNotices(idSvc)
	}
	handler := api.Handler()
	fmt.Fprintf(os.Stderr, "cxtd: listening on %s (auth=%s)\n", addr, runtime.AuthMode)
	if !runtime.ExternalWorkers() {
		notificationWorker, err := app.NewNotificationWorker(app.NotificationWorkerConfig{
			Metadata: st, Blobs: st, Repositories: st, Sender: webhookdelivery.New(),
		})
		if err != nil {
			return fmt.Errorf("configure notification worker: %w", err)
		}
		maintenanceProfile := systemmaintenance.Compatibility
		if _, production := st.(outbound.ProductionStore); production {
			maintenanceProfile = systemmaintenance.Complete
		}
		maintenanceWorkers, err := app.NewMaintenanceWorkers(app.MaintenanceWorkersConfig{Profile: maintenanceProfile, Repositories: st, ChunkCleanup: chunkCleanup})
		if err != nil {
			return fmt.Errorf("configure maintenance workers: %w", err)
		}
		remoteGitSync, err := app.NewRemoteGitSync(app.RemoteGitSyncConfig{Metadata: st, Blobs: st, Repositories: st, Reader: gitReader})
		if err != nil {
			return fmt.Errorf("configure remote Git worker: %w", err)
		}
		invitationEmailProfile := app.InvitationEmailCompatibility
		if _, production := st.(outbound.ProductionStore); production {
			invitationEmailProfile = app.InvitationEmailComplete
		}
		invitationEmailWorker, err := app.NewInvitationEmailWorker(idSvc.InvitationEmailWorkerConfig(invitationEmailProfile))
		if err != nil {
			return fmt.Errorf("configure invitation email worker: %w", err)
		}
		// Setting change requests go out with the invitation e-mail sender.
		settingChangeEmailWorker := idSvc.SettingChangeEmailWorker()
		// Enterprise retention periods delete session content through the
		// removal of a session, as the other maintenance does.
		retentionWorker, err := app.NewRetentionWorker(app.RetentionWorkerConfig{Metadata: st, Blobs: st, Repositories: st})
		if err != nil {
			return fmt.Errorf("configure retention worker: %w", err)
		}
		searchPacking, err := app.NewSearchPacking(app.SearchPackingConfig{Metadata: st, Blobs: st, Repositories: st})
		if err != nil {
			return fmt.Errorf("configure search packs worker: %w", err)
		}
		var githubWorker *app.GitHubWorker
		if githubConnections != nil {
			githubWorkerProfile := app.GitHubWorkerCompatibility
			if _, production := st.(outbound.ProductionStore); production {
				githubWorkerProfile = app.GitHubWorkerComplete
			}
			githubWorker, err = app.NewGitHubWorker(githubConnections.GitHubWorkerConfig(githubWorkerProfile))
			if err != nil {
				return fmt.Errorf("configure GitHub worker: %w", err)
			}
		}
		if githubConnections != nil {
			lifecycle.start(githubWorker.Run)
		}
		lifecycle.start(remoteGitSync.Run)
		if !runtime.BoundedDocuments() {
			documentWorkers, err := svc.DocumentWorkersForProfile(runtime.DocumentQueryProfile)
			if err != nil {
				return err
			}
			lifecycle.start(documentWorkers.Finalization.Run)
		}
		lifecycle.start(notificationWorker.Run)
		lifecycle.start(invitationEmailWorker.Run)
		lifecycle.start(maintenanceWorkers.Runtime.Run)
		lifecycle.start(maintenanceWorkers.Storage.Run)
		lifecycle.start(maintenanceWorkers.Chunks.Run)
		lifecycle.start(maintenanceWorkers.Replaced.Run)
		lifecycle.start(maintenanceWorkers.Deleted.Run)
		lifecycle.start(settingChangeEmailWorker.Run)
		lifecycle.start(retentionWorker.Run)
		lifecycle.start(searchPacking.Run)
		documentBodies := runtime.DocumentBodyWorkers()
		if documentBodies.Deletion != nil {
			lifecycle.start(documentBodies.Deletion)
		}
		if documentBodies.Mover != nil {
			lifecycle.start(documentBodies.Mover)
		}
	}
	if billingService != nil {
		lifecycle.start(billingService.Run)
		lifecycle.start(billingService.RunPauses)
	}
	// Audit sinks are delivered where the identity encryption key is: in
	// this process, with or without external workers.
	if auditSinks, ok := idSvc.AuditSinkWorker(); ok {
		lifecycle.start(auditSinks.Run)
	}
	// What a large change of a group left to do is short database work: it
	// runs in this process, with or without external workers.
	if groups, ok := idSvc.IdentityGroupWorker(); ok {
		lifecycle.start(groups.Run)
	}
	// The mapped GitHub teams are read here too: a few requests for each
	// organization that has one.
	if githubConnections != nil {
		if teams, ok := githubConnections.GroupWorker(); ok {
			lifecycle.start(teams.Run)
		}
	}
	// What waits after a deletion is short database work and a few e-mails.
	if deletions, ok := idSvc.DeletionWorker(); ok {
		lifecycle.start(deletions.Run)
	}
	if notices, ok := idSvc.NoticeEmailWorker(); ok {
		lifecycle.start(notices.Run)
	}
	return serverruntime.Serve(ctx, addr, runtime.HealthHandler(handler))
}

func envBool(value string) bool { return serverruntime.EnvBool(value) }

// flagOr selects the first non-empty value from args --name, envVal, or def.
func flagOr(args []string, name, envVal, def string) string {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == name {
			return args[i+1]
		}
	}
	if envVal != "" {
		return envVal
	}
	return def
}

// index is a restartable maintenance job for existing archives; new writes index
// themselves. Production uses the same PostgreSQL DSN and migration contract.
func buildReadIndexes(ctx context.Context, args []string) error {
	dsn := os.Getenv("CXT_POSTGRES_DSN")
	st, err := store.Open(flagOr(args, "--data", os.Getenv("CXT_DATA"), "./cxt-data"), dsn, envBool(os.Getenv("CXT_REQUIRE_POSTGRES")))
	if err != nil {
		return err
	}
	if closer, ok := st.(interface{ Close() }); ok {
		defer closer.Close()
	}
	if dsn != "" {
		mdir := flagOr(args, "--migrations", os.Getenv("CXT_MIGRATIONS_DIR"), "./schemas/db/migrations")
		if err := st.VerifyMigrations(ctx, mdir); err != nil {
			return err
		}
	}
	indexer, ok := st.(interface {
		BackfillReadIndexes(context.Context, func(int)) error
	})
	if !ok {
		return fmt.Errorf("read index maintenance unavailable")
	}
	n := 0
	err = indexer.BackfillReadIndexes(ctx, func(done int) {
		n = done
		if n%25 == 0 {
			log.Printf("read indexes: %d documents checked", n)
		}
	})
	if err == nil {
		log.Printf("read indexes ready: %d documents checked", n)
	}
	return err
}

// requireIPPolicyRights refuses to start the API while its database account
// lacks the rights of schemas/db/runtime_rights/0199.sql: every repository
// request reads the enterprise IP allowlists, and refusals are recorded, so
// without them every repository request would fail. A store without
// allowlists (the FS development store) needs nothing.
func requireIPPolicyRights(ctx context.Context, policies interface {
	IPPolicyRightsMissing(context.Context, bool) ([]string, error)
}) error {
	missing, err := policies.IPPolicyRightsMissing(ctx, true)
	if err != nil {
		return fmt.Errorf("check the IP allowlist rights: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the API's database account lacks %s: run schemas/db/runtime_rights/0199.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0199)", strings.Join(missing, ", "))
	}
	return nil
}

// requireAuditSinkRights refuses to start the API while its database account
// lacks the rights of schemas/db/runtime_rights/0193.sql: recording any
// enterprise audit event, SSO sign-ins included, reads the audit sinks and
// queues for them, so without them every enterprise change, and the sign-ins
// of an enterprise that requires SSO, would fail. A store without audit
// sinks (the FS development store) needs nothing.
// requireSCIMRights refuses to start the API while its database account
// lacks the rights of migration 0200's script: every OIDC or SAML
// verification reads the provisioned identities.
func requireSCIMRights(ctx context.Context, st any) error {
	scim, ok := st.(interface {
		SCIMRightsMissing(context.Context) ([]string, error)
	})
	if !ok {
		return nil
	}
	missing, err := scim.SCIMRightsMissing(ctx)
	if err != nil {
		return fmt.Errorf("check the SCIM rights: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the API's database account lacks %s: run schemas/db/runtime_rights/0200.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0200)", strings.Join(missing, ", "))
	}
	return nil
}

// requireDeletionRights refuses to start the API while its database account
// lacks the rights of the scripts of migrations 0208 and 0214: every deletion,
// restore and final deletion, and the end of a deleted audit log, needs them.
func requireDeletionRights(ctx context.Context, st any) error {
	deletions, ok := st.(interface {
		DeletionRightsMissing(context.Context) ([]string, error)
	})
	if !ok {
		return nil
	}
	missing, err := deletions.DeletionRightsMissing(ctx)
	if err != nil {
		return fmt.Errorf("check the deletion rights: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the API's database account lacks %s: run schemas/db/runtime_rights/0208.sql and 0214.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0214)", strings.Join(missing, ", "))
	}
	return nil
}

// requireEmailRights refuses to start the API while its database account
// lacks the rights of the script of migration 0209: the notices are queued
// there, and what became of an e-mail is read with every invitation.
func requireEmailRights(ctx context.Context, st any) error {
	emails, ok := st.(interface {
		EmailRightsMissing(context.Context) ([]string, error)
	})
	if !ok {
		return nil
	}
	missing, err := emails.EmailRightsMissing(ctx)
	if err != nil {
		return fmt.Errorf("check the e-mail rights: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the API's database account lacks %s: run schemas/db/runtime_rights/0209.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0209)", strings.Join(missing, ", "))
	}
	return nil
}

// requireBillingPauseRights refuses to start the API while its database
// account lacks the rights of the script of migration 0211: every deletion
// and restore, and every read of a paid plan, needs them.
func requireBillingPauseRights(ctx context.Context, st any) error {
	pauses, ok := st.(interface {
		BillingPauseRightsMissing(context.Context) ([]string, error)
	})
	if !ok {
		return nil
	}
	missing, err := pauses.BillingPauseRightsMissing(ctx)
	if err != nil {
		return fmt.Errorf("check the rights on paused plans: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the API's database account lacks %s: run schemas/db/runtime_rights/0211.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0211)", strings.Join(missing, ", "))
	}
	return nil
}

// requireBillingTrialRights refuses to start the API while its database
// account lacks the rights of the script of migration 0216: every account is
// told what it said about advertising by e-mail, and answers a year old are
// deleted, whether billing is on or not.
func requireBillingTrialRights(ctx context.Context, st any) error {
	trials, ok := st.(interface {
		BillingTrialRightsMissing(context.Context) ([]string, error)
	})
	if !ok {
		return nil
	}
	missing, err := trials.BillingTrialRightsMissing(ctx)
	if err != nil {
		return fmt.Errorf("check the rights on trial answers and consents: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the API's database account lacks %s: run schemas/db/runtime_rights/0216.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0216)", strings.Join(missing, ", "))
	}
	return nil
}

// requireRestShareRights refuses to start the API while its database account
// lacks the rights of the script of migration 0217: every read of another
// person's session asks whether its author shows what is not pushed yet.
func requireRestShareRights(ctx context.Context, svc interface {
	RestShareRightsMissing(ctx context.Context, write bool) ([]string, error)
}) error {
	missing, err := svc.RestShareRightsMissing(ctx, true)
	if err != nil {
		return fmt.Errorf("check the rights on who shows what is not pushed: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the API's database account lacks %s: run schemas/db/runtime_rights/0217.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0217)", strings.Join(missing, ", "))
	}
	return nil
}

// requireIdentityGroupRights refuses to start the API while its database
// account lacks the rights of the scripts of migrations 0206, 0207, 0212 and 0213:
// deleting a provisioned identity takes it out of its groups, and a change of
// an organization's or a team's members marks what a group gave.
func requireIdentityGroupRights(ctx context.Context, st any) error {
	groups, ok := st.(interface {
		IdentityGroupRightsMissing(context.Context) ([]string, error)
	})
	if !ok {
		return nil
	}
	missing, err := groups.IdentityGroupRightsMissing(ctx)
	if err != nil {
		return fmt.Errorf("check the identity group rights: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the API's database account lacks %s: run schemas/db/runtime_rights/0206.sql, 0207.sql, 0212.sql and 0213.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0213)", strings.Join(missing, ", "))
	}
	return nil
}

func requireAuditSinkRights(ctx context.Context, st any) error {
	sinks, ok := st.(interface {
		AuditSinkRightsMissing(context.Context) ([]string, error)
	})
	if !ok {
		return nil
	}
	missing, err := sinks.AuditSinkRightsMissing(ctx)
	if err != nil {
		return fmt.Errorf("check the audit sink rights: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the API's database account lacks %s: run schemas/db/runtime_rights/0193.sql as the migration principal (docs/DATABASE_MIGRATIONS.md, Upgrading to 0193)", strings.Join(missing, ", "))
	}
	return nil
}
