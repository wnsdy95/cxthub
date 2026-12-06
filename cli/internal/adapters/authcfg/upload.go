package authcfg

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
)

// An upload token lets cxt upload sessions from a computer that cannot sign
// in: a cloud agent's container or a CI job. It is made in the web's account
// settings and does nothing but upload (the server accepts it only on the
// routes the automatic collector uses). It is sent in its own header,
// Cxt-Upload-Token, never in Authorization, and only when cxt has no login
// for the server.
const (
	// UploadTokenEnv holds an upload token in CI and other clouds, from
	// their secret store.
	UploadTokenEnv = "CXT_UPLOAD_TOKEN"
	// ClaudeCodeRemoteEnv is set in Claude Code's cloud containers.
	ClaudeCodeRemoteEnv = "CLAUDE_CODE_REMOTE"
	// CloudUploadTokenPlaceholder is what cxt sends in a Claude Code cloud
	// container without CXT_UPLOAD_TOKEN. The environment's network secret
	// for the server's host, with header Cxt-Upload-Token, replaces it on the
	// way out, so the real token is never inside the container. Without that
	// secret the server refuses it as an unknown token.
	CloudUploadTokenPlaceholder = "cxt-cloud-upload-token-placeholder"
)

// UploadIdentityKind says whom automatic uploads go as.
type UploadIdentityKind string

const (
	// UploadAsSignedIn is a device login or CXT_TOKEN: everything goes as
	// that account and no upload token is sent.
	UploadAsSignedIn UploadIdentityKind = "signed in"
	// UploadAsToken is CXT_UPLOAD_TOKEN.
	UploadAsToken UploadIdentityKind = "upload token"
	// UploadAsCloudToken is the placeholder a Claude Code cloud environment's
	// network secret replaces.
	UploadAsCloudToken UploadIdentityKind = "cloud upload token"
	// UploadAsNobody uploads nothing.
	UploadAsNobody UploadIdentityKind = "none"
)

// UploadIdentity answers how automatic uploads authenticate, given whether
// cxt has a login for the server, and the upload token to send, if any.
func UploadIdentity(signedIn bool) (UploadIdentityKind, string) {
	if signedIn {
		return UploadAsSignedIn, ""
	}
	if token := strings.TrimSpace(os.Getenv(UploadTokenEnv)); token != "" {
		return UploadAsToken, token
	}
	if os.Getenv(ClaudeCodeRemoteEnv) != "" {
		return UploadAsCloudToken, CloudUploadTokenPlaceholder
	}
	return UploadAsNobody, ""
}

// UploadToken answers the upload token to send when cxt has no login for the
// server, or "".
func UploadToken() string {
	_, token := UploadIdentity(false)
	return token
}

// HasUploadIdentity reports whether uploads can go without a login.
func HasUploadIdentity() bool { return UploadToken() != "" }

// UploadTokenRefusal says why the server refused an upload.
type UploadTokenRefusal string

const (
	// UploadTokenInvalid: the server read the token and does not know it
	// (401 upload_token_invalid).
	UploadTokenInvalid UploadTokenRefusal = "invalid"
	// UploadTokenNotReceived: cxt sent the header, but the server answered
	// as to a request without any credential: something between them (a
	// proxy or a rewrite) dropped it.
	UploadTokenNotReceived UploadTokenRefusal = "not received"
)

// UploadTokenHelp is what to do when the server refuses the upload token
// cxt sends.
func UploadTokenHelp(kind UploadIdentityKind, why UploadTokenRefusal) string {
	if why == UploadTokenNotReceived {
		return "cxt sent the upload token in the Cxt-Upload-Token header, but it did not reach the server: the server answered as if no credential was sent. " +
			"The token itself may be fine. Something between this computer and the server dropped the header; uploads from here wait until it passes."
	}
	if kind == UploadAsCloudToken {
		return "no upload token is set for this cloud environment, so its sessions are not uploaded. " +
			"Make one on the server's web, in Account settings → Upload tokens, then add it to the environment as a network secret " +
			"for the host of the repository's address (cxthub.io for https://cxthub.io/<owner>/<repository>), with header Cxt-Upload-Token and no prefix. New sessions pick it up."
	}
	return "the server refused the upload token in " + UploadTokenEnv + ": it was revoked, or it is not one. " +
		"Make a new one on the server's web, in Account settings → Upload tokens, and put it in " + UploadTokenEnv + "."
}

func uploadTokenRefusedPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cxt", "upload-token-refused"), nil
}

// NoteUploadTokenRefused writes down that the server refused the upload
// token. It answers true only the first time since the token last worked,
// so the refusal is said once and not on every run.
func NoteUploadTokenRefused(now time.Time, why UploadTokenRefusal) bool {
	path, err := uploadTokenRefusedPath()
	if err != nil {
		return false
	}
	if _, err := os.Stat(path); err == nil {
		return false
	}
	if err := providerfs.EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return false
	}
	return providerfs.WriteRegularFileAtomic(path, []byte(now.UTC().Format(time.RFC3339)+"\n"+string(why)+"\n"), 0o600) == nil
}

// UploadTokenRefusedAt answers when and why the server last refused the
// upload token, while it has not worked since.
func UploadTokenRefusedAt() (time.Time, UploadTokenRefusal, bool) {
	path, err := uploadTokenRefusedPath()
	if err != nil {
		return time.Time{}, "", false
	}
	raw, err := providerfs.ReadRegularFile(path)
	if err != nil {
		return time.Time{}, "", false
	}
	when, why, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(when))
	if UploadTokenRefusal(strings.TrimSpace(why)) != UploadTokenNotReceived {
		why = string(UploadTokenInvalid)
	}
	return at, UploadTokenRefusal(strings.TrimSpace(why)), err == nil
}

// ClearUploadTokenRefused forgets a refusal once the token works.
func ClearUploadTokenRefused() {
	if path, err := uploadTokenRefusedPath(); err == nil {
		_ = os.Remove(path)
	}
}
