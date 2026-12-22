package serverruntime

import (
	"fmt"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/app/systemmaintenance"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type ApplicationWorkerConfig struct {
	// GitReader reads the remote of a repository: its branches, commits and pull requests.
	GitReader          app.RemoteGitProvider
	GitHubWorker       *app.GitHubWorker
	InvitationSender   outbound.InvitationMailer
	NotificationSender outbound.NotificationSender
	// ChunkCleanup is what the orphan chunk cleanup may do
	// (CXT_CHUNK_CLEANUP); the zero value is the default, report.
	ChunkCleanup domain.DocChunkCleanup
}

func newApplicationWorkers(storage store.Store, config ApplicationWorkerConfig) ([]workerBinding, error) {
	if _, production := storage.(outbound.ProductionStore); !production {
		return nil, fmt.Errorf("%w: application workers require production storage capabilities", domain.ErrCatalogUnsupported)
	}
	if config.GitReader == nil {
		return nil, fmt.Errorf("%w: application workers require a reader of the remote Git", domain.ErrValidation)
	}
	remoteGitSync, err := app.NewRemoteGitSync(app.RemoteGitSyncConfig{
		Metadata: storage, Blobs: storage, Repositories: storage, Reader: config.GitReader,
	})
	if err != nil {
		return nil, fmt.Errorf("configure remote Git worker: %w", err)
	}
	notificationWorker, err := app.NewNotificationWorker(app.NotificationWorkerConfig{
		Metadata: storage, Blobs: storage, Repositories: storage,
		Sender: config.NotificationSender,
	})
	if err != nil {
		return nil, fmt.Errorf("configure notification worker: %w", err)
	}
	invitationQueue, _ := storage.(outbound.InvitationEmailStore)
	invitations, _ := storage.(app.InvitationReader)
	invitationOrganizations, _ := storage.(app.InvitationOrganizationReader)
	invitationEnterprises, _ := storage.(app.InvitationEnterpriseReader)
	identityTransactions, _ := storage.(outbound.IdentityTransactions)
	invitationEmailWorker, err := app.NewInvitationEmailWorker(app.InvitationEmailWorkerConfig{
		Profile: app.InvitationEmailComplete, Queue: invitationQueue, Invitations: invitations,
		Organizations: invitationOrganizations, Enterprises: invitationEnterprises,
		Transactions: identityTransactions, Sender: config.InvitationSender,
	})
	if err != nil {
		return nil, fmt.Errorf("configure invitation email worker: %w", err)
	}
	// The recipients' authority is checked again before each e-mail, as the
	// settings page checks it.
	settingChangeEmailWorker := app.NewSettingChangeEmailWorker(app.NewIdentityService(nil, storage), config.InvitationSender)
	maintenanceWorkers, err := app.NewMaintenanceWorkers(app.MaintenanceWorkersConfig{
		Profile: systemmaintenance.Complete, Repositories: storage, ChunkCleanup: config.ChunkCleanup,
	})
	if err != nil {
		return nil, fmt.Errorf("configure maintenance workers: %w", err)
	}
	retentionWorker, err := app.NewRetentionWorker(app.RetentionWorkerConfig{Metadata: storage, Blobs: storage, Repositories: storage})
	if err != nil {
		return nil, fmt.Errorf("configure retention worker: %w", err)
	}
	searchPacking, err := app.NewSearchPacking(app.SearchPackingConfig{Metadata: storage, Blobs: storage, Repositories: storage})
	if err != nil {
		return nil, fmt.Errorf("configure search packs worker: %w", err)
	}
	var workers []workerBinding
	if config.GitHubWorker != nil {
		workers = append(workers, workerBinding{name: "github", run: config.GitHubWorker.Run})
	}
	return append(workers, []workerBinding{
		{name: "remote-git", run: remoteGitSync.Run},
		{name: "notification", run: notificationWorker.Run},
		{name: "invitation-email", run: invitationEmailWorker.Run},
		{name: "setting-change-email", run: settingChangeEmailWorker.Run},
		{name: "runtime-maintenance", run: maintenanceWorkers.Runtime.Run},
		{name: "storage-maintenance", run: maintenanceWorkers.Storage.Run},
		{name: "chunk-maintenance", run: maintenanceWorkers.Chunks.Run},
		{name: "replaced-report-maintenance", run: maintenanceWorkers.Replaced.Run},
		{name: "deleted-repository-maintenance", run: maintenanceWorkers.Deleted.Run},
		{name: "enterprise-retention", run: retentionWorker.Run},
		{name: "search-packs", run: searchPacking.Run},
	}...), nil
}
