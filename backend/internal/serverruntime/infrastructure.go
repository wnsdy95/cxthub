package serverruntime

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/objectstore"
	"github.com/wnsdy95/cxthub/backend/internal/adapters/store"
	"github.com/wnsdy95/cxthub/backend/internal/app"
	"github.com/wnsdy95/cxthub/backend/internal/app/documentquery"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

type InfrastructureConfig struct {
	DSN                 string
	DataDir             string
	RequirePostgres     bool
	MigrationsDirectory string
	// DocumentStorage comes from DocumentStorageFromEnvironment; the zero
	// value keeps every document body in PostgreSQL.
	DocumentStorage DocumentStorageConfig
	execution       *executionProfile
}

type Infrastructure struct {
	Store           store.Store
	DocumentProfile inbound.DocumentQueryProfile
	// DocumentBodies is the S3 tier when CXT_DOCUMENT_STORAGE=s3, and nil
	// otherwise. The store reads moved chunk bodies from it; the worker
	// moves bodies to it (with CXT_DOCUMENT_MOVER=on) and deletes the
	// objects of deleted bodies.
	DocumentBodies outbound.DocumentBodyStore
	// DocumentMover is CXT_DOCUMENT_MOVER=on.
	DocumentMover bool
	// DocumentMoverColdAge is how long a session's report has not changed
	// before the mover may move the chunks it names
	// (CXT_DOCUMENT_MOVER_COLD_DAYS).
	DocumentMoverColdAge time.Duration

	ownedStore store.Store
	closeOnce  sync.Once
	closeErr   error
	execution  *executionProfile
}

func OpenInfrastructure(ctx context.Context, config InfrastructureConfig) (_ *Infrastructure, err error) {
	dsn := strings.TrimSpace(config.DSN)
	if config.execution != nil {
		dsn, err = executionDataDSN(dsn, config.execution.role)
		if err != nil {
			return nil, err
		}
		config.RequirePostgres = true
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if config.DocumentStorage.S3Enabled() && !config.RequirePostgres && dsn == "" {
		return nil, fmt.Errorf("%w: CXT_DOCUMENT_STORAGE=s3 needs PostgreSQL storage (CXT_POSTGRES_DSN)", domain.ErrValidation)
	}
	storage, err := store.Open(config.DataDir, dsn, config.RequirePostgres)
	if err != nil {
		if config.execution != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("%w: cannot open bounded PostgreSQL store", errors.ErrUnsupported)
		}
		return nil, fmt.Errorf("open store: %w", err)
	}
	infrastructure := &Infrastructure{
		Store:           storage,
		DocumentProfile: documentquery.LegacyCompatibility,
		ownedStore:      storage,
		execution:       config.execution,
	}
	defer func() {
		if err != nil {
			_ = infrastructure.Close()
		}
	}()
	if config.RequirePostgres || dsn != "" {
		if err = app.ValidateProductionStore(storage); err != nil {
			return nil, err
		}
		directory := config.MigrationsDirectory
		if directory == "" {
			directory = "schemas/db/migrations"
		}
		err = storage.VerifyMigrations(ctx, directory)
		if err != nil {
			return nil, fmt.Errorf("verify schema (run cxt-admin migrate --apply before serving): %w", err)
		}
		log.Print("schema: verified")
		infrastructure.DocumentProfile = documentquery.VerifiedRoots
	}
	if config.DocumentStorage.S3Enabled() {
		bodies, err := objectstore.NewS3(config.DocumentStorage.S3, nil)
		if err != nil {
			return nil, err
		}
		remote, ok := storage.(interface {
			UseDocumentBodyStore(outbound.DocumentBodyStore)
		})
		if !ok {
			return nil, fmt.Errorf("%w: CXT_DOCUMENT_STORAGE=s3 needs PostgreSQL storage (CXT_POSTGRES_DSN)", domain.ErrValidation)
		}
		remote.UseDocumentBodyStore(bodies)
		infrastructure.DocumentBodies = bodies
		infrastructure.DocumentMover = config.DocumentStorage.Mover
		infrastructure.DocumentMoverColdAge = config.DocumentStorage.ColdAge
		mover := "off"
		if infrastructure.DocumentMover {
			mover = fmt.Sprintf("on, keeping the chunks of sessions updated within %d days", int(infrastructure.DocumentMoverColdAge/(24*time.Hour)))
		}
		log.Printf("document storage: s3 (%s); moved chunk bodies are read from it; mover %s", bodies, mover)
	}
	if config.execution != nil {
		if err = config.execution.configure(ctx, storage); err != nil {
			return nil, err
		}
	}
	return infrastructure, nil
}

func (infrastructure *Infrastructure) Close() error {
	if infrastructure == nil {
		return nil
	}
	infrastructure.closeOnce.Do(func() {
		infrastructure.closeErr = infrastructure.execution.close()
		switch closer := infrastructure.ownedStore.(type) {
		case interface{ Close() error }:
			storeErr := closer.Close()
			if infrastructure.closeErr == nil {
				infrastructure.closeErr = storeErr
			} else {
				infrastructure.closeErr = errors.Join(infrastructure.closeErr, storeErr)
			}
		case interface{ Close() }:
			closer.Close()
		}
	})
	return infrastructure.closeErr
}
