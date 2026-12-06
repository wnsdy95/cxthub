package workerserver

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/gitevidence"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/githubapp"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/resend"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/webhookdelivery"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
	"github.com/wnsdy95/cxthub/backend/internal/serverruntime"
)

func OpenWorker(ctx context.Context) (*serverruntime.WorkerRuntime, error) {
	if strings.TrimSpace(os.Getenv("CXT_EXECUTION_PROFILE")) != outbound.BoundedWorkersProfile {
		return serverruntime.OpenWorker(ctx)
	}
	if err := serverruntime.ValidateWorkerExecutionProfile(); err != nil {
		return nil, err
	}
	environment, err := applicationWorkerEnvironmentFromEnvironment()
	if err != nil {
		return nil, err
	}
	return serverruntime.OpenWorker(ctx, environment.sources)
}

type applicationWorkerEnvironment struct {
	configuration serverruntime.ApplicationWorkerConfig
	github        *githubapp.Client
}

func applicationWorkerEnvironmentFromEnvironment() (applicationWorkerEnvironment, error) {
	var environment applicationWorkerEnvironment
	cleanup, err := serverruntime.ChunkCleanupFromEnvironment()
	if err != nil {
		return applicationWorkerEnvironment{}, err
	}
	environment.configuration.ChunkCleanup = cleanup
	environment.configuration.NotificationSender = webhookdelivery.New()
	if key := strings.TrimSpace(os.Getenv("RESEND_API_KEY")); key != "" {
		environment.configuration.InvitationSender = resend.New(key)
	}
	keys := []string{"CXT_GITHUB_APP_ID", "CXT_GITHUB_APP_CLIENT_ID", "CXT_GITHUB_APP_CLIENT_SECRET", "CXT_GITHUB_APP_PRIVATE_KEY", "CXT_GITHUB_APP_SLUG", "CXT_GITHUB_APP_WEBHOOK_SECRET"}
	present := 0
	for _, key := range keys {
		if os.Getenv(key) != "" {
			present++
		}
	}
	if present == 0 {
		return environment, nil
	}
	if present != len(keys) {
		return applicationWorkerEnvironment{}, fmt.Errorf("configure all GitHub App environment variables before enabling the worker connection")
	}
	origin := strings.TrimRight(strings.TrimSpace(os.Getenv("CXT_PUBLIC_URL")), "/")
	if err := serverruntime.ValidateGitHubOrigin(origin); err != nil {
		return applicationWorkerEnvironment{}, err
	}
	client, err := githubapp.New(githubapp.Config{
		AppID: os.Getenv(keys[0]), ClientID: os.Getenv(keys[1]), ClientSecret: os.Getenv(keys[2]),
		PrivateKey: os.Getenv(keys[3]), Slug: os.Getenv(keys[4]), CallbackURL: origin + "/api/v1/github/callback",
	})
	if err != nil {
		return applicationWorkerEnvironment{}, fmt.Errorf("invalid worker GitHub App configuration")
	}
	// A revoked or wrong App key raises an operator alert at the worker's
	// first periodic GitHub read (the client logs a refused App JWT).
	environment.github = client
	return environment, nil
}

func (environment applicationWorkerEnvironment) sources(storage store.Store) (serverruntime.ApplicationWorkerConfig, error) {
	configuration := environment.configuration
	// Without a GitHub App public repositories are read without a credential.
	configuration.GitReader = gitevidence.NewGitHub()
	if environment.github == nil {
		return configuration, nil
	}
	teams, teamsSupported := storage.(outbound.TeamStore)
	transactions, transactionsSupported := storage.(outbound.IdentityTransactions)
	if !teamsSupported || !transactionsSupported {
		return serverruntime.ApplicationWorkerConfig{}, domain.ErrCatalogUnsupported
	}
	worker, err := app.NewGitHubWorker(app.GitHubWorkerConfig{
		Profile: app.GitHubWorkerComplete, Store: storage, Remote: environment.github,
		Metadata: storage, Blobs: storage, Repositories: storage, Organizations: storage,
		Teams: teams, IdentityTransactions: transactions,
	})
	if err != nil {
		return serverruntime.ApplicationWorkerConfig{}, err
	}
	configuration.GitHubWorker = worker
	configuration.GitReader = gitevidence.NewAuthenticated(func(ctx context.Context, path string) (string, string, string, error) {
		installation, resolved, err := worker.EvidenceInstallation(ctx, path)
		if err != nil {
			return "", "", "", err
		}
		token, err := environment.github.InstallationToken(ctx, installation)
		return token, fmt.Sprintf("installation:%d", installation), resolved, err
	})
	return configuration, nil
}
