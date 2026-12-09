package objectstore

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The two header-signed examples of
// https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html
// (GET Object with a range, PUT Object with a storage class). Their
// documented access key ID is replaced: it is not signed, and a scanner of
// the source tree would take it for a leaked one.
const (
	exampleSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	exampleKeyID  = "TESTKEYIDFORSIGV4ONLY"
)

var exampleTime = time.Date(2013, time.May, 24, 0, 0, 0, 0, time.UTC)

func exampleRequest(test *testing.T, method, rawURL string, headers map[string]string) *http.Request {
	test.Helper()
	request, err := http.NewRequest(method, rawURL, http.NoBody)
	if err != nil {
		test.Fatal(err)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	return request
}

func signature(test *testing.T, request *http.Request) (string, string) {
	test.Helper()
	authorization := request.Header.Get("Authorization")
	_, signed, found := strings.Cut(authorization, "SignedHeaders=")
	if !found {
		test.Fatalf("authorization %q names no signed headers", authorization)
	}
	signed, value, found := strings.Cut(signed, ", Signature=")
	if !found {
		test.Fatalf("authorization %q has no signature", authorization)
	}
	return signed, value
}

func TestSignS3RequestMatchesTheAWSGetObjectExample(test *testing.T) {
	request := exampleRequest(test, http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", map[string]string{"Range": "bytes=0-9 "})
	empty := sha256.Sum256(nil)
	payload := hex.EncodeToString(empty[:])
	canonical, _ := canonicalS3Request(func() *http.Request {
		clone := request.Clone(request.Context())
		clone.Header.Set("X-Amz-Date", "20130524T000000Z")
		clone.Header.Set("X-Amz-Content-Sha256", payload)
		return clone
	}(), payload)
	wantCanonical := "GET\n/test.txt\n\nhost:examplebucket.s3.amazonaws.com\nrange:bytes=0-9\n" +
		"x-amz-content-sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855\n" +
		"x-amz-date:20130524T000000Z\n\nhost;range;x-amz-content-sha256;x-amz-date\n" +
		"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if canonical != wantCanonical {
		test.Fatalf("canonical request\n%s\nwant\n%s", canonical, wantCanonical)
	}
	if err := signS3Request(request, payload, s3Credentials{accessKeyID: exampleKeyID, secretAccessKey: exampleSecret}, "us-east-1", exampleTime); err != nil {
		test.Fatal(err)
	}
	signed, value := signature(test, request)
	if signed != "host;range;x-amz-content-sha256;x-amz-date" || value != "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41" {
		test.Fatalf("signed %q with %q", signed, value)
	}
	if !strings.HasPrefix(request.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential="+exampleKeyID+"/20130524/us-east-1/s3/aws4_request, ") {
		test.Fatalf("authorization %q names the wrong scope", request.Header.Get("Authorization"))
	}
}

func TestSignS3RequestMatchesTheAWSPutObjectExample(test *testing.T) {
	request := exampleRequest(test, http.MethodPut, "https://examplebucket.s3.amazonaws.com/test$file.text", map[string]string{
		"Date":                "Fri, 24 May 2013 00:00:00 GMT",
		"X-Amz-Storage-Class": "REDUCED_REDUNDANCY",
	})
	body := sha256.Sum256([]byte("Welcome to Amazon S3."))
	payload := hex.EncodeToString(body[:])
	if payload != "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072" {
		test.Fatal("the example payload hash changed")
	}
	if err := signS3Request(request, payload, s3Credentials{accessKeyID: exampleKeyID, secretAccessKey: exampleSecret}, "us-east-1", exampleTime); err != nil {
		test.Fatal(err)
	}
	signed, value := signature(test, request)
	if signed != "date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class" || value != "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd" {
		test.Fatalf("signed %q with %q", signed, value)
	}
}

func TestSignS3RequestMatchesTheAWSListObjectsExample(test *testing.T) {
	request := exampleRequest(test, http.MethodGet, "https://examplebucket.s3.amazonaws.com/?max-keys=2&prefix=J", nil)
	empty := sha256.Sum256(nil)
	payload := hex.EncodeToString(empty[:])
	if err := signS3Request(request, payload, s3Credentials{accessKeyID: exampleKeyID, secretAccessKey: exampleSecret}, "us-east-1", exampleTime); err != nil {
		test.Fatal(err)
	}
	signed, value := signature(test, request)
	if signed != "host;x-amz-content-sha256;x-amz-date" || value != "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7" {
		test.Fatalf("signed %q with %q", signed, value)
	}
}

func TestCanonicalS3QuerySortsAndEncodes(test *testing.T) {
	got := canonicalS3Query(url.Values{"start-after": {"documents/v1/chunk/ab/c d"}, "list-type": {"2"}, "prefix": {"documents/v1/chunk/"}})
	if want := "list-type=2&prefix=documents%2Fv1%2Fchunk%2F&start-after=documents%2Fv1%2Fchunk%2Fab%2Fc%20d"; got != want {
		test.Fatalf("canonical query %q, want %q", got, want)
	}
}

func TestSignS3RequestSignsTheSessionTokenAndNotTransportHeaders(test *testing.T) {
	request := exampleRequest(test, http.MethodHead, "https://bucket-name.s3.us-east-1.amazonaws.com/documents/v1/chunk/ab/ab", map[string]string{
		"User-Agent": "changes on the way", "Accept-Encoding": "gzip",
	})
	if err := signS3Request(request, "UNSIGNED", s3Credentials{accessKeyID: exampleKeyID, secretAccessKey: exampleSecret, sessionToken: "token-of-a-session"}, "us-east-1", exampleTime); err != nil {
		test.Fatal(err)
	}
	signed, _ := signature(test, request)
	if signed != "host;x-amz-content-sha256;x-amz-date;x-amz-security-token" || request.Header.Get("X-Amz-Security-Token") != "token-of-a-session" {
		test.Fatalf("signed %q", signed)
	}
	if strings.Contains(request.Header.Get("Authorization"), exampleSecret) {
		test.Fatal("the secret left the process")
	}
	query := exampleRequest(test, http.MethodGet, "https://bucket-name.s3.us-east-1.amazonaws.com/?prefix=a&list-type=2", nil)
	if err := signS3Request(query, "UNSIGNED", s3Credentials{accessKeyID: exampleKeyID, secretAccessKey: exampleSecret}, "us-east-1", exampleTime); err == nil {
		test.Fatal("a query was signed without its canonical form")
	}
}

func TestS3URIEncodeKeepsOnlyUnreservedCharacters(test *testing.T) {
	for raw, want := range map[string]string{
		"/documents/v1/chunk/ab/abc": "/documents/v1/chunk/ab/abc",
		"/test$file.text":            "/test%24file.text",
		"/a b+c~d_e-f.g":             "/a%20b%2Bc~d_e-f.g",
		"/\u00e9":                    "/%C3%A9",
	} {
		if got := s3URIEncode(raw, false); got != want {
			test.Fatalf("s3URIEncode(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := s3URIEncode("a/b", true); got != "a%2Fb" {
		test.Fatalf("an encoded slash came out as %q", got)
	}
}
