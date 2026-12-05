package objectstore

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func s3Settings(overrides map[string]string) func(string) (string, bool) {
	settings := map[string]string{
		EnvBucket:          "cxthub-documents",
		EnvRegion:          "us-east-1",
		EnvAccessKeyID:     "TESTKEYIDFORUNITTESTS",
		EnvSecretAccessKey: "fake/secret+access=key-for-tests",
	}
	for name, value := range overrides {
		settings[name] = value
	}
	return func(name string) (string, bool) {
		value, found := settings[name]
		return value, found
	}
}

func TestParseS3ConfigTakesTheMinimalSettings(test *testing.T) {
	config, err := ParseS3Config(s3Settings(nil))
	if err != nil {
		test.Fatal(err)
	}
	if config.Bucket != "cxthub-documents" || config.Region != "us-east-1" || config.Prefix != DefaultPrefix ||
		config.Endpoint != nil || config.SessionToken != "" {
		test.Fatalf("parsed %#v", config)
	}
	config, err = ParseS3Config(s3Settings(map[string]string{
		EnvPrefix: " prod/documents ", EnvEndpoint: "http://localhost:9000/", EnvSessionToken: "a-session-token-of-temporary-credentials",
		EnvRegion: "ap-southeast-1",
	}))
	if err != nil {
		test.Fatal(err)
	}
	if config.Prefix != "prod/documents" || config.Endpoint.String() != "http://localhost:9000" || config.Region != "ap-southeast-1" {
		test.Fatalf("parsed %#v", config)
	}
}

func TestParseS3ConfigNamesTheWrongSettingAndNeverItsValue(test *testing.T) {
	secret := "fake/secret+access=key-for-tests"
	for name, value := range map[string]string{
		EnvBucket:          "Cxthub.Documents",
		EnvRegion:          "Europe (Paris)",
		EnvPrefix:          "/documents/",
		EnvEndpoint:        "http://s3.example.com",
		EnvAccessKeyID:     "not a key id",
		EnvSecretAccessKey: "short",
		EnvSessionToken:    "has space inside it, which no token has",
	} {
		_, err := ParseS3Config(s3Settings(map[string]string{name: value}))
		if !errors.Is(err, domain.ErrValidation) || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), value) {
			test.Fatalf("%s=%q answered %v", name, value, err)
		}
		if strings.Contains(err.Error(), secret) {
			test.Fatalf("%s: the error carries the secret", name)
		}
	}
	for _, name := range []string{EnvBucket, EnvRegion, EnvAccessKeyID, EnvSecretAccessKey} {
		if _, err := ParseS3Config(s3Settings(map[string]string{name: " "})); err == nil || !strings.Contains(err.Error(), name) {
			test.Fatalf("missing %s answered %v", name, err)
		}
	}
}

func TestS3ConfigRefusesBucketsPrefixesAndEndpointsS3CannotServeSafely(test *testing.T) {
	for _, bucket := range []string{"ab", "a.b.c", "-documents", "documents-", "docu--ments", "xn--documents",
		"sthree-documents", "amzn-s3-demo-documents", "documents-s3alias", strings.Repeat("a", 64), "Documents"} {
		if _, err := ParseS3Config(s3Settings(map[string]string{EnvBucket: bucket})); err == nil {
			test.Fatalf("bucket %q was taken", bucket)
		}
	}
	for _, prefix := range []string{"/a", "a/", "a//b", "..", "a/../b", "A", "a b", "a/./b", "\u00e9", strings.Repeat("a", 129)} {
		if _, err := ParseS3Config(s3Settings(map[string]string{EnvPrefix: prefix})); err == nil {
			test.Fatalf("prefix %q was taken", prefix)
		}
	}
	for _, endpoint := range []string{"ftp://127.0.0.1", "http://10.0.0.1:9000", "https://user:pass@s3.example.com",
		"https://s3.example.com/path", "https://s3.example.com?query", "https://s3.example.com#fragment", "https://", "127.0.0.1:9000"} {
		if _, err := ParseS3Config(s3Settings(map[string]string{EnvEndpoint: endpoint})); err == nil {
			test.Fatalf("endpoint %q was taken", endpoint)
		}
	}
	for _, endpoint := range []string{"https://s3.example.com", "http://127.0.0.1:9000", "http://[::1]:9000", "https://minio.internal:9443"} {
		if _, err := ParseS3Config(s3Settings(map[string]string{EnvEndpoint: endpoint})); err != nil {
			test.Fatalf("endpoint %q was refused: %v", endpoint, err)
		}
	}
}

func TestS3ConfigNeverPrintsCredentials(test *testing.T) {
	config, err := ParseS3Config(s3Settings(map[string]string{EnvSessionToken: "a-session-token-of-temporary-credentials"}))
	if err != nil {
		test.Fatal(err)
	}
	store, err := NewS3(config, newFakeS3("", "us-east-1"))
	if err != nil {
		test.Fatal(err)
	}
	for _, printed := range []string{fmt.Sprint(config), fmt.Sprintf("%v %+v %#v %s", config, config, config, config), store.String()} {
		for _, credential := range []string{config.SecretAccessKey, config.SessionToken, config.AccessKeyID} {
			if strings.Contains(printed, credential) {
				test.Fatalf("%q prints a credential", printed)
			}
		}
		if !strings.Contains(printed, "s3://cxthub-documents/documents/ in us-east-1") {
			test.Fatalf("%q does not say where bodies go", printed)
		}
	}
	if _, err := NewS3(S3Config{}, nil); !errors.Is(err, domain.ErrValidation) {
		test.Fatal("a client was made without a configuration", err)
	}
}
