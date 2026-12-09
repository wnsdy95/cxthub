package objectstore

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

const testSecret = "fake/secret+access=key-for-tests"

func testS3(test *testing.T, endpoint string) (*S3, *fakeS3) {
	test.Helper()
	config := S3Config{Bucket: "cxthub-documents-test", Region: "us-east-1", Prefix: "documents",
		AccessKeyID: "TESTKEYIDFORUNITTESTS", SecretAccessKey: testSecret}
	if endpoint != "" {
		parsed, err := url.Parse(endpoint)
		if err != nil {
			test.Fatal(err)
		}
		config.Endpoint = parsed
	}
	fake := newFakeS3(testSecret, "us-east-1")
	store, err := NewS3(config, fake)
	if err != nil {
		test.Fatal(err)
	}
	store.backoff = func(int) time.Duration { return 0 }
	store.now = func() time.Time { return time.Date(2026, time.December, 5, 1, 2, 3, 0, time.UTC) }
	return store, fake
}

func testBody(text string) (domain.ContentHash, []byte) {
	return domain.HashContent([]byte("canonical " + text)), []byte("\x28\xb5\x2f\xfd stored " + text)
}

func TestS3KeepsABodyByItsContentHash(test *testing.T) {
	store, fake := testS3(test, "")
	ctx := context.Background()
	hash, stored := testBody("one")
	key, err := store.ObjectKey(hash)
	if err != nil {
		test.Fatal(err)
	}
	digest := strings.TrimPrefix(string(hash), "sha256:")
	if key != "documents/v1/chunk/"+digest[:2]+"/"+digest {
		test.Fatalf("key %q does not follow the v1 layout", key)
	}
	if _, err := store.StatDocumentBody(ctx, hash); !errors.Is(err, domain.ErrNotFound) {
		test.Fatal("a body was found before it was written", err)
	}
	ref, err := store.WriteDocumentBody(ctx, hash, stored)
	if err != nil {
		test.Fatal(err)
	}
	want, _ := domain.NewDocumentBodyRef(hash, stored)
	if !ref.Same(want) {
		test.Fatalf("write answered %+v, want %+v", ref, want)
	}
	if fake.lastHost != "cxthub-documents-test.s3.us-east-1.amazonaws.com" || fake.lastClass != "INTELLIGENT_TIERING" {
		test.Fatalf("the body went to %q in class %q", fake.lastHost, fake.lastClass)
	}
	if object, found := fake.object("/" + key); !found || string(object.body) != string(stored) {
		test.Fatal("the body was not stored under its key")
	}
	again, err := store.WriteDocumentBody(ctx, hash, append([]byte(nil), stored...))
	if err != nil || !again.Same(ref) {
		test.Fatal("writing the same body again was not answered as stored", again, err)
	}
	stat, err := store.StatDocumentBody(ctx, hash)
	if err != nil || !stat.Same(ref) {
		test.Fatal("stat does not describe the stored body", stat, err)
	}
	properties, err := store.Properties(ctx, hash)
	if err != nil || properties != (S3Properties{StorageClass: "INTELLIGENT_TIERING", Encryption: "AES256", Versioned: true}) {
		test.Fatal("the bucket's set-up was not read", properties, err)
	}
	read, err := store.ReadDocumentBody(ctx, ref, 1<<20)
	if err != nil || string(read) != string(stored) {
		test.Fatal("the stored body did not read back", err)
	}
	if err := store.DeleteDocumentBody(ctx, hash); err != nil {
		test.Fatal(err)
	}
	if _, err := store.StatDocumentBody(ctx, hash); !errors.Is(err, domain.ErrNotFound) {
		test.Fatal("a deleted body is still described", err)
	}
	if _, err := store.Properties(ctx, hash); !errors.Is(err, domain.ErrNotFound) {
		test.Fatal("a deleted body still has properties", err)
	}
	if _, err := store.ReadDocumentBody(ctx, ref, 1<<20); !errors.Is(err, domain.ErrNotFound) {
		test.Fatal("a deleted body still reads", err)
	}
	if err := store.DeleteDocumentBody(ctx, hash); err != nil {
		test.Fatal("deleting an absent body failed", err)
	}
	for _, call := range fake.calls() {
		if strings.Contains(call, testSecret) {
			test.Fatal("the secret appeared in a request line")
		}
	}
}

func TestS3NeverReplacesAStoredBody(test *testing.T) {
	store, fake := testS3(test, "")
	ctx := context.Background()
	hash, stored := testBody("two")
	key, _ := store.ObjectKey(hash)
	other := []byte("another encoding of the same chunk")
	otherRef, _ := domain.NewDocumentBodyRef(hash, other)
	if _, err := store.WriteDocumentBody(ctx, hash, other); err != nil {
		test.Fatal(err)
	}
	got, err := store.WriteDocumentBody(ctx, hash, stored)
	if !errors.Is(err, domain.ErrConflict) || !got.Same(otherRef) {
		test.Fatalf("a second encoding answered %+v, %v; want the stored one and a conflict", got, err)
	}
	if object, _ := fake.object("/" + key); string(object.body) != string(other) {
		test.Fatal("the stored body was replaced")
	}
}

func TestS3RefusesBodiesThatAreNotTheReferencedOnes(test *testing.T) {
	store, fake := testS3(test, "")
	ctx := context.Background()
	hash, stored := testBody("three")
	key, _ := store.ObjectKey(hash)
	ref, err := store.WriteDocumentBody(ctx, hash, stored)
	if err != nil {
		test.Fatal(err)
	}
	object, _ := fake.object("/" + key)
	changed := append([]byte(nil), object.body...)
	changed[len(changed)-1] ^= 1
	// Bytes that changed under the checksum S3 keeps.
	fake.put("/"+key, fakeObject{body: changed, checksum: object.checksum})
	if _, err := store.ReadDocumentBody(ctx, ref, 1<<20); !errors.Is(err, domain.ErrIntegrity) {
		test.Fatal("bytes that do not match S3's checksum were returned", err)
	}
	// Another object, consistent in itself, where the reference names this one.
	otherRef, _ := domain.NewDocumentBodyRef(hash, changed)
	fake.put("/"+key, fakeObject{body: changed, checksum: encodeChecksum(otherRef)})
	if _, err := store.ReadDocumentBody(ctx, ref, 1<<20); !errors.Is(err, domain.ErrIntegrity) {
		test.Fatal("an object other than the referenced one was returned", err)
	}
	// An object S3 keeps no checksum of can be read but not described.
	fake.put("/"+key, fakeObject{body: stored})
	if body, err := store.ReadDocumentBody(ctx, ref, 1<<20); err != nil || string(body) != string(stored) {
		test.Fatal("a matching body without a checksum was refused", err)
	}
	if _, err := store.StatDocumentBody(ctx, hash); !errors.Is(err, domain.ErrIntegrity) {
		test.Fatal("a body without a checksum was described", err)
	}
	if _, err := store.ReadDocumentBody(ctx, ref, ref.Bytes-1); !errors.Is(err, domain.ErrDocumentResourceLimit) {
		test.Fatal("a body above the limit was read", err)
	}
	if _, err := store.ReadDocumentBody(ctx, ref, 0); !errors.Is(err, domain.ErrValidation) {
		test.Fatal("a read without a limit was made", err)
	}
	if _, err := store.ReadDocumentBody(ctx, domain.DocumentBodyRef{Hash: hash}, 1<<20); err == nil {
		test.Fatal("a reference without its digest was read")
	}
	if _, err := store.WriteDocumentBody(ctx, "sha256:bad", stored); err == nil {
		test.Fatal("a body was written under an invalid hash")
	}
}

func encodeChecksum(ref domain.DocumentBodyRef) string {
	return base64.StdEncoding.EncodeToString(ref.SHA256[:])
}

func TestS3RetriesWhatS3AsksToRetryAndNothingElse(test *testing.T) {
	store, fake := testS3(test, "")
	ctx := context.Background()
	hash, stored := testBody("four")
	fake.fail(503, 500)
	if _, err := store.WriteDocumentBody(ctx, hash, stored); err != nil {
		test.Fatal("two transient failures were not retried", err)
	}
	fake.fail(503, 503, 503)
	_, err := store.StatDocumentBody(ctx, hash)
	var refusal *S3Error
	if !errors.As(err, &refusal) || refusal.Status != 503 || refusal.Code != "" || refusal.Operation != "head" {
		test.Fatalf("three failures answered %v", err)
	}
	fake.fail(403)
	before := len(fake.calls())
	_, err = store.ReadDocumentBody(ctx, domain.DocumentBodyRef{Hash: hash, Bytes: int64(len(stored)), SHA256: mustRef(hash, stored).SHA256}, 1<<20)
	if !errors.As(err, &refusal) || refusal.Status != 403 || refusal.Code != "AccessDenied" || errors.Is(err, domain.ErrNotFound) {
		test.Fatalf("access denied answered %v", err)
	}
	if len(fake.calls()) != before+1 {
		test.Fatal("a refusal was retried")
	}
	if strings.Contains(err.Error(), string(hash)) || strings.Contains(err.Error(), testSecret) {
		test.Fatalf("error %q names the key or the secret", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.WriteDocumentBody(cancelled, hash, stored); !errors.Is(err, context.Canceled) {
		test.Fatal("a cancelled write was sent", err)
	}
}

func mustRef(hash domain.ContentHash, stored []byte) domain.DocumentBodyRef {
	ref, err := domain.NewDocumentBodyRef(hash, stored)
	if err != nil {
		panic(err)
	}
	return ref
}

func TestS3AddressesACustomEndpointByPath(test *testing.T) {
	store, fake := testS3(test, "http://127.0.0.1:9000")
	ctx := context.Background()
	hash, stored := testBody("five")
	if _, err := store.WriteDocumentBody(ctx, hash, stored); err != nil {
		test.Fatal(err)
	}
	key, _ := store.ObjectKey(hash)
	if fake.lastHost != "127.0.0.1:9000" {
		test.Fatalf("the body went to %q", fake.lastHost)
	}
	if _, found := fake.object("/cxthub-documents-test/" + key); !found {
		test.Fatal("a custom endpoint was not addressed by path", fake.calls())
	}
}

func TestS3SignsWithTheSessionToken(test *testing.T) {
	store, fake := testS3(test, "")
	store.config.SessionToken = "a-session-token-of-temporary-credentials"
	hash, stored := testBody("six")
	if _, err := store.WriteDocumentBody(context.Background(), hash, stored); err != nil {
		test.Fatal(err)
	}
	fake.secret = "another secret entirely"
	_, err := store.ReadDocumentBody(context.Background(), mustRef(hash, stored), 1<<20)
	var refusal *S3Error
	if !errors.As(err, &refusal) || refusal.Status != 403 || refusal.Code != "SignatureDoesNotMatch" {
		test.Fatal("a request signed with the wrong secret was taken", err)
	}
	// A HEAD answer has no body, so its refusal carries the status alone.
	_, err = store.StatDocumentBody(context.Background(), hash)
	if !errors.As(err, &refusal) || refusal.Status != 403 || refusal.Code != "" {
		test.Fatal("a HEAD signed with the wrong secret was taken", err)
	}
}

func TestS3ErrorCodeIsReadOnlyWhenPlain(test *testing.T) {
	response := &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader("<Error><Code>Bad Code\nwith newline</Code></Error>"))}
	err := refusal("put", response)
	if err.Error() != "s3 put: HTTP 400" {
		test.Fatalf("an unprintable code was echoed: %q", err)
	}
}

func TestS3ListsTheBodiesOfItsLayoutInKeyOrder(test *testing.T) {
	for _, endpoint := range []string{"", "http://127.0.0.1:9000"} {
		store, fake := testS3(test, endpoint)
		ctx := context.Background()
		var hashes []domain.ContentHash
		for _, text := range []string{"one", "two", "three", "four", "five"} {
			hash, stored := testBody(text)
			if _, err := store.WriteDocumentBody(ctx, hash, stored); err != nil {
				test.Fatal(err)
			}
			hashes = append(hashes, hash)
		}
		bucket := ""
		if endpoint != "" {
			bucket = "/cxthub-documents-test"
		}
		fake.put(bucket+"/documents/v1/chunk/zz/not-a-body", fakeObject{body: []byte("x")})
		fake.put(bucket+"/elsewhere/v1/chunk/ab/outside", fakeObject{body: []byte("x")})
		slices.Sort(hashes)
		first, next, err := store.ListDocumentBodies(ctx, "", 2)
		if err != nil || next == "" || len(first) != 2 || first[0].Hash != hashes[0] || first[1].Hash != hashes[1] || next != first[1].Key {
			test.Fatalf("first page %+v %q %v", first, next, err)
		}
		_, stored := testBody("one")
		if first[0].Bytes != int64(len(stored)) && first[1].Bytes != int64(len(stored)) {
			test.Fatalf("listed sizes %+v", first)
		}
		rest, next, err := store.ListDocumentBodies(ctx, next, 100)
		if err != nil || next != "" || len(rest) != 4 || rest[2].Hash != hashes[4] || rest[3].Hash != "" || !strings.HasSuffix(rest[3].Key, "/zz/not-a-body") {
			test.Fatalf("rest %+v %q %v", rest, next, err)
		}
		if _, _, err := store.ListDocumentBodies(ctx, "elsewhere/x", 1); !errors.Is(err, domain.ErrValidation) {
			test.Fatal("a cursor outside the layout was taken", err)
		}
	}
}
