package serverruntime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/adapters/objectstore"
	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func setS3Environment(test *testing.T) {
	test.Helper()
	for name, value := range map[string]string{
		objectstore.EnvBucket:          "cxthub-documents",
		objectstore.EnvRegion:          "us-east-1",
		objectstore.EnvAccessKeyID:     "TESTKEYIDFORUNITTESTS",
		objectstore.EnvSecretAccessKey: "fake/secret+access=key-for-tests",
	} {
		test.Setenv(name, value)
	}
}

func TestDocumentStorageDefaultsToPostgresAndIgnoresBucketSettings(test *testing.T) {
	// Bucket settings may be in place before s3 is chosen; until then they
	// are not read, so not even a wrong one stops a server.
	test.Setenv(objectstore.EnvBucket, "Not A Bucket")
	for _, configured := range []string{"", " ", "postgres", " postgres\n"} {
		test.Setenv("CXT_DOCUMENT_STORAGE", configured)
		config, err := DocumentStorageFromEnvironment()
		if err != nil || config.Storage != domain.DocumentStoragePostgres || config.S3Enabled() || config.S3 != (objectstore.S3Config{}) {
			test.Fatalf("CXT_DOCUMENT_STORAGE=%q: %#v %v", configured, config, err)
		}
	}
	os.Unsetenv("CXT_DOCUMENT_STORAGE")
	if config, err := DocumentStorageFromEnvironment(); err != nil || config.S3Enabled() {
		test.Fatal("unset storage was not postgres", config, err)
	}
	if (DocumentStorageConfig{}).S3Enabled() {
		test.Fatal("the zero configuration enables s3")
	}
}

func TestDocumentStorageRefusesUnknownValuesClearly(test *testing.T) {
	for _, configured := range []string{"S3", "on", "true", "1", "minio", "postgres,s3"} {
		test.Setenv("CXT_DOCUMENT_STORAGE", configured)
		config, err := DocumentStorageFromEnvironment()
		if config.Storage != "" || !errors.Is(err, domain.ErrValidation) ||
			err.Error() != domain.ErrValidation.Error()+": CXT_DOCUMENT_STORAGE must be postgres or s3" {
			test.Fatalf("CXT_DOCUMENT_STORAGE=%q was not refused clearly: %#v %v", configured, config, err)
		}
	}
}

func TestDocumentStorageS3ReadsAndChecksTheBucketSettings(test *testing.T) {
	setS3Environment(test)
	test.Setenv("CXT_DOCUMENT_STORAGE", "s3")
	config, err := DocumentStorageFromEnvironment()
	if err != nil || !config.S3Enabled() || config.S3.Bucket != "cxthub-documents" || config.S3.Prefix != objectstore.DefaultPrefix {
		test.Fatalf("%#v %v", config, err)
	}
	test.Setenv(objectstore.EnvSecretAccessKey, "")
	if _, err := DocumentStorageFromEnvironment(); !errors.Is(err, domain.ErrValidation) || !strings.Contains(err.Error(), objectstore.EnvSecretAccessKey) {
		test.Fatal("a missing secret was not named", err)
	}
}

func TestInfrastructureRefusesS3WithoutPostgres(test *testing.T) {
	setS3Environment(test)
	test.Setenv("CXT_DOCUMENT_STORAGE", "s3")
	storage, err := DocumentStorageFromEnvironment()
	if err != nil {
		test.Fatal(err)
	}
	dataDir := filepath.Join(test.TempDir(), "must-not-be-created")
	infrastructure, err := OpenInfrastructure(context.Background(), InfrastructureConfig{DataDir: dataDir, DocumentStorage: storage})
	if infrastructure != nil || !errors.Is(err, domain.ErrValidation) || !strings.Contains(err.Error(), "CXT_DOCUMENT_STORAGE=s3 needs PostgreSQL") {
		test.Fatal("s3 was configured over development storage", infrastructure, err)
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		test.Fatal("a refused configuration touched storage", err)
	}
}

func TestInfrastructureWithoutS3HasNoDocumentBodyStore(test *testing.T) {
	test.Setenv("CXT_DOCUMENT_STORAGE", "s3")
	infrastructure, err := OpenInfrastructure(context.Background(), InfrastructureConfig{DataDir: test.TempDir()})
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() { _ = infrastructure.Close() })
	if infrastructure.DocumentBodies != nil {
		test.Fatal("the environment, not the configuration, chose the document storage")
	}
}
