package objectstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

const (
	// s3Attempts bounds the tries of one call: the first and two retries,
	// for a lost connection, 409 (a conflicting conditional write still in
	// flight), 429 and 5xx (S3's SlowDown is a 503).
	s3Attempts = 3
	// s3RequestTimeout bounds one attempt, the body included. A body is at
	// most MaxDocumentBodyBytes and usually about 100 KiB.
	s3RequestTimeout = 60 * time.Second
	s3ErrorBodyBytes = 64 << 10
	// s3StorageClass is the class every body is written in: S3 moves an
	// object of 128 KiB or more that nobody reads to cheaper tiers by
	// itself, and reads it back from any of them at once and without a
	// retrieval fee. Smaller objects stay in the frequent tier.
	s3StorageClass = "INTELLIGENT_TIERING"
	// The key layout version: "<prefix>/v1/chunk/<2 hex digits>/<64 hex digits>".
	s3KeyLayout = "v1/chunk"
)

// S3 keeps the stored bodies of conversation document chunks in one bucket,
// under one prefix, one object per body, keyed by the chunk's content hash.
type S3 struct {
	config  S3Config
	client  *http.Client
	now     func() time.Time
	backoff func(attempt int) time.Duration
}

var _ outbound.DocumentBodyStore = (*S3)(nil)

// NewS3 returns the client for config. It sends nothing: a wrong bucket,
// policy or credential shows on the first call (cxt-admin
// document-storage-check makes those calls on purpose). A nil transport uses
// a copy of http.DefaultTransport.
func NewS3(config S3Config, transport http.RoundTripper) (*S3, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if transport == nil {
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.MaxIdleConnsPerHost = 16
		transport = base
	}
	return &S3{
		config: config,
		client: &http.Client{
			Transport: transport,
			Timeout:   s3RequestTimeout,
			// A redirect means a wrong region or endpoint; report it.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:     time.Now,
		backoff: func(attempt int) time.Duration { return time.Duration(100<<(2*attempt)) * time.Millisecond },
	}, nil
}

// String describes where the client keeps bodies, without credentials.
func (store *S3) String() string { return store.config.String() }

// ObjectKey is the key of the body of hash.
func (store *S3) ObjectKey(hash domain.ContentHash) (string, error) {
	if err := domain.ValidateContentHash(hash); err != nil {
		return "", err
	}
	digest := strings.TrimPrefix(string(hash), "sha256:")
	return store.config.Prefix + "/" + s3KeyLayout + "/" + digest[:2] + "/" + digest, nil
}

func (store *S3) objectURL(key string) *url.URL {
	if store.config.Endpoint == nil {
		path := "/" + key
		return &url.URL{Scheme: "https", Host: store.config.Bucket + ".s3." + store.config.Region + ".amazonaws.com",
			Path: path, RawPath: s3URIEncode(path, false)}
	}
	path := "/" + store.config.Bucket + "/" + key
	return &url.URL{Scheme: store.config.Endpoint.Scheme, Host: store.config.Endpoint.Host, Path: path, RawPath: s3URIEncode(path, false)}
}

// S3Error is a refusal from S3: the call, the HTTP status and S3's error
// code when the answer had one. It carries no key and no credential.
type S3Error struct {
	Operation string
	Status    int
	Code      string
}

func (refusal *S3Error) Error() string {
	if refusal.Code == "" {
		return fmt.Sprintf("s3 %s: HTTP %d", refusal.Operation, refusal.Status)
	}
	return fmt.Sprintf("s3 %s: HTTP %d %s", refusal.Operation, refusal.Status, refusal.Code)
}

type s3Call struct {
	operation string
	method    string
	key       string
	query     url.Values
	body      []byte
	headers   map[string]string
}

// send makes the call, retrying what can be retried, and returns the last
// answer for the caller to read and close.
func (store *S3) send(ctx context.Context, call s3Call) (*http.Response, error) {
	payload := sha256.Sum256(call.body)
	payloadSHA256 := hex.EncodeToString(payload[:])
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var body io.Reader = http.NoBody
		if call.body != nil {
			body = bytes.NewReader(call.body)
		}
		target := store.objectURL(call.key)
		if len(call.query) > 0 {
			target.RawQuery = canonicalS3Query(call.query)
		}
		request, err := http.NewRequestWithContext(ctx, call.method, target.String(), body)
		if err != nil {
			return nil, fmt.Errorf("s3 %s: %w", call.operation, err)
		}
		for name, value := range call.headers {
			request.Header.Set(name, value)
		}
		credentials := s3Credentials{accessKeyID: store.config.AccessKeyID, secretAccessKey: store.config.SecretAccessKey, sessionToken: store.config.SessionToken}
		if err := signS3Request(request, payloadSHA256, credentials, store.config.Region, store.now()); err != nil {
			return nil, err
		}
		response, err := store.client.Do(request)
		last := attempt+1 >= s3Attempts
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if last {
				return nil, fmt.Errorf("s3 %s: %w", call.operation, err)
			}
		} else if retryableS3Status(response.StatusCode) && !last {
			closeS3Body(response)
		} else {
			return response, nil
		}
		if err := sleepContext(ctx, store.backoff(attempt)); err != nil {
			return nil, err
		}
	}
}

func retryableS3Status(status int) bool {
	return status == http.StatusConflict || status == http.StatusTooManyRequests || status >= 500
}

func sleepContext(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func closeS3Body(response *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, s3ErrorBodyBytes))
	_ = response.Body.Close()
}

// refusal reads S3's error code from the answer and closes it.
func refusal(operation string, response *http.Response) error {
	defer closeS3Body(response)
	var answer struct {
		Code string `xml:"Code"`
	}
	raw, _ := io.ReadAll(io.LimitReader(response.Body, s3ErrorBodyBytes))
	if xml.Unmarshal(raw, &answer) != nil || !printableASCII(answer.Code, 1, 64) {
		answer.Code = ""
	}
	return &S3Error{Operation: operation, Status: response.StatusCode, Code: answer.Code}
}

// WriteDocumentBody stores the body once: the write is conditional
// (If-None-Match: *), so a body S3 already holds is never replaced. S3
// checks the SHA-256 it is sent against what it receives.
func (store *S3) WriteDocumentBody(ctx context.Context, hash domain.ContentHash, stored []byte) (domain.DocumentBodyRef, error) {
	ref, err := domain.NewDocumentBodyRef(hash, stored)
	if err != nil {
		return domain.DocumentBodyRef{}, err
	}
	key, err := store.ObjectKey(hash)
	if err != nil {
		return domain.DocumentBodyRef{}, err
	}
	response, err := store.send(ctx, s3Call{operation: "put", method: http.MethodPut, key: key, body: stored, headers: map[string]string{
		"Content-Type":          "application/octet-stream",
		"If-None-Match":         "*",
		"X-Amz-Storage-Class":   s3StorageClass,
		"X-Amz-Checksum-Sha256": base64.StdEncoding.EncodeToString(ref.SHA256[:]),
	}})
	if err != nil {
		return domain.DocumentBodyRef{}, err
	}
	switch response.StatusCode {
	case http.StatusOK:
		closeS3Body(response)
		return ref, nil
	case http.StatusPreconditionFailed:
		closeS3Body(response)
		existing, err := store.StatDocumentBody(ctx, hash)
		if err != nil {
			return domain.DocumentBodyRef{}, err
		}
		if !existing.Same(ref) {
			return existing, fmt.Errorf("%w: s3 holds another encoding of document body %s", domain.ErrConflict, hash)
		}
		return existing, nil
	}
	return domain.DocumentBodyRef{}, refusal("put", response)
}

// StatDocumentBody reads the length and the SHA-256 S3 keeps of the body.
func (store *S3) StatDocumentBody(ctx context.Context, hash domain.ContentHash) (domain.DocumentBodyRef, error) {
	key, err := store.ObjectKey(hash)
	if err != nil {
		return domain.DocumentBodyRef{}, err
	}
	response, err := store.send(ctx, s3Call{operation: "head", method: http.MethodHead, key: key,
		headers: map[string]string{"X-Amz-Checksum-Mode": "ENABLED"}})
	if err != nil {
		return domain.DocumentBodyRef{}, err
	}
	switch response.StatusCode {
	case http.StatusOK:
		closeS3Body(response)
	case http.StatusNotFound:
		closeS3Body(response)
		return domain.DocumentBodyRef{}, domain.ErrNotFound
	default:
		return domain.DocumentBodyRef{}, refusal("head", response)
	}
	length := response.ContentLength
	if header := response.Header.Get("Content-Length"); header != "" {
		if length, err = strconv.ParseInt(header, 10, 64); err != nil {
			length = -1
		}
	}
	if length < 0 {
		return domain.DocumentBodyRef{}, fmt.Errorf("%w: s3 named no length for document body %s", domain.ErrIntegrity, hash)
	}
	sum, found, err := s3Checksum(response.Header)
	if err != nil || !found {
		return domain.DocumentBodyRef{}, fmt.Errorf("%w: s3 keeps no SHA-256 of document body %s", domain.ErrIntegrity, hash)
	}
	ref := domain.DocumentBodyRef{Hash: hash, Bytes: length, SHA256: sum}
	if err := ref.Validate(); err != nil {
		return domain.DocumentBodyRef{}, fmt.Errorf("%w: s3 describes document body %s out of bounds", domain.ErrIntegrity, hash)
	}
	return ref, nil
}

// ReadDocumentBody reads the body and checks it against ref and against the
// SHA-256 S3 keeps of it.
func (store *S3) ReadDocumentBody(ctx context.Context, ref domain.DocumentBodyRef, limit int64) ([]byte, error) {
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("%w: a document body read needs a positive limit", domain.ErrValidation)
	}
	limit = min(limit, domain.MaxDocumentBodyBytes)
	if ref.Bytes > limit {
		return nil, domain.ErrDocumentResourceLimit
	}
	key, err := store.ObjectKey(ref.Hash)
	if err != nil {
		return nil, err
	}
	response, err := store.send(ctx, s3Call{operation: "get", method: http.MethodGet, key: key,
		headers: map[string]string{"X-Amz-Checksum-Mode": "ENABLED"}})
	if err != nil {
		return nil, err
	}
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		closeS3Body(response)
		return nil, domain.ErrNotFound
	default:
		return nil, refusal("get", response)
	}
	defer func() { _ = response.Body.Close() }()
	if response.ContentLength > limit {
		return nil, domain.ErrDocumentResourceLimit
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("s3 get: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, domain.ErrDocumentResourceLimit
	}
	if sum, found, err := s3Checksum(response.Header); err != nil {
		return nil, fmt.Errorf("%w: s3 sent an unreadable SHA-256 for document body %s", domain.ErrIntegrity, ref.Hash)
	} else if found && sum != sha256.Sum256(body) {
		return nil, fmt.Errorf("%w: s3 sent document body %s that does not match the SHA-256 it keeps", domain.ErrIntegrity, ref.Hash)
	}
	if err := ref.Check(body); err != nil {
		return nil, err
	}
	return body, nil
}

// DeleteDocumentBody removes the body. With bucket versioning on, S3 keeps
// the removed body as a noncurrent version until the bucket's lifecycle rule
// expires it; the server cannot remove a version itself.
func (store *S3) DeleteDocumentBody(ctx context.Context, hash domain.ContentHash) error {
	key, err := store.ObjectKey(hash)
	if err != nil {
		return err
	}
	response, err := store.send(ctx, s3Call{operation: "delete", method: http.MethodDelete, key: key})
	if err != nil {
		return err
	}
	switch response.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		closeS3Body(response)
		return nil
	}
	return refusal("delete", response)
}

// S3Properties is what the bucket's set-up shows on one stored body: its
// storage class, its server-side encryption, and whether the bucket keeps
// versions of it. cxt-admin document-storage-check reports them.
type S3Properties struct {
	StorageClass string `json:"storage_class"`
	Encryption   string `json:"encryption"`
	Versioned    bool   `json:"versioned"`
}

// Properties reads the S3Properties of the body kept under hash.
func (store *S3) Properties(ctx context.Context, hash domain.ContentHash) (S3Properties, error) {
	key, err := store.ObjectKey(hash)
	if err != nil {
		return S3Properties{}, err
	}
	response, err := store.send(ctx, s3Call{operation: "head", method: http.MethodHead, key: key})
	if err != nil {
		return S3Properties{}, err
	}
	switch response.StatusCode {
	case http.StatusOK:
		closeS3Body(response)
	case http.StatusNotFound:
		closeS3Body(response)
		return S3Properties{}, domain.ErrNotFound
	default:
		return S3Properties{}, refusal("head", response)
	}
	// S3 names no class for STANDARD, and names the version "null" in a
	// bucket whose versioning was never turned on.
	properties := S3Properties{StorageClass: response.Header.Get("X-Amz-Storage-Class"),
		Encryption: response.Header.Get("X-Amz-Server-Side-Encryption")}
	if properties.StorageClass == "" {
		properties.StorageClass = "STANDARD"
	}
	version := response.Header.Get("X-Amz-Version-Id")
	properties.Versioned = version != "" && version != "null"
	return properties, nil
}

// s3Checksum reads the whole-object SHA-256 S3 returns with
// x-amz-checksum-mode: ENABLED. found is false when the answer has none.
func s3Checksum(header http.Header) (sum [sha256.Size]byte, found bool, err error) {
	value := header.Get("X-Amz-Checksum-Sha256")
	if value == "" {
		return sum, false, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(decoded) != sha256.Size {
		return sum, true, errors.New("malformed SHA-256 checksum")
	}
	copy(sum[:], decoded)
	return sum, true, nil
}

// S3Listed is one object a listing of the server's key layout found. Hash is
// empty for a key outside the layout.
type S3Listed struct {
	Key   string
	Hash  domain.ContentHash
	Bytes int64
}

// s3ListPage bounds one listing call; S3 answers at most 1000 keys.
const s3ListPage = 1000

// ListDocumentBodies lists, in key order, at most limit objects under the
// server's key layout whose key sorts after cursor (from the first when
// cursor is empty). next is the cursor of the following page, or empty when
// the listing is complete. It needs s3:ListBucket on the prefix; cxt-admin
// document-orphans uses it.
func (store *S3) ListDocumentBodies(ctx context.Context, cursor string, limit int) (listed []S3Listed, next string, err error) {
	if limit <= 0 {
		return nil, "", fmt.Errorf("%w: a listing needs a positive limit", domain.ErrValidation)
	}
	layout := store.config.Prefix + "/" + s3KeyLayout + "/"
	if cursor != "" && !strings.HasPrefix(cursor, layout) {
		return nil, "", fmt.Errorf("%w: a listing cursor is a key of the layout", domain.ErrValidation)
	}
	query := url.Values{"list-type": {"2"}, "prefix": {layout}, "max-keys": {strconv.Itoa(min(s3ListPage, limit))}}
	if cursor != "" {
		query.Set("start-after", cursor)
	}
	response, err := store.send(ctx, s3Call{operation: "list", method: http.MethodGet, key: "", query: query})
	if err != nil {
		return nil, "", err
	}
	if response.StatusCode != http.StatusOK {
		return nil, "", refusal("list", response)
	}
	var page struct {
		Truncated bool `xml:"IsTruncated"`
		Contents  []struct {
			Key  string `xml:"Key"`
			Size int64  `xml:"Size"`
		} `xml:"Contents"`
	}
	decodeErr := xml.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&page)
	closeS3Body(response)
	if decodeErr != nil {
		return nil, "", fmt.Errorf("s3 list: %w", decodeErr)
	}
	last := cursor
	for _, object := range page.Contents {
		if object.Key <= last || !strings.HasPrefix(object.Key, layout) {
			return nil, "", errors.New("s3 list: keys out of order or outside the prefix")
		}
		last = object.Key
		entry := S3Listed{Key: object.Key, Bytes: object.Size}
		if digest := strings.TrimPrefix(object.Key, layout); len(digest) == 67 && digest[2] == '/' && digest[:2] == digest[3:5] {
			hash := domain.ContentHash("sha256:" + digest[3:])
			if domain.ValidateContentHash(hash) == nil {
				entry.Hash = hash
			}
		}
		listed = append(listed, entry)
	}
	if page.Truncated && len(page.Contents) > 0 {
		next = last
	}
	return listed, next, nil
}
