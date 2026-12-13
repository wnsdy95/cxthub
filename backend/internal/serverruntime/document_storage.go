package serverruntime

import (
	"fmt"
	"os"
	"strings"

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
}

// S3Enabled reports whether an S3 bucket is configured.
func (config DocumentStorageConfig) S3Enabled() bool {
	return config.Storage == domain.DocumentStorageS3
}

// DocumentStorageFromEnvironment reads CXT_DOCUMENT_STORAGE: postgres, the
// default also when unset or empty, or s3. With s3 it reads and checks the
// bucket settings; without it, it reads none of them, so they may be set
// ahead of time. CXT_DOCUMENT_MOVER is off (the default, also when unset) or
// on, which needs s3. Any other value, or a wrong bucket setting, fails
// startup with a message that names the setting and never its value.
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
