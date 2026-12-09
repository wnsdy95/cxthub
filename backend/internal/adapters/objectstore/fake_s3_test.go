package objectstore

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// fakeS3 answers the four S3 calls the client makes, in process: it is an
// http.RoundTripper that hands each request to its handler, so no test opens
// a socket. It checks each request's signature with the secret it shares
// with the client, the payload hash and the checksum, as S3 would.
type fakeS3 struct {
	mu        sync.Mutex
	secret    string
	region    string
	objects   map[string]fakeObject
	failNext  []int
	requests  []string
	lastHost  string
	lastClass string
}

type fakeObject struct {
	body     []byte
	checksum string
	class    string
	version  int
}

func newFakeS3(secret, region string) *fakeS3 {
	return &fakeS3{secret: secret, region: region, objects: map[string]fakeObject{}}
}

func (fake *fakeS3) RoundTrip(request *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	fake.ServeHTTP(recorder, request)
	response := recorder.Result()
	response.Request = request
	if request.Method == http.MethodHead {
		response.Body = http.NoBody
	}
	return response, nil
}

func s3Fault(writer http.ResponseWriter, status int, code string) {
	writer.Header().Set("Content-Type", "application/xml")
	writer.WriteHeader(status)
	fmt.Fprintf(writer, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<Error><Code>%s</Code><Message>fake</Message></Error>", code)
}

func (fake *fakeS3) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.requests = append(fake.requests, request.Method+" "+request.URL.EscapedPath())
	fake.lastHost = request.Host
	body, err := io.ReadAll(request.Body)
	if err != nil {
		s3Fault(writer, http.StatusBadRequest, "IncompleteBody")
		return
	}
	if len(fake.failNext) > 0 {
		status := fake.failNext[0]
		fake.failNext = fake.failNext[1:]
		s3Fault(writer, status, map[int]string{503: "SlowDown", 500: "InternalError", 403: "AccessDenied", 409: "ConditionalRequestConflict"}[status])
		return
	}
	if !fake.signedCorrectly(request, body) {
		s3Fault(writer, http.StatusForbidden, "SignatureDoesNotMatch")
		return
	}
	key := request.URL.Path
	if request.Method == http.MethodGet && request.URL.Query().Get("list-type") == "2" {
		fake.list(writer, request)
		return
	}
	switch request.Method {
	case http.MethodPut:
		sum := sha256.Sum256(body)
		checksum := base64.StdEncoding.EncodeToString(sum[:])
		if request.Header.Get("X-Amz-Checksum-Sha256") != checksum {
			s3Fault(writer, http.StatusBadRequest, "BadDigest")
			return
		}
		if _, exists := fake.objects[key]; exists && request.Header.Get("If-None-Match") == "*" {
			s3Fault(writer, http.StatusPreconditionFailed, "PreconditionFailed")
			return
		}
		fake.lastClass = request.Header.Get("X-Amz-Storage-Class")
		fake.objects[key] = fakeObject{body: append([]byte(nil), body...), checksum: checksum, class: fake.lastClass, version: len(fake.requests)}
		writer.WriteHeader(http.StatusOK)
	case http.MethodHead, http.MethodGet:
		object, exists := fake.objects[key]
		if !exists {
			if request.Method == http.MethodHead {
				writer.WriteHeader(http.StatusNotFound)
				return
			}
			s3Fault(writer, http.StatusNotFound, "NoSuchKey")
			return
		}
		if request.Header.Get("X-Amz-Checksum-Mode") == "ENABLED" && object.checksum != "" {
			writer.Header().Set("X-Amz-Checksum-Sha256", object.checksum)
			writer.Header().Set("X-Amz-Checksum-Type", "FULL_OBJECT")
		}
		if object.class != "" && object.class != "STANDARD" {
			writer.Header().Set("X-Amz-Storage-Class", object.class)
		}
		writer.Header().Set("X-Amz-Server-Side-Encryption", "AES256")
		writer.Header().Set("X-Amz-Version-Id", fmt.Sprint("v", object.version))
		writer.Header().Set("Content-Length", fmt.Sprint(len(object.body)))
		writer.WriteHeader(http.StatusOK)
		if request.Method == http.MethodGet {
			_, _ = writer.Write(object.body)
		}
	case http.MethodDelete:
		delete(fake.objects, key)
		writer.WriteHeader(http.StatusNoContent)
	default:
		s3Fault(writer, http.StatusMethodNotAllowed, "MethodNotAllowed")
	}
}

// signedCorrectly signs the request again as received and compares.
func (fake *fakeS3) signedCorrectly(request *http.Request, body []byte) bool {
	sum := sha256.Sum256(body)
	payload := hex.EncodeToString(sum[:])
	if request.Header.Get("X-Amz-Content-Sha256") != payload {
		return false
	}
	stamp, err := time.Parse(amzDateLayout, request.Header.Get("X-Amz-Date"))
	if err != nil {
		return false
	}
	authorization := request.Header.Get("Authorization")
	_, credential, _ := strings.Cut(authorization, "Credential=")
	keyID, _, _ := strings.Cut(credential, "/")
	again := request.Clone(request.Context())
	again.Header.Del("Authorization")
	if err := signS3Request(again, payload, s3Credentials{accessKeyID: keyID, secretAccessKey: fake.secret,
		sessionToken: request.Header.Get("X-Amz-Security-Token")}, fake.region, stamp); err != nil {
		return false
	}
	return again.Header.Get("Authorization") == authorization
}

func (fake *fakeS3) object(key string) (fakeObject, bool) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	object, found := fake.objects[key]
	return object, found
}

func (fake *fakeS3) put(key string, object fakeObject) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.objects[key] = object
}

func (fake *fakeS3) fail(statuses ...int) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.failNext = append(fake.failNext, statuses...)
}

func (fake *fakeS3) calls() []string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]string(nil), fake.requests...)
}

// list answers ListObjectsV2, virtual-hosted or path-style: the keys under prefix
// after start-after, at most max-keys of them.
func (fake *fakeS3) list(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	bucket := "/"
	if !strings.HasSuffix(request.Host, ".amazonaws.com") {
		bucket = "/" + strings.Split(strings.TrimPrefix(request.URL.Path, "/"), "/")[0] + "/"
	}
	prefix, after := bucket+query.Get("prefix"), ""
	if value := query.Get("start-after"); value != "" {
		after = bucket + value
	}
	limit, err := strconv.Atoi(query.Get("max-keys"))
	if err != nil || limit <= 0 {
		limit = 1000
	}
	var keys []string
	for key := range fake.objects {
		if strings.HasPrefix(key, prefix) && key > after {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	truncated := len(keys) > limit
	if truncated {
		keys = keys[:limit]
	}
	var out strings.Builder
	fmt.Fprintf(&out, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<ListBucketResult><IsTruncated>%t</IsTruncated>", truncated)
	for _, key := range keys {
		fmt.Fprintf(&out, "<Contents><Key>%s</Key><Size>%d</Size></Contents>", strings.TrimPrefix(key, bucket), len(fake.objects[key].body))
	}
	out.WriteString("</ListBucketResult>")
	writer.Header().Set("Content-Type", "application/xml")
	writer.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(writer, out.String())
}
