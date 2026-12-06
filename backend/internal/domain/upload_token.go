package domain

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// An upload token lets a computer that cannot sign in (a cloud agent's
// container, a CI job) upload the sessions its tools record, as the account
// that made the token. It does nothing else: the server accepts it only on the
// routes the automatic collector uses to upload (see the HTTP adapter's
// allowlist), and there it acts with the account's role in the repository as
// it is at that request.
//
// The secret is shown once, when the token is made. The server keeps only its
// hash (HashToken) and its last eight characters, to tell tokens apart.
const (
	// UploadTokenPrefix starts every upload token's secret.
	UploadTokenPrefix = "cxt_up_"
	// uploadTokenSecretBytes is the number of random bytes after the prefix.
	uploadTokenSecretBytes = 32
	// MaxLiveUploadTokens is how many tokens an account may have that are not
	// revoked.
	MaxLiveUploadTokens = 20
	// MaxUploadTokenName is the longest name, in characters.
	MaxUploadTokenName = 80
	// MaxUploadTokenMachine is the longest machine label kept, in bytes.
	MaxUploadTokenMachine = 64
	// UploadTokenTouchInterval is how often the last use of a token is
	// written down at most.
	UploadTokenTouchInterval = time.Minute
)

// UploadToken is one token as the server keeps it. Hash is never sent to
// anyone.
type UploadToken struct {
	ID          string     `json:"id"`
	UserID      string     `json:"user_id"`
	Name        string     `json:"name"`
	Hash        string     `json:"-"`
	Hint        string     `json:"hint"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	LastMachine string     `json:"last_machine,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

// Live reports whether the token is not revoked.
func (t UploadToken) Live() bool { return t.RevokedAt == nil }

// NewUploadTokenSecret makes a new secret: the prefix and 32 random bytes in
// hexadecimal. It panics if the system's random source fails, as NewID does.
func NewUploadTokenSecret() string {
	var b [uploadTokenSecretBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand failure — cannot generate safe token: " + err.Error())
	}
	return UploadTokenPrefix + hex.EncodeToString(b[:])
}

// LooksLikeUploadToken reports whether raw has the form of a secret, before
// any lookup.
func LooksLikeUploadToken(raw string) bool {
	rest, ok := strings.CutPrefix(raw, UploadTokenPrefix)
	if !ok || len(rest) != 2*uploadTokenSecretBytes {
		return false
	}
	for _, r := range rest {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// ValidateUploadTokenID checks a token's identifier.
func ValidateUploadTokenID(id string) error { return validatePrefixedHexID(id, "upt_", 32) }

// NormalizeUploadTokenName trims a name and checks it: 1 to 80 characters,
// with no control or format characters.
func NormalizeUploadTokenName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxUploadTokenName {
		return "", fmt.Errorf("%w: an upload token's name is 1 to %d characters", ErrValidation, MaxUploadTokenName)
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", fmt.Errorf("%w: an upload token's name has no control characters", ErrValidation)
		}
	}
	return name, nil
}

// UploadTokenMachine keeps what a request says of the computer it came from:
// printable characters only, at most 64 bytes, cut at a character boundary.
func UploadTokenMachine(label string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(label) {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > MaxUploadTokenMachine {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ValidateUploadToken checks a stored token.
func ValidateUploadToken(t UploadToken) error {
	if ValidateUploadTokenID(t.ID) != nil || ValidateExternalID(t.UserID) != nil || t.CreatedAt.IsZero() {
		return ErrValidation
	}
	if name, err := NormalizeUploadTokenName(t.Name); err != nil || name != t.Name {
		return ErrValidation
	}
	if !strings.HasPrefix(t.Hash, "tkh_") || len(t.Hash) != len("tkh_")+64 || len(t.Hint) != 8 {
		return ErrValidation
	}
	if UploadTokenMachine(t.LastMachine) != t.LastMachine {
		return ErrValidation
	}
	return nil
}

// ErrUploadTokenLimit refuses a new upload token while the account has
// MaxLiveUploadTokens live ones (409 upload_token_limit). Revoking one makes
// room.
var ErrUploadTokenLimit = errors.New("this account has the most upload tokens it may have; revoke one first")
