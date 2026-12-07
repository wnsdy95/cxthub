package app

import (
	"context"

	"github.com/wnsdy95/cxthub/backend/internal/app/notificationworker"
	"github.com/wnsdy95/cxthub/backend/internal/app/systemmaintenance"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type NotificationWorkerConfig struct {
	Metadata     outbound.MetadataStore
	Blobs        outbound.BlobStore
	Repositories outbound.RepositoryStore
	Sender       outbound.NotificationSender
}

type notificationWorkerScope struct {
	supported []domain.DocumentIdentity
}

func (scope notificationWorkerScope) WorkerContext(ctx context.Context) context.Context {
	return outbound.WithDocumentIdentityCompatibility(inbound.WithDocumentIdentities(ctx, scope.supported), scope.supported, scope.supported)
}

func NewNotificationWorker(config NotificationWorkerConfig) (*notificationworker.Worker, error) {
	if !rootAdapterPresent(config.Metadata) || !rootAdapterPresent(config.Blobs) {
		return nil, domain.ErrValidation
	}
	jobs, _ := config.Metadata.(outbound.NotificationStore)
	guard, _ := config.Metadata.(outbound.NotificationDeliveryGuard)
	return notificationworker.New(notificationworker.Config{
		Scope: notificationWorkerScope{supported: ReadDocumentIdentities(config.Metadata, config.Blobs)},
		Jobs:  jobs, Repositories: config.Repositories, Guard: guard, Sender: config.Sender,
	})
}

type MaintenanceWorkersConfig struct {
	Profile      systemmaintenance.Profile
	Repositories outbound.RepositoryStore
	// ChunkCleanup is what the orphan chunk cleanup may do; the zero value
	// is the default, report.
	ChunkCleanup domain.DocChunkCleanup
}

type MaintenanceWorkers struct {
	Runtime *systemmaintenance.Runtime
	Storage *systemmaintenance.Storage
	Chunks  *systemmaintenance.Chunks
	// Replaced deletes the session reports kept after a replacement that
	// dropped records once their repository's retention period has ended.
	Replaced *systemmaintenance.Replaced
	// Deleted purges the content of deleted repositories a batch at a time.
	Deleted *systemmaintenance.Deleted
}

func NewMaintenanceWorkers(config MaintenanceWorkersConfig) (*MaintenanceWorkers, error) {
	if !rootAdapterPresent(config.Repositories) {
		return nil, domain.ErrValidation
	}
	runtimeStore, _ := config.Repositories.(systemmaintenance.RuntimeStore)
	storageStore, _ := config.Repositories.(systemmaintenance.StorageStore)
	chunkStore, _ := config.Repositories.(systemmaintenance.ChunkStore)
	replacedStore, _ := config.Repositories.(systemmaintenance.ReplacedStore)
	deletedStore, _ := config.Repositories.(systemmaintenance.DeletedStore)
	if config.Profile == systemmaintenance.Complete && (!rootAdapterPresent(runtimeStore) || !rootAdapterPresent(storageStore) || !rootAdapterPresent(chunkStore) || !rootAdapterPresent(replacedStore)) {
		return nil, domain.ErrCatalogUnsupported
	}
	runtime, err := systemmaintenance.NewRuntime(systemmaintenance.RuntimeConfig{Profile: config.Profile, Store: runtimeStore})
	if err != nil {
		return nil, err
	}
	storage, err := systemmaintenance.NewStorage(systemmaintenance.StorageConfig{Profile: config.Profile, Store: storageStore})
	if err != nil {
		return nil, err
	}
	chunks, err := systemmaintenance.NewChunks(systemmaintenance.ChunksConfig{Profile: config.Profile, Store: chunkStore, Cleanup: config.ChunkCleanup})
	if err != nil {
		return nil, err
	}
	replaced, err := systemmaintenance.NewReplaced(systemmaintenance.ReplacedConfig{Profile: config.Profile, Store: replacedStore})
	if err != nil {
		return nil, err
	}
	deleted, err := systemmaintenance.NewDeleted(systemmaintenance.DeletedConfig{Profile: config.Profile, Store: deletedStore})
	if err != nil {
		return nil, err
	}
	return &MaintenanceWorkers{Runtime: runtime, Storage: storage, Chunks: chunks, Replaced: replaced, Deleted: deleted}, nil
}
