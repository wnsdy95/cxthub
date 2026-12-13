package serverruntime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestDocumentMoverIsOffUnlessTurnedOnWithS3(test *testing.T) {
	setS3Environment(test)
	for _, configured := range []string{"", "off", " off "} {
		test.Setenv("CXT_DOCUMENT_MOVER", configured)
		for _, storage := range []string{"", "postgres", "s3"} {
			test.Setenv("CXT_DOCUMENT_STORAGE", storage)
			if config, err := DocumentStorageFromEnvironment(); err != nil || config.Mover {
				test.Fatalf("CXT_DOCUMENT_MOVER=%q with %q: %#v %v", configured, storage, config, err)
			}
		}
	}
	test.Setenv("CXT_DOCUMENT_MOVER", "on")
	test.Setenv("CXT_DOCUMENT_STORAGE", "s3")
	if config, err := DocumentStorageFromEnvironment(); err != nil || !config.Mover {
		test.Fatal("the mover was not turned on", config, err)
	}
	for _, storage := range []string{"", "postgres"} {
		test.Setenv("CXT_DOCUMENT_STORAGE", storage)
		if _, err := DocumentStorageFromEnvironment(); !errors.Is(err, domain.ErrValidation) || !strings.Contains(err.Error(), "CXT_DOCUMENT_MOVER=on needs CXT_DOCUMENT_STORAGE=s3") {
			test.Fatal("the mover was turned on without s3", storage, err)
		}
	}
	test.Setenv("CXT_DOCUMENT_STORAGE", "s3")
	for _, configured := range []string{"ON", "true", "1", "yes"} {
		test.Setenv("CXT_DOCUMENT_MOVER", configured)
		if _, err := DocumentStorageFromEnvironment(); !errors.Is(err, domain.ErrValidation) || !strings.Contains(err.Error(), "CXT_DOCUMENT_MOVER must be on or off") {
			test.Fatal("an unknown mover value was taken", configured, err)
		}
	}
}

// CXT_DOCUMENT_MOVER_COLD_DAYS sets how recent a session keeps its chunks:
// 30 days unset, 0 keeps none, up to ten years; it is checked with the mover
// off too, and a wrong value names the setting.
func TestDocumentMoverColdDays(test *testing.T) {
	setS3Environment(test)
	test.Setenv("CXT_DOCUMENT_STORAGE", "s3")
	for _, mover := range []string{"off", "on"} {
		test.Setenv("CXT_DOCUMENT_MOVER", mover)
		for configured, want := range map[string]time.Duration{"": 30 * 24 * time.Hour, " ": 30 * 24 * time.Hour, "7": 7 * 24 * time.Hour, " 30 ": 30 * 24 * time.Hour, "0": 0, "3650": 3650 * 24 * time.Hour} {
			test.Setenv("CXT_DOCUMENT_MOVER_COLD_DAYS", configured)
			if config, err := DocumentStorageFromEnvironment(); err != nil || config.ColdAge != want {
				test.Fatalf("mover %s, CXT_DOCUMENT_MOVER_COLD_DAYS=%q: %v %v, want %v", mover, configured, config.ColdAge, err, want)
			}
		}
		for _, configured := range []string{"-1", "3651", "30d", "1.5", "thirty", "0x10"} {
			test.Setenv("CXT_DOCUMENT_MOVER_COLD_DAYS", configured)
			if _, err := DocumentStorageFromEnvironment(); !errors.Is(err, domain.ErrValidation) ||
				!strings.Contains(err.Error(), "CXT_DOCUMENT_MOVER_COLD_DAYS must be a whole number of days from 0 to 3650") || strings.Contains(err.Error(), configured) {
				test.Fatalf("mover %s took CXT_DOCUMENT_MOVER_COLD_DAYS=%q: %v", mover, configured, err)
			}
		}
	}
}

func TestWorkerRunsNoDocumentBodyLoopWithoutS3(test *testing.T) {
	infrastructure, err := OpenInfrastructure(context.Background(), InfrastructureConfig{DataDir: test.TempDir()})
	if err != nil {
		test.Fatal(err)
	}
	test.Cleanup(func() { _ = infrastructure.Close() })
	if bindings := documentBodyBindings(infrastructure); len(bindings) != 0 {
		test.Fatal("loops for moved bodies run without an object store", len(bindings))
	}
	if bindings := documentBodyBindings(nil); len(bindings) != 0 {
		test.Fatal("loops run without infrastructure")
	}
}
