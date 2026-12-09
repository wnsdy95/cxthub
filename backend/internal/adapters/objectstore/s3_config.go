// Package objectstore keeps the stored bodies of conversation document chunks
// in an S3 bucket.
//
// It speaks the S3 calls it needs (PutObject, HeadObject, GetObject and
// DeleteObject on one key at a time, with bodies held in memory, and
// ListObjectsV2 under its key layout for the orphan check) and signs
// them with AWS Signature Version 4 itself, so the server takes no AWS SDK
// dependency. It reads only the credentials it is given, never the ambient
// AWS configuration of the machine it runs on.
package objectstore

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

// The settings S3Config is read from. Credentials are named for this server
// alone, so that a developer's or a platform's AWS credentials are never
// picked up by accident.
const (
	EnvBucket          = "CXT_DOCUMENT_S3_BUCKET"
	EnvRegion          = "CXT_DOCUMENT_S3_REGION"
	EnvPrefix          = "CXT_DOCUMENT_S3_PREFIX"
	EnvEndpoint        = "CXT_DOCUMENT_S3_ENDPOINT"
	EnvAccessKeyID     = "CXT_DOCUMENT_S3_ACCESS_KEY_ID"
	EnvSecretAccessKey = "CXT_DOCUMENT_S3_SECRET_ACCESS_KEY"
	EnvSessionToken    = "CXT_DOCUMENT_S3_SESSION_TOKEN"
)

// DefaultPrefix is the key prefix when CXT_DOCUMENT_S3_PREFIX is unset.
const DefaultPrefix = "documents"

var (
	// Lowercase letters, digits and hyphens: no dots, so that the
	// virtual-hosted name stays valid under the bucket wildcard certificate.
	s3BucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
	s3Region     = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]{1,2}$`)
	s3PrefixPart = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	s3AccessKey  = regexp.MustCompile(`^[A-Z0-9]{16,128}$`)
)

// S3Config is where and as whom the server keeps document bodies in S3.
type S3Config struct {
	Bucket string
	Region string
	// Prefix starts every key the server writes; the IAM policy grants
	// exactly "<Prefix>/*".
	Prefix string
	// Endpoint replaces the AWS endpoint, for an S3-compatible server in
	// development. With it, keys are addressed path-style. Nil uses
	// https://<Bucket>.s3.<Region>.amazonaws.com.
	Endpoint        *url.URL
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// ParseS3Config reads the CXT_DOCUMENT_S3_* settings through lookup (for
// example os.LookupEnv). An error names the setting that is wrong and never
// the value given for it.
func ParseS3Config(lookup func(string) (string, bool)) (S3Config, error) {
	get := func(name string) string {
		value, _ := lookup(name)
		return strings.TrimSpace(value)
	}
	config := S3Config{
		Bucket:          get(EnvBucket),
		Region:          get(EnvRegion),
		Prefix:          get(EnvPrefix),
		AccessKeyID:     get(EnvAccessKeyID),
		SecretAccessKey: get(EnvSecretAccessKey),
		SessionToken:    get(EnvSessionToken),
	}
	if config.Prefix == "" {
		config.Prefix = DefaultPrefix
	}
	if endpoint := get(EnvEndpoint); endpoint != "" {
		parsed, err := parseS3Endpoint(endpoint)
		if err != nil {
			return S3Config{}, err
		}
		config.Endpoint = parsed
	}
	if err := config.Validate(); err != nil {
		return S3Config{}, err
	}
	return config, nil
}

func invalidS3Setting(name, rule string) error {
	return fmt.Errorf("%w: %s %s", domain.ErrValidation, name, rule)
}

// Validate checks every field. Like ParseS3Config, it names a wrong setting
// and never its value.
func (config S3Config) Validate() error {
	if !s3BucketName.MatchString(config.Bucket) || strings.Contains(config.Bucket, "--") ||
		strings.HasPrefix(config.Bucket, "xn--") || strings.HasPrefix(config.Bucket, "sthree-") ||
		strings.HasPrefix(config.Bucket, "amzn-s3-demo-") || strings.HasSuffix(config.Bucket, "-s3alias") {
		return invalidS3Setting(EnvBucket, "must be an S3 bucket name of 3 to 63 lowercase letters, digits and single hyphens, without dots")
	}
	if !s3Region.MatchString(config.Region) {
		return invalidS3Setting(EnvRegion, "must be an AWS Region code such as us-east-1")
	}
	if err := validateS3Prefix(config.Prefix); err != nil {
		return err
	}
	if config.Endpoint != nil {
		if _, err := parseS3Endpoint(config.Endpoint.String()); err != nil {
			return err
		}
	}
	if !s3AccessKey.MatchString(config.AccessKeyID) {
		return invalidS3Setting(EnvAccessKeyID, "is required with CXT_DOCUMENT_STORAGE=s3 and must be an AWS access key ID")
	}
	if !printableASCII(config.SecretAccessKey, 16, 128) {
		return invalidS3Setting(EnvSecretAccessKey, "is required with CXT_DOCUMENT_STORAGE=s3 and must be an AWS secret access key")
	}
	if config.SessionToken != "" && !printableASCII(config.SessionToken, 16, 4096) {
		return invalidS3Setting(EnvSessionToken, "must be an AWS session token when set")
	}
	return nil
}

func validateS3Prefix(prefix string) error {
	if len(prefix) == 0 || len(prefix) > 128 {
		return invalidS3Setting(EnvPrefix, "must hold 1 to 128 characters")
	}
	for _, part := range strings.Split(prefix, "/") {
		if !s3PrefixPart.MatchString(part) || strings.Trim(part, ".") == "" {
			return invalidS3Setting(EnvPrefix, "must be lowercase letters, digits, '.', '_' and '-' in parts separated by single slashes, without a slash at either end")
		}
	}
	return nil
}

// printableASCII reports whether value holds least to most printable ASCII
// characters other than the space.
func printableASCII(value string, least, most int) bool {
	if len(value) < least || len(value) > most {
		return false
	}
	for index := 0; index < len(value); index++ {
		if value[index] <= ' ' || value[index] > '~' {
			return false
		}
	}
	return true
}

// parseS3Endpoint takes an origin: HTTPS, or HTTP for a loopback address
// only, without credentials, path, query or fragment.
func parseS3Endpoint(value string) (*url.URL, error) {
	refuse := invalidS3Setting(EnvEndpoint, "must be an https origin (http only on a loopback address) without credentials, path, query or fragment")
	parsed, err := url.Parse(strings.TrimRight(value, "/"))
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil || parsed.Path != "" ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != "" {
		return nil, refuse
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		host := parsed.Hostname()
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return nil, refuse
		}
	default:
		return nil, refuse
	}
	return &url.URL{Scheme: parsed.Scheme, Host: parsed.Host}, nil
}

// String describes where bodies go, for a log line. It never includes a
// credential.
func (config S3Config) String() string {
	where := "s3://" + config.Bucket + "/" + config.Prefix + "/ in " + config.Region
	if config.Endpoint != nil {
		where += " at " + config.Endpoint.String()
	}
	return where
}

// GoString keeps credentials out of %#v as well.
func (config S3Config) GoString() string { return "objectstore.S3Config{" + config.String() + "}" }
