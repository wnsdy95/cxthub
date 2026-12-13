package serverruntime

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/objectstore"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// DocumentStorageConfig is where conversation document bodies may be kept:
// CXT_DOCUMENT_STORAGE and, for s3, the CXT_DOCUMENT_S3_* settings. The zero
// value is postgres.
type DocumentStorageConfig struct {
	Storage domain.DocumentStorage
	S3      objectstore.S3Config
	// Mover runs the worker's mover of the chunk bodies no recent session
	// names (CXT_DOCUMENT_MOVER=on). It needs s3.
	Mover bool
	// ColdAge is how long a session's stored report has not changed before
	// the mover may move the chunks it names: CXT_DOCUMENT_MOVER_COLD_DAYS
	// days, 30 when unset. Zero keeps no chunk in PostgreSQL.
	ColdAge time.Duration
}

const (
	defaultDocumentMoverColdDays = 30
	maxDocumentMoverColdDays     = 3650
)

// S3Enabled reports whether an S3 bucket is configured.
func (config DocumentStorageConfig) S3Enabled() bool {
	return config.Storage == domain.DocumentStorageS3
}

// DocumentStorageFromEnvironment reads CXT_DOCUMENT_STORAGE: postgres, the
// default also when unset or empty, or s3. With s3 it reads and checks the
// bucket settings; without it, it reads none of them, so they may be set
// ahead of time. CXT_DOCUMENT_MOVER is off (the default, also when unset) or
// on, which needs s3. CXT_DOCUMENT_MOVER_COLD_DAYS is a whole number of days
// from 0 to 3650, 30 when unset; it is checked even with the mover off, so a
// value set ahead of time cannot fail a later start. Any other value, or a
// wrong bucket setting, fails startup with a message that names the setting
// and never its value.
func DocumentStorageFromEnvironment() (DocumentStorageConfig, error) {
	storage, err := domain.ParseDocumentStorage(os.Getenv("CXT_DOCUMENT_STORAGE"))
	if err != nil {
		return DocumentStorageConfig{}, fmt.Errorf("%w: CXT_DOCUMENT_STORAGE must be postgres or s3", domain.ErrValidation)
	}
	config := DocumentStorageConfig{Storage: storage}
	switch strings.TrimSpace(os.Getenv("CXT_DOCUMENT_MOVER")) {
	case "", "off":
	case "on":
		config.Mover = true
	default:
		return DocumentStorageConfig{}, fmt.Errorf("%w: CXT_DOCUMENT_MOVER must be on or off", domain.ErrValidation)
	}
	days := defaultDocumentMoverColdDays
	if configured := strings.TrimSpace(os.Getenv("CXT_DOCUMENT_MOVER_COLD_DAYS")); configured != "" {
		if days, err = strconv.Atoi(configured); err != nil || days < 0 || days > maxDocumentMoverColdDays {
			return DocumentStorageConfig{}, fmt.Errorf("%w: CXT_DOCUMENT_MOVER_COLD_DAYS must be a whole number of days from 0 to %d", domain.ErrValidation, maxDocumentMoverColdDays)
		}
	}
	config.ColdAge = time.Duration(days) * 24 * time.Hour
	if config.Mover && !config.S3Enabled() {
		return DocumentStorageConfig{}, fmt.Errorf("%w: CXT_DOCUMENT_MOVER=on needs CXT_DOCUMENT_STORAGE=s3", domain.ErrValidation)
	}
	if config.S3Enabled() {
		if config.S3, err = objectstore.ParseS3Config(os.LookupEnv); err != nil {
			return DocumentStorageConfig{}, err
		}
	}
	return config, nil
}
