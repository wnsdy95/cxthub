package telemetry

import (
	"net/url"
	"os"
	"regexp"
	"strings"
)

// maxMessageBytes bounds what one error message may carry to Sentry. A longer
// message is cut, so that a payload an error echoed back cannot travel whole.
const maxMessageBytes = 1024

// Redactor masks what an error message must never carry out of the process:
// secrets and tokens, URLs and repository addresses, e-mail and IP addresses,
// the connection settings of a database and the values a database error names.
//
// It works on text, so it is a second line of defence. The first is that the
// events carry no request data at all (see scrubEvent).
type Redactor struct {
	hostAddress *regexp.Regexp
}

var (
	privateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)
	// Anything with a scheme: https://, postgres://, git+ssh:// and so on.
	anyURL = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>)\]}]+`)
	// Written for git: git@host:owner/repository(.git).
	scpAddress = regexp.MustCompile(`(?i)\b[a-z0-9._-]+@[a-z0-9.-]+\.[a-z]{2,}:[^\s"'<>)\]}]+`)
	// The hosted service's own addresses, with or without a scheme.
	hostedAddress = regexp.MustCompile(`(?i)\b(?:[a-z0-9-]+\.)*cxthub\.(?:io|com)(?::\d+)?(?:/[^\s"'<>)\]}]*)?`)
	// The paths the web app and the API address a repository by.
	apiPath     = regexp.MustCompile(`(^|[\s"'(=:])/(?:api/v1|w|oauth|mcp)(?:/[^\s"'<>)\]}]*|\b)`)
	emailAddr   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+`)
	ipv4        = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`)
	ipv6        = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{1,4}:){2,7}[0-9a-f]{0,4}\b|\[[0-9a-f:]+\](?::\d+)?`)
	jwt         = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`)
	authScheme  = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	namedToken  = regexp.MustCompile(`\b(?:sess_[A-Za-z0-9_-]{6,}|(?:gh[pousr]_|github_pat_|glpat-|sk-|xox[abprs]-|sntrys_|sntryu_)[A-Za-z0-9_-]{10,}|AIza[A-Za-z0-9_-]{20,}|(?:AKIA|ASIA)[0-9A-Z]{16}|(?:ci|req)_[0-9a-f]{16,}|sha256:[0-9a-f]{8,})`)
	secretField = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key|authorization|credential|dsn|private[_-]?key)[a-z0-9_.-]*)(\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)`)
	// The key=value words of a PostgreSQL connection error.
	connectionField = regexp.MustCompile(`(?i)\b(host|hostaddr|user|dbname|database|port|sslmode|service|application_name)=("[^"]*"|'[^']*'|[^\s,;]+)`)
	// DETAIL: Key (owner, slug)=(alice, private-repo) already exists.
	databaseKey    = regexp.MustCompile(`(?i)\bKey \([^)]*\)=\([^)]*\)`)
	databaseDetail = regexp.MustCompile(`(?i)\b(?:DETAIL|HINT|CONTEXT|WHERE):.*`)
	// A run of hexadecimal digits or of URL-safe characters that is long enough to be a secret, a hash, or an
	// identifier derived from one. Repository identifiers are content hashes.
	longHex    = regexp.MustCompile(`\b[0-9a-fA-F]{32,}\b`)
	longOpaque = regexp.MustCompile(`[A-Za-z0-9_+/-]{40,}={0,2}`)
	digit      = regexp.MustCompile(`[0-9]`)
	letter     = regexp.MustCompile(`[A-Za-z]`)
	// A quoted string. Only the name of a database object keeps its text (see maskQuoted).
	quoted = regexp.MustCompile("\"[^\"\\n]*\"|'[^'\\n]*'|`[^`\\n]*`")
	// Database objects the way PostgreSQL names them in errors: constraint "x", relation "x".
	databaseObject = regexp.MustCompile(`(?i)\b(?:constraint|relation|table|column|index|sequence|function|type|schema|trigger|extension|role|database)\s+$`)
	identifierText = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	spaces         = regexp.MustCompile(`[ \t]{2,}`)
	// owner/repository, with or without more path after it, written bare. Names have no dot, so a
	// first segment with one is a host or a module path and is left alone.
	bareAddress = regexp.MustCompile(`(^|[^A-Za-z0-9_./:@-])([A-Za-z][A-Za-z0-9_-]*(?:/[A-Za-z0-9][A-Za-z0-9._-]*){1,4})`)
)

// notAddresses are first path segments of text that has the shape of an address and is not one: Go
// package paths, directories of this repository, and media types.
var notAddresses = map[string]bool{
	"archive": true, "bufio": true, "bytes": true, "compress": true, "container": true, "context": true, "crypto": true,
	"database": true, "debug": true, "embed": true, "encoding": true, "errors": true, "flag": true, "fmt": true, "go": true,
	"hash": true, "html": true, "image": true, "index": true, "io": true, "iter": true, "log": true, "maps": true, "math": true,
	"mime": true, "net": true, "os": true, "path": true, "reflect": true, "regexp": true, "runtime": true, "slices": true,
	"sort": true, "strconv": true, "strings": true, "sync": true, "syscall": true, "testing": true, "text": true,
	"time": true, "unicode": true, "unique": true, "internal": true, "cmd": true,
	"application": true, "audio": true, "font": true, "message": true, "model": true, "multipart": true, "video": true,
	"tcp": true, "udp": true, "unix": true,
}

// NewRedactor returns a Redactor that also treats the given hosts, the
// addresses a deployment serves its own repositories from, as repository
// addresses wherever they appear.
func NewRedactor(hosts ...string) *Redactor {
	var names []string
	for _, host := range hosts {
		host = strings.TrimSpace(host)
		if strings.Contains(host, "://") {
			if parsed, err := url.Parse(host); err == nil {
				host = parsed.Host
			}
		}
		if host = strings.ToLower(strings.TrimSuffix(host, "/")); host != "" && !strings.ContainsAny(host, " \t/") {
			names = append(names, regexp.QuoteMeta(host))
		}
	}
	redactor := &Redactor{}
	if len(names) > 0 {
		redactor.hostAddress = regexp.MustCompile(`(?i)\b(?:` + strings.Join(names, "|") + `)(?::\d+)?(?:/[^\s"'<>)\]}]*)?`)
	}
	return redactor
}

// hostsFromEnvironment names the hosts this process serves repositories from.
func hostsFromEnvironment(getenv func(string) string) []string {
	var hosts []string
	for _, name := range []string{"CXT_PUBLIC_URL", "CXT_MCP_PUBLIC_URL", "CXT_WEB_URL"} {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			hosts = append(hosts, value)
		}
	}
	return hosts
}

var defaultRedactor = NewRedactor()

func newEnvironmentRedactor() *Redactor { return NewRedactor(hostsFromEnvironment(os.Getenv)...) }

// Redact returns text with everything listed on Redactor masked, and at most
// maxMessageBytes long. The empty string stays empty.
func (r *Redactor) Redact(text string) string {
	if text == "" {
		return ""
	}
	if r == nil {
		r = defaultRedactor
	}
	text = privateKeyBlock.ReplaceAllString(text, "[private key]")
	text = databaseDetail.ReplaceAllString(text, "[detail]")
	text = databaseKey.ReplaceAllString(text, "Key [values]")
	// URLs go first: they hold the other things (hosts, paths, credentials) whole.
	text = anyURL.ReplaceAllString(text, "[url]")
	text = scpAddress.ReplaceAllString(text, "[address]")
	text = hostedAddress.ReplaceAllString(text, "[repository]")
	if r.hostAddress != nil {
		text = r.hostAddress.ReplaceAllString(text, "[repository]")
	}
	text = apiPath.ReplaceAllString(text, "$1[path]")
	text = jwt.ReplaceAllString(text, "[token]")
	text = authScheme.ReplaceAllString(text, "[token]")
	text = namedToken.ReplaceAllString(text, "[token]")
	text = secretField.ReplaceAllString(text, "$1$2[redacted]")
	text = connectionField.ReplaceAllString(text, "$1=[redacted]")
	text = emailAddr.ReplaceAllString(text, "[email]")
	text = bareAddress.ReplaceAllStringFunc(text, maskBareAddress)
	text = ipv4.ReplaceAllString(text, "[ip]")
	text = ipv6.ReplaceAllString(text, "[ip]")
	text = longHex.ReplaceAllString(text, "[hex]")
	text = longOpaque.ReplaceAllStringFunc(text, func(run string) string {
		// A path of words has no digits; a secret mixes letters and digits.
		if digit.MatchString(run) && letter.MatchString(run) {
			return "[token]"
		}
		return run
	})
	text = maskQuoted(text)
	text = spaces.ReplaceAllString(text, " ")
	if len(text) > maxMessageBytes {
		text = strings.ToValidUTF8(text[:maxMessageBytes], "") + "…"
	}
	return text
}

// maskBareAddress masks owner/repository written without a host, unless the
// text is one of the shapes in notAddresses.
func maskBareAddress(match string) string {
	prefix := ""
	if match != "" && !isAddressStart(match[0]) {
		prefix, match = match[:1], match[1:]
	}
	first, _, _ := strings.Cut(match, "/")
	if notAddresses[strings.ToLower(first)] {
		return prefix + match
	}
	return prefix + "[repository]"
}

func isAddressStart(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

// maskQuoted keeps the text of a quoted string only when PostgreSQL put it
// there to name one of its own objects (constraint "repos_pkey"). Any other
// quoted text may be a user name, a repository name or a line of a
// conversation, and is masked.
func maskQuoted(text string) string {
	var out strings.Builder
	last := 0
	for _, loc := range quoted.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		out.WriteString(text[last:start])
		last = end
		inner := text[start+1 : end-1]
		if text[start] == '"' && identifierText.MatchString(inner) && databaseObject.MatchString(text[:start]) {
			out.WriteString(text[start:end])
			continue
		}
		out.WriteByte(text[start])
		out.WriteString("[text]")
		out.WriteByte(text[end-1])
	}
	out.WriteString(text[last:])
	return out.String()
}
