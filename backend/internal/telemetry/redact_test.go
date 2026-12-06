package telemetry

import (
	"strings"
	"testing"
)

// Token-shaped fixtures are written in pieces, so that no whole token appears in the source for a secret scanner
// to find. None is a real credential.
const (
	fakeJWT         = "eyJhbGci" + "OiJSUzI1NiJ9.eyJzdWIi" + "OiJhbGljZSJ9.c2lnbmF0" + "dXJl"
	fakeGitHubToken = "gh" + "p_0123456789abcdefghij" + "ABCDEFGHIJ012345"
	fakeFineGrained = "github" + "_pat_11ABCDEFG0123456789" + "_abcdefghijklmnop"
)

// Every sample below carries a canary that must never survive redaction. The
// values are synthetic; none is a real credential.
func TestRedactMasksWhatMustNotLeave(t *testing.T) {
	redactor := NewRedactor("https://git.example.test")
	cases := []struct {
		name    string
		input   string
		secrets []string
	}{
		{"jwt", "verify id token " + fakeJWT + " failed", []string{"eyJhbGci", "c2lnbmF0"}},
		{"bearer header", "got Authorization: Bearer abcdef0123456789abcdef", []string{"abcdef0123456789abcdef"}},
		{"cli token", "token sess_cli_AbCdEf123456789xyz revoked", []string{"AbCdEf123456789xyz"}},
		{"github token", "clone with " + fakeGitHubToken + " failed", []string{"0123456789abcdefghij"}},
		{"github fine grained", fakeFineGrained, []string{"11ABCDEFG0123456789"}},
		{"aws key", "key AKIAIOSFODNN7EXAMPLE rejected", []string{"AKIAIOSFODNN7EXAMPLE"}},
		{"firebase key", "key AIzaSyA1234567890abcdefghijklmnopqrstuvw rejected", []string{"AIzaSyA1234567890"}},
		{"invitation id", "invite ci_0123456789abcdef0123456789abcdef not found", []string{"0123456789abcdef0123456789abcdef"}},
		{"sha256 id", "document sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef missing", []string{"0123456789abcdef"}},
		{"repository id", "repo 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 not found", []string{"9f86d081884c7d65"}},
		{"long opaque", "secret AbCdEfGhIjKlMnOpQrStUvWxYz0123456789AbCdEf rejected", []string{"AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"}},
		{"password field", "dial failed: password=hunter2hunter2 refused", []string{"hunter2hunter2"}},
		{"api key field", `config api_key: "k-12345678" invalid`, []string{"k-12345678"}},
		{"private key", "bad key -----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEF\n-----END PRIVATE KEY-----", []string{"MIIEvQIBADANBgkqhkiG9w0BAQEF"}},
		{"https url", "fetch https://cxthub.io/alice/private-repo?tab=sessions failed", []string{"alice", "private-repo", "cxthub.io"}},
		{"url with credentials", "clone https://user:pass@github.com/alice/private-repo.git failed", []string{"user:pass", "private-repo"}},
		{"database url", "connect postgres://cxt_user:s3cret@db.internal:5432/cxthub failed", []string{"s3cret", "db.internal", "cxt_user"}},
		{"scp address", "fetch git@github.com:alice/private-repo.git failed", []string{"alice", "private-repo"}},
		{"hosted address without scheme", "no repository at cxthub.io/alice/private-repo", []string{"alice", "private-repo"}},
		{"hosted address cxthub.com", "no repository at www.cxthub.com/alice/private-repo", []string{"alice", "private-repo"}},
		{"configured host", "no repository at git.example.test/alice/private-repo", []string{"alice", "private-repo"}},
		{"api path", "GET /api/v1/repos/abc123/anchored-sessions/claude/xyz returned 500", []string{"abc123", "xyz", "anchored-sessions"}},
		{"web path", "redirect to /w/someid failed", []string{"someid"}},
		{"email", "invite alice@example.com failed", []string{"alice@example.com"}},
		{"ipv4", "dial 10.1.2.3:5432: refused", []string{"10.1.2.3"}},
		{"ipv6", "dial [2001:db8::1]:5432: refused", []string{"2001:db8"}},
		{"pg key detail", `ERROR: duplicate key value violates unique constraint "repos_pkey" DETAIL: Key (owner, slug)=(alice, private-repo) already exists.`, []string{"alice", "private-repo"}},
		{"pg key without detail label", "Key (owner_username, slug)=(alice, private-repo) already exists", []string{"alice", "private-repo"}},
		{"connection fields", "failed to connect to host=db.internal user=cxt_user database=cxthub: refused", []string{"db.internal", "cxt_user"}},
		{"quoted name", `repository "private-repo" of user 'alice' not found`, []string{"private-repo", "alice"}},
		{"backquoted name", "namespace `acme-secret` not found", []string{"acme-secret"}},
		{"sql literal", `insert failed: INSERT INTO notes (body) VALUES ('please fix the login bug')`, []string{"please fix the login bug"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := redactor.Redact(test.input)
			for _, secret := range test.secrets {
				if strings.Contains(got, secret) {
					t.Errorf("redacted text still holds %q:\n  in:  %s\n  out: %s", secret, test.input, got)
				}
			}
		})
	}
}

// What an operator needs to read an error stays readable.
func TestRedactKeepsWhatDebuggingNeeds(t *testing.T) {
	redactor := NewRedactor()
	cases := []struct{ input, want string }{
		{"context deadline exceeded", "context deadline exceeded"},
		{"internal error: pq: relation does not exist", "internal error: pq: relation does not exist"},
		{`ERROR: duplicate key value violates unique constraint "repos_owner_slug_key" (SQLSTATE 23505)`, `constraint "repos_owner_slug_key"`},
		{`ERROR: relation "repositories" does not exist`, `relation "repositories"`},
		{"verify schema (run cxt-admin migrate --apply before serving): version 188 < 189", "version 188 < 189"},
		{"open internal/adapters/store/very_long_path_with_only_letters_and_underscores_here: no such file", "very_long_path_with_only_letters_and_underscores_here"},
		{"HTTP 503 from GET /api/v1/repos/{repoID}", "HTTP 503 from GET"},
		{"cxt-worker requires CXT_EXECUTION_PROFILE=bounded-documents-v1 or bounded-workers-v1", "CXT_EXECUTION_PROFILE=bounded-documents-v1 or bounded-workers-v1"},
	}
	for _, test := range cases {
		if got := redactor.Redact(test.input); !strings.Contains(got, test.want) {
			t.Errorf("Redact(%q) = %q, want it to keep %q", test.input, got, test.want)
		}
	}
}

func TestRedactBoundsLengthAndKeepsEmpty(t *testing.T) {
	redactor := NewRedactor()
	if got := redactor.Redact(""); got != "" {
		t.Fatalf("empty text became %q", got)
	}
	long := strings.Repeat("an ordinary sentence of words. ", 200)
	if got := redactor.Redact(long); len(got) > maxMessageBytes+len("…") {
		t.Fatalf("a long message kept %d bytes", len(got))
	}
	var nilRedactor *Redactor
	if got := nilRedactor.Redact("mail alice@example.com"); strings.Contains(got, "alice") {
		t.Fatalf("a nil redactor must still redact: %q", got)
	}
}

func TestRedactorIgnoresMalformedHosts(t *testing.T) {
	redactor := NewRedactor("", "  ", "not a host", "https://good.example.test/ignored/path")
	if got := redactor.Redact("see good.example.test/alice/private-repo"); strings.Contains(got, "private-repo") {
		t.Fatalf("a configured host's repository address survived: %q", got)
	}
}
