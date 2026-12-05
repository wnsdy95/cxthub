package objectstore

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"
)

// AWS Signature Version 4 for S3, with the signature in the Authorization
// header and a signed payload hash
// (https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html).

const (
	sigV4Algorithm = "AWS4-HMAC-SHA256"
	amzDateLayout  = "20060102T150405Z"
	s3Service      = "s3"
)

// Headers a transport may add or change on the way, so they are not signed.
var unsignedS3Headers = map[string]bool{
	"authorization": true, "user-agent": true, "content-length": true,
	"accept-encoding": true, "expect": true, "connection": true,
	"transfer-encoding": true, "x-amzn-trace-id": true,
}

type s3Credentials struct {
	accessKeyID     string
	secretAccessKey string
	sessionToken    string
}

// signS3Request sets X-Amz-Date, X-Amz-Content-Sha256 (the hex SHA-256 of
// the payload), X-Amz-Security-Token when there is one, and Authorization
// on request. It signs the host and every other header the request carries
// except unsignedS3Headers, so set those first. The request must have no
// query: the client never sends one.
func signS3Request(request *http.Request, payloadSHA256 string, credentials s3Credentials, region string, now time.Time) error {
	if request.URL.RawQuery != "" || request.URL.ForceQuery {
		return errors.New("s3 request signing: query parameters are not supported")
	}
	stamp := now.UTC().Format(amzDateLayout)
	request.Header.Set("X-Amz-Date", stamp)
	request.Header.Set("X-Amz-Content-Sha256", payloadSHA256)
	if credentials.sessionToken != "" {
		request.Header.Set("X-Amz-Security-Token", credentials.sessionToken)
	}
	scope := stamp[:8] + "/" + region + "/" + s3Service + "/aws4_request"
	canonical, signed := canonicalS3Request(request, payloadSHA256)
	digest := sha256.Sum256([]byte(canonical))
	toSign := sigV4Algorithm + "\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(digest[:])
	key := hmacSHA256([]byte("AWS4"+credentials.secretAccessKey), stamp[:8])
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, s3Service)
	key = hmacSHA256(key, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(key, toSign))
	request.Header.Set("Authorization", sigV4Algorithm+" Credential="+credentials.accessKeyID+"/"+scope+
		", SignedHeaders="+signed+", Signature="+signature)
	return nil
}

// canonicalS3Request returns the canonical request and its signed header
// list.
func canonicalS3Request(request *http.Request, payloadSHA256 string) (string, string) {
	host := request.Host
	if host == "" {
		host = request.URL.Host
	}
	values := map[string]string{"host": collapseHeaderSpace(host)}
	for name, list := range request.Header {
		lower := strings.ToLower(name)
		if unsignedS3Headers[lower] || lower == "host" {
			continue
		}
		parts := make([]string, len(list))
		for index, value := range list {
			parts[index] = collapseHeaderSpace(value)
		}
		values[lower] = strings.Join(parts, ",")
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	var headers strings.Builder
	for _, name := range names {
		headers.WriteString(name)
		headers.WriteByte(':')
		headers.WriteString(values[name])
		headers.WriteByte('\n')
	}
	signed := strings.Join(names, ";")
	// Method, URI, the empty query, the headers (each line ends in a newline),
	// the signed header list and the payload hash.
	return request.Method + "\n" + s3URIEncode(request.URL.Path, false) + "\n\n" +
		headers.String() + "\n" + signed + "\n" + payloadSHA256, signed
}

func collapseHeaderSpace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// s3URIEncode encodes every byte but the unreserved characters, and the
// slash unless encodeSlash, as S3's canonical URI requires: once, with
// uppercase hexadecimal digits.
func s3URIEncode(path string, encodeSlash bool) string {
	const digits = "0123456789ABCDEF"
	var out strings.Builder
	for index := 0; index < len(path); index++ {
		c := path[index]
		switch {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '-', c == '_', c == '.', c == '~':
			out.WriteByte(c)
		case c == '/' && !encodeSlash:
			out.WriteByte(c)
		default:
			out.WriteByte('%')
			out.WriteByte(digits[c>>4])
			out.WriteByte(digits[c&15])
		}
	}
	return out.String()
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}
